// Package db manages the SQLite database, schema migrations, and queries for codive.
package db

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	_ "modernc.org/sqlite"
)

// FileRecord represents a scanned source file stored in SQLite.
type FileRecord struct {
	Path         string
	Language     string
	SizeBytes    int64
	ContentHash  string
	LastModified time.Time
	LastIndexed  time.Time
}

// SymbolRecord represents an extracted code symbol (function, method, class, struct, etc.).
type SymbolRecord struct {
	FilePath   string
	Name       string
	Kind       string
	Signature  string
	LineNumber int
}

// SymbolTerms is what the symbol search index holds for one definition: the
// words of its name, of its signature and doc comment, and of its body, each
// already split into lowercase words ("processPaymentError" → "process
// payment error"). The fields other than the terms identify the symbol.
type SymbolTerms struct {
	FilePath   string
	Name       string
	Kind       string
	LineNumber int
	NameTerms  string
	DocTerms   string
	BodyTerms  string
}

// RepoStats contains aggregate statistics from the index.
type RepoStats struct {
	TotalFiles     int
	TotalSizeBytes int64
	LastUpdated    time.Time
	LanguageCounts map[string]int
}

// CurrentSchemaVersion is the latest database schema version.
const CurrentSchemaVersion = 12

const maxIndexedReadBytes = 5 * 1024 * 1024

var dbRoots sync.Map // map[*sql.DB]string

// RegisterRoot associates database with its repository root so contentless
// file_fts lookups can read source text directly from disk instead of storing a
// duplicate copy inside SQLite.
func RegisterRoot(database *sql.DB, rootDir string) {
	if database == nil || strings.TrimSpace(rootDir) == "" {
		return
	}
	if abs, err := filepath.Abs(rootDir); err == nil {
		rootDir = abs
	}
	dbRoots.Store(database, filepath.Clean(rootDir))
}

// UnregisterRoot removes database from the root directory registry.
func UnregisterRoot(database *sql.DB) {
	if database != nil {
		dbRoots.Delete(database)
	}
}

func autoRegisterRoot(database *sql.DB, dbPath string) {
	if dbPath == ":memory:" {
		return
	}
	dir := filepath.Dir(dbPath)
	if filepath.Base(dir) == ".codive" {
		RegisterRoot(database, filepath.Dir(dir))
	}
}

func readIndexedFile(database *sql.DB, relPath string) (string, error) {
	val, ok := dbRoots.Load(database)
	if !ok {
		return "", os.ErrNotExist
	}
	root := val.(string)
	if relPath == "" || filepath.IsAbs(relPath) {
		return "", fmt.Errorf("invalid relative path: %q", relPath)
	}
	cleaned := filepath.Clean(filepath.FromSlash(relPath))
	if cleaned == ".." || strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path escapes repository root: %q", relPath)
	}
	full := filepath.Join(root, cleaned)
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		realRoot = root
	}
	realFull, err := filepath.EvalSymlinks(full)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(realRoot, realFull)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("symlink escapes repository root: %q", relPath)
	}
	info, err := os.Stat(realFull)
	if err != nil {
		return "", err
	}
	if info.IsDir() {
		return "", fmt.Errorf("path is a directory: %q", relPath)
	}
	if info.Size() > maxIndexedReadBytes {
		return "", fmt.Errorf("file exceeds max read size (%d bytes): %q", maxIndexedReadBytes, relPath)
	}
	b, err := os.ReadFile(realFull)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func sqliteDSN(dbPath string, mode string, busyTimeoutMs int) string {
	if dbPath == ":memory:" {
		return dbPath
	}
	slash := filepath.ToSlash(dbPath)
	// Preserve Windows drive letters (C:/...) as /C:/... inside file: URIs.
	if len(slash) >= 2 && slash[1] == ':' {
		slash = "/" + slash
	}
	u := url.URL{Scheme: "file", Path: slash}
	q := url.Values{}
	if mode != "" {
		q.Set("mode", mode)
	}
	q.Add("_pragma", fmt.Sprintf("busy_timeout(%d)", busyTimeoutMs))
	q.Add("_pragma", "journal_mode(WAL)")
	q.Add("_pragma", "synchronous(NORMAL)")
	// 16 MB per connection keeps multi-repo daemon memory bounded while still
	// caching hot FTS/graph pages.
	q.Add("_pragma", "cache_size(-16000)")
	q.Add("_pragma", "mmap_size(268435456)")
	q.Add("_pragma", "temp_store(MEMORY)")
	u.RawQuery = q.Encode()
	return u.String()
}

// Open initializes and opens the SQLite database at dbPath, creating parent dirs and migrating schema.
func Open(dbPath string) (*sql.DB, error) {
	if dbPath != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(dbPath), 0755); err != nil {
			return nil, fmt.Errorf("failed to create db directory: %w", err)
		}
		ignoreIndexDir(filepath.Dir(dbPath))
	}

	dsn := sqliteDSN(dbPath, "", 10000)

	database, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("failed to open sqlite database: %w", err)
	}

	// Limit idle connections to prevent holding lock during restarts
	if dbPath == ":memory:" {
		database.SetMaxOpenConns(1)
		database.SetMaxIdleConns(1)
	} else {
		database.SetMaxOpenConns(4)
		database.SetMaxIdleConns(2)
	}
	database.SetConnMaxLifetime(10 * time.Minute)

	// Ensure WAL & busy timeout with retry if another process is briefly finishing
	var pragmaErr error
	for attempt := 0; attempt < 5; attempt++ {
		_, pragmaErr = database.Exec("PRAGMA busy_timeout = 10000; PRAGMA journal_mode = WAL; PRAGMA synchronous = NORMAL; PRAGMA mmap_size = 268435456; PRAGMA temp_store = MEMORY;")
		if pragmaErr == nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}

	// Automatically migrate schema on open
	if err := Migrate(database); err != nil {
		database.Close()
		return nil, fmt.Errorf("database schema migration failed: %w\nSuggestion: run 'codive init' to rebuild the index from scratch", err)
	}

	// Ensure performance index on graph_nodes(label) for ResolveNodeRef,
	// AnalyzeBlastStored, and CallResolutions without forcing a schema bump.
	_, _ = database.Exec("CREATE INDEX IF NOT EXISTS idx_gn_label ON graph_nodes(label);")
	ensureContentGenerationTriggers(database)
	autoRegisterRoot(database, dbPath)

	return database, nil
}

// ensureContentGenerationTriggers keeps meta[content_generation] accurate
// across all writers (ApplyIndexChanges, IndexReplaceWriter, SaveFiles,
// DeleteFiles, or direct SQL) while ignoring mtime-only MetadataOnly updates.
func ensureContentGenerationTriggers(database *sql.DB) {
	bump := fmt.Sprintf(`INSERT INTO meta (key, value) VALUES ('%s', '1') ON CONFLICT(key) DO UPDATE SET value = CAST(CAST(meta.value AS INTEGER) + 1 AS TEXT);`, ContentGenerationKey)
	_, _ = database.Exec(`
		CREATE TRIGGER IF NOT EXISTS trg_files_gen_ins AFTER INSERT ON files BEGIN ` + bump + ` END;
		CREATE TRIGGER IF NOT EXISTS trg_files_gen_del AFTER DELETE ON files BEGIN ` + bump + ` END;
		DROP TRIGGER IF EXISTS trg_files_gen_upd;
		CREATE TRIGGER trg_files_gen_upd AFTER UPDATE OF language, size_bytes, content_hash ON files
		WHEN OLD.language IS NOT NEW.language OR OLD.size_bytes IS NOT NEW.size_bytes OR OLD.content_hash IS NOT NEW.content_hash
		BEGIN ` + bump + ` END;
	`)
}

// ignoreIndexDir makes a .codive directory ignore itself in git by giving it
// its own .gitignore, so the index (gigabytes on a large repository) and its
// log never show up as untracked files or get committed, without codive
// editing the repository's own .gitignore. An existing file is left alone.
func ignoreIndexDir(dir string) {
	if filepath.Base(dir) != ".codive" {
		return
	}
	path := filepath.Join(dir, ".gitignore")
	if _, err := os.Stat(path); err == nil {
		return
	}
	_ = os.WriteFile(path, []byte("# Created by codive: this directory is a local index, not source.\n*\n"), 0644)
}

// OpenRaw opens a SQLite database connection without executing schema migrations (useful for testing).
func OpenRaw(dbPath string) (*sql.DB, error) {
	if err := os.MkdirAll(filepath.Dir(dbPath), 0755); err != nil {
		return nil, fmt.Errorf("failed to create db directory: %w", err)
	}
	return sql.Open("sqlite", dbPath)
}

// OpenReadOnly opens SQLite in read-only mode with fast-path connection settings (no migration or write locks).
func OpenReadOnly(dbPath string) (*sql.DB, error) {
	dsn := sqliteDSN(dbPath, "ro", 5000)
	database, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("failed to open read-only sqlite database: %w", err)
	}
	database.SetMaxOpenConns(4)
	database.SetMaxIdleConns(2)
	database.SetConnMaxLifetime(10 * time.Minute)
	autoRegisterRoot(database, dbPath)
	return database, nil
}

// GetSchemaVersion returns the current user_version from SQLite PRAGMA.
func GetSchemaVersion(database *sql.DB) (int, error) {
	var version int
	row := database.QueryRow("PRAGMA user_version;")
	if err := row.Scan(&version); err != nil {
		return 0, fmt.Errorf("failed to read schema version: %w", err)
	}
	return version, nil
}

// SetSchemaVersion updates the user_version PRAGMA in SQLite.
func SetSchemaVersion(database *sql.DB, version int) error {
	_, err := database.Exec(fmt.Sprintf("PRAGMA user_version = %d;", version))
	if err != nil {
		return fmt.Errorf("failed to set schema version to %d: %w", version, err)
	}
	return nil
}

// Migration represents an incremental schema change.
type Migration struct {
	Version     int
	Description string
	SQL         string
}

