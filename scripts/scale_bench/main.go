package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/recscse/codive/internal/db"
	"github.com/recscse/codive/internal/indexer"
)

type benchmarkResult struct {
	Files              int     `json:"files"`
	TargetFileBytes    int     `json:"target_file_bytes"`
	SourceBytes        int64   `json:"source_bytes"`
	IndexedFiles       int     `json:"indexed_files"`
	IndexedSymbols     int     `json:"indexed_symbols"`
	FullRebuildMillis  float64 `json:"full_rebuild_ms"`
	IncrementalChanged int     `json:"incremental_changed_files"`
	IncrementalMillis  float64 `json:"incremental_sync_ms"`
	SearchMedianMillis float64 `json:"search_median_ms"`
	SearchP95Millis    float64 `json:"search_p95_ms"`
	SearchRuns         int     `json:"search_runs"`
	SearchResults      int     `json:"search_results_returned"`
	DatabaseBytes      int64   `json:"database_bytes"`
	PeakHeapAllocBytes uint64  `json:"peak_heap_alloc_bytes"`
	PeakHeapSysBytes   uint64  `json:"peak_heap_sys_bytes"`
}

type report struct {
	Timestamp string            `json:"timestamp"`
	GoVersion string            `json:"go_version"`
	OS        string            `json:"os"`
	Arch      string            `json:"arch"`
	Results   []benchmarkResult `json:"results"`
}

func main() {
	sizesFlag := flag.String("sizes", "10000,50000,100000", "comma-separated repository file counts")
	fileBytes := flag.Int("file-bytes", 1024, "target source file size in bytes (minimum 256)")
	searchRuns := flag.Int("search-runs", 25, "number of warm FTS search latency samples")
	output := flag.String("output", "", "optional JSON report path")
	flag.Parse()

	sizes, err := parseSizes(*sizesFlag)
	if err != nil {
		fatal(err)
	}
	if *fileBytes < 256 {
		fatal(errors.New("-file-bytes must be at least 256"))
	}
	if *searchRuns < 5 {
		fatal(errors.New("-search-runs must be at least 5"))
	}

	result := report{
		Timestamp: time.Now().UTC().Format(time.RFC3339),
		GoVersion: runtime.Version(),
		OS:        runtime.GOOS,
		Arch:      runtime.GOARCH,
	}
	for _, count := range sizes {
		fmt.Fprintf(os.Stderr, "Benchmarking %d files (%d bytes each)...\n", count, *fileBytes)
		row, err := runBenchmark(count, *fileBytes, *searchRuns)
		if err != nil {
			fatal(fmt.Errorf("%d-file benchmark: %w", count, err))
		}
		result.Results = append(result.Results, row)
	}
	data, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		fatal(err)
	}
	if *output != "" {
		if err := os.MkdirAll(filepath.Dir(*output), 0755); err != nil {
			fatal(err)
		}
		if err := os.WriteFile(*output, append(data, '\n'), 0644); err != nil {
			fatal(err)
		}
	}
	fmt.Println(string(data))
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "scale-bench:", err)
	os.Exit(1)
}

func parseSizes(raw string) ([]int, error) {
	parts := strings.Split(raw, ",")
	sizes := make([]int, 0, len(parts))
	seen := make(map[int]bool)
	for _, part := range parts {
		n, err := strconv.Atoi(strings.TrimSpace(part))
		if err != nil || n < 1 {
			return nil, fmt.Errorf("invalid file count %q", part)
		}
		if seen[n] {
			return nil, fmt.Errorf("duplicate file count %d", n)
		}
		seen[n] = true
		sizes = append(sizes, n)
	}
	sort.Ints(sizes)
	return sizes, nil
}

