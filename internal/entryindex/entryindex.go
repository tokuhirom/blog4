// Package entryindex は記事リポジトリの写しを SQLite に持つ。公開ページはここから表示する。
package entryindex

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/url"
	"slices"
	"time"

	_ "modernc.org/sqlite" // database/sql のドライバー

	"github.com/tokuhirom/blog4/internal/entryfile"
	"github.com/tokuhirom/blog4/internal/entrylink"
)

const syncInterval = time.Minute

//go:embed schema.sql
var schema string

// Open は SQLite のファイルを開く。なければ作る。
func Open(ctx context.Context, path string) (*sql.DB, error) {
	params := url.Values{
		"_pragma":      {"busy_timeout(5000)", "journal_mode(WAL)", "foreign_keys(1)"},
		"_txlock":      {"immediate"},
		"_time_format": {"sqlite"},
	}
	db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Opaque: url.PathEscape(path), RawQuery: params.Encode()}).String())
	if err != nil {
		return nil, fmt.Errorf("failed to open %s: %w", path, err)
	}
	if _, err := db.ExecContext(ctx, schema); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("failed to prepare %s: %w", path, err)
	}
	return db, nil
}

// Source は記事リポジトリ。entryrepo.Client が実装する。
type Source interface {
	HeadCommit(ctx context.Context) (string, error)
	ListEntries(ctx context.Context, commit string) (map[string]string, error)
	ReadEntries(ctx context.Context, commit string, blobs map[string]string) (entryfile.Files, error)
}

// Syncer は SQLite を記事リポジトリの内容に合わせる
type Syncer struct {
	db       *sql.DB
	source   Source
	location *time.Location
}

// NewSyncer creates a new Syncer. 日時は location の時刻として保存する。
func NewSyncer(db *sql.DB, source Source, location *time.Location) *Syncer {
	return &Syncer{db: db, source: source, location: location}
}

// Start は最初の取り込みを終えてから戻り、その後は ctx が終わるまで定期的に取り込む。
// 前回の写しがあれば、最初の取り込みに失敗しても古い内容のまま続ける。
func (s *Syncer) Start(ctx context.Context) error {
	if err := s.Sync(ctx); err != nil {
		commit, commitErr := s.commit(ctx)
		if commitErr != nil || commit == "" {
			return errors.Join(fmt.Errorf("failed to load entries: %w", err), commitErr)
		}
		slog.Error("failed to sync entries, showing the previous copy", slog.String("commit", commit), slog.Any("error", err))
	}
	go func() {
		ticker := time.NewTicker(syncInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := s.Sync(ctx); err != nil {
					slog.Error("failed to sync entries", slog.Any("error", err))
				}
			}
		}
	}()
	return nil
}

func (s *Syncer) commit(ctx context.Context) (string, error) {
	var commit string
	err := s.db.QueryRowContext(ctx, "SELECT commit_sha FROM sync_state").Scan(&commit)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("failed to get synced commit: %w", err)
	}
	return commit, nil
}

// Sync はリポジトリで変わったファイルだけを取り込む。
//
// 読めないファイルやタイトルが重複したファイルがあっても、残りは取り込む。
// そのファイルに前の版があれば、前の版を残す。
func (s *Syncer) Sync(ctx context.Context) error {
	head, err := s.source.HeadCommit(ctx)
	if err != nil {
		return err
	}
	if synced, err := s.commit(ctx); err != nil || synced == head {
		return err
	}
	blobs, err := s.source.ListEntries(ctx, head)
	if err != nil {
		return err
	}
	known, err := s.syncedFiles(ctx)
	if err != nil {
		return err
	}

	changed := make(map[string]string)
	for name, sha := range blobs {
		if known[name] != sha {
			changed[name] = sha
		}
	}
	var deleted []string
	for name := range known {
		if _, ok := blobs[name]; !ok {
			deleted = append(deleted, name)
		}
	}
	files, err := s.source.ReadEntries(ctx, head, changed)
	if err != nil {
		return err
	}
	return s.apply(ctx, head, changed, files, deleted)
}

// syncedFiles は記録済みのファイルと blob の ID を返す。取り込めなかったファイルの ID は空にする。
func (s *Syncer) syncedFiles(ctx context.Context) (map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT file_path, CASE WHEN error = '' THEN blob_sha ELSE '' END FROM entry_file")
	if err != nil {
		return nil, fmt.Errorf("failed to list synced files: %w", err)
	}
	defer func() { _ = rows.Close() }()
	files := make(map[string]string)
	for rows.Next() {
		var name, sha string
		if err := rows.Scan(&name, &sha); err != nil {
			return nil, fmt.Errorf("failed to list synced files: %w", err)
		}
		files[name] = sha
	}
	return files, rows.Err()
}

