// Package change composes Codive's Git change summaries with the structural graph.
package change

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	gitchange "github.com/recscse/codive/internal/git"
	"github.com/recscse/codive/internal/graph"
)

type Options struct {
	Base         string
	IncludeHunks bool
}

// Report is a deterministic snapshot of the known impact of a Git change.
// It deliberately contains no predicted probabilities.
type Report struct {
	Repository     string                     `json:"repository"`
	Branch         string                     `json:"branch"`
	Base           string                     `json:"base,omitempty"`
	ChangeSummary  ChangeSummary              `json:"change_summary"`
	ChangedFiles   []gitchange.FileDiffSummary `json:"changed_files"`
	SymbolImpacts  []SymbolImpact             `json:"symbol_impacts"`
	ImpactedFiles  []string                   `json:"impacted_files"`
	CandidateTests []graph.Node               `json:"candidate_tests"`
	Unresolved     []string                   `json:"unresolved,omitempty"`
	GraphWarnings  []string                   `json:"graph_warnings,omitempty"`
	Coverage       Coverage                   `json:"coverage"`
	RiskLevels     map[string]int             `json:"risk_level_counts"`
	RiskFactors    []string                   `json:"risk_factors,omitempty"`
}

type ChangeSummary struct {
	ChangedFiles     int `json:"changed_files"`
	ChangedLines     int `json:"changed_lines"`
	OmittedFiles     int `json:"omitted_files,omitempty"`
	FilesNotAnalyzed int `json:"files_not_analyzed,omitempty"`
	ChangedLinesComplete bool `json:"changed_lines_complete"`
}

// Coverage makes missing graph analysis visible instead of treating it as
// proof that a changed declaration has no dependents.
type Coverage struct {
	ChangedDeclarations    int `json:"changed_declarations"`
	GraphAnalyzed          int `json:"graph_analyzed"`
	DeclarationsUnresolved int `json:"declarations_unresolved"`
	DeclarationsSkipped    int `json:"declarations_skipped"`
	FilesWithoutSymbols    int `json:"files_without_symbols"`
}

const maxAnalyzedDeclarations = 100

type SymbolImpact struct {
	Reference string             `json:"reference"`
	File      string             `json:"file"`
	Name      string             `json:"name"`
	Kind      string             `json:"kind,omitempty"`
	Line      int                `json:"line,omitempty"`
	Analysis  *graph.BlastResult `json:"analysis,omitempty"`
	Note      string             `json:"note,omitempty"`
}

