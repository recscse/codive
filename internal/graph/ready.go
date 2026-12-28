package graph

import (
	"context"
	"database/sql"
	"fmt"
	"sync"
	"time"

	"github.com/recscse/codive/internal/db"
)

// A graph build reads every file of the repository; on a large one it takes
// longer than a tool call may run. Builds therefore run on their own clock,
// one at a time per index: a caller starts one or joins the one running,
// waits as long as it can afford, and the build carries on after the caller
// stops waiting. The next call finds the graph ready instead of starting
// over (before, a build cut off by the call's deadline was rolled back, so a
// large repository never got a graph at all).

type graphBuild struct {
	done    chan struct{}
	cancel  context.CancelFunc
	err     error
	started time.Time
}

var (
	buildsMu sync.Mutex
	builds   = map[*sql.DB]*graphBuild{}
)

// startBuild returns the build running for database, starting one if none is.
func startBuild(database *sql.DB, rootDir string) *graphBuild {
	buildsMu.Lock()
	defer buildsMu.Unlock()
	if b := builds[database]; b != nil {
		return b
	}
	ctx, cancel := context.WithCancel(context.Background())
	b := &graphBuild{done: make(chan struct{}), cancel: cancel, started: time.Now()}
	builds[database] = b
	go func() {
		defer cancel()
		_, err := BuildGraph(ctx, database, rootDir)
		buildsMu.Lock()
		b.err = err
		delete(builds, database)
		buildsMu.Unlock()
		close(b.done)
	}()
	return b
}

// CancelBuild cancels any background graph build running for database.
func CancelBuild(database *sql.DB) {
	buildsMu.Lock()
	b := builds[database]
	buildsMu.Unlock()
	if b != nil && b.cancel != nil {
		b.cancel()
	}
}

// EnsureFresh brings the graph up to date with the file index, waiting until
// it is or ctx ends. A build cut short by ctx keeps running in the
// background.
func EnsureFresh(ctx context.Context, database *sql.DB, rootDir string) error {
	stale, err := IsStale(ctx, database)
	if err != nil || !stale {
		return err
	}
	b := startBuild(database, rootDir)
	select {
	case <-b.done:
		return b.err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Readiness says what the stored graph can answer.
type Readiness int

const (
	// GraphFresh: the graph matches the file index.
	GraphFresh Readiness = iota
	// GraphStale: a graph from an earlier index is stored and a new one is
	// being built; answers from it can miss the latest edits.
	GraphStale
	// GraphBuilding: no graph is stored yet; one is being built.
	GraphBuilding
)

// GraphState is the outcome of Prepare.
type GraphState struct {
	Readiness Readiness
	// Building is how long the running build has taken so far.
	Building time.Duration
}

// Usable reports whether the stored graph can answer, fresh or not.
func (s GraphState) Usable() bool { return s.Readiness != GraphBuilding }

// Note is the line to add to an answer that used the graph in this state,
// or "" when it is fresh.
func (s GraphState) Note() string {
	switch s.Readiness {
	case GraphStale:
		return fmt.Sprintf("Partial: the code graph is being rebuilt after recent edits (%s so far); this answer is from the previous graph and can miss changes made since.", s.Building.Round(time.Second))
	case GraphBuilding:
		return fmt.Sprintf("Partial: the code graph is still being built (%s so far, first use of this index); this answer does not use it. Ask again in a minute for the graph-based answer.", s.Building.Round(time.Second))
	}
	return ""
}

// Prepare brings the graph up to date, waiting at most wait for a build. When
// the build takes longer it keeps running, and the state says whether the
// stored (older) graph can answer meanwhile. err is set only when the index
// can't be read or a finished build failed.
func Prepare(ctx context.Context, database *sql.DB, rootDir string, wait time.Duration) (GraphState, error) {
	stale, err := IsStale(ctx, database)
	if err != nil {
		return GraphState{}, err
	}
	if !stale {
		return GraphState{Readiness: GraphFresh}, nil
	}
	b := startBuild(database, rootDir)
	t := time.NewTimer(wait)
	defer t.Stop()
	select {
	case <-b.done:
		if b.err != nil {
			return GraphState{}, b.err
		}
		return GraphState{Readiness: GraphFresh}, nil
	case <-t.C:
	case <-ctx.Done():
	}
	st := GraphState{Readiness: GraphBuilding, Building: time.Since(b.started)}
	if fp, _ := db.GetMeta(ctx, database, graphFingerprintKey); fp != "" {
		st.Readiness = GraphStale
	}
	return st, nil
}
