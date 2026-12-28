package graph

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// FormatFlow renders an execution flow as an indented trace in which every
// hop names the edge that justifies it: kind, how it was resolved, its
// confidence and the source line it was read from.
func FormatFlow(f *ExecutionFlow) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "Execution flow from %s (%s:%d)\n", stepName(f.EntryPoint), f.EntryPoint.FilePath, f.EntryPoint.LineNumber)
	if s := f.EntryPoint.Metadata["security_rule"]; s != "" {
		fmt.Fprintf(&sb, "  security: %s [inferred from path pattern]\n", s)
	}
	if s := f.EntryPoint.Metadata["method_security"]; s != "" {
		fmt.Fprintf(&sb, "  method security: %s\n", s)
	}
	fmt.Fprintf(&sb, "%d step(s), max depth %d, %d branch point(s)\n\n", f.TotalSteps, f.MaxDepth, f.BranchPoints)
	for _, st := range f.Steps[min(1, len(f.Steps)):] {
		indent := strings.Repeat("  ", st.Depth)
		role := string(st.Node.Kind)
		if r := st.Node.Metadata["stereotype"]; r != "" {
			role += ", " + r
		}
		fmt.Fprintf(&sb, "%s-> %s [%s] %s:%d\n", indent, stepName(st.Node), role, st.Node.FilePath, st.Node.LineNumber)
		if e := st.CallEdge; e != nil {
			via := ""
			if v := e.Metadata["via"]; v != "" {
				via = " via " + v
			}
			if v := e.Metadata["inherited_from"]; v != "" {
				via = " inherited from " + v
			}
			fmt.Fprintf(&sb, "%s   %s, %s%s, confidence %.2f, at %s:%d\n", indent, e.Kind, EdgeResolution(*e), via, e.Confidence, e.LocationFile, e.LocationLine)
		}
	}
	if len(f.RelatedTests) > 0 {
		sb.WriteString("\nRelated tests:\n")
		for _, t := range f.RelatedTests {
			how := t.Metadata["test_link"]
			if how == "" {
				how = "name match"
			}
			fmt.Fprintf(&sb, "  %s (%s:%d) covers %s [%s]\n", stepName(t), t.FilePath, t.LineNumber, t.Metadata["covers"], how)
		}
	} else {
		sb.WriteString("\nRelated tests: none found.\n")
	}
	if len(f.Unresolved) > 0 {
		sb.WriteString("\nNot followed (unresolved or ambiguous calls on this path):\n")
		for _, u := range f.Unresolved {
			fmt.Fprintf(&sb, "  %s\n", u)
		}
	}
	sb.WriteString("\nEdges below confidence 0.50 (such as an interface call with several implementations) are not followed; they are listed above instead.")
	return sb.String()
}

// Relation names accepted by Relationships.
var RelationNames = []string{
	"implementations", "subclasses", "supertypes", "dependencies", "dependents",
	"endpoints", "components", "entities", "config", "tests",
}

// RelatedItem is one answer to a relationship query, with its evidence.
type RelatedItem struct {
	Node       Node    `json:"node"`
	Relation   string  `json:"relation"`
	Resolution string  `json:"resolution,omitempty"`
	Confidence float64 `json:"confidence,omitempty"`
	Location   string  `json:"location,omitempty"`
	Detail     string  `json:"detail,omitempty"`
}

