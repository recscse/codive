package workspace

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidateIndexRootRejectsFilesystemRoot(t *testing.T) {
	t.Setenv("CODIVE_ALLOW_BROAD_ROOT", "")
	root := filepath.Clean(filepath.VolumeName(os.TempDir()) + string(os.PathSeparator))
	if err := ValidateIndexRoot(root); err == nil || !strings.Contains(err.Error(), "filesystem root") {
		t.Fatalf("ValidateIndexRoot(%q) error = %v, want filesystem-root rejection", root, err)
	}
}

func TestValidateIndexRootRejectsHomeDirectory(t *testing.T) {
	t.Setenv("CODIVE_ALLOW_BROAD_ROOT", "")
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if err := ValidateIndexRoot(home); err == nil || !strings.Contains(err.Error(), "home directory") {
		t.Fatalf("ValidateIndexRoot(%q) error = %v, want home-directory rejection", home, err)
	}
}

func TestValidateIndexRootAllowsRepositoryBelowHome(t *testing.T) {
	t.Setenv("CODIVE_ALLOW_BROAD_ROOT", "")
	home := t.TempDir()
	t.Setenv("HOME", home)
	repo := filepath.Join(home, "work", "project")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := ValidateIndexRoot(repo); err != nil {
		t.Fatalf("repository below home should be allowed: %v", err)
	}
}

func TestValidateIndexRootAllowsExplicitOverride(t *testing.T) {
	t.Setenv("CODIVE_ALLOW_BROAD_ROOT", "1")
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := ValidateIndexRoot(home); err != nil {
		t.Fatalf("explicit broad-root override should allow indexing: %v", err)
	}
}
