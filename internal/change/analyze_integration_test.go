package change

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/recscse/codive/internal/db"
	"github.com/recscse/codive/internal/indexer"
)

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func TestAnalyzeChangedGoDeclarationAndCaller(t *testing.T) {
	root := t.TempDir()
	runGit(t, root, "init")
	runGit(t, root, "config", "user.email", "codive-test@example.invalid")
	runGit(t, root, "config", "user.name", "Codive Test")

	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.test/changefixture\n\ngo 1.22\n"), 0644); err != nil {
		t.Fatal(err)
	}
	source := "package sample\n\nfunc target() int {\n\treturn 1\n}\n\nfunc caller() int {\n\treturn target()\n}\n"
	sourcePath := filepath.Join(root, "sample.go")
	if err := os.WriteFile(sourcePath, []byte(source), 0644); err != nil {
		t.Fatal(err)
	}
	testSource := "package sample\n\nimport \"testing\"\n\nfunc TestTarget(t *testing.T) {\n\tif target() != 1 { t.Fatal(\"unexpected value\") }\n}\n"
	if err := os.WriteFile(filepath.Join(root, "sample_test.go"), []byte(testSource), 0644); err != nil {
		t.Fatal(err)
	}
	runGit(t, root, "add", ".")
	runGit(t, root, "commit", "-m", "test: initial fixture")

	changed := strings.Replace(source, "return 1", "return 2", 1)
	if err := os.WriteFile(sourcePath, []byte(changed), 0644); err != nil {
		t.Fatal(err)
	}

	database, err := db.Open(filepath.Join(root, ".codive", "index.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if _, err := indexer.Rebuild(context.Background(), database, root, nil); err != nil {
		t.Fatal(err)
	}

	report, err := Analyze(context.Background(), database, root, Options{})
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	if report.ChangeSummary.ChangedFiles != 1 || report.Coverage.ChangedDeclarations != 1 {
		t.Fatalf("expected one changed file and declaration, got summary=%+v coverage=%+v", report.ChangeSummary, report.Coverage)
	}
	if report.Coverage.GraphAnalyzed != 1 || len(report.SymbolImpacts) != 1 || report.SymbolImpacts[0].Analysis == nil {
		t.Fatalf("changed declaration was not analyzed by graph: %+v", report)
	}
	foundCaller := false
	for _, definition := range report.SymbolImpacts[0].Analysis.Definitions {
		for _, caller := range definition.DirectCallers {
			if caller.Label == "caller" {
				foundCaller = true
			}
		}
	}
	if !foundCaller {
		t.Fatalf("expected graph to identify caller() as a direct caller: %+v", report.SymbolImpacts[0].Analysis)
	}
	if len(report.CandidateTests) == 0 {
		t.Fatalf("expected the graph to identify TestTarget as a candidate test: %+v", report)
	}
	if len(report.RiskFactors) == 0 {
		t.Fatalf("expected evidence-based risk factors in the report: %+v", report)
	}
}