// Relationships answers a structural question about the graph. symbol is
// required for every relation except endpoints, components, entities and
// config, where it filters by name instead.
func Relationships(ctx context.Context, database *sql.DB, relation, symbol string) ([]RelatedItem, error) {
	known := false
	for _, r := range RelationNames {
		known = known || r == relation
	}
	if !known {
		return nil, fmt.Errorf("unknown relation %q; use one of: %s", relation, strings.Join(RelationNames, ", "))
	}
	switch relation {
	case "endpoints", "components", "entities", "config":
		return listing(ctx, database, relation, symbol)
	}
	if strings.TrimSpace(symbol) == "" {
		return nil, fmt.Errorf("relation %q needs a symbol", relation)
	}
	id, err := ResolveNodeRef(ctx, database, symbol)
	if err != nil {
		return nil, err
	}
	var items []RelatedItem
	add := func(e Edge, otherID, rel string) {
		n, err := getNodeByID(ctx, database, otherID)
		if err != nil {
			return
		}
		it := RelatedItem{Node: *n, Relation: rel, Resolution: EdgeResolution(e), Confidence: e.Confidence}
		if e.LocationFile != "" {
			it.Location = fmt.Sprintf("%s:%d", e.LocationFile, e.LocationLine)
		}
		var details []string
		for _, k := range []string{"injection", "name", "relation", "field", "mapped_by", "implementations", "bean", "query", "request", "via", "qualifier", "access", "pattern"} {
			if v := e.Metadata[k]; v != "" {
				details = append(details, k+"="+v)
			}
		}
		it.Detail = strings.Join(details, ", ")
		items = append(items, it)
	}
	switch relation {
	case "implementations", "subclasses":
		// Everything below the type (or method), transitively.
		seen := map[string]bool{id: true}
		queue := []string{id}
		for len(queue) > 0 {
			cur := queue[0]
			queue = queue[1:]
			in, err := getIncomingEdges(ctx, database, cur)
			if err != nil {
				return nil, err
			}
			for _, e := range in {
				if (e.Kind == EdgeImplements || e.Kind == EdgeExtends) && !seen[e.SourceID] {
					seen[e.SourceID] = true
					add(e, e.SourceID, strings.ToLower(string(e.Kind)))
					queue = append(queue, e.SourceID)
				}
			}
		}
	case "supertypes":
		out, err := getOutgoingEdges(ctx, database, id)
		if err != nil {
			return nil, err
		}
		for _, e := range out {
			if e.Kind == EdgeImplements || e.Kind == EdgeExtends {
				add(e, e.TargetID, strings.ToLower(string(e.Kind)))
			}
		}
		if n, err := getNodeByID(ctx, database, id); err == nil && n.Metadata["external_supertypes"] != "" {
			items = append(items, RelatedItem{Node: Node{Label: n.Metadata["external_supertypes"], Kind: KindExternal}, Relation: "external supertypes (outside the repository)"})
		}
	case "dependencies", "dependents":
		var edges []Edge
		if relation == "dependencies" {
			edges, err = getOutgoingEdges(ctx, database, id)
		} else {
			edges, err = getIncomingEdges(ctx, database, id)
		}
		if err != nil {
			return nil, err
		}
		for _, e := range edges {
			other := e.TargetID
			if relation == "dependents" {
				other = e.SourceID
			}
			switch e.Kind {
			case EdgeDependsOn:
				add(e, other, "injects")
			case EdgeReferences, EdgeReadsFrom, EdgeWritesTo:
				rel := strings.ToLower(string(e.Kind))
				if r := e.Metadata["relation"]; r != "" {
					rel = r
				}
				add(e, other, rel)
			}
		}
		if relation == "dependencies" {
			if n, err := getNodeByID(ctx, database, id); err == nil && n.Metadata["external_dependencies"] != "" {
				items = append(items, RelatedItem{Node: Node{Label: n.Metadata["external_dependencies"], Kind: KindExternal}, Relation: "injected from outside the repository"})
			}
		}
	case "tests":
		ts, err := explicitTests(ctx, database, id)
		if err != nil {
			return nil, err
		}
		// Tests of the class a method belongs to also count.
		in, _ := getIncomingEdges(ctx, database, id)
		for _, e := range in {
			if e.Kind == EdgeContains && strings.HasPrefix(e.SourceID, "sym:") {
				more, _ := explicitTests(ctx, database, e.SourceID)
				ts = append(ts, more...)
			}
		}
		seen := map[string]bool{}
		for _, t := range ts {
			if seen[t.ID] {
				continue
			}
			seen[t.ID] = true
			conf := 0.0
			fmt.Sscanf(t.Metadata["test_link_confidence"], "%g", &conf)
			items = append(items, RelatedItem{Node: t, Relation: "tests", Resolution: t.Metadata["test_link"], Confidence: conf,
				Location: fmt.Sprintf("%s:%d", t.FilePath, t.LineNumber)})
		}
	default:
		return nil, fmt.Errorf("unknown relation %q; use one of: %s", relation, strings.Join(RelationNames, ", "))
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].Confidence > items[j].Confidence })
	return items, nil
}

func listing(ctx context.Context, database *sql.DB, relation, filter string) ([]RelatedItem, error) {
	where := ""
	switch relation {
	case "endpoints":
		where = "kind = 'endpoint'"
	case "components":
		where = "metadata_json LIKE '%\"stereotype\"%'"
	case "entities":
		where = "kind = 'model'"
	case "config":
		where = "kind = 'config'"
	}
	rows, err := database.QueryContext(ctx, `SELECT id, kind, label, file_path, line_number, end_line_number, language, signature, metadata_json
		FROM graph_nodes WHERE `+where+` ORDER BY file_path, line_number;`)
	if err != nil {
		return nil, err
	}
	nodes, err := scanNodes(rows)
	rows.Close()
	if err != nil {
		return nil, err
	}
	filter = strings.ToLower(strings.TrimSpace(filter))
	var items []RelatedItem
	for _, n := range nodes {
		if filter != "" && !strings.Contains(strings.ToLower(n.Label+" "+n.FilePath+" "+n.Metadata["stereotype"]), filter) {
			continue
		}
		it := RelatedItem{Node: n, Relation: relation, Location: fmt.Sprintf("%s:%d", n.FilePath, n.LineNumber)}
		var details []string
		for _, k := range []string{"stereotype", "handler", "security_rule", "method_security", "table", "repository_for", "defined_in", "framework"} {
			if v := n.Metadata[k]; v != "" {
				details = append(details, k+"="+v)
			}
		}
		it.Detail = strings.Join(details, ", ")
		if relation == "endpoints" {
			if n.Metadata["framework"] != "" {
				it.Resolution = ResolutionAnnotation
			} else {
				it.Resolution = "pattern"
			}
		}
		items = append(items, it)
	}
	return items, nil
}