// Migrations contains all incremental migrations in order.
var Migrations = []Migration{
	{
		Version:     1,
		Description: "Create files table and index",
		SQL: `
		CREATE TABLE IF NOT EXISTS files (
			path TEXT PRIMARY KEY,
			language TEXT NOT NULL,
			size_bytes INTEGER NOT NULL,
			content_hash TEXT NOT NULL,
			last_modified TIMESTAMP NOT NULL,
			last_indexed TIMESTAMP NOT NULL
		);
		CREATE INDEX IF NOT EXISTS idx_files_language ON files(language);
		`,
	},
	{
		Version:     2,
		Description: "Create symbols table and indexes",
		SQL: `
		CREATE TABLE IF NOT EXISTS symbols (
			file_path TEXT NOT NULL,
			name TEXT NOT NULL,
			kind TEXT NOT NULL,
			signature TEXT NOT NULL,
			line_number INTEGER NOT NULL,
			PRIMARY KEY (file_path, name, kind, line_number)
		);
		CREATE INDEX IF NOT EXISTS idx_symbols_name ON symbols(name);
		CREATE INDEX IF NOT EXISTS idx_symbols_file ON symbols(file_path);
		`,
	},
	{
		Version:     3,
		Description: "Create file_fts virtual table for full-text search",
		SQL: `
		CREATE VIRTUAL TABLE IF NOT EXISTS file_fts USING fts5(
			path UNINDEXED,
			content,
			tokenize = 'porter unicode61'
		);
		`,
	},
	{
		Version:     4,
		Description: "Create decisions table for persistent agent memory",
		SQL: `
		CREATE TABLE IF NOT EXISTS decisions (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			topic TEXT NOT NULL,
			summary TEXT NOT NULL,
			created_at TIMESTAMP NOT NULL
		);
		CREATE INDEX IF NOT EXISTS idx_decisions_topic ON decisions(topic);
		`,
	},
	{
		Version:     5,
		Description: "Create telemetry table for token & money savings tracker",
		SQL: `
		CREATE TABLE IF NOT EXISTS telemetry (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			tool_name TEXT NOT NULL,
			tokens_saved INTEGER NOT NULL,
			latency_saved_ms INTEGER NOT NULL,
			created_at TIMESTAMP NOT NULL
		);
		CREATE INDEX IF NOT EXISTS idx_telemetry_created ON telemetry(created_at);
		`,
	},
	{
		Version:     6,
		Description: "Add raw_estimate to telemetry so speed multiplier is computed from real data",
		SQL: `
		ALTER TABLE telemetry ADD COLUMN raw_estimate INTEGER NOT NULL DEFAULT 0;
		`,
	},
	{
		Version:     7,
		Description: "Create meta table for index-wide settings such as the extractor version",
		SQL: `
		CREATE TABLE IF NOT EXISTS meta (
			key TEXT PRIMARY KEY,
			value TEXT NOT NULL
		);
		`,
	},
	{
		Version:     8,
		Description: "Create symbol_fts virtual table for searching definitions by what they do",
		SQL: `
		CREATE VIRTUAL TABLE IF NOT EXISTS symbol_fts USING fts5(
			file_path UNINDEXED,
			name UNINDEXED,
			kind UNINDEXED,
			line_number UNINDEXED,
			name_terms,
			doc_terms,
			body_terms,
			tokenize = 'porter unicode61'
		);
		`,
	},
	{
		Version:     9,
		Description: "Create intent_log and symbol_usage tables so intent ranking can learn from use",
		SQL: `
		CREATE TABLE IF NOT EXISTS intent_log (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			created_at TIMESTAMP NOT NULL,
			query TEXT NOT NULL,
			candidates TEXT NOT NULL,
			shown INTEGER NOT NULL,
			positives TEXT,
			resolved_at TIMESTAMP
		);
		CREATE TABLE IF NOT EXISTS symbol_usage (
			file_path TEXT NOT NULL,
			name TEXT NOT NULL,
			kind TEXT NOT NULL,
			uses INTEGER NOT NULL,
			last_used TIMESTAMP NOT NULL,
			PRIMARY KEY (file_path, name, kind)
		);
		`,
	}, {
		Version:     10,
		Description: "Create graph_nodes and graph_edges tables for unified codebase explorer",
		SQL: `
		CREATE TABLE IF NOT EXISTS graph_nodes (
			id TEXT PRIMARY KEY,
			kind TEXT NOT NULL,
			label TEXT NOT NULL,
			file_path TEXT NOT NULL,
			line_number INTEGER NOT NULL DEFAULT 0,
			end_line_number INTEGER NOT NULL DEFAULT 0,
			language TEXT NOT NULL DEFAULT '',
			signature TEXT NOT NULL DEFAULT '',
			metadata_json TEXT NOT NULL DEFAULT '{}'
		);
		CREATE INDEX IF NOT EXISTS idx_gn_kind ON graph_nodes(kind);
		CREATE INDEX IF NOT EXISTS idx_gn_file ON graph_nodes(file_path);

		CREATE TABLE IF NOT EXISTS graph_edges (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			source_id TEXT NOT NULL,
			target_id TEXT NOT NULL,
			kind TEXT NOT NULL,
			evidence TEXT NOT NULL,
			location_file TEXT NOT NULL DEFAULT '',
			location_line INTEGER NOT NULL DEFAULT 0,
			confidence REAL NOT NULL DEFAULT 1.0,
			metadata_json TEXT NOT NULL DEFAULT '{}',
			UNIQUE(source_id, target_id, kind)
		);
		CREATE INDEX IF NOT EXISTS idx_ge_source ON graph_edges(source_id);
		CREATE INDEX IF NOT EXISTS idx_ge_target ON graph_edges(target_id);
		CREATE INDEX IF NOT EXISTS idx_ge_kind ON graph_edges(kind);
		`,
	},
	{
		Version:     11,
		Description: "Rebuild graph_edges as WITHOUT ROWID with composite PRIMARY KEY to drop redundant rowid and autoindex",
		SQL: `
		CREATE TABLE graph_edges_new (
			source_id TEXT NOT NULL,
			target_id TEXT NOT NULL,
			kind TEXT NOT NULL,
			evidence TEXT NOT NULL,
			location_file TEXT NOT NULL DEFAULT '',
			location_line INTEGER NOT NULL DEFAULT 0,
			confidence REAL NOT NULL DEFAULT 1.0,
			metadata_json TEXT NOT NULL DEFAULT '{}',
			PRIMARY KEY (source_id, target_id, kind)
		) WITHOUT ROWID;
		INSERT OR IGNORE INTO graph_edges_new (source_id, target_id, kind, evidence, location_file, location_line, confidence, metadata_json)
		SELECT source_id, target_id, kind, evidence, location_file, location_line, confidence, metadata_json
		FROM graph_edges;
		DROP TABLE graph_edges;
		ALTER TABLE graph_edges_new RENAME TO graph_edges;
		CREATE INDEX IF NOT EXISTS idx_ge_target ON graph_edges(target_id);
		CREATE INDEX IF NOT EXISTS idx_ge_kind ON graph_edges(kind);
		`,
	},
	{
		Version:     12,
		Description: "Give files an explicit INTEGER PRIMARY KEY and convert file_fts to contentless FTS5 (content='', contentless_delete=1) to drop duplicate file_fts_content",
		SQL: `
		CREATE TABLE files_new (
			id INTEGER PRIMARY KEY,
			path TEXT NOT NULL UNIQUE,
			language TEXT NOT NULL,
			size_bytes INTEGER NOT NULL,
			content_hash TEXT NOT NULL,
			last_modified TIMESTAMP NOT NULL,
			last_indexed TIMESTAMP NOT NULL
		);
		INSERT INTO files_new (id, path, language, size_bytes, content_hash, last_modified, last_indexed)
		SELECT rowid, path, language, size_bytes, content_hash, last_modified, last_indexed
		FROM files;
		DROP TABLE files;
		ALTER TABLE files_new RENAME TO files;
		CREATE INDEX IF NOT EXISTS idx_files_language ON files(language);

		CREATE VIRTUAL TABLE file_fts_new USING fts5(
			content,
			content='',
			contentless_delete=1,
			tokenize = 'porter unicode61'
		);
		INSERT INTO file_fts_new (rowid, content)
		SELECT f.id, old.content
		FROM file_fts old
		JOIN files f ON f.path = old.path;
		DROP TABLE file_fts;
		ALTER TABLE file_fts_new RENAME TO file_fts;
		`,
	},
}

// GetMeta returns an index-wide setting, or "" if it has never been set.
func GetMeta(ctx context.Context, database *sql.DB, key string) (string, error) {
	var v string
	err := database.QueryRowContext(ctx, "SELECT value FROM meta WHERE key = ?;", key).Scan(&v)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return v, err
}

// SetMeta stores an index-wide setting.
func SetMeta(ctx context.Context, database *sql.DB, key, value string) error {
	_, err := database.ExecContext(ctx, `
		INSERT INTO meta (key, value) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value;
	`, key, value)
	return err
}

// Migrate applies all pending schema migrations up to CurrentSchemaVersion.
func Migrate(database *sql.DB) error {
	currentVersion, err := GetSchemaVersion(database)
	if err != nil {
		return err
	}

	for _, m := range Migrations {
		if currentVersion < m.Version {
			if err := applyMigration(database, m); err != nil {
				return err
			}
		}
	}

	return nil
}

