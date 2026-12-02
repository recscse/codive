// Command graph-bench profiles Codive's indexing and graph-building pipeline
// against an existing repository without writing an index into that repository.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/pprof"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/recscse/codive/internal/db"
	"github.com/recscse/codive/internal/graph"
	"github.com/recscse/codive/internal/indexer"
)

type report struct {
	Timestamp          string         `json:"timestamp"`
	GoVersion          string         `json:"go_version"`
	OS                 string         `json:"os"`
	Arch               string         `json:"arch"`
	Repository         string         `json:"repository"`
	Commit             string         `json:"commit,omitempty"`
	IndexedFiles       int            `json:"indexed_files"`
	IndexedSymbols     int            `json:"indexed_symbols"`
	LanguageCounts     map[string]int `json:"language_counts"`
	IndexRebuildMS     float64        `json:"index_rebuild_ms"`
	GraphBuildMS       float64        `json:"graph_build_ms"`
	TotalPipelineMS    float64        `json:"total_pipeline_ms"`
	GraphNodes         int            `json:"graph_nodes"`
	GraphEdges         int            `json:"graph_edges"`
	GraphNodeKinds     map[string]int `json:"graph_node_kinds"`
	GraphEdgeKinds     map[string]int `json:"graph_edge_kinds"`
	DatabaseBytes      int64          `json:"database_bytes"`
	PeakHeapAllocBytes uint64         `json:"peak_heap_alloc_bytes"`
	PeakHeapSysBytes   uint64         `json:"peak_heap_sys_bytes"`
	HeapAllocAfter     uint64         `json:"heap_alloc_after_bytes"`
	HeapSysAfter       uint64         `json:"heap_sys_after_bytes"`
}

type heapSampler struct {
	stop      chan struct{}
	done      chan struct{}
	mu        sync.Mutex
	peakAlloc uint64
	peakSys   uint64
}

func startHeapSampler() *heapSampler {
	s := &heapSampler{stop: make(chan struct{}), done: make(chan struct{})}
	sample := func() {
		var stats runtime.MemStats
		runtime.ReadMemStats(&stats)
		s.mu.Lock()
		if stats.HeapAlloc > s.peakAlloc {
			s.peakAlloc = stats.HeapAlloc
		}
		if stats.HeapSys > s.peakSys {
			s.peakSys = stats.HeapSys
		}
		s.mu.Unlock()
	}
	go func() {
		defer close(s.done)
		ticker := time.NewTicker(5 * time.Millisecond)
		defer ticker.Stop()
		sample()
		for {
			select {
			case <-s.stop:
				sample()
				return
			case <-ticker.C:
				sample()
			}
		}
	}()
	return s
}

func (s *heapSampler) finish() (uint64, uint64) {
	close(s.stop)
	<-s.done
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.peakAlloc, s.peakSys
}