// Analyze computes change impact using the existing Git and graph engines.
// It never runs tests or changes repository files.
func Analyze(ctx context.Context, database *sql.DB, root string, opts Options) (*Report, error) {
	changes, err := gitchange.GetGitChangesWithOptions(ctx, root, database, gitchange.GitChangesOptions{
		IncludeHunks: opts.IncludeHunks,
		Base:         opts.Base,
	})
	if err != nil {
		return nil, fmt.Errorf("read Git changes: %w", err)
	}

	report := &Report{
		Repository: root,
		Branch: changes.Branch,
		Base: opts.Base,
		ChangeSummary: ChangeSummary{
			ChangedFiles: changes.TotalChanged,
			OmittedFiles: changes.Omitted,
			FilesNotAnalyzed: changes.NotAnalyzed,
			ChangedLinesComplete: changes.NotAnalyzed == 0 && changes.Omitted == 0,
		},
		ChangedFiles: append([]gitchange.FileDiffSummary{}, changes.Files...),
		SymbolImpacts: make([]SymbolImpact, 0),
		ImpactedFiles: make([]string, 0),
		CandidateTests: make([]graph.Node, 0),
		RiskLevels: map[string]int{"HIGH": 0, "MEDIUM": 0, "LOW": 0},
	}
	if changes.TotalChanged == 0 {
		return report, nil
	}

	impactedFiles := make(map[string]struct{})
	tests := make(map[string]graph.Node)
	warnings := make(map[string]struct{})
	unresolved := make(map[string]struct{})
	riskFactors := make(map[string]struct{})
	attemptedDeclarations := 0
	notAnalyzedStart := len(changes.Files) - changes.NotAnalyzed

	for fileIndex, file := range changes.Files {
		report.ChangeSummary.ChangedLines += file.ChangedLineCount
		if file.Note != "" {
			report.ChangeSummary.ChangedLinesComplete = false
			unresolved[file.Path+": "+file.Note] = struct{}{}
			continue
		}
		if fileIndex >= notAnalyzedStart {
			unresolved[file.Path+": symbol analysis skipped by the Git change analysis cap"] = struct{}{}
			continue
		}
		if len(file.AffectedSymbols) == 0 {
			if file.Status != "deleted" {
				report.Coverage.FilesWithoutSymbols++
				unresolved["No enclosing declaration was mapped for changed file "+file.Path] = struct{}{}
			}
			continue
		}
		for _, rendered := range file.AffectedSymbols {
			kind, name, line, ok := parseAffectedSymbol(rendered)
			if !ok {
				report.Coverage.DeclarationsUnresolved++
				unresolved[fmt.Sprintf("Could not parse changed declaration %q in %s", rendered, file.Path)] = struct{}{}
				continue
			}
			report.Coverage.ChangedDeclarations++
			ref := filepath.ToSlash(file.Path) + ":" + name
			if attemptedDeclarations >= maxAnalyzedDeclarations {
				report.Coverage.DeclarationsSkipped++
				unresolved[ref+": graph analysis skipped by the declaration safety cap"] = struct{}{}
				continue
			}
			attemptedDeclarations++
			impact := SymbolImpact{Reference: ref, File: file.Path, Name: name, Kind: kind, Line: line}
			analysis, analysisErr := graph.AnalyzeBlast(ctx, database, root, ref)
			if analysisErr != nil {
				return nil, fmt.Errorf("analyze impact for %s: %w", ref, analysisErr)
			}
			if analysis == nil {
				impact.Note = "No blast-radius target resolved for this declaration in the available graph; this does not mean it has no dependents."
				report.Coverage.DeclarationsUnresolved++
				unresolved[ref+": no supported graph definition resolved"] = struct{}{}
				report.SymbolImpacts = append(report.SymbolImpacts, impact)
				continue
			}

			impact.Analysis = analysis
			report.Coverage.GraphAnalyzed++
			for _, warning := range analysis.Warnings {
				warnings[warning] = struct{}{}
			}
			for _, definition := range analysis.Definitions {
				if definition == nil {
					continue
				}
				report.RiskLevels[definition.RiskLevel]++
				riskFactors[fmt.Sprintf("%s: existing graph heuristic risk is %s", ref, definition.RiskLevel)] = struct{}{}
				if len(definition.DirectCallers) > 0 {
					riskFactors[fmt.Sprintf("%s: %d known direct caller(s)", ref, len(definition.DirectCallers))] = struct{}{}
				}
				if len(definition.Transitive) > 0 {
					riskFactors[fmt.Sprintf("%s: %d known second-hop caller(s)", ref, len(definition.Transitive))] = struct{}{}
				}
				if len(definition.EntryPoints) > 0 {
					riskFactors[fmt.Sprintf("%s: reachable from %d known entry point(s)", ref, len(definition.EntryPoints))] = struct{}{}
				}
				if len(definition.PossibleCallers) > 0 {
					riskFactors[fmt.Sprintf("%s: %d possible unresolved caller(s) require review", ref, len(definition.PossibleCallers))] = struct{}{}
				}
				if len(definition.TestsToRun) > 0 {
					riskFactors[fmt.Sprintf("%s: %d candidate test(s) linked", ref, len(definition.TestsToRun))] = struct{}{}
				}
				for _, path := range definition.ImpactedFiles {
					impactedFiles[path] = struct{}{}
				}
				for _, test := range definition.TestsToRun {
					tests[test.ID] = test
				}
				for _, possible := range definition.PossibleCallers {
					unresolved[ref+": possible unresolved caller: "+possible] = struct{}{}
				}
			}
			report.SymbolImpacts = append(report.SymbolImpacts, impact)
		}
	}

	for path := range impactedFiles {
		report.ImpactedFiles = append(report.ImpactedFiles, path)
	}
	sort.Strings(report.ImpactedFiles)
	for _, test := range tests {
		report.CandidateTests = append(report.CandidateTests, test)
	}
	sort.Slice(report.CandidateTests, func(i, j int) bool {
		if report.CandidateTests[i].FilePath != report.CandidateTests[j].FilePath {
			return report.CandidateTests[i].FilePath < report.CandidateTests[j].FilePath
		}
		if report.CandidateTests[i].LineNumber != report.CandidateTests[j].LineNumber {
			return report.CandidateTests[i].LineNumber < report.CandidateTests[j].LineNumber
		}
		return report.CandidateTests[i].ID < report.CandidateTests[j].ID
	})
	for factor := range riskFactors {
		report.RiskFactors = append(report.RiskFactors, factor)
	}
	sort.Strings(report.RiskFactors)
	for warning := range warnings {
		report.GraphWarnings = append(report.GraphWarnings, warning)
	}
	sort.Strings(report.GraphWarnings)
	for item := range unresolved {
		report.Unresolved = append(report.Unresolved, item)
	}
	sort.Strings(report.Unresolved)
	return report, nil
}

