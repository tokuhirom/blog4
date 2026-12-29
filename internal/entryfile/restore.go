package entryfile

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/tokuhirom/blog4/db/admin/admindb"
)

// RestoreResult は Restore が変えた記事の件数
type RestoreResult struct {
	Written int
	Deleted int
}

// Restore は MySQL の全記事を files と同じ内容にする。files にない記事は消す。
// GitHub を正本にした後で、MySQL に切り戻すために使う。
//
// 1 つのトランザクションで行い、読み戻した内容が files と違えば何も変えずに失敗する。
// 記事間リンク (entry_link) は作り直さないので、呼び出し側が作り直す。
func Restore(ctx context.Context, db *sql.DB, files Files, dryRun bool) (RestoreResult, error) {
	if len(files) == 0 {
		return RestoreResult{}, errors.New("there are no entries to restore")
	}
	want := make(map[string]Entry, len(files))
	var errs []error
	for name, content := range files {
		entry, err := Unmarshal(content)
		entryPath, ok := EntryPath(name)
		if err == nil && !ok {
			err = errors.New("not an entry file")
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", name, err))
			continue
		}
		want[entryPath] = inSeconds(entry)
	}
	if err := errors.Join(errs...); err != nil {
		return RestoreResult{}, err
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return RestoreResult{}, fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	queries := admindb.New(tx)
	stored, err := loadEntries(ctx, queries)
	if err != nil {
		return RestoreResult{}, err
	}

	var result RestoreResult
	var stale []string
	for entryPath, entry := range stored {
		if wanted, ok := want[entryPath]; !ok {
			result.Deleted++
			stale = append(stale, entryPath)
		} else if !wanted.Equal(entry) {
			stale = append(stale, entryPath)
		}
	}
	var changed []string
	for entryPath, entry := range want {
		if current, ok := stored[entryPath]; !ok || !entry.Equal(current) {
			changed = append(changed, entryPath)
		}
	}
	result.Written = len(changed)
	if dryRun {
		return result, nil
	}

	// タイトルを入れ替えた記事どうしがぶつからないように、変わる記事を全部消してから入れる
	for _, entryPath := range stale {
		for _, query := range []string{
			"DELETE FROM entry_link WHERE src_path = ?",
			"DELETE FROM entry_image WHERE path = ?",
			"DELETE FROM entry WHERE path = ?",
		} {
			if _, err := tx.ExecContext(ctx, query, entryPath); err != nil {
				return RestoreResult{}, fmt.Errorf("failed to delete %s: %w", entryPath, err)
			}
		}
	}
	for _, entryPath := range changed {
		if err := insert(ctx, tx, entryPath, want[entryPath]); err != nil {
			return RestoreResult{}, fmt.Errorf("failed to insert %s: %w", entryPath, err)
		}
	}

	restored, err := loadEntries(ctx, queries)
	if err != nil {
		return RestoreResult{}, err
	}
	if len(restored) != len(want) {
		return RestoreResult{}, fmt.Errorf("the database has %d entries after restoring %d files", len(restored), len(want))
	}
	for entryPath, entry := range want {
		if !entry.Equal(restored[entryPath]) {
			return RestoreResult{}, fmt.Errorf("%s in the database does not match its file", entryPath)
		}
	}
	if err := tx.Commit(); err != nil {
		return RestoreResult{}, fmt.Errorf("failed to commit transaction: %w", err)
	}
	return result, nil
}

func loadEntries(ctx context.Context, queries *admindb.Queries) (map[string]Entry, error) {
	rows, err := queries.AdminListAllEntries(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to list entries: %w", err)
	}
	entries := make(map[string]Entry, len(rows))
	for _, row := range rows {
		entries[row.Path] = fromRow(row)
	}
	return entries, nil
}

func insert(ctx context.Context, tx *sql.Tx, entryPath string, e Entry) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO entry (path, title, body, visibility, format, published_at, last_edited_at, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		entryPath, e.Title, e.Body, e.Visibility, e.Format, e.PublishedAt, e.LastEditedAt, e.CreatedAt)
	if err != nil || e.Image == "" {
		return err
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO entry_image (path, url) VALUES (?, ?)", entryPath, e.Image)
	return err
}

// inSeconds は、MySQL の datetime に入る精度に日時をそろえる
func inSeconds(e Entry) Entry {
	for _, t := range []**time.Time{&e.CreatedAt, &e.PublishedAt, &e.LastEditedAt} {
		if *t != nil {
			truncated := (*t).Truncate(time.Second)
			*t = &truncated
		}
	}
	return e
}