// applyMigration runs a migration's SQL and records its version in a single
// transaction (SQLite DDL and user_version are both transactional). Doing them
// separately meant a crash in between left a non-idempotent migration such as
// ALTER TABLE ADD COLUMN applied but unrecorded, so every later Open retried
// it and failed with "duplicate column".
func applyMigration(database *sql.DB, m Migration) error {
	tx, err := database.Begin()
	if err != nil {
		return fmt.Errorf("migration %d: failed to begin transaction: %w", m.Version, err)
	}
	defer tx.Rollback()

	if _, err := tx.Exec(m.SQL); err != nil {
		return fmt.Errorf("migration %d failed (%s): %w", m.Version, m.Description, err)
	}
	if _, err := tx.Exec(fmt.Sprintf("PRAGMA user_version = %d;", m.Version)); err != nil {
		return fmt.Errorf("failed to set schema version to %d: %w", m.Version, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("migration %d: failed to commit: %w", m.Version, err)
	}
	return nil
}

// InitSchema ensures all migrations are applied.
func InitSchema(database *sql.DB) error {
	return Migrate(database)
}

// SaveFiles batch-upserts file records into the files table.
func SaveFiles(ctx context.Context, database *sql.DB, files []FileRecord) error {
	if len(files) == 0 {
		return nil
	}

	tx, err := database.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer tx.Rollback()

	query := `
	INSERT INTO files (path, language, size_bytes, content_hash, last_modified, last_indexed)
	VALUES (?, ?, ?, ?, ?, ?)
	ON CONFLICT(path) DO UPDATE SET
		language = excluded.language,
		size_bytes = excluded.size_bytes,
		content_hash = excluded.content_hash,
		last_modified = excluded.last_modified,
		last_indexed = excluded.last_indexed;
	`
	stmt, err := tx.PrepareContext(ctx, query)
	if err != nil {
		return fmt.Errorf("failed to prepare insert statement: %w", err)
	}
	defer stmt.Close()

	for _, f := range files {
		_, err := stmt.ExecContext(
			ctx,
			f.Path,
			f.Language,
			f.SizeBytes,
			f.ContentHash,
			f.LastModified.UTC(),
			f.LastIndexed.UTC(),
		)
		if err != nil {
			return fmt.Errorf("failed to insert record for %s: %w", f.Path, err)
		}
	}

	return tx.Commit()
}

// GetStats returns aggregated statistics from the indexed files.
func GetStats(ctx context.Context, database *sql.DB) (*RepoStats, error) {
	stats := &RepoStats{
		LanguageCounts: make(map[string]int),
	}

	// 1. Total files, total size, and max last_indexed
	var maxIndexedStr sql.NullString
	var totalFiles sql.NullInt64
	var totalSize sql.NullInt64

	row := database.QueryRowContext(ctx, `
		SELECT COUNT(*), COALESCE(SUM(size_bytes), 0), MAX(last_indexed)
		FROM files;
	`)
	if err := row.Scan(&totalFiles, &totalSize, &maxIndexedStr); err != nil {
		return nil, fmt.Errorf("failed to query file summary: %w", err)
	}

	stats.TotalFiles = int(totalFiles.Int64)
	stats.TotalSizeBytes = totalSize.Int64
	if maxIndexedStr.Valid && maxIndexedStr.String != "" {
		// Attempt common SQLite / Go timestamp layouts
		layouts := []string{
			time.RFC3339Nano,
			time.RFC3339,
			"2006-01-02 15:04:05.999999999 -0700 MST",
			"2006-01-02 15:04:05.999999999+00:00",
			"2006-01-02 15:04:05.999999999",
			"2006-01-02 15:04:05",
		}
		for _, layout := range layouts {
			if t, err := time.Parse(layout, maxIndexedStr.String); err == nil {
				stats.LastUpdated = t
				break
			}
		}
	}

	// 2. Language breakdown
	rows, err := database.QueryContext(ctx, `
		SELECT language, COUNT(*) 
		FROM files 
		GROUP BY language 
		ORDER BY COUNT(*) DESC, language ASC;
	`)
	if err != nil {
		return nil, fmt.Errorf("failed to query language counts: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var lang string
		var count int
		if err := rows.Scan(&lang, &count); err != nil {
			return nil, fmt.Errorf("failed to scan language count: %w", err)
		}
		stats.LanguageCounts[lang] = count
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error reading language count rows: %w", err)
	}

	return stats, nil
}

var timestampLayouts = []string{
	time.RFC3339Nano,
	time.RFC3339,
	"2006-01-02 15:04:05.999999999 -0700 MST",
	"2006-01-02 15:04:05.999999999+00:00",
	"2006-01-02 15:04:05.999999999",
	"2006-01-02 15:04:05",
}

// ContentGenerationKey is incremented in meta by SQLite triggers whenever
// indexed file contents or the set of indexed paths changes (never on
// mtime-only MetadataOnly updates). That lets graph staleness checks run in
// O(1) instead of scanning all files.
const ContentGenerationKey = "content_generation"

func parseTimestamp(val string) time.Time {
	for _, layout := range timestampLayouts {
		if t, err := time.Parse(layout, val); err == nil {
			return t
		}
	}
	return time.Time{}
}

// GetAllFiles returns all currently indexed file records keyed by relative path.
func GetAllFiles(ctx context.Context, database *sql.DB) (map[string]FileRecord, error) {
	rows, err := database.QueryContext(ctx, `
		SELECT path, language, size_bytes, content_hash, last_modified, last_indexed
		FROM files;
	`)
	if err != nil {
		return nil, fmt.Errorf("failed to query all files: %w", err)
	}
	defer rows.Close()

	records := make(map[string]FileRecord)
	for rows.Next() {
		var r FileRecord
		var lastModStr, lastIdxStr string
		if err := rows.Scan(&r.Path, &r.Language, &r.SizeBytes, &r.ContentHash, &lastModStr, &lastIdxStr); err != nil {
			return nil, fmt.Errorf("failed to scan file record: %w", err)
		}
		r.LastModified = parseTimestamp(lastModStr)
		r.LastIndexed = parseTimestamp(lastIdxStr)
		records[r.Path] = r
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating file records: %w", err)
	}

	return records, nil
}

// GetFile returns the indexed record for a single file path. The bool result
// is false (with a nil error) when the path isn't in the index.
func GetFile(ctx context.Context, database *sql.DB, path string) (FileRecord, bool, error) {
	var r FileRecord
	var lastModStr, lastIdxStr string
	err := database.QueryRowContext(ctx, `
		SELECT path, language, size_bytes, content_hash, last_modified, last_indexed
		FROM files
		WHERE path = ?;
	`, path).Scan(&r.Path, &r.Language, &r.SizeBytes, &r.ContentHash, &lastModStr, &lastIdxStr)
	if err == sql.ErrNoRows {
		return FileRecord{}, false, nil
	}
	if err != nil {
		return FileRecord{}, false, fmt.Errorf("failed to query file %s: %w", path, err)
	}
	r.LastModified = parseTimestamp(lastModStr)
	r.LastIndexed = parseTimestamp(lastIdxStr)
	return r, true, nil
}

// IndexChanges is one batch of index updates, applied atomically by
// ApplyIndexChanges.
// The full-text tables keep each row's path in an UNINDEXED column, which
// FTS5 can only filter by reading every row. A sync that touched two files
// therefore scanned both tables in full, inside the write transaction. FTS5
// stores its column values in an ordinary table (<name>_content, columns c0,
// c1, ... in declaration order, keyed by the FTS rowid), so a plain index on
// that table's path column lets a file's rows be found directly and deleted
// by rowid.
const (
	symbolFTSRowsByPath = "SELECT id FROM symbol_fts_content WHERE c0"
)

// execer is the part of *sql.DB and *sql.Tx that ensureFTSPathIndexes needs.
type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// ensureFTSPathIndexes creates the path index on symbol_fts_content so
// incremental updates delete a file's symbol terms by rowid instead of scanning
// the virtual table. file_fts is contentless and keyed directly by files.id.
func ensureFTSPathIndexes(ctx context.Context, e execer) {
	_, _ = e.ExecContext(ctx, "CREATE INDEX IF NOT EXISTS idx_symbol_fts_path ON symbol_fts_content(c0);")
}

type IndexChanges struct {
	// ReplaceAll clears every file, symbol, and FTS row first, making the
	// batch a full rebuild. Decisions and telemetry are always kept: they
	// aren't derived from the source.
	ReplaceAll bool
	// Files are added or modified files. Their existing symbols and FTS rows
	// are replaced by the Symbols and FTS entries in this batch.
	Files   []FileRecord
	Symbols []SymbolRecord
	FTS     map[string]string
	// SymbolTerms are the symbol search entries for Files, replacing theirs.
	SymbolTerms []SymbolTerms
	// MetadataOnly are files whose content is unchanged but whose stored
	// size/mtime must be refreshed. Their symbols and FTS rows are untouched.
	MetadataOnly []FileRecord
	// Deleted paths lose their file, symbol, and FTS rows.
	Deleted []string
}

// ApplyIndexChanges writes a batch of index updates in a single transaction.
// A file's record, symbols, and FTS content therefore always change together:
// a crash can't leave a file marked as indexed at its new hash while still
// holding the previous version's symbols, which no later incremental scan
// would notice or repair.
func ApplyIndexChanges(ctx context.Context, database *sql.DB, c IndexChanges) error {
	tx, err := database.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("failed to begin index transaction: %w", err)
	}
	defer tx.Rollback()

	exec := func(query string, args ...any) error {
		_, err := tx.ExecContext(ctx, query, args...)
		return err
	}
	ensureFTSPathIndexes(ctx, tx)

	if c.ReplaceAll {
		for _, table := range []string{"files", "symbols", "file_fts", "symbol_fts"} {
			if err := exec("DELETE FROM " + table + ";"); err != nil {
				return fmt.Errorf("failed to clear %s: %w", table, err)
			}
		}
	} else {
		stale := make([]string, 0, len(c.Files)+len(c.Deleted))
		for _, f := range c.Files {
			stale = append(stale, f.Path)
		}
		stale = append(stale, c.Deleted...)
		const delBatchSize = 100
		for i := 0; i < len(stale); i += delBatchSize {
			end := i + delBatchSize
			if end > len(stale) {
				end = len(stale)
			}
			batch := stale[i:end]
			placeholders := strings.Repeat("?,", len(batch))
			placeholders = placeholders[:len(placeholders)-1]
			args := make([]any, len(batch))
			for j, p := range batch {
				args[j] = p
			}
			if err := exec("DELETE FROM symbols WHERE file_path IN ("+placeholders+");", args...); err != nil {
				return fmt.Errorf("failed to batch delete symbols: %w", err)
			}
			if err := exec("DELETE FROM file_fts WHERE rowid IN (SELECT id FROM files WHERE path IN ("+placeholders+"));", args...); err != nil {
				return fmt.Errorf("failed to batch delete fts: %w", err)
			}
			if err := exec("DELETE FROM symbol_fts WHERE rowid IN ("+symbolFTSRowsByPath+" IN ("+placeholders+"));", args...); err != nil {
				return fmt.Errorf("failed to batch delete symbol search terms: %w", err)
			}
		}
		for i := 0; i < len(c.Deleted); i += delBatchSize {
			end := i + delBatchSize
			if end > len(c.Deleted) {
				end = len(c.Deleted)
			}
			batch := c.Deleted[i:end]
			placeholders := strings.Repeat("?,", len(batch))
			placeholders = placeholders[:len(placeholders)-1]
			args := make([]any, len(batch))
			for j, p := range batch {
				args[j] = p
			}
			if err := exec("DELETE FROM files WHERE path IN ("+placeholders+");", args...); err != nil {
				return fmt.Errorf("failed to batch delete record: %w", err)
			}
		}
	}

	var allFilesToUpsert []FileRecord
	allFilesToUpsert = append(allFilesToUpsert, c.Files...)
	allFilesToUpsert = append(allFilesToUpsert, c.MetadataOnly...)
	if len(allFilesToUpsert) > 0 {
		const batchSize = 100
		for i := 0; i < len(allFilesToUpsert); i += batchSize {
			end := i + batchSize
			if end > len(allFilesToUpsert) {
				end = len(allFilesToUpsert)
			}
			batch := allFilesToUpsert[i:end]

			var query strings.Builder
			query.WriteString("INSERT INTO files (path, language, size_bytes, content_hash, last_modified, last_indexed) VALUES ")
			args := make([]any, 0, len(batch)*6)
			for j, f := range batch {
				if j > 0 {
					query.WriteString(",")
				}
				query.WriteString("(?, ?, ?, ?, ?, ?)")
				args = append(args, f.Path, f.Language, f.SizeBytes, f.ContentHash, f.LastModified.UTC(), f.LastIndexed.UTC())
			}
			query.WriteString(` ON CONFLICT(path) DO UPDATE SET
				language = excluded.language,
				size_bytes = excluded.size_bytes,
				content_hash = excluded.content_hash,
				last_modified = excluded.last_modified,
				last_indexed = excluded.last_indexed;`)

			if _, err := tx.ExecContext(ctx, query.String(), args...); err != nil {
				return fmt.Errorf("failed to batch upsert files: %w", err)
			}
		}
	}

	if len(c.Symbols) > 0 {
		const batchSize = 100
		for i := 0; i < len(c.Symbols); i += batchSize {
			end := i + batchSize
			if end > len(c.Symbols) {
				end = len(c.Symbols)
			}
			batch := c.Symbols[i:end]

			var query strings.Builder
			query.WriteString("INSERT INTO symbols (file_path, name, kind, signature, line_number) VALUES ")
			args := make([]any, 0, len(batch)*5)
			for j, s := range batch {
				if j > 0 {
					query.WriteString(",")
				}
				query.WriteString("(?, ?, ?, ?, ?)")
				args = append(args, s.FilePath, s.Name, s.Kind, s.Signature, s.LineNumber)
			}
			query.WriteString(" ON CONFLICT(file_path, name, kind, line_number) DO UPDATE SET signature = excluded.signature;")

			if _, err := tx.ExecContext(ctx, query.String(), args...); err != nil {
				return fmt.Errorf("failed to batch insert symbols: %w", err)
			}
		}
	}

	if len(c.FTS) > 0 {
		insStmt, err := tx.PrepareContext(ctx, "INSERT INTO file_fts (rowid, content) SELECT id, ? FROM files WHERE path = ?;")
		if err != nil {
			return fmt.Errorf("failed to prepare fts insert: %w", err)
		}
		defer insStmt.Close()
		for p, content := range c.FTS {
			if _, err := insStmt.ExecContext(ctx, content, p); err != nil {
				return fmt.Errorf("failed to insert fts for %s: %w", p, err)
			}
		}
	}

	if len(c.SymbolTerms) > 0 {
		const batchSize = 100
		for i := 0; i < len(c.SymbolTerms); i += batchSize {
			end := i + batchSize
			if end > len(c.SymbolTerms) {
				end = len(c.SymbolTerms)
			}
			batch := c.SymbolTerms[i:end]

			var query strings.Builder
			query.WriteString("INSERT INTO symbol_fts (file_path, name, kind, line_number, name_terms, doc_terms, body_terms) VALUES ")
			args := make([]any, 0, len(batch)*7)
			for j, t := range batch {
				if j > 0 {
					query.WriteString(",")
				}
				query.WriteString("(?, ?, ?, ?, ?, ?, ?)")
				args = append(args, t.FilePath, t.Name, t.Kind, t.LineNumber, t.NameTerms, t.DocTerms, t.BodyTerms)
			}
			query.WriteString(";")

			if _, err := tx.ExecContext(ctx, query.String(), args...); err != nil {
				return fmt.Errorf("failed to batch insert symbol search terms: %w", err)
			}
		}
	}

	return tx.Commit()
}

// DeleteFiles removes records for the specified file paths and their associated symbols and FTS rows.
func DeleteFiles(ctx context.Context, database *sql.DB, paths []string) error {
	if len(paths) == 0 {
		return nil
	}

	tx, err := database.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("failed to begin delete transaction: %w", err)
	}
	defer tx.Rollback()

	stmtFTS, err := tx.PrepareContext(ctx, "DELETE FROM file_fts WHERE rowid IN (SELECT id FROM files WHERE path = ?);")
	if err != nil {
		return fmt.Errorf("failed to prepare delete fts statement: %w", err)
	}
	defer stmtFTS.Close()

	stmtFiles, err := tx.PrepareContext(ctx, "DELETE FROM files WHERE path = ?;")
	if err != nil {
		return fmt.Errorf("failed to prepare delete files statement: %w", err)
	}
	defer stmtFiles.Close()

	stmtSymbols, err := tx.PrepareContext(ctx, "DELETE FROM symbols WHERE file_path = ?;")
	if err != nil {
		return fmt.Errorf("failed to prepare delete symbols statement: %w", err)
	}
	defer stmtSymbols.Close()

	for _, p := range paths {
		if _, err := stmtFTS.ExecContext(ctx, p); err != nil {
			return fmt.Errorf("failed to delete fts for %s: %w", p, err)
		}
		if _, err := stmtSymbols.ExecContext(ctx, p); err != nil {
			return fmt.Errorf("failed to delete symbols for %s: %w", p, err)
		}
		if _, err := stmtFiles.ExecContext(ctx, p); err != nil {
			return fmt.Errorf("failed to delete record for %s: %w", p, err)
		}
	}

	return tx.Commit()
}

