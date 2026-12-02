package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunReindexRefusesHomeBeforeDeletingExistingIndex(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CODIVE_ALLOW_BROAD_ROOT", "")

	indexDir := filepath.Join(home, ".codive")
	if err := os.MkdirAll(indexDir, 0o755); err != nil {
		t.Fatal(err)
	}
	indexPath := filepath.Join(indexDir, "index.db")
	original := []byte("existing-index-placeholder")
	if err := os.WriteFile(indexPath, original, 0o600); err != nil {
		t.Fatal(err)
	}

	err := RunReindex(home)
	if err == nil || !strings.Contains(err.Error(), "home directory") {
		t.Fatalf("RunReindex error = %v, want home-directory rejection", err)
	}
	got, readErr := os.ReadFile(indexPath)
	if readErr != nil {
		t.Fatalf("existing index was removed before rejection: %v", readErr)
	}
	if string(got) != string(original) {
		t.Fatalf("existing index changed: got %q, want %q", got, original)
	}
}

func TestRunWatchRefusesHomeWithExistingIndex(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CODIVE_ALLOW_BROAD_ROOT", "")

	if err := os.MkdirAll(filepath.Join(home, ".codive"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".codive", "index.db"), []byte("placeholder"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := RunWatch(home, 0); err == nil || !strings.Contains(err.Error(), "home directory") {
		t.Fatalf("RunWatch error = %v, want home-directory rejection", err)
	}
}
