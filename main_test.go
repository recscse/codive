package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Release Please bumps main.go's Version and writes the matching CHANGELOG.md
// section in the same release PR. Fail here, on that PR, if the two disagree.
// Release Please writes the heading without the tag's "v"
// (`## [1.6.0](...)`); sections written by hand before it took over keep it
// (`## [v1.5.0] - date`). Either form counts.
func TestVersionHasChangelogEntry(t *testing.T) {
	data, err := os.ReadFile("CHANGELOG.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(Version, "v") {
		t.Fatalf("Version %q must start with v", Version)
	}
	if !hasChangelogSection(string(data), Version) {
		t.Errorf("CHANGELOG.md has no '## [%s]' section for Version %s", strings.TrimPrefix(Version, "v"), Version)
	}
}

// hasChangelogSection reports whether changelog has a section heading for
// version, written with or without its "v".
func hasChangelogSection(changelog, version string) bool {
	bare := strings.TrimPrefix(version, "v")
	return strings.Contains(changelog, "## ["+bare+"]") || strings.Contains(changelog, "## [v"+bare+"]")
}

func TestHasChangelogSection(t *testing.T) {
	cases := []struct {
		changelog, version string
		want               bool
	}{
		{"## [1.6.0](https://github.com/x/y/compare/v1.5.0...v1.6.0) (2026-12-17)", "v1.6.0", true},
		{"## [v1.5.0] - 2026-12-08", "v1.5.0", true},
		{"## [1.6.0](...)", "v1.6.1", false},
		{"## [1.6.10](...)", "v1.6.1", false},
		{"## [Unreleased]", "v1.6.0", false},
	}
	for _, c := range cases {
		if got := hasChangelogSection(c.changelog, c.version); got != c.want {
			t.Errorf("hasChangelogSection(%q, %q) = %v, want %v", c.changelog, c.version, got, c.want)
		}
	}
}

func TestLogDirFor(t *testing.T) {
	tempDir := t.TempDir()
	missing := filepath.Join(tempDir, "GenerateToken")

	tests := []struct {
		name string
		args []string
		want string
	}{
		{"no args", []string{"status"}, "."},
		{"directory arg", []string{"init", tempDir}, tempDir},
		{"symbol arg is not a directory", []string{"blast", missing}, "."},
		{"symbol then directory", []string{"symbol", "Foo", tempDir}, tempDir},
		{"flag is skipped", []string{"serve", "--verbose"}, "."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := logDirFor(tt.args); got != tt.want {
				t.Errorf("logDirFor(%v) = %q, want %q", tt.args, got, tt.want)
			}
		})
	}

	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Errorf("logDirFor must not create directories, but %s exists", missing)
	}
}
