package db

import (
	"context"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestFindFilesEscapesLikeWildcards(t *testing.T) {
	database, err := Open(filepath.Join(t.TempDir(), "index.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	ctx := context.Background()
	now := time.Now().UTC()
	files := []FileRecord{
		{Path: "pkg/foo_bar.go", Language: "Go", SizeBytes: 10, ContentHash: "a", LastModified: now, LastIndexed: now},
		{Path: "pkg/fooXbar.go", Language: "Go", SizeBytes: 10, ContentHash: "b", LastModified: now, LastIndexed: now},
	}
	if err := SaveFiles(ctx, database, files); err != nil {
		t.Fatal(err)
	}
	got, err := FindFiles(ctx, database, "pkg/foo_bar*.go", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Path != "pkg/foo_bar.go" {
		t.Fatalf("expected only literal underscore match pkg/foo_bar.go, got %+v", got)
	}
}

func TestOpenHandlesSpecialURIPathCharacters(t *testing.T) {
	name := "repo#1?test"
	if runtime.GOOS == "windows" {
		name = "repo#1%20test"
	}
	dir := filepath.Join(t.TempDir(), name)
	dbPath := filepath.Join(dir, "index.db")
	database, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open failed for path with special URI chars: %v", err)
	}
	defer database.Close()
	if err := SetMeta(context.Background(), database, "k", "v"); err != nil {
		t.Fatalf("SetMeta failed: %v", err)
	}
}

func TestContentGenerationIgnoresMetadataOnly(t *testing.T) {
	database, err := Open(filepath.Join(t.TempDir(), "index.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	ctx := context.Background()
	now := time.Now().UTC()
	rec := FileRecord{Path: "a.go", Language: "Go", SizeBytes: 5, ContentHash: "h1", LastModified: now, LastIndexed: now}

	if err := ApplyIndexChanges(ctx, database, IndexChanges{Files: []FileRecord{rec}}); err != nil {
		t.Fatal(err)
	}
	g1, err := GetMeta(ctx, database, ContentGenerationKey)
	if err != nil || g1 != "1" {
		t.Fatalf("expected generation 1, got %q err=%v", g1, err)
	}

	rec.LastModified = now.Add(time.Minute)
	if err := ApplyIndexChanges(ctx, database, IndexChanges{MetadataOnly: []FileRecord{rec}}); err != nil {
		t.Fatal(err)
	}
	g2, err := GetMeta(ctx, database, ContentGenerationKey)
	if err != nil || g2 != "1" {
		t.Fatalf("MetadataOnly must not bump generation, got %q err=%v", g2, err)
	}

	if err := ApplyIndexChanges(ctx, database, IndexChanges{Deleted: []string{"a.go"}}); err != nil {
		t.Fatal(err)
	}
	g3, err := GetMeta(ctx, database, ContentGenerationKey)
	if err != nil || g3 != "2" {
		t.Fatalf("Deleted must bump generation to 2, got %q err=%v", g3, err)
	}
}
