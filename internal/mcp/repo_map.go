package mcp

import (
	"fmt"
	"path"
	"sort"
	"strings"

	"github.com/recscse/codive/internal/db"
)

// maxSummaryModules bounds the rows of a module summary.
const maxSummaryModules = 80

// moduleSummary lists a repository too large to map file by file as one row
// per module: files, symbols and languages under each directory prefix. The
// depth is the deepest one at which the rows fit maxSummaryModules and
// maxChars, so a multi-module repository shows its modules rather than its
// top-level folder alone.
func moduleSummary(filePaths []string, files map[string]db.FileRecord, symbolCounts map[string]int, filter string, maxChars int) string {
	type module struct {
		files, symbols int
		langs          map[string]int
	}
	group := func(depth int) (map[string]*module, []string) {
		mods := map[string]*module{}
		for _, p := range filePaths {
			rel := strings.TrimPrefix(strings.TrimPrefix(path.Clean("/"+p), "/"+filter), "/")
			parts := strings.Split(path.Dir(rel), "/")
			key := "(root)"
			if parts[0] != "." {
				if len(parts) > depth {
					parts = parts[:depth]
				}
				key = strings.Join(parts, "/") + "/"
				if filter != "" {
					key = filter + "/" + key
				}
			}
			m := mods[key]
			if m == nil {
				m = &module{langs: map[string]int{}}
				mods[key] = m
			}
			m.files++
			m.symbols += symbolCounts[p]
			if l := files[p].Language; l != "" {
				m.langs[l]++
			}
		}
		keys := make([]string, 0, len(mods))
		for k := range mods {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		return mods, keys
	}

	const rowChars = 90
	mods, keys := group(1)
	for depth := 2; depth <= 8; depth++ {
		m, k := group(depth)
		if len(k) > maxSummaryModules || len(k)*rowChars > maxChars {
			break
		}
		// A level that splits nothing (`module/src/`) adds no detail.
		if len(k) > len(keys) {
			mods, keys = m, k
		}
	}

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("Too many directories to list files within the token budget; %d modules:\n\n", len(keys)))
	for _, k := range keys {
		m := mods[k]
		var langs []string
		for l := range m.langs {
			langs = append(langs, l)
		}
		sort.Slice(langs, func(i, j int) bool { return m.langs[langs[i]] > m.langs[langs[j]] })
		if len(langs) > 3 {
			langs = langs[:3]
		}
		sb.WriteString(fmt.Sprintf("- `%s` — %d files, %d symbols (%s)\n", k, m.files, m.symbols, strings.Join(langs, ", ")))
	}
	sb.WriteString("\n> Use `directory_filter` with one of these modules (or `max_depth`) for its files and symbols.\n")
	return sb.String()
}
