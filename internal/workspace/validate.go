package workspace

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ValidateIndexRoot rejects filesystem roots and the user's home directory.
// Indexing either by accident can traverse caches, credentials, and unrelated
// repositories. Set CODIVE_ALLOW_BROAD_ROOT=1 only when intentionally indexing
// one of these broad locations.
func ValidateIndexRoot(dir string) error {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return fmt.Errorf("invalid workspace path: %w", err)
	}
	abs = canonicalPath(abs)

	if allowed := strings.ToLower(strings.TrimSpace(os.Getenv("CODIVE_ALLOW_BROAD_ROOT"))); allowed == "1" || allowed == "true" || allowed == "yes" {
		return nil
	}

	volumeRoot := filepath.Clean(filepath.VolumeName(abs) + string(os.PathSeparator))
	if samePath(abs, volumeRoot) {
		return fmt.Errorf("refusing to index filesystem root %q; run codive from a repository directory, or set CODIVE_ALLOW_BROAD_ROOT=1 to explicitly override", abs)
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" && samePath(abs, canonicalPath(home)) {
		return fmt.Errorf("refusing to index the home directory %q; run codive from a repository directory, or set CODIVE_ALLOW_BROAD_ROOT=1 to explicitly override", abs)
	}
	return nil
}

func canonicalPath(path string) string {
	path = filepath.Clean(path)
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return filepath.Clean(resolved)
	}
	return path
}

func samePath(a, b string) bool {
	if filepath.Separator == '\\' {
		return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
	}
	return filepath.Clean(a) == filepath.Clean(b)
}
