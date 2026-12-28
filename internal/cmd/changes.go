// Package cmd implements the command line actions and subcommands for codive.
package cmd

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/recscse/codive/internal/db"
	"github.com/recscse/codive/internal/git"
	"github.com/recscse/codive/internal/graph"
	"github.com/recscse/codive/internal/ui"
)

// AffectedTestsResult reports the changed files, affected symbols, impacted tests,
// and ready-to-run test commands for a diff or PR.
type AffectedTestsResult struct {
	Branch      string   `json:"branch"`
	Base        string   `json:"base,omitempty"`
	Files       []string `json:"files"`
	Symbols     []string `json:"symbols,omitempty"`
	TestFiles   []string `json:"test_files,omitempty"`
	Commands    []string `json:"commands,omitempty"`
	UsedGraph   bool     `json:"used_graph"`
}

// RunChanges inspects uncommitted git changes and prints an AST-aware token-efficient summary.
// A non-empty base (a branch or commit) compares against where HEAD diverged
// from it, which is what a pull request into base would contain.
func RunChanges(targetDir string, asJSON bool, base string) error {
	return RunChangesWithOptions(targetDir, asJSON, base, false)
}

// RunChangesWithOptions extends RunChanges with optional affected-test calculation (--tests).
func RunChangesWithOptions(targetDir string, asJSON bool, base string, showTests bool) error {
	absDir, err := filepath.Abs(targetDir)
	if err != nil {
		return fmt.Errorf("invalid directory path: %w", err)
	}

	dbPath := filepath.Join(absDir, ".codive", "index.db")
	dbConn, err := db.Open(dbPath)
	if err == nil {
		defer dbConn.Close()
	}

	ctx := context.Background()
	res, err := git.GetGitChangesWithOptions(ctx, absDir, dbConn, git.GitChangesOptions{Base: base})
	if err != nil {
		return fmt.Errorf("failed to retrieve git changes: %w", err)
	}

	if showTests {
		affected := CollectAffectedTests(ctx, dbConn, absDir, res, base)
		if asJSON {
			return ui.PrintJSON(affected)
		}
		if res.TotalChanged == 0 {
			if base != "" {
				ui.Success(fmt.Sprintf("No changes compared with %s.", base))
			} else {
				ui.Success("Clean working tree: No uncommitted changes detected.")
			}
			return nil
		}
		ui.CyanBold.Printf("Affected Tests (%s on branch '%s'):\n\n", ui.Count(len(affected.Files), "file", "files"), affected.Branch)
		if len(affected.Symbols) > 0 {
			fmt.Printf("  Changed symbols: %s\n", strings.Join(affected.Symbols, ", "))
		}
		if len(affected.TestFiles) == 0 {
			fmt.Println("  No matching test files detected.")
			return nil
		}
		fmt.Printf("  Test files (%d):\n", len(affected.TestFiles))
		for _, tf := range affected.TestFiles {
			fmt.Printf("   %s %s\n", ui.Dim.Sprint("•"), tf)
		}
		if len(affected.Commands) > 0 {
			fmt.Println("\n  Suggested commands:")
			for _, cmdLine := range affected.Commands {
				fmt.Printf("    %s\n", ui.GreenBold.Sprint(cmdLine))
			}
		}
		fmt.Println()
		return nil
	}

	if asJSON {
		return ui.PrintJSON(res)
	}

	if res.TotalChanged == 0 {
		if base != "" {
			ui.Success(fmt.Sprintf("No changes compared with %s.", base))
		} else {
			ui.Success("Clean working tree: No uncommitted changes detected.")
		}
		return nil
	}

	ui.CyanBold.Printf("Git Changes (%s on branch '%s'):\n\n", ui.Count(res.TotalChanged, "file", "files"), res.Branch)
	for _, f := range res.Files {
		statusColor := ui.Yellow.Sprint(f.Status)
		if f.Status == "added" || f.Status == "untracked" {
			statusColor = ui.GreenBold.Sprint(f.Status)
		} else if f.Status == "deleted" {
			statusColor = ui.Red.Sprint(f.Status)
		}

		fmt.Printf("• %s [%s]\n", ui.Bold.Sprint(f.Path), statusColor)
		if len(f.AffectedSymbols) > 0 {
			for _, sym := range f.AffectedSymbols {
				fmt.Printf("   %s %s\n", ui.Dim.Sprint("└─"), ui.CyanBold.Sprint(sym))
			}
		}
		fmt.Println()
	}

	return nil
}

