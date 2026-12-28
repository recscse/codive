package mcp

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/recscse/codive/internal/db"
	"github.com/recscse/codive/internal/graph"
)

// graphWait is how long a tool call waits for a code graph build before it
// answers without it. The build carries on in the background, so a later
// call gets the graph; the tool call's own deadline is never spent on it.
const graphWait = 20 * time.Second

// prepareGraph brings the code graph up to date, waiting at most graphWait.
func (s *Server) prepareGraph(ctx context.Context, database *sql.DB, root string) (graph.GraphState, error) {
	return graph.Prepare(ctx, database, root, graphWait)
}

// graphUnavailable is the answer of a graph-only tool while the graph is
// still being built: what is happening and when to ask again, not an error.
func graphUnavailable(st graph.GraphState) *ToolCallResult {
	return &ToolCallResult{Content: []ContentItem{{Type: "text", Text: st.Note()}}}
}

// withGraphNote adds the state note of a graph that is not fresh to r.
func withGraphNote(r *ToolCallResult, st graph.GraphState) *ToolCallResult {
	if note := st.Note(); note != "" {
		r.Content = append(r.Content, ContentItem{Type: "text", Text: note})
	}
	return r
}

// appendNote adds note, when there is one, after text.
func appendNote(text, note string) string {
	if note == "" {
		return text
	}
	return strings.TrimRight(text, "\n") + "\n\n" + note
}

// testSearchNote says how find_tests_for searched, so an answer can be
// judged complete or not.
func testSearchNote(search db.TestSearch, graphNote string) string {
	var sb strings.Builder
	sb.WriteString("\n---\nSearched: ")
	if search.Subject == "" {
		sb.WriteString("nothing (empty target)")
	} else {
		fmt.Fprintf(&sb, "test files named %s", strings.Join(search.Names, ", "))
		if search.MentionSearch {
			fmt.Fprintf(&sb, "; test files that mention %s", search.Subject)
		}
		fmt.Fprintf(&sb, "; in all %d indexed files, every module.", search.FilesIndexed)
	}
	sb.WriteString(" Files excluded from the index (.gitignore, .codiveignore) are not seen.")
	if graphNote != "" {
		sb.WriteString("\n" + graphNote)
	}
	return sb.String() + "\n"
}

// graphCallees answers find_callees from the resolved call graph for
// languages with resolved graphs (Go and Java). ok is false when the graph
// has nothing for the symbol, so the caller falls back.
func graphCallees(ctx context.Context, database *sql.DB, root, symbol string) (text string, ok bool, note string) {
	st, err := graph.Prepare(ctx, database, root, graphWait)
	if err != nil {
		return "", false, ""
	}
	if !st.Usable() {
		return "", false, st.Note()
	}
	note = st.Note()
	id, err := graph.ResolveNodeRef(ctx, database, symbol)
	if err != nil {
		return "", false, ""
	}
	lang := graph.NodeLanguage(ctx, database, id)
	if lang != "Java" && lang != "Go" {
		return "", false, ""
	}
	items, err := graph.Callees(ctx, database, id)
	if err != nil {
		return "", false, note
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "Found %d resolved callee(s) of '%s' (%s call graph):\n\n", len(items), symbol, lang)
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
	return sb.String(), true, note
}

// graphTests lists the tests linked to a symbol in the graph, with how each
// link was established. It is empty when the target isn't a graph symbol.
// note is set when the graph was not fresh enough to be used as is.
func graphTests(ctx context.Context, database *sql.DB, root, target string) (text, note string) {
	st, err := graph.Prepare(ctx, database, root, graphWait)
	if err != nil {
		return "", ""
	}
	if !st.Usable() {
		return "", st.Note()
	}
	id, err := graph.ResolveNodeRef(ctx, database, target)
	if err != nil {
		return "", st.Note()
	}
	lang := graph.NodeLanguage(ctx, database, id)
	if lang != "Java" && lang != "Go" {
		return "", st.Note()
	}
	items, err := graph.Relationships(ctx, database, "tests", id)
	if err != nil || len(items) == 0 {
		return "", st.Note()
	}
	return graph.FormatRelationships("tests", target, items) + "\n", st.Note()
}
