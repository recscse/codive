package graph

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/recscse/codive/internal/db"
	"github.com/recscse/codive/internal/symbols"
)

var treeSitterFixture = map[string]string{
	"app/billing/tax.py":   "def helper():\n    return 1\n\ndef calc(x):\n    return helper() + x\n",
	"app/billing/other.py": "def calc(x):\n    return x * 2\n",
	"app/orders.py":        "from billing.tax import calc\n\ndef total():\n    return calc(1)\n",
	"app/amb.py":           "def run():\n    return calc(2)\n",
	"app/meth.py":          "from billing.tax import calc\n\ndef m(o):\n    return o.calc(1)\n",
	"app/solo.py":          "def only_here():\n    return 0\n",
	"app/use.py":           "def go():\n    return only_here()\n",
	"app/leak.py":          "def leak():\n    return fmt()\n",
	"src/format.ts":        "export function fmt(): string { return 'x'; }\n",
	"src/cart.ts":          "import { fmt } from \"./format\";\nexport function checkout() { return fmt(); }\n",
}

func languageOf(rel string) string {
	if filepath.Ext(rel) == ".py" {
		return "Python"
	}
	return "TypeScript"
}

func buildTreeSitterFixture(t *testing.T) *GraphSnapshot {
	t.Helper()
	_, _, s := buildTreeSitterFixtureDB(t)
	return s
}

func buildTreeSitterFixtureDB(t *testing.T) (*sql.DB, string, *GraphSnapshot) {
	t.Helper()
	root := t.TempDir()
	database, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })

	var changes db.IndexChanges
	for rel, content := range treeSitterFixture {
		abs := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(abs, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		lang := languageOf(rel)
		changes.Files = append(changes.Files, db.FileRecord{Path: rel, Language: lang})
		syms, err := symbols.ExtractSymbols(rel, lang, []byte(content))
		if err != nil {
			t.Fatal(err)
		}
		changes.Symbols = append(changes.Symbols, syms...)
	}
	if err := db.ApplyIndexChanges(context.Background(), database, changes); err != nil {
		t.Fatal(err)
	}
	snapshot, err := BuildGraph(context.Background(), database, root)
	if err != nil {
		t.Fatal(err)
	}
	return database, root, snapshot
}

// callEdge finds the CALLS edge from the function named from (in fromFile) to
// the function named to (in toFile).
func callEdge(s *GraphSnapshot, fromFile, from, toFile, to string) *Edge {
	label := map[string][2]string{}
	for _, n := range s.Nodes {
		label[n.ID] = [2]string{n.FilePath, n.Label}
	}
	for i, e := range s.Edges {
		if e.Kind != EdgeCalls {
			continue
		}
		if label[e.SourceID] == [2]string{fromFile, from} && label[e.TargetID] == [2]string{toFile, to} {
			return &s.Edges[i]
		}
	}
	return nil
}

func TestTreeSitterIsOffByDefault(t *testing.T) {
	t.Setenv(treeSitterEnv, "")
	for _, e := range buildTreeSitterFixture(t).Edges {
		if e.Kind == EdgeCalls {
			t.Fatalf("no CALLS edges are expected for Python and TypeScript without %s, got %+v", treeSitterEnv, e)
		}
	}
}

func TestTreeSitterCallResolution(t *testing.T) {
	t.Setenv(treeSitterEnv, "1")
	s := buildTreeSitterFixture(t)

	cases := []struct {
		name                       string
		fromFile, from, toFile, to string
		want                       bool
		resolution                 string
		confidence                 float64
	}{
		{"same file", "app/billing/tax.py", "calc", "app/billing/tax.py", "helper", true, ResolutionSameFile, confSameFile},
		{"import picks the imported calc", "app/orders.py", "total", "app/billing/tax.py", "calc", true, ResolutionImport, confImport},
		{"import does not pick the decoy calc", "app/orders.py", "total", "app/billing/other.py", "calc", false, "", 0},
		{"two calc and no import is ambiguous", "app/amb.py", "run", "app/billing/tax.py", "calc", false, "", 0},
		{"method call in an imported file is only a name match", "app/meth.py", "m", "app/billing/tax.py", "calc", true, ResolutionName, confMethodImport},
		{"method call does not reach a file that was not imported", "app/meth.py", "m", "app/billing/other.py", "calc", false, "", 0},
		{"unique name with no import", "app/use.py", "go", "app/solo.py", "only_here", true, ResolutionName, confUniqueName},
		{"typescript relative import", "src/cart.ts", "checkout", "src/format.ts", "fmt", true, ResolutionImport, confImport},
		{"python never calls into typescript", "app/leak.py", "leak", "src/format.ts", "fmt", false, "", 0},
	}
	for _, c := range cases {
		e := callEdge(s, c.fromFile, c.from, c.toFile, c.to)
		if (e != nil) != c.want {
			t.Errorf("%s: edge present = %v, want %v", c.name, e != nil, c.want)
			continue
		}
		if e == nil {
			continue
		}
		if e.Metadata["resolution"] != c.resolution || e.Confidence != c.confidence {
			t.Errorf("%s: resolution %q confidence %v, want %q %v", c.name, e.Metadata["resolution"], e.Confidence, c.resolution, c.confidence)
		}
	}
}

