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
	"sync"
	"time"

	_ "modernc.org/sqlite" // database/sql のドライバー

	"github.com/tokuhirom/blog4/internal/entryfile"
	"github.com/tokuhirom/blog4/internal/entrylink"
	"github.com/tokuhirom/blog4/internal/entryrepo"
)

// SyncInterval はリポジトリの変更を確かめる間隔
const SyncInterval = time.Minute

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
	if err := addMissingColumns(ctx, db); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := rebuildSearch(ctx, db); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

// addMissingColumns は、前の版が作ったファイルに、後から schema.sql に加えた列を足す。
// CREATE TABLE IF NOT EXISTS は、すでにある表を変えないため。
func addMissingColumns(ctx context.Context, db *sql.DB) error {
	for _, table := range []string{"entry", "draft"} {
		var exists bool
		err := db.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM pragma_table_info(?) WHERE name = 'ai_written')", table).Scan(&exists)
		if err != nil {
			return fmt.Errorf("failed to list columns of %s: %w", table, err)
		}
		if exists {
			continue
		}
		if _, err := db.ExecContext(ctx, "ALTER TABLE "+table+" ADD COLUMN ai_written BOOLEAN NOT NULL DEFAULT FALSE"); err != nil {
			return fmt.Errorf("failed to add ai_written to %s: %w", table, err)
		}
	}
	return nil
}

// AddAmazonProducts は、まだない商品情報を加える。すでにあるものは、API から取り直した新しい情報かもしれないので変えない。
func AddAmazonProducts(ctx context.Context, db *sql.DB, products []entryrepo.AmazonProduct) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	for _, p := range products {
		if _, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO amazon_cache (asin, title, image_medium_url, link) VALUES (?, ?, ?, ?)",
			p.ASIN, p.Title, p.ImageURL, p.Link); err != nil {
			return fmt.Errorf("failed to insert Amazon product %s: %w", p.ASIN, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit transaction: %w", err)
	}
	return nil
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

	// mu は Sync と Write を同時に動かさないためのロック。Sync が一覧を取った後に Write が
	// 進むと、古い一覧で新しい内容を上書きしてしまう。
	mu sync.Mutex

	// TrackPublications を true にすると、公開された記事を entry_publication に記録する。
	// 記録した側が、画像の生成と更新通知を済ませてから消す。
	TrackPublications bool
}

// NewSyncer creates a new Syncer. 日時は location の時刻として保存する。
func NewSyncer(db *sql.DB, source Source, location *time.Location) *Syncer {
	return &Syncer{db: db, source: source, location: location}
}

// Load は起動時の取り込みをする。前回の写しがあれば、失敗しても古い内容のまま続ける。
func (s *Syncer) Load(ctx context.Context) error {
	if err := s.Sync(ctx); err != nil {
		commit, commitErr := s.commit(ctx)
		if commitErr != nil || commit == "" {
			return errors.Join(fmt.Errorf("failed to load entries: %w", err), commitErr)
		}
		slog.Error("failed to sync entries, showing the previous copy", slog.String("commit", commit), slog.Any("error", err))
	}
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
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sync(ctx)
}

