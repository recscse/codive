package db

import (
	"context"
	"database/sql"
	"fmt"
)

// IndexReplaceWriter streams a complete replacement index into one SQLite
// transaction. Readers continue to see the previous committed index until
// Commit; Rollback preserves it if parsing, writing, or cancellation fails.
// WriteFile calls must be serialized by the caller.
type IndexReplaceWriter struct {
	tx *sql.Tx
	files *sql.Stmt
	symbols *sql.Stmt
	fileFTS *sql.Stmt
	symbolFTS *sql.Stmt
	closed bool
}

// BeginIndexReplacement clears source-derived tables inside a transaction;
// no partial replacement is visible to other database connections.
func BeginIndexReplacement(ctx context.Context, database *sql.DB) (*IndexReplaceWriter, error) {
	if err := ctx.Err(); err != nil { return nil, err }
	tx, err := database.BeginTx(ctx, nil)
	if err != nil { return nil, fmt.Errorf("failed to begin streaming index transaction: %w", err) }
	rollback := func(err error) (*IndexReplaceWriter, error) { _ = tx.Rollback(); return nil, err }
	ensureFTSPathIndexes(ctx, tx)
	for _, table := range []string{"files", "symbols", "file_fts", "symbol_fts"} {
		if _, err := tx.ExecContext(ctx, "DELETE FROM "+table+";"); err != nil {
			return rollback(fmt.Errorf("failed to clear %s for streaming rebuild: %w", table, err))
		}
	}
	w := &IndexReplaceWriter{tx: tx}
	if w.files, err = tx.PrepareContext(ctx, `INSERT INTO files (path, language, size_bytes, content_hash, last_modified, last_indexed) VALUES (?, ?, ?, ?, ?, ?) RETURNING id;`); err != nil {
		return rollback(fmt.Errorf("prepare streaming file insert: %w", err))
	}
	if w.symbols, err = tx.PrepareContext(ctx, `INSERT INTO symbols (file_path, name, kind, signature, line_number) VALUES (?, ?, ?, ?, ?) ON CONFLICT(file_path, name, kind, line_number) DO UPDATE SET signature = excluded.signature;`); err != nil {
		w.closeStatements(); return rollback(fmt.Errorf("prepare streaming symbol insert: %w", err))
	}
	if w.fileFTS, err = tx.PrepareContext(ctx, "INSERT INTO file_fts (rowid, content) VALUES (?, ?);"); err != nil {
		w.closeStatements(); return rollback(fmt.Errorf("prepare streaming full-text insert: %w", err))
	}
	if w.symbolFTS, err = tx.PrepareContext(ctx, `INSERT INTO symbol_fts (file_path, name, kind, line_number, name_terms, doc_terms, body_terms) VALUES (?, ?, ?, ?, ?, ?, ?);`); err != nil {
		w.closeStatements(); return rollback(fmt.Errorf("prepare streaming symbol search insert: %w", err))
	}
	return w, nil
}

// WriteFile persists a file and its derived records without retaining them.
func (w *IndexReplaceWriter) WriteFile(ctx context.Context, file FileRecord, content string, symbols []SymbolRecord, terms []SymbolTerms) error {
	if w == nil || w.closed { return fmt.Errorf("streaming index writer is closed") }
	if err := ctx.Err(); err != nil { return err }
	var fileID int64
	if err := w.files.QueryRowContext(ctx, file.Path, file.Language, file.SizeBytes, file.ContentHash, file.LastModified.UTC(), file.LastIndexed.UTC()).Scan(&fileID); err != nil {
		return fmt.Errorf("insert file record: %w", err)
	}
	for _, symbol := range symbols {
		if err := ctx.Err(); err != nil { return err }
		if _, err := w.symbols.ExecContext(ctx, symbol.FilePath, symbol.Name, symbol.Kind, symbol.Signature, symbol.LineNumber); err != nil {
			return fmt.Errorf("insert symbol %s: %w", symbol.Name, err)
		}
	}
	if _, err := w.fileFTS.ExecContext(ctx, fileID, content); err != nil { return fmt.Errorf("insert full-text content: %w", err) }
	for _, term := range terms {
		if err := ctx.Err(); err != nil { return err }
		if _, err := w.symbolFTS.ExecContext(ctx, term.FilePath, term.Name, term.Kind, term.LineNumber, term.NameTerms, term.DocTerms, term.BodyTerms); err != nil {
			return fmt.Errorf("insert symbol search terms for %s: %w", term.Name, err)
		}
	}
	return nil
}

// Commit stores extractor metadata and publishes all replacement rows atomically.
func (w *IndexReplaceWriter) Commit(ctx context.Context, metaKey, metaValue string) error {
	if w == nil || w.closed { return fmt.Errorf("streaming index writer is closed") }
	if err := ctx.Err(); err != nil { return err }
	if _, err := w.tx.ExecContext(ctx, `INSERT INTO meta (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value;`, metaKey, metaValue); err != nil {
		return fmt.Errorf("write index metadata: %w", err)
	}
	if err := w.closeStatements(); err != nil { return fmt.Errorf("close streaming index statements: %w", err) }
	if err := ctx.Err(); err != nil { return err }
	if err := w.tx.Commit(); err != nil { w.closed = true; return fmt.Errorf("commit streaming index replacement: %w", err) }
	w.closed = true
	return nil
}

// Rollback discards the in-progress replacement and leaves the prior index intact.
func (w *IndexReplaceWriter) Rollback() error {
	if w == nil || w.closed { return nil }
	w.closed = true
	_ = w.closeStatements()
	if err := w.tx.Rollback(); err != nil && err != sql.ErrTxDone { return err }
	return nil
}

func (w *IndexReplaceWriter) closeStatements() error {
	var firstErr error
	closeOne := func(stmt **sql.Stmt) {
		if *stmt == nil {
			return
		}
		if err := (*stmt).Close(); err != nil && firstErr == nil {
			firstErr = err
		}
		*stmt = nil
	}
	closeOne(&w.files)
	closeOne(&w.symbols)
	closeOne(&w.fileFTS)
	closeOne(&w.symbolFTS)
	return firstErr
}
