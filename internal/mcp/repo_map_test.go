package mcp

import (
	"fmt"
	"strings"
	"testing"

	"github.com/recscse/codive/internal/db"
)

// A multi-module repository is summarised by its modules, not by its single
// top-level folder, and each row counts the module's files and symbols.
func TestModuleSummaryShowsModules(t *testing.T) {
	files := map[string]db.FileRecord{}
	counts := map[string]int{}
	var paths []string
	for _, mod := range []string{"lsmvAdverseEvent", "lsmv-web/web", "lsmvE2B"} {
		for i := 0; i < 50; i++ {
			p := fmt.Sprintf("CODING/%s/src/main/java/pkg%d/C%d.java", mod, i, i)
			paths = append(paths, p)
			files[p] = db.FileRecord{Path: p, Language: "Java"}
			counts[p] = 3
		}
	}
	out := moduleSummary(paths, files, counts, "", 12000)
	for _, want := range []string{
		"`CODING/lsmvAdverseEvent/",
		"`CODING/lsmvE2B/",
		"50 files, 150 symbols (Java)",
		"directory_filter",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("summary lacks %q:\n%s", want, out)
		}
	}
	if rows := strings.Count(out, "\n- "); rows > maxSummaryModules {
		t.Errorf("%d rows, want at most %d", rows, maxSummaryModules)
	}
}