func singularRelation(relation string) string {
	switch relation {
	case "dependencies":
		return "dependency"
	case "entities":
		return "entity"
	case "subclasses":
		return "subclass"
	case "config":
		return "config"
	}
	return strings.TrimSuffix(relation, "s")
}

// FormatRelationships renders relationship results as text.
func FormatRelationships(relation, symbol string, items []RelatedItem) string {
	var sb strings.Builder
	subject := ""
	if symbol != "" {
		subject = " of " + symbol
	}
	if len(items) == 0 {
		fmt.Fprintf(&sb, "No %s%s found in the graph.\n", relation, subject)
		sb.WriteString("Only relationships the analyzers could establish are stored; a type from a dependency (a jar, node_modules) is never in the graph.")
		return sb.String()
	}
	label := singularRelation(relation)
	if len(items) != 1 {
		label = relation
	}
	fmt.Fprintf(&sb, "%d %s%s:\n\n", len(items), label, subject)
	for _, it := range items {
		name := stepName(it.Node)
		if it.Node.Kind == KindEndpoint {
			name = it.Node.Label
		}
		fmt.Fprintf(&sb, "- %s [%s]", name, it.Node.Kind)
		if it.Node.FilePath != "" {
			fmt.Fprintf(&sb, " %s:%d", it.Node.FilePath, it.Node.LineNumber)
		}
		sb.WriteString("\n")
		var ev []string
		if it.Relation != relation {
			ev = append(ev, it.Relation)
		}
		if it.Resolution != "" {
			ev = append(ev, "resolution "+it.Resolution)
		}
		if it.Confidence > 0 {
			ev = append(ev, fmt.Sprintf("confidence %.2f", it.Confidence))
		}
		if it.Location != "" && relation != "endpoints" && relation != "components" && relation != "entities" && relation != "config" {
			ev = append(ev, "at "+it.Location)
		}
		if len(ev) > 0 {
			fmt.Fprintf(&sb, "  %s\n", strings.Join(ev, ", "))
		}
		if it.Detail != "" {
			fmt.Fprintf(&sb, "  %s\n", it.Detail)
		}
	}
	return sb.String()
}

// MarshalRelationships renders results as compact zero-indent JSON.
func MarshalRelationships(items []RelatedItem) string {
	b, _ := json.MarshalIndent(items, "", "")
	return string(b)
}

// DisplayName is a node's label qualified by its class when it has one.
func DisplayName(n Node) string { return stepName(n) }

// NodeLanguage returns the language recorded on a node, or "".
func NodeLanguage(ctx context.Context, database *sql.DB, id string) string {
	n, err := getNodeByID(ctx, database, id)
	if err != nil {
		return ""
	}
	return n.Language
}

// UnresolvedCalls returns the calls in a method that could not be tied to a
// declaration, one per line.
func UnresolvedCalls(ctx context.Context, database *sql.DB, id string) string {
	n, err := getNodeByID(ctx, database, id)
	if err != nil {
		return ""
	}
	return n.Metadata["unresolved_calls"]
}

// ExternalCallCount is how many calls in a method go to types outside the
// repository.
func ExternalCallCount(ctx context.Context, database *sql.DB, id string) int {
	n, err := getNodeByID(ctx, database, id)
	if err != nil {
		return 0
	}
	c := 0
	fmt.Sscanf(n.Metadata["external_calls"], "%d", &c)
	return c
}

// Callees returns the CALLS, READS_FROM and WRITES_TO edges out of the node
// symbol resolves to, with their targets.
func Callees(ctx context.Context, database *sql.DB, symbol string) ([]RelatedItem, error) {
	id, err := ResolveNodeRef(ctx, database, symbol)
	if err != nil {
		return nil, err
	}
	out, err := getOutgoingEdges(ctx, database, id)
	if err != nil {
		return nil, err
	}
	var items []RelatedItem
	for _, e := range out {
		if e.Kind != EdgeCalls && e.Kind != EdgeReadsFrom && e.Kind != EdgeWritesTo {
			continue
		}
		n, err := getNodeByID(ctx, database, e.TargetID)
		if err != nil {
			continue
		}
		it := RelatedItem{Node: *n, Relation: strings.ToLower(string(e.Kind)), Resolution: EdgeResolution(e), Confidence: e.Confidence,
			Location: fmt.Sprintf("%s:%d", e.LocationFile, e.LocationLine)}
		if v := e.Metadata["via"]; v != "" {
			it.Detail = "via " + v
		}
		items = append(items, it)
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].Location < items[j].Location })
	return items, nil
}