func (s *Syncer) sync(ctx context.Context) error {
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

// Writer は、写しがほかの更新で変わらない間だけ使える操作
type Writer struct{ s *Syncer }

// Exclusive は、取り込みを止めた状態で f を呼ぶ
func (s *Syncer) Exclusive(f func(Writer) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return f(Writer{s})
}

// Commit は写しが表しているコミットを返す
func (w Writer) Commit(ctx context.Context) (string, error) { return w.s.commit(ctx) }

// Sync はリポジトリの変更を取り込む
func (w Writer) Sync(ctx context.Context) error { return w.s.sync(ctx) }

// Apply は、リポジトリに書き込んだ 1 ファイルを次の取り込みを待たずに写しへ反映する。
// content が nil なら削除。record は同じトランザクションの中で呼ぶ。
func (w Writer) Apply(ctx context.Context, name string, content []byte, commit entryrepo.Commit, record func(*sql.Tx) error) error {
	s := w.s
	synced, err := s.commit(ctx)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if content == nil {
		err = deleteFile(ctx, tx, name)
	} else {
		_, err = s.loadFiles(ctx, tx, map[string]string{name: commit.BlobSHA}, entryfile.Files{name: content}, s.TrackPublications)
	}
	if err != nil {
		return err
	}
	// 間にほかのコミットがなければ、写しはもう最新になっている
	if synced == commit.Parent {
		if err := recordCommit(ctx, tx, commit.SHA); err != nil {
			return err
		}
	}
	if err := record(tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit transaction: %w", err)
	}
	return nil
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
	synced, err := s.commit(ctx)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	for _, name := range deleted {
		if err := deleteFile(ctx, tx, name); err != nil {
			return err
		}
	}
	// 最初の取り込みでは、公開済みの記事もすべて新しく見える
	problems, err := s.loadFiles(ctx, tx, blobs, files, s.TrackPublications && synced != "")
	if err != nil {
		return err
	}
	if err := recordCommit(ctx, tx, head); err != nil {
		return err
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

// loadFiles は files を保存し、取り込めなかったファイルとその理由を返す
func (s *Syncer) loadFiles(ctx context.Context, tx *sql.Tx, blobs map[string]string, files entryfile.Files, trackPublications bool) (map[string]string, error) {
	problems := make(map[string]string)
	entries := make(map[string]entryfile.Entry)
	wasPublic := make(map[string]bool)
	for name, content := range files {
		entry, err := entryfile.Unmarshal(content)
		if err != nil {
			problems[name] = err.Error()
			continue
		}
		entries[name] = entry
		if !trackPublications {
			continue
		}
		entryPath, _ := entryfile.EntryPath(name)
		var public bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM entry WHERE path = ? AND visibility = 'public')", entryPath).Scan(&public); err != nil {
			return nil, fmt.Errorf("failed to get visibility of %s: %w", name, err)
		}
		wasPublic[name] = public
	}
	// 取り込めない記事を除くと、その記事の前の版とぶつかる記事が新たに出ることがあるので、
	// なくなるまでやり直す。除いた記事の前の版には触らないので、そのまま残る。
	for {
		conflicts, err := s.replaceEntries(ctx, tx, entries)
		if err != nil {
			return nil, err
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
			return nil, fmt.Errorf("failed to record %s: %w", name, err)
		}
	}
	if !trackPublications {
		return problems, nil
	}
	for name, entry := range entries {
		if entry.Visibility != entryfile.VisibilityPublic || wasPublic[name] {
			continue
		}
		entryPath, _ := entryfile.EntryPath(name)
		if _, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO entry_publication (path) VALUES (?)", entryPath); err != nil {
			return nil, fmt.Errorf("failed to record publication of %s: %w", name, err)
		}
	}
	return problems, nil
}

func recordCommit(ctx context.Context, tx *sql.Tx, commit string) error {
	if _, err := tx.ExecContext(ctx, "INSERT OR REPLACE INTO sync_state (id, commit_sha) VALUES (1, ?)", commit); err != nil {
		return fmt.Errorf("failed to record commit: %w", err)
	}
	return nil
}

func deleteFile(ctx context.Context, tx *sql.Tx, name string) error {
	if err := deleteEntry(ctx, tx, name); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM entry_file WHERE file_path = ?", name); err != nil {
		return fmt.Errorf("failed to delete %s: %w", name, err)
	}
	return nil
}

func deleteEntry(ctx context.Context, tx *sql.Tx, name string) error {
	entryPath, _ := entryfile.EntryPath(name)
	if _, err := tx.ExecContext(ctx, "DELETE FROM entry WHERE path = ?", entryPath); err != nil {
		return fmt.Errorf("failed to delete %s: %w", name, err)
	}
	return unindexDoc(ctx, tx, false, entryPath)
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
		(path, title, body, visibility, format, published_at, last_edited_at, created_at, updated_at, ai_written)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		entryPath, entry.Title, entry.Body, entry.Visibility, entry.Format,
		s.localTime(entry.PublishedAt), s.localTime(entry.LastEditedAt), s.localTime(entry.CreatedAt), s.localTime(entry.LastEditedAt),
		entry.AIWritten)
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
	if err := indexDoc(ctx, tx, false, entryPath, entry.Title, entry.Body); err != nil {
		return false, err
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