// CollectAffectedTests maps changed files and AST symbols to impacted test files
// and builds runnable go test / mvn test commands.
func CollectAffectedTests(ctx context.Context, dbConn *sql.DB, absDir string, res *git.GitChangesResult, base string) *AffectedTestsResult {
	out := &AffectedTestsResult{
		Branch: res.Branch,
		Base:   base,
	}
	symSet := map[string]bool{}
	testSet := map[string]bool{}

	graphReady := false
	if dbConn != nil {
		if err := graph.EnsureFresh(ctx, dbConn, absDir); err == nil {
			graphReady = true
		}
	}

	for _, f := range res.Files {
		if strings.HasPrefix(f.Path, ".codive/") {
			continue
		}
		out.Files = append(out.Files, f.Path)
		if db.IsTestPath(f.Path) {
			testSet[filepath.ToSlash(f.Path)] = true
		}
		for _, raw := range f.AffectedSymbols {
			name := parseAffectedSymbolName(raw)
			if name == "" {
				continue
			}
			symSet[name] = true
			if dbConn == nil {
				continue
			}
			if graphReady {
				if exact, err := graph.AnalyzeBlastStored(ctx, dbConn, f.Path+":"+name); err == nil && exact != nil {
					out.UsedGraph = true
					for _, def := range exact.Definitions {
						for _, t := range def.TestsToRun {
							if t.FilePath != "" {
								testSet[filepath.ToSlash(t.FilePath)] = true
							}
						}
					}
					continue
				}
			}
			if found, err := db.FindTestsFor(ctx, dbConn, name); err == nil {
				for _, t := range found {
					if t.TestFilePath != "" {
						testSet[filepath.ToSlash(t.TestFilePath)] = true
					}
				}
			}
		}
		if dbConn != nil {
			if found, err := db.FindTestsFor(ctx, dbConn, f.Path); err == nil {
				for _, t := range found {
					if t.TestFilePath != "" {
						testSet[filepath.ToSlash(t.TestFilePath)] = true
					}
				}
			}
		}
	}

	for s := range symSet {
		out.Symbols = append(out.Symbols, s)
	}
	sort.Strings(out.Symbols)
	for tf := range testSet {
		out.TestFiles = append(out.TestFiles, tf)
	}
	sort.Strings(out.TestFiles)
	out.Commands = suggestTestCommands(out.TestFiles)
	return out
}

// parseAffectedSymbolName extracts the symbol identifier from strings like
// "[function] BrandNew (L3)" or "[method] OrderServiceImpl.placeOrder (L28)".
func parseAffectedSymbolName(raw string) string {
	s := strings.TrimSpace(raw)
	if strings.HasPrefix(s, "[") {
		if end := strings.IndexByte(s, ']'); end >= 0 {
			s = strings.TrimSpace(s[end+1:])
		}
	}
	if idx := strings.LastIndex(s, " (L"); idx > 0 && strings.HasSuffix(s, ")") {
		s = strings.TrimSpace(s[:idx])
	}
	return s
}

func suggestTestCommands(testFiles []string) []string {
	goPkgs := map[string]bool{}
	javaClasses := map[string]bool{}
	for _, tf := range testFiles {
		slash := filepath.ToSlash(tf)
		switch {
		case strings.HasSuffix(slash, "_test.go"):
			dir := filepath.ToSlash(filepath.Dir(slash))
			if dir == "." {
				goPkgs["."] = true
			} else {
				goPkgs["./"+dir] = true
			}
		case strings.HasSuffix(slash, ".java"):
			base := filepath.Base(slash)
			javaClasses[strings.TrimSuffix(base, ".java")] = true
		}
	}
	var cmds []string
	if len(goPkgs) > 0 {
		pkgs := make([]string, 0, len(goPkgs))
		for p := range goPkgs {
			pkgs = append(pkgs, p)
		}
		sort.Strings(pkgs)
		cmds = append(cmds, "go test "+strings.Join(pkgs, " "))
	}
	if len(javaClasses) > 0 {
		classes := make([]string, 0, len(javaClasses))
		for c := range javaClasses {
			classes = append(classes, c)
		}
		sort.Strings(classes)
		cmds = append(cmds, "mvn test -Dtest="+strings.Join(classes, ","))
	}
	return cmds
}