func (s *Syncer) apply(ctx context.Context, head string, blobs map[string]string, files entryfile.Files, deleted []string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	for _, name := range deleted {
		if err := deleteEntry(ctx, tx, name); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM entry_file WHERE file_path = ?", name); err != nil {
			return fmt.Errorf("failed to delete %s: %w", name, err)
		}
	}

	problems := make(map[string]string)
	entries := make(map[string]entryfile.Entry)
	for name, content := range files {
		entry, err := entryfile.Unmarshal(content)
		if err != nil {
			problems[name] = err.Error()
			continue
		}
		entries[name] = entry
	}
	// 取り込めない記事を除くと、その記事の前の版とぶつかる記事が新たに出ることがあるので、
	// なくなるまでやり直す。除いた記事の前の版には触らないので、そのまま残る。
	for {
		conflicts, err := s.replaceEntries(ctx, tx, entries)
		if err != nil {
			return err
		}
		if len(conflicts) == 0 {
			break
		}
		for _, name := range conflicts {
			problems[name] = fmt.Sprintf("title %q is already used by another entry", entries[name].Title)
			delete(entries, name)
		}
	}
	for name := range files {
		if _, err := tx.ExecContext(ctx, "INSERT OR REPLACE INTO entry_file (file_path, blob_sha, error) VALUES (?, ?, ?)",
			name, blobs[name], problems[name]); err != nil {
			return fmt.Errorf("failed to record %s: %w", name, err)
		}
	}

	if _, err := tx.ExecContext(ctx, "INSERT OR REPLACE INTO sync_state (id, commit_sha) VALUES (1, ?)", head); err != nil {
		return fmt.Errorf("failed to record commit: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit transaction: %w", err)
	}
	for name, problem := range problems {
		slog.Warn("entry file was not loaded", slog.String("file", name), slog.String("reason", problem))
	}
	slog.Info("synced entries", slog.String("commit", head), slog.Int("changed", len(files)),
		slog.Int("deleted", len(deleted)), slog.Int("problems", len(problems)))
	return nil
}

func deleteEntry(ctx context.Context, tx *sql.Tx, name string) error {
	entryPath, _ := entryfile.EntryPath(name)
	if _, err := tx.ExecContext(ctx, "DELETE FROM entry WHERE path = ?", entryPath); err != nil {
		return fmt.Errorf("failed to delete %s: %w", name, err)
	}
	return nil
}

// replaceEntries は entries を保存する。ほかの記事とぶつかる記事があれば、何も変えずにそのファイル名を返す。
func (s *Syncer) replaceEntries(ctx context.Context, tx *sql.Tx, entries map[string]entryfile.Entry) ([]string, error) {
	if _, err := tx.ExecContext(ctx, "SAVEPOINT replace_entries"); err != nil {
		return nil, fmt.Errorf("failed to create savepoint: %w", err)
	}
	// タイトルを入れ替えた記事どうしがぶつからないように、全部消してから入れる
	names := slices.Sorted(maps.Keys(entries))
	for _, name := range names {
		if err := deleteEntry(ctx, tx, name); err != nil {
			return nil, err
		}
	}
	var conflicts []string
	for _, name := range names {
		inserted, err := s.insertEntry(ctx, tx, name, entries[name])
		if err != nil {
			return nil, err
		}
		if !inserted {
			conflicts = append(conflicts, name)
		}
	}
	if len(conflicts) > 0 {
		if _, err := tx.ExecContext(ctx, "ROLLBACK TO replace_entries"); err != nil {
			return nil, fmt.Errorf("failed to roll back to savepoint: %w", err)
		}
	}
	return conflicts, nil
}

// insertEntry は記事と、本文から作るリンクを保存する。パスかタイトルが使われていれば false を返す。
func (s *Syncer) insertEntry(ctx context.Context, tx *sql.Tx, name string, entry entryfile.Entry) (bool, error) {
	entryPath, _ := entryfile.EntryPath(name)
	result, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO entry
		(path, title, body, visibility, format, published_at, last_edited_at, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		entryPath, entry.Title, entry.Body, entry.Visibility, entry.Format,
		s.localTime(entry.PublishedAt), s.localTime(entry.LastEditedAt), s.localTime(entry.CreatedAt), s.localTime(entry.LastEditedAt))
	if err != nil {
		return false, fmt.Errorf("failed to insert %s: %w", name, err)
	}
	if count, err := result.RowsAffected(); err != nil || count == 0 {
		return false, err
	}
	if entry.Image != "" {
		if _, err := tx.ExecContext(ctx, "INSERT INTO entry_image (path, url) VALUES (?, ?)", entryPath, entry.Image); err != nil {
			return false, fmt.Errorf("failed to insert image of %s: %w", name, err)
		}
	}
	for _, title := range entrylink.Extract(entry.Title, entry.Body) {
		if _, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO entry_link (src_path, dst_title) VALUES (?, ?)", entryPath, title); err != nil {
			return false, fmt.Errorf("failed to insert link of %s: %w", name, err)
		}
	}
	return true, nil
}

// localTime はタイムゾーンをそろえる。SQLite は日時を文字列として並べるので、混ざると順番が狂う。
func (s *Syncer) localTime(t *time.Time) any {
	if t == nil {
		return nil
	}
	return t.In(s.location).Truncate(time.Second)
}
