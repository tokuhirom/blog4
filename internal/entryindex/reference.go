package entryindex

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/tokuhirom/blog4/internal/entrylink"
)

// rebuildReferences は記事どうしのリンクを取り出し直す。同期では変わった記事しか読まないので、
// 取り出し方を変えたときもすべての記事に反映されるように、起動のたびに行う。
func rebuildReferences(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	// entry_link は、リンク先をタイトルで持っていた前の版の表
	if _, err := tx.ExecContext(ctx, "DROP TABLE IF EXISTS entry_link; DELETE FROM entry_reference"); err != nil {
		return fmt.Errorf("failed to clear references: %w", err)
	}
	bodies, err := entryBodies(ctx, tx)
	if err != nil {
		return err
	}
	for path, body := range bodies {
		if err := insertReferences(ctx, tx, path, body); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit transaction: %w", err)
	}
	return nil
}

func entryBodies(ctx context.Context, tx *sql.Tx) (map[string]string, error) {
	rows, err := tx.QueryContext(ctx, "SELECT path, body FROM entry")
	if err != nil {
		return nil, fmt.Errorf("failed to list entries: %w", err)
	}
	defer func() { _ = rows.Close() }()
	bodies := make(map[string]string)
	for rows.Next() {
		var path, body string
		if err := rows.Scan(&path, &body); err != nil {
			return nil, fmt.Errorf("failed to list entries: %w", err)
		}
		bodies[path] = body
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to list entries: %w", err)
	}
	return bodies, nil
}

func insertReferences(ctx context.Context, tx *sql.Tx, path, body string) error {
	for _, dst := range entrylink.Extract(path, body) {
		if _, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO entry_reference (src_path, dst_path) VALUES (?, ?)", path, dst); err != nil {
			return fmt.Errorf("failed to insert link of %s: %w", path, err)
		}
	}
	return nil
}
