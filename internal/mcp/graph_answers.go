package mcp

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/recscse/codive/internal/graph"
)

// graphCallees answers find_callees from the resolved call graph for
// languages that have one beyond Go's symbol index (Java). ok is false when
// the graph has nothing for the symbol, so the caller falls back.
func graphCallees(ctx context.Context, database *sql.DB, root, symbol string) (string, bool) {
	if graph.EnsureFresh(ctx, database, root) != nil {
		return "", false
	}
	id, err := graph.ResolveNodeRef(ctx, database, symbol)
	if err != nil || graph.NodeLanguage(ctx, database, id) != "Java" {
		return "", false
	}
	items, err := graph.Callees(ctx, database, id)
	if err != nil {
		return "", false
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "Found %d resolved callee(s) of '%s' (Java call graph):\n\n", len(items), symbol)
	for i, it := range items {
		fmt.Fprintf(&sb, "%d. [%s] %s  %s:%d\n   %s, %s, confidence %.2f, at %s", i+1, it.Node.Kind, graph.DisplayName(it.Node),
			it.Node.FilePath, it.Node.LineNumber, it.Relation, it.Resolution, it.Confidence, it.Location)
		if it.Detail != "" {
			sb.WriteString(", " + it.Detail)
		}
		sb.WriteString("\n")
	}
	if u := graph.UnresolvedCalls(ctx, database, id); u != "" {
		sb.WriteString("\nCalls not resolved to a declaration (may reach other code):\n" + u + "\n")
	}
	if n := graph.ExternalCallCount(ctx, database, id); n > 0 {
		fmt.Fprintf(&sb, "\n%d call(s) go to types outside the repository (JDK, libraries) and are not listed.\n", n)
	}
	return sb.String(), true
}

// graphTests lists the tests linked to a symbol in the graph, with how each
// link was established. It is empty when the target isn't a graph symbol.
func graphTests(ctx context.Context, database *sql.DB, root, target string) string {
	if graph.EnsureFresh(ctx, database, root) != nil {
		return ""
	}
	id, err := graph.ResolveNodeRef(ctx, database, target)
	if err != nil || graph.NodeLanguage(ctx, database, id) != "Java" {
		return ""
	}
	items, err := graph.Relationships(ctx, database, "tests", id)
	if err != nil || len(items) == 0 {
		return ""
	}
	return graph.FormatRelationships("tests", target, items) + "\n"
}
