package graph

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"
)

// maxBlastDefinitions and maxBlastListed keep blast radius output small enough
// for an agent's context while still saying how much was left out.
const (
	maxBlastDefinitions = 8
	maxBlastListed      = 25
)

// BlastResult is the graph-based blast radius of every Go definition of a name.
type BlastResult struct {
	Symbol           string          `json:"symbol"`
	Method           string          `json:"method"`
	TotalDefinitions int             `json:"total_definitions"`
	Warnings         []string        `json:"warnings,omitempty"`
	Definitions      []*ImpactReport `json:"definitions"`
}

// AnalyzeBlast finds the Go definitions of symbol and reports each one's impact.
// symbol may be "Name", "Recv.Name" or "path/file.go:Name". It returns nil if
// there is no Go definition, so callers can fall back to a text search.
func AnalyzeBlast(ctx context.Context, database *sql.DB, rootDir, symbol string) (*BlastResult, error) {
	if err := EnsureFresh(ctx, database, rootDir); err != nil {
		return nil, err
	}
	return AnalyzeBlastStored(ctx, database, symbol)
}

// AnalyzeBlastStored is AnalyzeBlast on the graph as stored, without
// bringing it up to date first (see Prepare).
func AnalyzeBlastStored(ctx context.Context, database *sql.DB, symbol string) (*BlastResult, error) {
	name, file, qual := strings.TrimSpace(symbol), "", ""
	if i := strings.LastIndex(name, ":"); i >= 0 {
		file, name = strings.ReplaceAll(name[:i], "\\", "/"), name[i+1:]
	}
	if i := strings.LastIndex(name, "."); i >= 0 {
		qual, name = name[:i], name[i+1:]
	}

	// Go is type-checked. Python, JavaScript and TypeScript have call edges
	// only when the tree-sitter pass is on, and classes count there because a
	// call to a class is a call to its constructor.
	// Java is parsed by the Java pass unless it was turned off.
	where := `kind IN ('function', 'method') AND file_path LIKE '%.go'`
	if javaASTEnabled() {
		where = `((` + where + `) OR (kind IN ('function', 'method', 'class', 'interface', 'model', 'struct') AND file_path LIKE '%.java'))`
	}
	if treeSitterEnabled() {
		where = `(` + where + ` OR
			(kind IN ('function', 'method', 'class') AND (file_path LIKE '%.py' OR file_path LIKE '%.js' OR
			file_path LIKE '%.jsx' OR file_path LIKE '%.mjs' OR file_path LIKE '%.cjs' OR file_path LIKE '%.ts' OR file_path LIKE '%.tsx')))`
	}
	rows, err := database.QueryContext(ctx, `
		SELECT id, file_path, signature FROM graph_nodes
		WHERE label = ? AND `+where+`
		ORDER BY file_path, line_number;
	`, name)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var ids []string
	for rows.Next() {
		var id, path, sig string
		if err := rows.Scan(&id, &path, &sig); err != nil {
			return nil, err
		}
		if file != "" && path != file && !strings.HasSuffix(path, "/"+file) {
			continue
		}
		// For Java, Class.method selects the class; other languages keep
		// matching every definition of the name, as before.
		if qual != "" && strings.HasSuffix(path, ".java") && !qualifierMatches(sig, id, qual) {
			continue
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, nil
	}

	reports := make([]*ImpactReport, 0, len(ids))
	for _, id := range ids {
		report, err := AnalyzeImpact(ctx, database, id)
		if err != nil {
			return nil, err
		}
		reports = append(reports, report)
	}
	// The definitions most likely to matter come first.
	sort.SliceStable(reports, func(i, j int) bool {
		return len(reports[i].DirectCallers)+len(reports[i].Transitive) > len(reports[j].DirectCallers)+len(reports[j].Transitive)
	})
	method := "type_checked_call_graph"
	for _, r := range reports {
		if !strings.HasSuffix(r.TargetNode.FilePath, ".go") {
			method = "call_graph"
			break
		}
	}
	result := &BlastResult{Symbol: name, Method: method, TotalDefinitions: len(reports), Definitions: reports, Warnings: Warnings(ctx, database)}
	if len(reports) > maxBlastDefinitions {
		result.Definitions = reports[:maxBlastDefinitions]
	}
	return result, nil
}

// Format renders a blast result as compact text for the CLI and MCP tool.
func (r *BlastResult) Format() string {
	var sb strings.Builder
	if r.Method == "call_graph" {
		fmt.Fprintf(&sb, "Blast radius for '%s': %d definition(s)\n", r.Symbol, r.TotalDefinitions)
	} else {
		fmt.Fprintf(&sb, "Blast radius for '%s' (type-checked Go call graph): %d definition(s)\n", r.Symbol, r.TotalDefinitions)
	}
	if r.TotalDefinitions > 1 {
		sb.WriteString("Several definitions share this name. Use file.go:Name to select one.\n")
	}
	for _, def := range r.Definitions {
		fmt.Fprintf(&sb, "\n%s:%d  %s\n", def.TargetNode.FilePath, def.TargetNode.LineNumber, firstNonEmpty(def.TargetNode.Signature, def.TargetNode.Label))
		fmt.Fprintf(&sb, "  Risk: %s | %d direct, %d indirect callers | %d file(s) | %d test(s)\n",
			def.RiskLevel, len(def.DirectCallers), len(def.Transitive), len(def.ImpactedFiles), len(def.TestsToRun))
		if r.Method == "call_graph" {
			if s := describeResolutions(def.CallerResolutions); s != "" {
				fmt.Fprintf(&sb, "  Callers found by: %s\n", s)
			}
		}
		writeNodes(&sb, "Direct callers", def.DirectCallers)
		writeNodes(&sb, "Indirect callers (2 hops)", def.Transitive)
		writeNodes(&sb, "Affected entry points", def.EntryPoints)
		writeNodes(&sb, "Tests to run", def.TestsToRun)
		if len(def.PossibleCallers) > 0 {
			sb.WriteString("  Possible callers the graph could not resolve (check by hand):\n")
			for i, p := range def.PossibleCallers {
				if i == maxBlastListed {
					fmt.Fprintf(&sb, "    ... and %d more\n", len(def.PossibleCallers)-maxBlastListed)
					break
				}
				fmt.Fprintf(&sb, "    %s\n", p)
			}
		}
	}
	if hidden := r.TotalDefinitions - len(r.Definitions); hidden > 0 {
		fmt.Fprintf(&sb, "\n%d more definition(s) with fewer callers not shown.\n", hidden)
	}
	for _, w := range r.Warnings {
		fmt.Fprintf(&sb, "\nWarning: %s\n", w)
	}
	sb.WriteString("\nThese are known callers, not a guarantee: calls through standard library interfaces and reflection are not included.")
	if r.hasJava() {
		sb.WriteString("\nJava callers come from the syntax tree with declared types (fields, parameters, locals, return types), " +
			"not a compiler: calls whose receiver type needs inference (lambda parameters, generic results) are listed as unresolved, " +
			"and calls through an interface with several implementations are reported, not followed.")
	}
	if r.Method == "call_graph" && !r.onlyJava() {
		sb.WriteString("\nPython, JavaScript and TypeScript callers come from tree-sitter with import-aware name matching, not type checking. " +
			"A method call (obj.m()) is matched by name only, and a call whose target is ambiguous is left out, so use find_references to see every textual mention.")
	}
	return sb.String()
}

func (r *BlastResult) hasJava() bool {
	for _, d := range r.Definitions {
		if strings.HasSuffix(d.TargetNode.FilePath, ".java") {
			return true
		}
	}
	return false
}

func (r *BlastResult) onlyJava() bool {
	for _, d := range r.Definitions {
		if !strings.HasSuffix(d.TargetNode.FilePath, ".java") {
			return false
		}
	}
	return true
}

// resolutionOrder lists how callers were found, most trustworthy first.
var resolutionOrder = []string{"type-checked", ResolutionTypeResolved, ResolutionSameClass, ResolutionStaticImport,
	ResolutionFramework, ResolutionSameFile, ResolutionImport, ResolutionSpringQualifier, ResolutionSpringPrimary,
	ResolutionDispatch, "via-supertype", ResolutionOverload, ResolutionName, "inferred"}

// describeResolutions renders caller counts in order of trustworthiness.
func describeResolutions(counts map[string]int) string {
	var parts []string
	done := map[string]bool{}
	for _, k := range resolutionOrder {
		done[k] = true
		if n := counts[k]; n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n, k))
		}
	}
	var rest []string
	for k := range counts {
		if !done[k] && counts[k] > 0 {
			rest = append(rest, k)
		}
	}
	sort.Strings(rest)
	for _, k := range rest {
		parts = append(parts, fmt.Sprintf("%d %s", counts[k], k))
	}
	return strings.Join(parts, ", ")
}

func writeNodes(sb *strings.Builder, title string, nodes []Node) {
	if len(nodes) == 0 {
		return
	}
	fmt.Fprintf(sb, "  %s:\n", title)
	for i, n := range nodes {
		if i == maxBlastListed {
			fmt.Fprintf(sb, "    ... and %d more\n", len(nodes)-maxBlastListed)
			return
		}
		reason := ""
		if r := n.Metadata["reason"]; r != "" {
			reason = "  - " + r
			if l := n.Metadata["test_link"]; l != "" {
				reason += " [" + l + "]"
			}
		}
		if n.LineNumber > 0 {
			fmt.Fprintf(sb, "    %s (%s:%d)%s\n", stepName(n), n.FilePath, n.LineNumber, reason)
		} else {
			fmt.Fprintf(sb, "    %s%s\n", n.FilePath, reason)
		}
	}
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