// SaveSymbols batch-upserts extracted symbol records.
func SaveSymbols(ctx context.Context, database *sql.DB, symbols []SymbolRecord) error {
	if len(symbols) == 0 {
		return nil
	}

	tx, err := database.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("failed to begin symbols transaction: %w", err)
	}
	defer tx.Rollback()

	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO symbols (file_path, name, kind, signature, line_number)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(file_path, name, kind, line_number) DO UPDATE SET
			signature = excluded.signature;
	`)
	if err != nil {
		return fmt.Errorf("failed to prepare symbols insert statement: %w", err)
	}
	defer stmt.Close()

	for _, s := range symbols {
		_, err := stmt.ExecContext(ctx, s.FilePath, s.Name, s.Kind, s.Signature, s.LineNumber)
		if err != nil {
			return fmt.Errorf("failed to insert symbol %s in %s: %w", s.Name, s.FilePath, err)
		}
	}

	return tx.Commit()
}

// DeleteSymbolsForFiles removes all symbols for a set of file paths (useful before re-extracting).
func DeleteSymbolsForFiles(ctx context.Context, database *sql.DB, paths []string) error {
	if len(paths) == 0 {
		return nil
	}

	tx, err := database.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("failed to begin delete symbols transaction: %w", err)
	}
	defer tx.Rollback()

	stmt, err := tx.PrepareContext(ctx, "DELETE FROM symbols WHERE file_path = ?;")
	if err != nil {
		// If table doesn't exist yet, ignore
		return nil
	}
	defer stmt.Close()

	for _, p := range paths {
		if _, err := stmt.ExecContext(ctx, p); err != nil {
			return fmt.Errorf("failed to delete symbols for %s: %w", p, err)
		}
	}

	return tx.Commit()
}

// GetAllSymbols returns all symbols indexed in the repository.
func GetAllSymbols(ctx context.Context, database *sql.DB) ([]SymbolRecord, error) {
	rows, err := database.QueryContext(ctx, `
		SELECT file_path, name, kind, signature, line_number
		FROM symbols
		ORDER BY file_path ASC, line_number ASC;
	`)
	if err != nil {
		return nil, fmt.Errorf("failed to query symbols: %w", err)
	}
	defer rows.Close()

	var symbols []SymbolRecord
	for rows.Next() {
		var s SymbolRecord
		if err := rows.Scan(&s.FilePath, &s.Name, &s.Kind, &s.Signature, &s.LineNumber); err != nil {
			return nil, fmt.Errorf("failed to scan symbol: %w", err)
		}
		symbols = append(symbols, s)
	}
	return symbols, rows.Err()
}

// SymbolCountsByFile returns how many symbols each indexed file declares,
// without loading the symbols themselves.
func SymbolCountsByFile(ctx context.Context, database *sql.DB) (map[string]int, error) {
	rows, err := database.QueryContext(ctx, `SELECT file_path, COUNT(*) FROM symbols GROUP BY file_path;`)
	if err != nil {
		return nil, fmt.Errorf("failed to count symbols: %w", err)
	}
	defer rows.Close()
	out := make(map[string]int)
	for rows.Next() {
		var p string
		var n int
		if err := rows.Scan(&p, &n); err != nil {
			return nil, fmt.Errorf("failed to scan symbol count: %w", err)
		}
		out[p] = n
	}
	return out, rows.Err()
}

// FindSymbols searches for symbols matching the query string (case-insensitive substring or exact match).
func FindSymbols(ctx context.Context, database *sql.DB, query string) ([]SymbolRecord, error) {
	likePattern := "%" + escapeLike(query) + "%"
	rows, err := database.QueryContext(ctx, `
		SELECT file_path, name, kind, signature, line_number
		FROM symbols
		WHERE name LIKE ? ESCAPE '\' OR signature LIKE ? ESCAPE '\'
		ORDER BY (name = ?) DESC, name ASC, file_path ASC, line_number ASC;
	`, likePattern, likePattern, query)
	if err != nil {
		return nil, fmt.Errorf("failed to find symbols: %w", err)
	}
	defer rows.Close()

	var symbols []SymbolRecord
	for rows.Next() {
		var s SymbolRecord
		if err := rows.Scan(&s.FilePath, &s.Name, &s.Kind, &s.Signature, &s.LineNumber); err != nil {
			return nil, fmt.Errorf("failed to scan symbol: %w", err)
		}
		symbols = append(symbols, s)
	}
	return symbols, rows.Err()
}

// FindSymbolsByName returns symbols whose name is exactly name (case
// sensitive), ordered by file and line.
func FindSymbolsByName(ctx context.Context, database *sql.DB, name string) ([]SymbolRecord, error) {
	rows, err := database.QueryContext(ctx, `
		SELECT file_path, name, kind, signature, line_number
		FROM symbols
		WHERE name = ?
		ORDER BY file_path ASC, line_number ASC;
	`, name)
	if err != nil {
		return nil, fmt.Errorf("failed to find symbol %s: %w", name, err)
	}
	defer rows.Close()

	var syms []SymbolRecord
	for rows.Next() {
		var s SymbolRecord
		if err := rows.Scan(&s.FilePath, &s.Name, &s.Kind, &s.Signature, &s.LineNumber); err != nil {
			return nil, fmt.Errorf("failed to scan symbol: %w", err)
		}
		syms = append(syms, s)
	}
	return syms, rows.Err()
}

// FindSymbolsInFile returns every symbol declared in exactly the given file
// path, ordered by line number. Unlike FindSymbols (a fuzzy name/signature
// search), this is an exact file lookup — the right tool when you already
// know which file you want the declared symbols for.
func FindSymbolsInFile(ctx context.Context, database *sql.DB, filePath string) ([]SymbolRecord, error) {
	rows, err := database.QueryContext(ctx, `
		SELECT file_path, name, kind, signature, line_number
		FROM symbols
		WHERE file_path = ?
		ORDER BY line_number ASC;
	`, filePath)
	if err != nil {
		return nil, fmt.Errorf("failed to find symbols in file: %w", err)
	}
	defer rows.Close()

	var syms []SymbolRecord
	for rows.Next() {
		var s SymbolRecord
		if err := rows.Scan(&s.FilePath, &s.Name, &s.Kind, &s.Signature, &s.LineNumber); err != nil {
			return nil, fmt.Errorf("failed to scan symbol: %w", err)
		}
		syms = append(syms, s)
	}
	return syms, rows.Err()
}

// SearchResult represents a matching file from FTS search.
type SearchResult struct {
	Path    string
	Snippet string
	Rank    float64
}

// SaveFTS stores or updates file contents into the full-text search index.
func SaveFTS(ctx context.Context, database *sql.DB, files map[string]string) error {
	if len(files) == 0 {
		return nil
	}

	tx, err := database.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("failed to begin fts transaction: %w", err)
	}
	defer tx.Rollback()

	ensureFTSPathIndexes(ctx, tx)
	stubFileStmt, err := tx.PrepareContext(ctx, `INSERT INTO files (path, language, size_bytes, content_hash, last_modified, last_indexed) VALUES (?, '', ?, '', ?, ?) ON CONFLICT(path) DO NOTHING;`)
	if err != nil {
		return fmt.Errorf("failed to prepare stub file insert: %w", err)
	}
	defer stubFileStmt.Close()

	idStmt, err := tx.PrepareContext(ctx, "SELECT id FROM files WHERE path = ?;")
	if err != nil {
		return fmt.Errorf("failed to prepare file id lookup: %w", err)
	}
	defer idStmt.Close()

	delStmt, err := tx.PrepareContext(ctx, "DELETE FROM file_fts WHERE rowid = ?;")
	if err != nil {
		return fmt.Errorf("failed to prepare fts delete statement: %w", err)
	}
	defer delStmt.Close()

	insStmt, err := tx.PrepareContext(ctx, "INSERT INTO file_fts (rowid, content) VALUES (?, ?);")
	if err != nil {
		return fmt.Errorf("failed to prepare fts insert statement: %w", err)
	}
	defer insStmt.Close()

	now := time.Now().UTC()
	for path, content := range files {
		if _, err := stubFileStmt.ExecContext(ctx, path, int64(len(content)), now, now); err != nil {
			return fmt.Errorf("failed to ensure file record for %s: %w", path, err)
		}
		var fileID int64
		if err := idStmt.QueryRowContext(ctx, path).Scan(&fileID); err != nil {
			return fmt.Errorf("failed to lookup file id for %s: %w", path, err)
		}
		if _, err := delStmt.ExecContext(ctx, fileID); err != nil {
			return fmt.Errorf("failed to clean fts for %s: %w", path, err)
		}
		if _, err := insStmt.ExecContext(ctx, fileID, content); err != nil {
			return fmt.Errorf("failed to insert fts for %s: %w", path, err)
		}
	}

	return tx.Commit()
}

// DeleteFTSForFiles removes full-text records for the specified file paths.
func DeleteFTSForFiles(ctx context.Context, database *sql.DB, paths []string) error {
	if len(paths) == 0 {
		return nil
	}

	tx, err := database.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("failed to begin fts delete transaction: %w", err)
	}
	defer tx.Rollback()

	stmt, err := tx.PrepareContext(ctx, "DELETE FROM file_fts WHERE rowid IN (SELECT id FROM files WHERE path = ?);")
	if err != nil {
		return fmt.Errorf("failed to prepare fts delete statement: %w", err)
	}
	defer stmt.Close()

	for _, p := range paths {
		if _, err := stmt.ExecContext(ctx, p); err != nil {
			return fmt.Errorf("failed to delete fts for %s: %w", p, err)
		}
	}

	return tx.Commit()
}

// SearchFTS performs full-text code search across indexed files with symbol-match relevance boost.
func SearchFTS(ctx context.Context, database *sql.DB, query string, limit int) ([]SearchResult, error) {
	if limit <= 0 {
		limit = 20
	}

	// Escape special FTS5 characters: quote individual tokens if needed
	ftsQuery := formatFTSQuery(query)

	rows, err := database.QueryContext(ctx, `
		SELECT f.path, rank
		FROM file_fts
		JOIN files f ON f.id = file_fts.rowid
		WHERE file_fts MATCH ?
		ORDER BY rank ASC
		LIMIT ?;
	`, ftsQuery, limit*2)
	if err != nil {
		return nil, fmt.Errorf("fts query failed: %w", err)
	}
	defer rows.Close()

	var results []SearchResult
	for rows.Next() {
		var res SearchResult
		if err := rows.Scan(&res.Path, &res.Rank); err != nil {
			return nil, fmt.Errorf("failed to scan fts result: %w", err)
		}
		results = append(results, res)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	for i := range results {
		if content, err := readIndexedFile(database, results[i].Path); err == nil {
			results[i].Snippet = buildDiskSnippet(content, query)
		}
	}

	// Apply Symbol-Boost in a single batched query instead of one query per result.
	if len(results) > 0 {
		args := make([]any, 0, len(results)+1)
		for _, r := range results {
			args = append(args, r.Path)
		}
		args = append(args, "%"+escapeLike(query)+"%")
		placeholders := strings.Repeat("?,", len(results))
		placeholders = placeholders[:len(placeholders)-1]
		boostRows, bErr := database.QueryContext(ctx,
			`SELECT DISTINCT file_path FROM symbols WHERE file_path IN (`+placeholders+`) AND name LIKE ? ESCAPE '\';`,
			args...,
		)
		if bErr == nil {
			boosted := make(map[string]bool)
			for boostRows.Next() {
				var p string
				if boostRows.Scan(&p) == nil {
					boosted[p] = true
				}
			}
			boostRows.Close()
			for i := range results {
				if boosted[results[i].Path] {
					results[i].Rank -= 10.0
				}
			}
		}
	}

	sort.Slice(results, func(i, j int) bool {
		return results[i].Rank < results[j].Rank
	})

	if len(results) > limit {
		results = results[:limit]
	}

	return results, nil
}