// parseAffectedSymbol reads the Git summarizer format: "[kind] Name (L123)".
func parseAffectedSymbol(value string) (kind, name string, line int, ok bool) {
	value = strings.TrimSpace(value)
	if !strings.HasPrefix(value, "[") {
		return "", "", 0, false
	}
	closeKind := strings.Index(value, "] ")
	lineStart := strings.LastIndex(value, " (L")
	if closeKind < 2 || lineStart <= closeKind+2 || !strings.HasSuffix(value, ")") {
		return "", "", 0, false
	}
	kind = value[1:closeKind]
	name = strings.TrimSpace(value[closeKind+2 : lineStart])
	n, err := strconv.Atoi(value[lineStart+3 : len(value)-1])
	if kind == "" || name == "" || err != nil || n < 1 {
		return "", "", 0, false
	}
	return kind, name, n, true
}

// FormatText renders a concise developer-facing summary.
func FormatText(r *Report) string {
	if r == nil {
		return "No change analysis available."
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# Change Intelligence\n\n")
	fmt.Fprintf(&b, "Repository: %q | Branch: %q", r.Repository, r.Branch)
	if r.Base != "" {
		fmt.Fprintf(&b, " | Base: %q", r.Base)
	}
	fmt.Fprintf(&b, "\n\nChanged files: %d | Changed lines: %d | Declarations: %d | Graph analyzed: %d | Unresolved: %d | Skipped: %d\n",
		r.ChangeSummary.ChangedFiles, r.ChangeSummary.ChangedLines, r.Coverage.ChangedDeclarations,
		r.Coverage.GraphAnalyzed, r.Coverage.DeclarationsUnresolved, r.Coverage.DeclarationsSkipped)
	if !r.ChangeSummary.ChangedLinesComplete {
		b.WriteString("Changed-line total is partial because some files or declarations were not analyzed; inspect coverage and unresolved entries.\n")
	}
	if r.ChangeSummary.ChangedFiles == 0 {
		b.WriteString("\nWorking tree and requested comparison are clean.\n")
		return b.String()
	}
	b.WriteString("\n## Changed files\n")
	for _, f := range r.ChangedFiles {
		fmt.Fprintf(&b, "- %s (%s, %d changed lines)", f.Path, f.Status, f.ChangedLineCount)
		if f.Note != "" {
			fmt.Fprintf(&b, " — %s", f.Note)
		}
		b.WriteString("\n")
		for _, s := range f.AffectedSymbols {
			fmt.Fprintf(&b, "  - %s\n", s)
		}
	}
	b.WriteString("\n## Symbol impact\n")
	if len(r.SymbolImpacts) == 0 {
		b.WriteString("No changed declarations could be analyzed.\n")
	}
	for _, item := range r.SymbolImpacts {
		fmt.Fprintf(&b, "\n### %s\n", item.Reference)
		if item.Note != "" {
			fmt.Fprintf(&b, "%s\n", item.Note)
			continue
		}
		if item.Analysis != nil {
			b.WriteString(item.Analysis.Format())
			b.WriteString("\n")
		}
	}
	if len(r.CandidateTests) > 0 {
		b.WriteString("\n## Candidate tests (not executed)\n")
		for _, test := range r.CandidateTests {
			fmt.Fprintf(&b, "- %s:%d — %s\n", test.FilePath, test.LineNumber, test.Label)
		}
	}
	if len(r.RiskFactors) > 0 {
		b.WriteString("\n## Risk factors (evidence, not probability)\n")
		for _, factor := range r.RiskFactors {
			fmt.Fprintf(&b, "- %s\n", factor)
		}
	}
	if len(r.Unresolved) > 0 {
		b.WriteString("\n## Unresolved / manual review\n")
		for _, item := range r.Unresolved {
			fmt.Fprintf(&b, "- %s\n", item)
		}
	}
	if len(r.GraphWarnings) > 0 {
		b.WriteString("\n## Graph warnings\n")
		for _, item := range r.GraphWarnings {
			fmt.Fprintf(&b, "- %s\n", item)
		}
	}
	b.WriteString("\nRisk levels are existing graph heuristics, not calibrated regression probabilities. Candidate tests have not been run.\n")
	return b.String()
}
