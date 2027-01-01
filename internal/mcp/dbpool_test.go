package mcp

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/recscse/codive/internal/db"
)

func openTestDB(t *testing.T, dir string) string {
	t.Helper()
	return filepath.Join(dir, ".codive", "index.db")
}

// Two sessions that resolve the same workspace at once must share one handle:
// the one that registers second gets the first one's connection back.
func TestDBPoolGetOrPutKeepsFirstConnection(t *testing.T) {
	dir := t.TempDir()
	first, err := db.Open(openTestDB(t, dir))
	if err != nil {
		t.Fatal(err)
	}
	second, err := db.Open(openTestDB(t, dir))
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()

	pool := NewDBPool()
	defer pool.CloseAll()
	if got, added := pool.getOrPut(dir, first); !added || got != first {
		t.Fatalf("first getOrPut = %p, %v; want the first connection added", got, added)
	}
	if got, added := pool.getOrPut(dir+string(os.PathSeparator), second); added || got != first {
		t.Fatalf("second getOrPut = %p, %v; want the first connection back", got, added)
	}
}

// Put replacing a connection the pool opened on demand closes the old one, so
// it doesn't linger as a second writer on the same index.
func TestDBPoolPutClosesReplacedConnection(t *testing.T) {
	dir := t.TempDir()
	old, err := db.Open(openTestDB(t, dir))
	if err != nil {
		t.Fatal(err)
	}
	replacement, err := db.Open(openTestDB(t, dir))
	if err != nil {
		t.Fatal(err)
	}
	defer replacement.Close()

	pool := NewDBPool()
	pool.getOrPut(dir, old)
	pool.Put(dir, replacement)
	if err := old.Ping(); err == nil || !strings.Contains(err.Error(), "closed") {
		t.Errorf("replaced connection still open (Ping err = %v)", err)
	}
	if got, ok := pool.get(dir); !ok || got != replacement {
		t.Error("pool does not hold the replacement connection")
	}
	// Putting the same connection again must not close it.
	pool.Put(dir, replacement)
	if err := replacement.Ping(); err != nil {
		t.Errorf("re-putting the same connection closed it: %v", err)
	}
}

// An on-demand first index that runs out of time reports an error and leaves
// no empty index behind for the next call to answer from.
func TestAutoIndexHonorsCallDeadline(t *testing.T) {
	repo := t.TempDir()
	if err := os.Mkdir(filepath.Join(repo, ".git"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "z.go"), []byte("package z\n\nfunc Zed() {}\n"), 0644); err != nil {
		t.Fatal(err)
	}
	server := NewServer(t.TempDir(), nil, "test")
	defer server.Close()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := server.getDBForPath(ctx, repo); err == nil {
		t.Fatal("expected an auto-index with a cancelled context to fail")
	}
	if _, err := os.Stat(filepath.Join(repo, ".codive")); !os.IsNotExist(err) {
		t.Errorf("failed auto-index left .codive behind (stat err = %v)", err)
	}

	// A later call with time to spare indexes it normally.
	res, err := server.executeTool(context.Background(), "find_symbol", map[string]any{"query": "Zed", "workspace_path": repo})
	if err != nil {
		t.Fatalf("auto-index after a failed attempt: %v", err)
	}
	if !strings.Contains(res.Content[0].Text, "z.go") {
		t.Errorf("auto-indexed repo did not return its symbol: %s", res.Content[0].Text)
	}
}