func main() {
	repoFlag := flag.String("repo", ".", "repository root to benchmark")
	output := flag.String("output", "", "optional JSON report path")
	cpuProfile := flag.String("cpu-profile", "", "optional CPU profile output path")
	heapProfile := flag.String("heap-profile", "", "optional post-run heap profile output path")
	timeout := flag.Duration("timeout", 30*time.Minute, "maximum duration for indexing and graph construction")
	flag.Parse()

	if *timeout <= 0 {
		fatal(errors.New("-timeout must be positive"))
	}
	root, err := filepath.Abs(*repoFlag)
	if err != nil {
		fatal(err)
	}
	info, err := os.Stat(root)
	if err != nil {
		fatal(fmt.Errorf("repository: %w", err))
	}
	if !info.IsDir() {
		fatal(fmt.Errorf("repository path is not a directory: %s", root))
	}

	tempDir, err := os.MkdirTemp("", "codive-graph-bench-*")
	if err != nil {
		fatal(err)
	}
	defer os.RemoveAll(tempDir)

	database, err := db.Open(filepath.Join(tempDir, "index.db"))
	if err != nil {
		fatal(fmt.Errorf("open temporary index: %w", err))
	}
	defer database.Close()

	var cpuFile *os.File
	if *cpuProfile != "" {
		cpuFile, err = createOutput(*cpuProfile)
		if err != nil {
			fatal(err)
		}
		if err := pprof.StartCPUProfile(cpuFile); err != nil {
			_ = cpuFile.Close()
			fatal(fmt.Errorf("start CPU profile: %w", err))
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	sampler := startHeapSampler()
	totalStart := time.Now()
	rebuildStart := time.Now()
	indexed, err := indexer.Rebuild(ctx, database, root, nil)
	indexRebuild := time.Since(rebuildStart)
	if err != nil {
		if cpuFile != nil {
			pprof.StopCPUProfile()
			_ = cpuFile.Close()
		}
		sampler.finish()
		fatal(fmt.Errorf("index rebuild: %w", err))
	}

	graphStart := time.Now()
	snapshot, err := graph.BuildGraph(ctx, database, root)
	graphBuild := time.Since(graphStart)
	if cpuFile != nil {
		pprof.StopCPUProfile()
		if closeErr := cpuFile.Close(); closeErr != nil && err == nil {
			err = closeErr
		}
	}
	if err != nil {
		sampler.finish()
		fatal(fmt.Errorf("graph build: %w", err))
	}
	peakAlloc, peakSys := sampler.finish()
	total := time.Since(totalStart)

	if *heapProfile != "" {
		runtime.GC()
		f, profileErr := createOutput(*heapProfile)
		if profileErr != nil {
			fatal(profileErr)
		}
		if profileErr = pprof.WriteHeapProfile(f); profileErr != nil {
			_ = f.Close()
			fatal(fmt.Errorf("write heap profile: %w", profileErr))
		}
		if profileErr = f.Close(); profileErr != nil {
			fatal(profileErr)
		}
	}

	if _, err := database.ExecContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
		fatal(fmt.Errorf("checkpoint temporary index: %w", err))
	}
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	dbInfo, err := os.Stat(filepath.Join(tempDir, "index.db"))
	if err != nil {
		fatal(fmt.Errorf("stat temporary index: %w", err))
	}

	result := report{
		Timestamp:          time.Now().UTC().Format(time.RFC3339),
		GoVersion:          runtime.Version(),
		OS:                 runtime.GOOS,
		Arch:               runtime.GOARCH,
		Repository:         filepath.Base(root),
		Commit:             gitCommit(root),
		IndexedFiles:       indexed.FileCount,
		IndexedSymbols:     indexed.SymbolCount,
		LanguageCounts:     indexed.Scan.LanguageCounts,
		IndexRebuildMS:     float64(indexRebuild.Microseconds()) / 1000,
		GraphBuildMS:       float64(graphBuild.Microseconds()) / 1000,
		TotalPipelineMS:    float64(total.Microseconds()) / 1000,
		GraphNodes:         snapshot.TotalNodes,
		GraphEdges:         snapshot.TotalEdges,
		GraphNodeKinds:     nodeKinds(snapshot.Nodes),
		GraphEdgeKinds:     edgeKinds(snapshot.Edges),
		DatabaseBytes:      dbInfo.Size(),
		PeakHeapAllocBytes: peakAlloc,
		PeakHeapSysBytes:   peakSys,
		HeapAllocAfter:     mem.HeapAlloc,
		HeapSysAfter:       mem.HeapSys,
	}
	if result.IndexedFiles != len(indexed.Scan.Files) {
		fatal(fmt.Errorf("index count mismatch: index=%d scan=%d", result.IndexedFiles, len(indexed.Scan.Files)))
	}
	if result.GraphNodes < result.IndexedFiles {
		fatal(fmt.Errorf("graph node count %d is below indexed file count %d", result.GraphNodes, result.IndexedFiles))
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

func createOutput(path string) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return nil, err
	}
	return os.Create(path)
}

func gitCommit(root string) string {
	cmd := exec.Command("git", "-C", root, "rev-parse", "HEAD")
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func nodeKinds(nodes []graph.Node) map[string]int {
	counts := make(map[string]int)
	for _, node := range nodes {
		counts[string(node.Kind)]++
	}
	return sortedCounts(counts)
}

func edgeKinds(edges []graph.Edge) map[string]int {
	counts := make(map[string]int)
	for _, edge := range edges {
		counts[string(edge.Kind)]++
	}
	return sortedCounts(counts)
}

func sortedCounts(counts map[string]int) map[string]int {
	keys := make([]string, 0, len(counts))
	for key := range counts {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	out := make(map[string]int, len(counts))
	for _, key := range keys {
		out[key] = counts[key]
	}
	return out
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "graph-bench:", err)
	os.Exit(1)
}
