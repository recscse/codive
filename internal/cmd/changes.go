// Package cmd implements the command line actions and subcommands for codive.
package cmd

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/recscse/codive/internal/db"
	"github.com/recscse/codive/internal/git"
	"github.com/recscse/codive/internal/ui"
)

// RunChanges inspects uncommitted git changes and prints an AST-aware token-efficient summary.
// A non-empty base (a branch or commit) compares against where HEAD diverged
// from it, which is what a pull request into base would contain.
func RunChanges(targetDir string, asJSON bool, base string) error {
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