func runBenchmark(fileCount, fileBytes, searchRuns int) (benchmarkResult, error) {
	var row benchmarkResult
	row.Files = fileCount
	row.TargetFileBytes = fileBytes

	root, err := os.MkdirTemp("", "codive-scale-bench-*")
	if err != nil {
		return row, err
	}
	defer os.RemoveAll(root)

	sourceBytes, err := writeFixture(root, fileCount, fileBytes)
	if err != nil {
		return row, err
	}
	row.SourceBytes = sourceBytes

	database, err := db.Open(filepath.Join(root, ".codive", "index.db"))
	if err != nil {
		return row, err
	}
	defer database.Close()

	ctx := context.Background()
	runtime.GC()
	duration, peakAlloc, peakSys, err := measureHeap(func() error {
		rebuilt, rebuildErr := indexer.Rebuild(ctx, database, root, nil)
		if rebuildErr != nil {
			return rebuildErr
		}
		row.IndexedFiles = rebuilt.FileCount
		row.IndexedSymbols = rebuilt.SymbolCount
		return nil
	})
	if err != nil {
		return row, fmt.Errorf("full rebuild: %w", err)
	}
	row.FullRebuildMillis = float64(duration.Microseconds()) / 1000
	row.PeakHeapAllocBytes = peakAlloc
	row.PeakHeapSysBytes = peakSys
	if row.IndexedFiles != fileCount {
		return row, fmt.Errorf("expected %d indexed files, got %d", fileCount, row.IndexedFiles)
	}

	changed := fileCount / 100
	if changed == 0 {
		changed = 1
	}
	for i := 0; i < changed; i++ {
		path := filepath.Join(root, fmt.Sprintf("pkg-%04d", i/100), fmt.Sprintf("file-%06d.py", i))
		f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0644)
		if err != nil {
			return row, err
		}
		_, writeErr := f.WriteString("\n# codive benchmark incremental change\n")
		closeErr := f.Close()
		if writeErr != nil {
			return row, writeErr
		}
		if closeErr != nil {
			return row, closeErr
		}
	}
	start := time.Now()
	syncResult, err := indexer.Sync(ctx, database, root)
	if err != nil {
		return row, fmt.Errorf("incremental sync: %w", err)
	}
	row.IncrementalMillis = float64(time.Since(start).Microseconds()) / 1000
	row.IncrementalChanged = len(syncResult.Modified) + len(syncResult.Added) + len(syncResult.Deleted) + len(syncResult.MetadataOnly)

	latencies := make([]float64, 0, searchRuns)
	for i := 0; i < searchRuns; i++ {
		start := time.Now()
		var count int
		err := database.QueryRowContext(ctx, "SELECT COUNT(*) FROM (SELECT f.path FROM file_fts JOIN files f ON f.id = file_fts.rowid WHERE file_fts MATCH ? LIMIT 20)", "codivebenchmark").Scan(&count)
		if err != nil {
			return row, fmt.Errorf("FTS search: %w", err)
		}
		latencies = append(latencies, float64(time.Since(start).Microseconds())/1000)
		row.SearchResults = count
	}
	sort.Float64s(latencies)
	row.SearchRuns = len(latencies)
	row.SearchMedianMillis = percentile(latencies, 0.50)
	row.SearchP95Millis = percentile(latencies, 0.95)

	if _, err := database.ExecContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
		return row, fmt.Errorf("checkpoint database: %w", err)
	}
	info, err := os.Stat(filepath.Join(root, ".codive", "index.db"))
	if err != nil {
		return row, err
	}
	row.DatabaseBytes = info.Size()
	return row, nil
}

func writeFixture(root string, count, fileBytes int) (int64, error) {
	var total int64
	for i := 0; i < count; i++ {
		dir := filepath.Join(root, fmt.Sprintf("pkg-%04d", i/100))
		if i%100 == 0 {
			if err := os.MkdirAll(dir, 0755); err != nil {
				return total, err
			}
		}
		path := filepath.Join(dir, fmt.Sprintf("file-%06d.py", i))
		content := fixtureSource(i, fileBytes)
		if err := os.WriteFile(path, []byte(content), 0644); err != nil {
			return total, err
		}
		total += int64(len(content))
	}
	return total, nil
}

func fixtureSource(index, targetBytes int) string {
	base := fmt.Sprintf("\"\"\"Synthetic Codive scale benchmark module %06d.\"\"\"\ndef process_record_%06d(record):\n    \"\"\"Find codivebenchmark records and normalize values.\"\"\"\n    value = record.get(\"value\", 0)\n    return {\"id\": %d, \"value\": value}\n", index, index, index)
	if len(base) >= targetBytes {
		return base
	}
	padding := targetBytes - len(base)
	for padding > 0 {
		line := "# codive benchmark filler xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx\n"
		if len(line) > padding {
			switch padding {
			case 1:
				line = "#"
			case 2:
				line = "#\n"
			default:
				line = "#" + strings.Repeat("x", padding-2) + "\n"
			}
		}
		base += line
		padding = targetBytes - len(base)
	}
	return base
}

func percentile(sortedValues []float64, p float64) float64 {
	if len(sortedValues) == 0 {
		return 0
	}
	index := int(math.Ceil(float64(len(sortedValues))*p)) - 1
	return sortedValues[index]
}

func measureHeap(fn func() error) (time.Duration, uint64, uint64, error) {
	stop := make(chan struct{})
	done := make(chan struct{})
	var peakAlloc, peakSys uint64
	go func() {
		defer close(done)
		ticker := time.NewTicker(5 * time.Millisecond)
		defer ticker.Stop()
		sample := func() {
			var stats runtime.MemStats
			runtime.ReadMemStats(&stats)
			if stats.HeapAlloc > peakAlloc {
				peakAlloc = stats.HeapAlloc
			}
			if stats.HeapSys > peakSys {
				peakSys = stats.HeapSys
			}
		}
		sample()
		for {
			select {
			case <-stop:
				sample()
				return
			case <-ticker.C:
				sample()
			}
		}
	}()

	start := time.Now()
	err := fn()
	duration := time.Since(start)
	close(stop)
	<-done
	return duration, peakAlloc, peakSys, err
}
