package graph

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
)

// CallResolution describes how one call site was tied to a definition.
type CallResolution struct {
	How        string  // "type-checked", "same-file", "import-resolved", "name-match", "inferred"
	TargetFile string  // file of the definition the call was matched to
	Confidence float64 // 0 to 1
}

// CallResolutions maps "file:line" of each known call to a definition named
// symbol onto how that call was resolved. It reads the stored graph without
// rebuilding it, and returns nil when the graph is missing or out of date, so
// a caller can leave its output unannotated rather than annotate wrongly.
func CallResolutions(ctx context.Context, database *sql.DB, symbol string) (map[string]CallResolution, error) {
	if stale, err := IsStale(ctx, database); err != nil || stale {
		return nil, err
	}
	name := strings.TrimSpace(symbol)
	if i := strings.LastIndex(name, "."); i >= 0 {
		name = name[i+1:]
	}
	rows, err := database.QueryContext(ctx, `
		SELECT e.location_file, e.location_line, e.evidence, e.confidence, e.metadata_json, n.file_path
		FROM graph_edges e
		JOIN graph_nodes n ON n.id = e.target_id
		WHERE e.kind = 'CALLS' AND n.label = ?;
	`, name)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make(map[string]CallResolution)
	for rows.Next() {
		var file, evidence, metaJSON, target string
		var line int
		var conf float64
		if err := rows.Scan(&file, &line, &evidence, &conf, &metaJSON, &target); err != nil {
			return nil, err
		}
		e := Edge{Evidence: EvidenceType(evidence)}
		if metaJSON != "" {
			_ = json.Unmarshal([]byte(metaJSON), &e.Metadata)
		}
		key := fmt.Sprintf("%s:%d", filepath.ToSlash(file), line)
		// A line that resolves to several definitions keeps the most confident.
		if prev, ok := out[key]; ok && prev.Confidence >= conf {
			continue
		}
		out[key] = CallResolution{How: EdgeResolution(e), TargetFile: filepath.ToSlash(target), Confidence: conf}
	}
	return out, rows.Err()
}

// CallerNote is the text appended to a caller line: how the call was resolved
// and which definition it points at. It is empty when the line isn't a call
// the graph knows about, which is itself information for the languages the
// graph covers: the call could not be tied to a definition.
func CallerNote(res map[string]CallResolution, file string, line int) string {
	if res == nil {
		return ""
	}
	r, ok := res[fmt.Sprintf("%s:%d", filepath.ToSlash(file), line)]
	if !ok {
		return ""
	}
	if r.TargetFile == "" || r.TargetFile == filepath.ToSlash(file) {
		return fmt.Sprintf("  [%s]", r.How)
	}
	return fmt.Sprintf("  [%s → %s]", r.How, r.TargetFile)
}
