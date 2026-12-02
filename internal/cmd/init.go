// Package cmd implements the command line actions and subcommands for codive.
package cmd

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/recscse/codive/internal/db"
	"github.com/recscse/codive/internal/graph"
	"github.com/recscse/codive/internal/indexer"
	"github.com/recscse/codive/internal/ui"
	"github.com/recscse/codive/internal/workspace"
)

// formatBytes converts byte count to human-readable format.
func formatBytes(b int64) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := int64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.2f %cB", float64(b)/float64(div), "KMGTPE"[exp])
}

// IndexResult summarizes the outcome of indexing a repository.
type IndexResult struct {
	TotalFiles     int
	TotalSizeBytes int64
	SymbolCount    int
	LanguageCounts map[string]int
	PrimaryLang    string
	DBPath         string
	Duration       time.Duration
}

// indexRepository scans absDir and populates its .codive/index.db. It performs
// no output of its own — onFile (may be nil) is invoked once per file as
// results come in, so callers where stdout must carry nothing but a protocol
// stream (like the MCP server) can safely pass nil.
func indexRepository(absDir string, onFile indexer.ProgressFunc) (*IndexResult, error) {
	return indexRepositoryWithHooks(absDir, indexer.RebuildHooks{OnFileProgress: onFile})
}

func indexRepositoryWithHooks(absDir string, hooks indexer.RebuildHooks) (*IndexResult, error) {
	return indexRepositoryOpts(absDir, hooks, true)
}

// indexRepositoryOpts indexes absDir. withGraph says whether to build the code
// graph straight away. The graph can take far longer than the index itself
// (about 30 s for a one-file Go repository, which loads the standard
// library's type data), and the tools that use it build it on first use
// (graph.EnsureFresh), so the silent auto-index behind `serve` leaves it out:
// an AI client waits for its first reply, and gives up after a while.
func indexRepositoryOpts(absDir string, hooks indexer.RebuildHooks, withGraph bool) (*IndexResult, error) {
	if err := workspace.ValidateIndexRoot(absDir); err != nil {
		return nil, err
	}
	startTime := time.Now()

	dbPath := filepath.Join(absDir, ".codive", "index.db")
	database, err := db.Open(dbPath)
	if err != nil {
		return nil, fmt.Errorf("failed to open index database: %w", err)
	}
	defer database.Close()

	// init is a full rebuild, replacing the old index in one transaction:
	// otherwise files deleted since the last index, and symbols whose line
	// number moved (line_number is part of the symbols primary key), would
	// survive alongside the fresh rows.
	rebuilt, err := indexer.RebuildWithHooks(context.Background(), database, absDir, hooks)
	if err != nil {
		return nil, fmt.Errorf("indexing failed: %w", err)
	}
	indexDone := time.Now()
	slog.Info("Index written", "elapsed", indexDone.Sub(startTime).Round(time.Millisecond))
	if withGraph {
		if hooks.OnGraphStart != nil {
			hooks.OnGraphStart()
		}
		// Populate unified codebase graph
		if _, err := graph.BuildGraph(context.Background(), database, absDir); err != nil {
			ui.Warning(fmt.Sprintf("Code graph build failed: %v", err))
		}
		slog.Info("Code graph built", "elapsed", time.Since(indexDone).Round(time.Millisecond))
		for _, w := range graph.Warnings(context.Background(), database) {
			ui.Warning(w)
		}
	}
	rememberProject(absDir)
	scanResult := rebuilt.Scan

	// Determine primary language(s)
	type langCount struct {
		name  string
		count int
	}
	var sortedLangs []langCount
	for l, c := range scanResult.LanguageCounts {
		sortedLangs = append(sortedLangs, langCount{name: l, count: c})
	}
	sort.Slice(sortedLangs, func(i, j int) bool {
		if sortedLangs[i].count == sortedLangs[j].count {
			return sortedLangs[i].name < sortedLangs[j].name
		}
		return sortedLangs[i].count > sortedLangs[j].count
	})

	primaryLang := "None"
	if len(sortedLangs) > 0 {
		primaryLang = sortedLangs[0].name
	}

	return &IndexResult{
		TotalFiles:     rebuilt.FileCount,
		TotalSizeBytes: scanResult.TotalSizeBytes,
		SymbolCount:    rebuilt.SymbolCount,
		LanguageCounts: scanResult.LanguageCounts,
		PrimaryLang:    primaryLang,
		DBPath:         dbPath,
		Duration:       time.Since(startTime),
	}, nil
}