func TestImportResolver(t *testing.T) {
	files := map[string]string{
		"pkg/__init__.py":   "Python",
		"pkg/util.py":       "Python",
		"pkg/sub/mod.py":    "Python",
		"src/app/models.py": "Python",
		"web/lib/index.ts":  "TypeScript",
		"web/lib/thing.ts":  "TypeScript",
		"web/main.ts":       "TypeScript",
		"web/legacy.js":     "JavaScript",
		"web/readme.md":     "Markdown",
	}
	r := newImportResolver(files)
	cases := []struct {
		language, from, module string
		want                   []string
	}{
		{"Python", "pkg/sub/mod.py", "..util", []string{"pkg/util.py"}},
		{"Python", "pkg/sub/mod.py", ".", nil}, // no pkg/sub/__init__.py exists
		{"Python", "pkg/util.py", ".", []string{"pkg/__init__.py"}},
		{"Python", "pkg/util.py", "pkg.sub.mod", []string{"pkg/sub/mod.py"}},
		{"Python", "pkg/util.py", "app.models", []string{"src/app/models.py"}},
		{"Python", "pkg/util.py", "os.path", nil},
		{"TypeScript", "web/main.ts", "./lib/thing", []string{"web/lib/thing.ts"}},
		{"TypeScript", "web/main.ts", "./lib", []string{"web/lib/index.ts"}},
		{"TypeScript", "web/main.ts", "./lib/thing.js", []string{"web/lib/thing.ts"}},
		{"TypeScript", "web/main.ts", "react", nil},
		{"TypeScript", "web/main.ts", "./readme", nil},
	}
	for _, c := range cases {
		got := r.resolve(c.language, c.from, c.module)
		if len(got) != len(c.want) || (len(got) > 0 && got[0] != c.want[0]) {
			t.Errorf("%s %s imports %q: got %v, want %v", c.language, c.from, c.module, got, c.want)
		}
	}
}

func TestBlastRadiusCoversPythonWithEvidence(t *testing.T) {
	t.Setenv(treeSitterEnv, "1")
	database, root, _ := buildTreeSitterFixtureDB(t)

	res, err := AnalyzeBlast(context.Background(), database, root, "calc")
	if err != nil || res == nil {
		t.Fatalf("want a blast result for a Python function, got %v err=%v", res, err)
	}
	if res.Method != "call_graph" || res.TotalDefinitions != 2 {
		t.Fatalf("method %q, %d definitions; want call_graph and 2", res.Method, res.TotalDefinitions)
	}
	for _, def := range res.Definitions {
		switch def.TargetNode.FilePath {
		case "app/billing/tax.py":
			if def.CallerResolutions[ResolutionImport] != 1 || def.CallerResolutions[ResolutionName] != 1 {
				t.Errorf("tax.calc callers = %v, want 1 import-resolved (total) and 1 name-match (o.calc)", def.CallerResolutions)
			}
		case "app/billing/other.py":
			if len(def.DirectCallers) != 0 {
				t.Errorf("other.calc was never imported but has callers %v", def.DirectCallers)
			}
		}
	}
	out := res.Format()
	for _, want := range []string{"Callers found by:", "1 import-resolved", "not type checking"} {
		if !strings.Contains(out, want) {
			t.Errorf("Format() is missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "type-checked Go call graph") {
		t.Errorf("a Python result must not claim a type-checked call graph:\n%s", out)
	}
}

func TestBlastRadiusIgnoresPythonWhenOff(t *testing.T) {
	t.Setenv(treeSitterEnv, "")
	database, root, _ := buildTreeSitterFixtureDB(t)
	res, err := AnalyzeBlast(context.Background(), database, root, "calc")
	if err != nil || res != nil {
		t.Fatalf("without the flag Python has no graph answer, got %v err=%v", res, err)
	}
}

func TestCallerAnnotations(t *testing.T) {
	t.Setenv(treeSitterEnv, "1")
	database, _, _ := buildTreeSitterFixtureDB(t)

	res, err := CallResolutions(context.Background(), database, "calc")
	if err != nil || res == nil {
		t.Fatalf("CallResolutions: %v %v", res, err)
	}
	if got, want := CallerNote(res, "app/orders.py", 4), "  [import-resolved → app/billing/tax.py]"; got != want {
		t.Errorf("orders.py note = %q, want %q", got, want)
	}
	if got := CallerNote(res, "app/amb.py", 2); got != "" {
		t.Errorf("an ambiguous call has no edge, so no note; got %q", got)
	}
	if got := CallerNote(nil, "app/orders.py", 4); got != "" {
		t.Errorf("no graph, no note; got %q", got)
	}

	// A graph built before a file changed must not annotate.
	if _, err := database.Exec(`UPDATE files SET size_bytes = size_bytes + 1`); err != nil {
		t.Skipf("cannot age the index in this schema: %v", err)
	}
	if stale, _ := CallResolutions(context.Background(), database, "calc"); stale != nil {
		t.Errorf("a stale graph must give no annotations, got %v", stale)
	}
}
