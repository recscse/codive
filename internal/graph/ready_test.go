package graph

import (
	"context"
	"testing"
	"time"

	"github.com/recscse/codive/internal/db"
)

// A build that outlives the caller's wait keeps running and lands, so the
// next call finds the graph ready. (A build cut off by a tool call's
// deadline used to be rolled back, so a large repository never got a graph.)
func TestGraphBuildOutlivesTheCaller(t *testing.T) {
	database, root, _ := buildFixture(t)
	ctx := context.Background()

	// Make the stored graph stale.
	if err := db.ApplyIndexChanges(ctx, database, db.IndexChanges{Files: []db.FileRecord{{Path: "new.go", Language: "Go"}}}); err != nil {
		t.Fatal(err)
	}

	// The caller gives up at once; the build must not.
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	_ = EnsureFresh(cancelled, database, root)

	st, err := Prepare(ctx, database, root, 30*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if st.Readiness != GraphFresh || st.Note() != "" {
		t.Fatalf("state = %+v, note %q; want fresh", st, st.Note())
	}
	if stale, _ := IsStale(ctx, database); stale {
		t.Fatal("graph still stale after the build finished")
	}
}

// While a build runs past the wait, an index that has an older graph says it
// is answering from it, and one with no graph says it has none yet.
func TestPrepareReportsBuildInProgress(t *testing.T) {
	database, root, _ := buildFixture(t)
	ctx := context.Background()

	// Hold a build "running" for this index, so Prepare has to stop waiting.
	b := &graphBuild{done: make(chan struct{}), started: time.Now().Add(-90 * time.Second)}
	buildsMu.Lock()
	builds[database] = b
	buildsMu.Unlock()
	t.Cleanup(func() {
		buildsMu.Lock()
		delete(builds, database)
		buildsMu.Unlock()
		close(b.done)
	})

	if err := db.ApplyIndexChanges(ctx, database, db.IndexChanges{Files: []db.FileRecord{{Path: "new.go", Language: "Go"}}}); err != nil {
		t.Fatal(err)
	}
	st, err := Prepare(ctx, database, root, 10*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if st.Readiness != GraphStale || !st.Usable() {
		t.Fatalf("with an older graph stored: %+v, want stale and usable", st)
	}

	if err := db.SetMeta(ctx, database, graphFingerprintKey, ""); err != nil {
		t.Fatal(err)
	}
	st, err = Prepare(ctx, database, root, 10*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if st.Readiness != GraphBuilding || st.Usable() || st.Note() == "" {
		t.Fatalf("with no graph stored: %+v, want building, not usable, with a note", st)
	}
}