// RunInit initializes the repository index by scanning files and populating .codive/index.db.
func RunInit(targetDir string) error {
	absDir, err := filepath.Abs(targetDir)
	if err != nil {
		return fmt.Errorf("invalid directory path: %w", err)
	}

	stat, err := os.Stat(absDir)
	if err != nil {
		return fmt.Errorf("cannot access directory %s: %w", absDir, err)
	}
	if !stat.IsDir() {
		return fmt.Errorf("path %s is not a directory", absDir)
	}

	slog.Info("Starting repository initialization", "path", absDir)

	fmt.Println()
	ui.Info("Scanning repository and discovering files...")

	var bar *ui.ProgressBar
	result, err := indexRepositoryWithHooks(absDir, indexer.RebuildHooks{
		OnScanComplete: func(totalFiles int) {
			if totalFiles > 0 {
				bar = ui.NewProgressBar(totalFiles, "Indexing Codebase", "files")
			}
		},
		OnFileProgress: func(processed, total int, path string) {
			if bar == nil {
				bar = ui.NewProgressBar(total, "Indexing Codebase", "files")
			}
			bar.Update(1, path)
		},
		OnCommitStart: func(totalSymbols, totalFTS int) {
			if bar != nil {
				bar.Finish("Symbols & AST extracted")
			}
			ui.Info(fmt.Sprintf("Writing %s to SQLite database (WAL mode)...", ui.Count(totalSymbols, "symbol", "symbols")))
		},
		OnGraphStart: func() {
			ui.Info("Building code graph (routes, calls, tables)...")
		},
	})
	if err != nil {
		slog.Error("Failed to index repository", "error", err)
		return err
	}

	fmt.Println()
	ui.Header("codive — Repository Index Initialization")
	ui.Divider()
	ui.KeyValueHighlight("Indexed Files", fmt.Sprintf("%s (%s)", ui.Count(result.TotalFiles, "file", "files"), formatBytes(result.TotalSizeBytes)))
	ui.KeyValueHighlight("AST Symbols", ui.Count(result.SymbolCount, "symbol", "symbols"))
	ui.KeyValue("Language", result.PrimaryLang)
	ui.KeyValue("Database Path", result.DBPath)
	ui.KeyValue("Latency", fmt.Sprintf("%v", result.Duration.Round(time.Millisecond)))
	ui.Divider()
	fmt.Println()
	ui.Success("Repository successfully indexed into local SQLite (WAL mode)!")
	fmt.Println()

	return nil
}

// RunInitSilent performs the same indexing as RunInit but produces no output
// of any kind. Use it from contexts — like the MCP stdio server — where
// stdout must carry nothing but the protocol stream: any human-readable text
// written there would corrupt the JSON-RPC transport for whichever client is
// reading it.
func RunInitSilent(targetDir string) error {
	absDir, err := filepath.Abs(targetDir)
	if err != nil {
		return fmt.Errorf("invalid directory path: %w", err)
	}

	stat, err := os.Stat(absDir)
	if err != nil {
		return fmt.Errorf("cannot access directory %s: %w", absDir, err)
	}
	if !stat.IsDir() {
		return fmt.Errorf("path %s is not a directory", absDir)
	}

	slog.Info("Silently auto-indexing repository for MCP server", "path", absDir)
	_, err = indexRepositoryOpts(absDir, indexer.RebuildHooks{}, false)
	if err != nil {
		slog.Error("Silent auto-index failed", "error", err)
	}
	return err
}