// CountFTSMatches returns how many indexed files match query, so a caller
// showing the first few can say how many there are in all.
func CountFTSMatches(ctx context.Context, database *sql.DB, query string) (int, error) {
	var n int
	err := database.QueryRowContext(ctx, "SELECT COUNT(*) FROM file_fts WHERE file_fts MATCH ?;", formatFTSQuery(query)).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("fts count failed: %w", err)
	}
	return n, nil
}

// SymbolMatch is a definition found by SearchSymbols. Score is FTS5's bm25:
// lower (more negative) is a better match.
type SymbolMatch struct {
	SymbolRecord
	Score     float64
	NameTerms string
	DocTerms  string
	BodyTerms string
}

// SearchSymbols ranks definitions by how many of terms (lowercase words, as
// produced by symbols.QueryTerms) appear in their name, signature and doc
// comment, or body, weighted in that order. Any term may match, so a
// definition that shares more and rarer words with the query ranks higher.
func SearchSymbols(ctx context.Context, database *sql.DB, terms []string, limit int) ([]SymbolMatch, error) {
	if len(terms) == 0 {
		return nil, nil
	}
	if limit <= 0 {
		limit = 20
	}
	quoted := make([]string, len(terms))
	for i, t := range terms {
		quoted[i] = `"` + strings.ReplaceAll(t, `"`, `""`) + `"`
	}
	// bm25 takes one weight per column, unindexed ones included:
	// file_path, name, kind, line_number, name_terms, doc_terms, body_terms.
	rows, err := database.QueryContext(ctx, `
		SELECT s.file_path, s.name, s.kind, s.signature, s.line_number,
		       bm25(symbol_fts, 0, 0, 0, 0, 10.0, 4.0, 1.0) AS score,
		       f.name_terms, f.doc_terms, f.body_terms
		FROM symbol_fts f
		JOIN symbols s ON s.file_path = f.file_path AND s.name = f.name
			AND s.kind = f.kind AND s.line_number = f.line_number
		WHERE symbol_fts MATCH ?
		ORDER BY score ASC
		LIMIT ?;
	`, strings.Join(quoted, " OR "), limit)
	if err != nil {
		return nil, fmt.Errorf("symbol search failed: %w", err)
	}
	defer rows.Close()

	var out []SymbolMatch
	for rows.Next() {
		var m SymbolMatch
		if err := rows.Scan(&m.FilePath, &m.Name, &m.Kind, &m.Signature, &m.LineNumber, &m.Score,
			&m.NameTerms, &m.DocTerms, &m.BodyTerms); err != nil {
			return nil, fmt.Errorf("failed to scan symbol search result: %w", err)
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// SplitSearchQuery splits a search query into its words. A query wrapped in
// double quotes is a phrase: its words must appear next to each other, in
// order. Otherwise each word may appear anywhere in the file.
func SplitSearchQuery(raw string) (words []string, phrase bool) {
	raw = strings.TrimSpace(raw)
	if len(raw) >= 2 && strings.HasPrefix(raw, `"`) && strings.HasSuffix(raw, `"`) {
		if inner := strings.TrimSpace(raw[1 : len(raw)-1]); inner != "" && !strings.Contains(inner, `"`) {
			return strings.Fields(inner), true
		}
	}
	return strings.Fields(raw), false
}

// formatFTSQuery prepares a safe FTS5 MATCH query string: every word quoted
// so FTS5 operators and punctuation in it are taken literally, or the whole
// query as one quoted phrase.
func formatFTSQuery(raw string) string {
	terms, phrase := SplitSearchQuery(raw)
	if len(terms) == 0 {
		return `""`
	}
	if phrase {
		return `"` + strings.Join(terms, " ") + `"`
	}
	var escapedTerms []string
	for _, term := range terms {
		// Clean and double-quote term
		cleaned := strings.ReplaceAll(term, `"`, `""`)
		escapedTerms = append(escapedTerms, fmt.Sprintf(`"%s"`, cleaned))
	}
	return strings.Join(escapedTerms, " ")
}

// buildDiskSnippet extracts a short matching excerpt around the first query
// term found in content, highlighting hits with >>>...<<< like FTS5 snippet().
func buildDiskSnippet(content, query string) string {
	terms := strings.Fields(strings.TrimSpace(query))
	if len(terms) == 0 || content == "" {
		return ""
	}
	lowerContent := strings.ToLower(content)
	bestIdx := -1
	bestTerm := ""
	for _, raw := range terms {
		t := strings.Trim(raw, `"'()[]{},;:.`)
		if t == "" {
			continue
		}
		if idx := strings.Index(lowerContent, strings.ToLower(t)); idx >= 0 && (bestIdx < 0 || idx < bestIdx) {
			bestIdx = idx
			bestTerm = t
		}
	}
	if bestIdx < 0 {
		line := content
		if nl := strings.IndexByte(line, '\n'); nl >= 0 {
			line = line[:nl]
		}
		return clipAround(strings.TrimSpace(line), "", maxSnippetChars)
	}
	start := strings.LastIndexByte(content[:bestIdx], '\n') + 1
	end := strings.IndexByte(content[bestIdx:], '\n')
	if end < 0 {
		end = len(content)
	} else {
		end = bestIdx + end
	}
	line := strings.TrimSpace(strings.TrimRight(content[start:end], "\r"))
	excerpt := clipAround(line, bestTerm, maxSnippetChars)
	if idx := strings.Index(strings.ToLower(excerpt), strings.ToLower(bestTerm)); idx >= 0 {
		return excerpt[:idx] + ">>>" + excerpt[idx:idx+len(bestTerm)] + "<<<" + excerpt[idx+len(bestTerm):]
	}
	return excerpt
}

// GetFileContent retrieves the text content of an indexed file from disk.
// It verifies the path is still in the index so deleted files return sql.ErrNoRows.
func GetFileContent(ctx context.Context, database *sql.DB, path string) (string, error) {
	var exists int
	if err := database.QueryRowContext(ctx, "SELECT 1 FROM files WHERE path = ? LIMIT 1;", path).Scan(&exists); err != nil {
		return "", err
	}
	return readIndexedFile(database, path)
}

// ReferenceResult represents a reference or call-site of a symbol in the codebase.
type ReferenceResult struct {
	FilePath   string `json:"file_path"`
	LineNumber int    `json:"line_number"`
	Snippet    string `json:"snippet"`
}

// ReferencePage is one page of reference or call-site results.
type ReferencePage struct {
	Refs []ReferenceResult
	// More is true when at least one further match exists beyond Refs, so
	// callers can say "N+ matches" instead of implying Refs is complete.
	More bool
}

// FindCallers narrows FindReferences down to genuine call sites: it excludes the
// symbol's own declaration (using the exact AST-derived location from the symbols
// table, not a text-pattern guess, so this is precise across every supported
// language), excludes comment lines, and keeps only lines that look like an actual
// call expression (`symbol(`, optionally qualified by a receiver/package prefix).
func FindCallers(ctx context.Context, database *sql.DB, symbol string, limit int) ([]ReferenceResult, error) {
	page, err := FindCallersPage(ctx, database, symbol, limit)
	if err != nil {
		return nil, err
	}
	return page.Refs, nil
}

// FindCallersPage is FindCallers plus whether more callers exist past limit.
func FindCallersPage(ctx context.Context, database *sql.DB, symbol string, limit int) (*ReferencePage, error) {
	if limit <= 0 {
		limit = 30
	}

	declSyms, err := FindSymbolsByName(ctx, database, symbol)
	if err != nil {
		return nil, err
	}
	declSites := make(map[string]bool, len(declSyms))
	for _, s := range declSyms {
		declSites[fmt.Sprintf("%s:%d", s.FilePath, s.LineNumber)] = true
	}

	// Filtering happens during the scan (rather than over-fetching references
	// and filtering afterwards), so a symbol mentioned mostly in comments or
	// imports can't crowd real call sites out of the result.
	return scanReferences(ctx, database, symbol, limit, func(path string, lineNo int, line string) bool {
		if declSites[fmt.Sprintf("%s:%d", path, lineNo)] {
			return false
		}
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "//") || strings.HasPrefix(trimmed, "#") ||
			strings.HasPrefix(trimmed, "*") || strings.HasPrefix(trimmed, "/*") {
			return false
		}
		return containsCall(line, symbol)
	})
}

// FindReferences scans indexed file contents to locate call sites, imports, and usages of a symbol.
func FindReferences(ctx context.Context, database *sql.DB, symbol string, limit int) ([]ReferenceResult, error) {
	page, err := FindReferencesPage(ctx, database, symbol, limit)
	if err != nil {
		return nil, err
	}
	return page.Refs, nil
}

// FindReferencesPage is FindReferences plus whether more references exist past limit.
func FindReferencesPage(ctx context.Context, database *sql.DB, symbol string, limit int) (*ReferencePage, error) {
	if limit <= 0 {
		limit = 50
	}
	return scanReferences(ctx, database, symbol, limit, func(_ string, _ int, line string) bool {
		return containsWord(line, symbol)
	})
}

// scanReferences streams candidate paths from contentless file_fts, reads each
// file from disk, and collects lines accepted by keep, stopping as soon as
// limit+1 lines are found (the extra one only sets More). The FTS match
// (tokenized, stemmed) only narrows candidates; keep decides what actually
// counts on each line.
func scanReferences(ctx context.Context, database *sql.DB, symbol string, limit int, keep func(path string, lineNo int, line string) bool) (*ReferencePage, error) {
	if strings.TrimSpace(symbol) == "" {
		return &ReferencePage{}, nil
	}
	rows, err := database.QueryContext(ctx, `
		SELECT f.path
		FROM file_fts
		JOIN files f ON f.id = file_fts.rowid
		WHERE file_fts MATCH ?
		ORDER BY rank;
	`, formatFTSQuery(symbol))
	if err != nil {
		return nil, fmt.Errorf("failed to search references: %w", err)
	}
	defer rows.Close()

	var paths []string
	for rows.Next() {
		var path string
		if err := rows.Scan(&path); err != nil {
			return nil, fmt.Errorf("failed to read reference candidate: %w", err)
		}
		paths = append(paths, path)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()

	page := &ReferencePage{}
	for _, path := range paths {
		content, err := readIndexedFile(database, path)
		if err != nil {
			continue
		}
		// Cheap pre-check before splitting the file into lines.
		if !strings.Contains(content, symbol) {
			continue
		}
		lineNo := 0
		for rest := content; rest != ""; {
			lineNo++
			line := rest
			if i := strings.IndexByte(rest, '\n'); i >= 0 {
				line, rest = rest[:i], rest[i+1:]
			} else {
				rest = ""
			}
			line = strings.TrimRight(line, "\r")
			if !strings.Contains(line, symbol) || !keep(path, lineNo, line) {
				continue
			}
			if len(page.Refs) == limit {
				page.More = true
				return page, nil
			}
			page.Refs = append(page.Refs, ReferenceResult{
				FilePath:   path,
				LineNumber: lineNo,
				Snippet:    clipAround(strings.TrimSpace(line), symbol, maxSnippetChars),
			})
		}
	}
	return page, rows.Err()
}

// TestLocation represents a test file and its test functions/methods.
type TestLocation struct {
	TestFilePath string   `json:"test_file_path"`
	TestNames    []string `json:"test_names"`
	// Reason says why the file was matched: its name, or that it mentions
	// the target.
	Reason string `json:"reason,omitempty"`
}

// TestSearch describes what FindTestsForDetailed looked for, so that an
// empty answer can say what "no tests" means.
type TestSearch struct {
	// Subject is the type or file name the target was reduced to.
	Subject string
	// Names are the test file names tried (without extension); a trailing
	// `*` is a prefix pattern.
	Names []string
	// MentionSearch reports whether test files were also searched for the
	// subject's name in their text (imports, mocks, `new X(...)`).
	MentionSearch bool
	// MoreMentions reports that the mention search hit its cap.
	MoreMentions bool
	// FilesIndexed is how many files the index holds.
	FilesIndexed int
}

// maxTestMentions caps how many test files are listed for mentioning the
// target; more is reported as MoreMentions.
const maxTestMentions = 25

// codeExtensions are file extensions that mark a target as a file path
// rather than a Class.method name.
var codeExtensions = map[string]bool{
	".go": true, ".py": true, ".js": true, ".jsx": true, ".mjs": true, ".cjs": true,
	".ts": true, ".tsx": true, ".java": true, ".kt": true, ".kts": true, ".cs": true,
	".rs": true, ".rb": true, ".php": true, ".scala": true, ".swift": true,
	".c": true, ".cc": true, ".cpp": true, ".h": true, ".hpp": true,
}

// FindTestsFor locates matching test files and their test functions for a given source file or symbol.
func FindTestsFor(ctx context.Context, database *sql.DB, target string) ([]TestLocation, error) {
	tests, _, err := FindTestsForDetailed(ctx, database, target)
	return tests, err
}

// FindTestsForDetailed finds the tests for target, which may be a file path
// (`pkg/auth.go`), a type (`OrderService`), `Type.method` or
// `path/File.java:method`. A test file matches by name in every naming
// convention in use (`auth_test.go`, `test_auth.py`, `auth.test.ts`,
// `OrderServiceTest.java`, `OrderServiceTests`, `OrderServiceIT`,
// `TestOrderService`, `OrderService*Test`), in any module; for `XImpl` the
// tests of `X` count too. A test file whose text mentions a type name (an
// import, `@InjectMocks X`, `new X(...)`) matches as well.
func FindTestsForDetailed(ctx context.Context, database *sql.DB, target string) ([]TestLocation, TestSearch, error) {
	allFiles, err := GetAllFiles(ctx, database)
	if err != nil {
		return nil, TestSearch{}, err
	}
	subject, isType := testSubject(target)
	search := TestSearch{Subject: subject, FilesIndexed: len(allFiles)}
	if subject == "" {
		return nil, search, nil
	}

	stems := []string{subject}
	if strings.HasSuffix(subject, "Impl") && len(subject) > len("Impl") {
		stems = append(stems, strings.TrimSuffix(subject, "Impl"))
	}
	exact := make(map[string]bool)
	var prefixes []string
	for _, st := range stems {
		for _, n := range []string{
			st + "_test", "test_" + st, st + ".test", st + ".spec",
			st + "Test", st + "Tests", st + "IT", st + "ITCase", "Test" + st,
		} {
			exact[n] = true
			search.Names = append(search.Names, n)
		}
		if isType {
			prefixes = append(prefixes, st)
			search.Names = append(search.Names, st+"*Test", st+"*Tests", st+"*IT")
		}
	}

	var results []TestLocation
	matched := make(map[string]bool)
	var named []string
	for path := range allFiles {
		base := filepath.Base(filepath.ToSlash(path))
		stem := strings.TrimSuffix(base, filepath.Ext(base))
		if exact[stem] {
			named = append(named, path)
			continue
		}
		for _, pre := range prefixes {
			if strings.HasPrefix(stem, pre) && (strings.HasSuffix(stem, "Test") || strings.HasSuffix(stem, "Tests") || strings.HasSuffix(stem, "IT")) {
				named = append(named, path)
				break
			}
		}
	}
	sort.Strings(named)
	for _, p := range named {
		matched[p] = true
		results = append(results, TestLocation{TestFilePath: p, Reason: "named after " + subject})
	}

	// Test files that use the type without being named after it. Short or
	// lower-case names (functions, `auth`) would match too much text.
	if isType && len(subject) >= 4 {
		search.MentionSearch = true
		mentions, more := testFilesMentioning(ctx, database, subject, matched)
		search.MoreMentions = more
		for _, p := range mentions {
			matched[p] = true
			results = append(results, TestLocation{TestFilePath: p, Reason: "mentions " + subject})
		}
	}

	// Last resort, as before: a test symbol named Test<target>.
	if len(results) == 0 {
		syms, _ := FindSymbols(ctx, database, "Test"+subject)
		for _, s := range syms {
			if !matched[s.FilePath] {
				matched[s.FilePath] = true
				results = append(results, TestLocation{TestFilePath: s.FilePath, Reason: "declares Test" + subject})
			}
		}
	}

	if len(results) > 0 {
		byFile := make(map[string][]SymbolRecord, len(results))
		const chunkSize = 500
		for start := 0; start < len(results); start += chunkSize {
			end := start + chunkSize
			if end > len(results) {
				end = len(results)
			}
			placeholders := make([]string, end-start)
			args := make([]any, end-start)
			for i := start; i < end; i++ {
				placeholders[i-start] = "?"
				args[i-start] = results[i].TestFilePath
			}
			q := "SELECT file_path, name, kind, signature, line_number FROM symbols WHERE file_path IN (" +
				strings.Join(placeholders, ",") + ") ORDER BY file_path, line_number;"
			rows, err := database.QueryContext(ctx, q, args...)
			if err != nil {
				continue
			}
			for rows.Next() {
				var s SymbolRecord
				if err := rows.Scan(&s.FilePath, &s.Name, &s.Kind, &s.Signature, &s.LineNumber); err == nil {
					byFile[s.FilePath] = append(byFile[s.FilePath], s)
				}
			}
			rows.Close()
		}
		for i := range results {
			for _, s := range byFile[results[i].TestFilePath] {
				if IsTestSymbol(s) {
					results[i].TestNames = append(results[i].TestNames, fmt.Sprintf("%s (L%d)", s.Name, s.LineNumber))
				}
			}
		}
	}
	return results, search, nil
}

// testSubject reduces a find-tests target to the file or type name test
// files are named after, and reports whether it names a type (which test
// files are also searched for by text).
func testSubject(target string) (string, bool) {
	t := strings.TrimSpace(filepath.ToSlash(target))
	// `path/File.java:method` → the file.
	if i := strings.LastIndex(t, ":"); i > 0 && codeExtensions[strings.ToLower(filepath.Ext(t[:i]))] {
		t = t[:i]
	}
	base := t
	if i := strings.LastIndex(base, "/"); i >= 0 {
		base = base[i+1:]
	}
	if ext := filepath.Ext(base); codeExtensions[strings.ToLower(ext)] {
		name := strings.TrimSuffix(base, ext)
		return name, startsUpper(name)
	}
	// `pkg.Type.method`, `Type.method` or `pkg.Type`: the last segment that
	// starts with a capital letter is the type.
	if strings.Contains(base, ".") {
		parts := strings.Split(base, ".")
		for i := len(parts) - 1; i >= 0; i-- {
			if startsUpper(parts[i]) {
				return parts[i], true
			}
		}
		return parts[len(parts)-1], false
	}
	return base, startsUpper(base)
}

func startsUpper(s string) bool { return s != "" && s[0] >= 'A' && s[0] <= 'Z' }

// IsTestPath reports whether path is a test file by the conventions of the
// languages codive indexes.
func IsTestPath(path string) bool {
	p := "/" + filepath.ToSlash(path)
	lower := strings.ToLower(p)
	for _, dir := range []string{"/test/", "/tests/", "/__tests__/", "/spec/", "/testing/"} {
		if strings.Contains(lower, dir) {
			return true
		}
	}
	base := p[strings.LastIndex(p, "/")+1:]
	stem := strings.TrimSuffix(base, filepath.Ext(base))
	lb := strings.ToLower(base)
	return strings.Contains(lb, "_test.") || strings.Contains(lb, ".test.") || strings.Contains(lb, ".spec.") ||
		strings.HasPrefix(lb, "test_") ||
		strings.HasSuffix(stem, "Test") || strings.HasSuffix(stem, "Tests") || strings.HasSuffix(stem, "IT") ||
		(strings.HasPrefix(stem, "Test") && len(stem) > 4 && startsUpper(stem[4:]))
}

// IsTestSymbol reports whether s is a test case: a JUnit/TestNG/xUnit method
// annotated as a test, a Go `TestX`, a Python `test_x`, or a JS `it(`/`describe(`.
func IsTestSymbol(s SymbolRecord) bool {
	if s.Kind == "annotation" || s.Kind == "dependency" {
		return false
	}
	for _, ann := range []string{"@Test", "@ParameterizedTest", "@RepeatedTest", "@TestFactory", "[Fact", "[Theory", "[Test", "[TestMethod"} {
		if strings.Contains(s.Signature, ann) {
			return true
		}
	}
	return strings.HasPrefix(s.Name, "Test") || strings.HasPrefix(s.Name, "test") ||
		strings.HasPrefix(s.Name, "it(") || strings.HasPrefix(s.Name, "describe(")
}

// testFilesMentioning returns the indexed test files whose text contains
// name as a word, skipping those in skip, at most maxTestMentions of them.
func testFilesMentioning(ctx context.Context, database *sql.DB, name string, skip map[string]bool) ([]string, bool) {
	rows, err := database.QueryContext(ctx, `
		SELECT f.path
		FROM file_fts
		JOIN files f ON f.id = file_fts.rowid
		WHERE file_fts MATCH ?;
	`, `"`+strings.ReplaceAll(name, `"`, `""`)+`"`)
	if err != nil {
		return nil, false
	}
	defer rows.Close()
	var out []string
	more := false
	for rows.Next() {
		var p string
		if rows.Scan(&p) != nil || skip[p] || !IsTestPath(p) {
			continue
		}
		if len(out) == maxTestMentions {
			more = true
			break
		}
		out = append(out, p)
	}
	sort.Strings(out)
	return out, more
}

// FindCallees locates symbols declared in the codebase that are referenced inside the given symbol's definition.
func FindCallees(ctx context.Context, database *sql.DB, symbol string) ([]SymbolRecord, error) {
	syms, err := FindSymbolsByName(ctx, database, symbol)
	if err != nil || len(syms) == 0 {
		syms, err = FindSymbols(ctx, database, symbol)
		if err != nil || len(syms) == 0 {
			return nil, fmt.Errorf("symbol '%s' not found", symbol)
		}
	}

	targetSym := syms[0]
	content, err := GetFileContent(ctx, database, targetSym.FilePath)
	if err != nil {
		return nil, err
	}

	lines := strings.Split(content, "\n")
	startLine := targetSym.LineNumber - 1
	if startLine < 0 {
		startLine = 0
	}

	fileSyms, err := FindSymbolsInFile(ctx, database, targetSym.FilePath)
	if err != nil {
		return nil, err
	}

	// Determine the real end of the function body: the line just before the next
	// declared symbol in the same file, instead of a fixed line-count window that
	// silently truncated analysis of any function longer than that window (and
	// could pick up unrelated symbols from whatever code happened to follow it).
	// This mirrors the same conservative next-declaration boundary heuristic
	// GenerateSkeleton already uses.
	endLine := len(lines)
	for _, s := range fileSyms {
		if s.LineNumber > targetSym.LineNumber && s.LineNumber-1 < endLine {
			endLine = s.LineNumber - 1
		}
	}
	if endLine > len(lines) {
		endLine = len(lines)
	}
	if endLine <= startLine {
		endLine = len(lines)
	}

	bodyLines := lines[startLine:endLine]
	// Exclude the target's own declaration/signature line from matching: a
	// receiver type, parameter types, or return type named there (e.g.
	// `func (s *Server) executeTool(...) (*ToolCallResult, error) {`) are not
	// things the function actually calls, and were previously reported as
	// false-positive callees.
	var bodyOnly string
	if len(bodyLines) > 1 {
		bodyOnly = strings.Join(bodyLines[1:], "\n")
	}

	// Look up only the identifiers that actually occur in the body, instead of
	// loading every symbol in the repository (96k+ rows on a large codebase)
	// and substring-testing each one against the body.
	words, calls := bodyIdentifiers(bodyOnly)
	var names []any
	for w := range words {
		if w != symbol && len(w) > 3 {
			names = append(names, w)
		}
	}
	if len(names) == 0 {
		return nil, nil
	}
	sort.Slice(names, func(i, j int) bool { return names[i].(string) < names[j].(string) })

	var callees []SymbolRecord
	seen := make(map[string]bool)
	// Chunk to stay well under SQLite's bound-parameter limit.
	for start := 0; start < len(names); start += 500 {
		chunk := names[start:min(start+500, len(names))]
		rows, err := database.QueryContext(ctx, `
			SELECT file_path, name, kind, signature, line_number
			FROM symbols
			WHERE name IN (?`+strings.Repeat(",?", len(chunk)-1)+`)
			ORDER BY file_path ASC, line_number ASC;
		`, chunk...)
		if err != nil {
			return nil, fmt.Errorf("failed to look up callees: %w", err)
		}
		for rows.Next() {
			var s SymbolRecord
			if err := rows.Scan(&s.FilePath, &s.Name, &s.Kind, &s.Signature, &s.LineNumber); err != nil {
				rows.Close()
				return nil, fmt.Errorf("failed to scan symbol: %w", err)
			}
			if seen[s.Name] {
				continue
			}
			// A callable symbol (function/method) must appear as an actual call or
			// instantiation — `Name(` — to count; a bare mention elsewhere in the
			// body (e.g. in a comment, or as part of a longer identifier) doesn't
			// mean it's called. Non-callable symbols (types/structs/interfaces)
			// have no equivalent call syntax, so a plain reference still counts —
			// e.g. `Type{...}` composite literals or a variable's declared type.
			if (s.Kind == "function" || s.Kind == "method") && !calls[s.Name] {
				continue
			}
			seen[s.Name] = true
			callees = append(callees, s)
		}
		if err := rows.Close(); err != nil {
			return nil, err
		}
	}
	sort.SliceStable(callees, func(i, j int) bool {
		if callees[i].FilePath != callees[j].FilePath {
			return callees[i].FilePath < callees[j].FilePath
		}
		return callees[i].LineNumber < callees[j].LineNumber
	})
	return callees, nil
}

// bodyIdentifiers returns every whole identifier in body (same boundary rules
// as containsWord) and the subset immediately followed by "(" (containsCall).
func bodyIdentifiers(body string) (words, calls map[string]bool) {
	words, calls = make(map[string]bool), make(map[string]bool)
	for i := 0; i < len(body); {
		if !isIdentByte(body[i]) {
			i++
			continue
		}
		j := i
		for j < len(body) && isIdentByte(body[j]) {
			j++
		}
		w := body[i:j]
		words[w] = true
		if j < len(body) && body[j] == '(' {
			calls[w] = true
		}
		i = j
	}
	return words, calls
}

// BlastRadiusResult represents the impact analysis of changing a symbol.
type BlastRadiusResult struct {
	Symbol     string
	RiskLevel  string // "HIGH", "MEDIUM", "LOW"
	References []ReferenceResult
	// MoreReferences is true when the reference scan hit its cap, so
	// References and AffectedFiles are a lower bound, not the full set.
	MoreReferences bool
	AffectedFiles  []string
	TestsToRun     []string
}

// blastReferenceLimit caps the reference scan behind blast radius analysis.
const blastReferenceLimit = 500

// AnalyzeBlastRadius performs call graph and test suite impact analysis for a
// symbol: it finds every reference, the files they live in, and any test
// suites that already cover it, then derives a coarse risk level from those
// counts. Shared by the CLI `blast` command and the MCP blast_radius tool so
// the two surfaces can't silently drift on what counts as high risk.
func AnalyzeBlastRadius(ctx context.Context, database *sql.DB, symbol string) (*BlastRadiusResult, error) {
	// Strip file prefix if passed like "auth.go:GenerateToken"
	cleanSymbol := symbol
	if strings.Contains(symbol, ":") {
		parts := strings.Split(symbol, ":")
		cleanSymbol = parts[len(parts)-1]
	}

	page, err := FindReferencesPage(ctx, database, cleanSymbol, blastReferenceLimit)
	if err != nil {
		return nil, err
	}
	refs := page.Refs

	fileMap := make(map[string]bool)
	for _, r := range refs {
		fileMap[r.FilePath] = true
	}

	var affectedFiles []string
	for f := range fileMap {
		affectedFiles = append(affectedFiles, f)
	}
	sort.Strings(affectedFiles)

	tests, _ := FindTestsFor(ctx, database, cleanSymbol)
	var testsToRun []string
	for _, t := range tests {
		testsToRun = append(testsToRun, t.TestFilePath)
		for _, name := range t.TestNames {
			testsToRun = append(testsToRun, name)
		}
	}

	riskLevel := "LOW"
	if len(affectedFiles) >= 3 || len(refs) >= 5 {
		riskLevel = "HIGH"
	} else if len(affectedFiles) >= 2 || len(refs) >= 2 {
		riskLevel = "MEDIUM"
	}

	return &BlastRadiusResult{
		Symbol:         cleanSymbol,
		RiskLevel:      riskLevel,
		References:     refs,
		MoreReferences: page.More,
		AffectedFiles:  affectedFiles,
		TestsToRun:     testsToRun,
	}, nil
}

// DecisionRecord represents a durable architectural or design decision recorded by an AI agent.
type DecisionRecord struct {
	ID        int64     `json:"id"`
	Topic     string    `json:"topic"`
	Summary   string    `json:"summary"`
	CreatedAt time.Time `json:"created_at"`
}

// SaveDecision stores an architectural decision in the persistent SQLite database.
func SaveDecision(ctx context.Context, database *sql.DB, topic string, summary string) (*DecisionRecord, error) {
	now := time.Now().UTC()
	res, err := database.ExecContext(ctx, `
		INSERT INTO decisions (topic, summary, created_at)
		VALUES (?, ?, ?);
	`, topic, summary, now)
	if err != nil {
		return nil, fmt.Errorf("failed to save decision: %w", err)
	}

	id, _ := res.LastInsertId()
	return &DecisionRecord{
		ID:        id,
		Topic:     topic,
		Summary:   summary,
		CreatedAt: now,
	}, nil
}

// GetDecisions retrieves stored decisions, optionally filtered by topic.
func GetDecisions(ctx context.Context, database *sql.DB, topic string) ([]DecisionRecord, error) {
	var rows *sql.Rows
	var err error

	if strings.TrimSpace(topic) == "" {
		rows, err = database.QueryContext(ctx, `
			SELECT id, topic, summary, created_at
			FROM decisions
			ORDER BY created_at DESC;
		`)
	} else {
		rows, err = database.QueryContext(ctx, `
			SELECT id, topic, summary, created_at
			FROM decisions
			WHERE topic LIKE ? ESCAPE '\' OR summary LIKE ? ESCAPE '\'
			ORDER BY created_at DESC;
		`, "%"+escapeLike(topic)+"%", "%"+escapeLike(topic)+"%")
	}
	if err != nil {
		return nil, fmt.Errorf("failed to query decisions: %w", err)
	}
	defer rows.Close()

	var decisions []DecisionRecord
	for rows.Next() {
		var d DecisionRecord
		if err := rows.Scan(&d.ID, &d.Topic, &d.Summary, &d.CreatedAt); err != nil {
			return nil, err
		}
		decisions = append(decisions, d)
	}

	return decisions, rows.Err()
}

// SavingsReport summarizes recorded tool usage. It only reports quantities
// that were measured.
type SavingsReport struct {
	// TotalQueriesServed counts every recorded tool call.
	TotalQueriesServed int64 `json:"total_queries_served"`
	// PartialReads counts the calls that returned part of a file (an outline
	// or a single definition) and so have a known alternative: reading the
	// file in full.
	PartialReads int64 `json:"partial_reads"`
	// TokensReturned is the size of those responses, and WholeFileTokens the
	// size of the files they came from; TotalTokensSaved is the difference.
	// All three are estimates at four characters per token.
	TokensReturned   int64 `json:"tokens_returned"`
	WholeFileTokens  int64 `json:"whole_file_tokens"`
	TotalTokensSaved int64 `json:"total_tokens_saved"`
}

// partialReadTools are the tools that return part of a file in place of the
// whole file. Only their calls have a baseline that is measured rather than
// assumed: the size of the file itself. A search or a reference lookup
// replaces a grep of about the same size, or an unknowable number of file
// reads, so no saving is claimed for those.
const partialReadTools = "'get_file_skeleton', 'read_symbol'"

// RecordTelemetry records one tool call. usedTokens is the size of the
// response. wholeFileTokens is the size of the file(s) the response was cut
// from, for tools that return part of a file; pass 0 for every other tool,
// whose calls are counted but have no measured alternative.
func RecordTelemetry(ctx context.Context, database *sql.DB, toolName string, usedTokens int, wholeFileTokens int) {
	if database == nil {
		return
	}
	tokensSaved := wholeFileTokens - usedTokens
	if tokensSaved < 0 {
		tokensSaved = 0
	}
	_, _ = database.ExecContext(ctx, `
		INSERT INTO telemetry (tool_name, tokens_saved, raw_estimate, latency_saved_ms, created_at)
		VALUES (?, ?, ?, 0, ?);
	`, toolName, tokensSaved, wholeFileTokens, time.Now().UTC())
}

// GetSavingsReport summarizes recorded telemetry. Token figures cover only
// the partial-read tools (see partialReadTools): rows of other tools, which
// older versions recorded with assumed per-result savings, are counted as
// queries and nothing else.
func GetSavingsReport(ctx context.Context, database *sql.DB) (*SavingsReport, error) {
	const measured = "tool_name IN (" + partialReadTools + ") AND raw_estimate > 0"
	row := database.QueryRowContext(ctx, `
		SELECT
			COUNT(1),
			COALESCE(SUM(CASE WHEN `+measured+` THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN `+measured+` THEN tokens_saved ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN `+measured+` THEN raw_estimate ELSE 0 END), 0)
		FROM telemetry;
	`)

	var r SavingsReport
	if err := row.Scan(&r.TotalQueriesServed, &r.PartialReads, &r.TotalTokensSaved, &r.WholeFileTokens); err != nil {
		return nil, fmt.Errorf("failed to compute savings report: %w", err)
	}
	r.TokensReturned = r.WholeFileTokens - r.TotalTokensSaved
	return &r, nil
}

// escapeLike escapes LIKE wildcards so a query is matched literally (used with
// ESCAPE '\'). Without it, the '_' in a snake_case name matches any character.
func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(s)
}

func isIdentByte(b byte) bool {
	return b == '_' || b == '$' || b >= 0x80 ||
		('0' <= b && b <= '9') || ('a' <= b && b <= 'z') || ('A' <= b && b <= 'Z')
}

// wordMatches calls match for each occurrence of word in s that isn't part of
// a longer identifier, so "Scan" doesn't match inside "ScanIncremental" or
// "rescan". Boundaries are only enforced on edges where word itself starts or
// ends with an identifier character. match receives the index just past the
// occurrence and stops the search by returning true.
func wordMatches(s, word string, match func(end int) bool) bool {
	return wordMatchesWithSpan(s, word, func(_, end int) bool { return match(end) })
}

// wordMatchesWithSpan calls match with both start and end offsets for each occurrence of word in s.
func wordMatchesWithSpan(s, word string, match func(start, end int) bool) bool {
	if word == "" {
		return false
	}
	checkStart := isIdentByte(word[0])
	checkEnd := isIdentByte(word[len(word)-1])
	for from := 0; from <= len(s)-len(word); {
		i := strings.Index(s[from:], word)
		if i < 0 {
			return false
		}
		start := from + i
		end := start + len(word)
		if (!checkStart || start == 0 || !isIdentByte(s[start-1])) &&
			(!checkEnd || end == len(s) || !isIdentByte(s[end])) && match(start, end) {
			return true
		}
		from = start + 1
	}
	return false
}

// containsWord reports whether s mentions word as a whole identifier.
func containsWord(s, word string) bool {
	return wordMatches(s, word, func(int) bool { return true })
}

// containsCall reports whether s contains a call to name: direct call with '(',
// decorator, or dynamic reflection call in Python/Ruby/JS.
func containsCall(s, name string) bool {
	return wordMatchesWithSpan(s, name, func(start, end int) bool {
		// 1. Direct call with optional spaces before '('
		idx := end
		for idx < len(s) && (s[idx] == ' ' || s[idx] == '\t') {
			idx++
		}
		if idx < len(s) && s[idx] == '(' {
			return true
		}

		// 2. Python decorator (@name or @name())
		if start > 0 && s[start-1] == '@' {
			return true
		}

		// 3. Ruby symbol dispatch (:name or send :name)
		if start > 0 && s[start-1] == ':' {
			return true
		}

		// 4. Dynamic reflection in Python/Ruby/JS (getattr, hasattr, send, invoke, call)
		isQuoted := (start > 0 && (s[start-1] == '"' || s[start-1] == '\'') &&
			end < len(s) && (s[end] == '"' || s[end] == '\''))
		if isQuoted {
			prefix := strings.ToLower(s[:start])
			if strings.Contains(prefix, "getattr") || strings.Contains(prefix, "hasattr") ||
				strings.Contains(prefix, "send") || strings.Contains(prefix, "invoke") ||
				strings.Contains(prefix, "method") || strings.Contains(prefix, "call") {
				return true
			}
		}

		return false
	})
}

// maxSnippetChars caps a reference snippet. Source lines are normally far
// shorter; this only bites on minified or generated lines, which can be
// hundreds of kilobytes long.
const maxSnippetChars = 240

// clipAround shortens line to about limit bytes, keeping a window centred on
// the first occurrence of word and marking the cut ends with "…".
func clipAround(line, word string, limit int) string {
	if len(line) <= limit {
		return line
	}
	i := strings.Index(line, word)
	if i < 0 {
		i = 0
	}
	start := i + len(word)/2 - limit/2
	if start < 0 {
		start = 0
	}
	end := start + limit
	if end > len(line) {
		end = len(line)
		start = max(0, end-limit)
	}
	for start > 0 && !utf8.RuneStart(line[start]) {
		start--
	}
	for end < len(line) && !utf8.RuneStart(line[end]) {
		end++
	}
	out := line[start:end]
	if start > 0 {
		out = "…" + out
	}
	if end < len(line) {
		out += "…"
	}
	return out
}

// FindFiles searches for indexed files matching a wildcard or substring pattern.
func FindFiles(ctx context.Context, database *sql.DB, pattern string, limit int) ([]FileRecord, error) {
	if limit <= 0 {
		limit = 50
	}
	clean := strings.TrimSpace(filepath.ToSlash(pattern))
	if clean == "" {
		clean = "*"
	}

	var sqlPattern string
	if strings.Contains(clean, "*") || strings.Contains(clean, "?") {
		escaped := escapeLike(clean)
		sqlPattern = strings.ReplaceAll(escaped, "*", "%")
		sqlPattern = strings.ReplaceAll(sqlPattern, "?", "_")
	} else {
		sqlPattern = "%" + escapeLike(clean) + "%"
	}

	rows, err := database.QueryContext(ctx, `
		SELECT path, language, size_bytes, content_hash, last_modified, last_indexed
		FROM files
		WHERE path LIKE ? ESCAPE '\'
		ORDER BY path ASC
		LIMIT ?;
	`, sqlPattern, limit)
	if err != nil {
		return nil, fmt.Errorf("failed to find files: %w", err)
	}
	defer rows.Close()

	var files []FileRecord
	for rows.Next() {
		var f FileRecord
		if err := rows.Scan(&f.Path, &f.Language, &f.SizeBytes, &f.ContentHash, &f.LastModified, &f.LastIndexed); err != nil {
			return nil, err
		}
		files = append(files, f)
	}
	return files, rows.Err()
}
