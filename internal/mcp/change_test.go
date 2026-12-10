package mcp

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/recscse/codive/internal/db"
)

func TestAnalyzeChangeReturnsStructuredCleanReport(t *testing.T) {
	root, cleanup := setupTestDB(t)
	defer cleanup()

	database, err := db.Open(filepath.Join(root, ".codive", "index.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	server := NewServer(root, database, "test")
	defer server.Close()

	result, err := server.executeTool(context.Background(), "analyze_change", map[string]any{
		"workspace_path": root,
	})
	if err != nil {
		t.Fatalf("analyze_change: %v", err)
	}
	if len(result.Content) != 1 {
		t.Fatalf("expected one text result, got %d", len(result.Content))
	}
	var report struct {
		Branch string `json:"branch"`
		ChangeSummary struct {
			ChangedFiles int `json:"changed_files"`
		} `json:"change_summary"`
		Coverage struct {
			GraphAnalyzed int `json:"graph_analyzed"`
		} `json:"coverage"`
	}
	if err := json.Unmarshal([]byte(result.Content[0].Text), &report); err != nil {
		t.Fatalf("analyze_change did not return JSON: %v\n%s", err, result.Content[0].Text)
	}
	if report.Branch != "none (not a git repo)" || report.ChangeSummary.ChangedFiles != 0 || report.Coverage.GraphAnalyzed != 0 {
		t.Fatalf("unexpected clean report: %+v", report)
	}
}

func TestAnalyzeChangeTextFormat(t *testing.T) {
	root, cleanup := setupTestDB(t)
	defer cleanup()

	database, err := db.Open(filepath.Join(root, ".codive", "index.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	server := NewServer(root, database, "test")
	defer server.Close()

	result, err := server.executeTool(context.Background(), "analyze_change", map[string]any{
		"workspace_path": root,
		"format": "text",
	})
	if err != nil {
		t.Fatalf("analyze_change text: %v", err)
	}
	if !strings.Contains(result.Content[0].Text, "# Change Intelligence") || !strings.Contains(result.Content[0].Text, "clean") {
		t.Fatalf("unexpected text report: %s", result.Content[0].Text)
	}
}
