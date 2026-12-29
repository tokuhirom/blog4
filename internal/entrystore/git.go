package entrystore

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/tokuhirom/blog4/db/admin/admindb"
	"github.com/tokuhirom/blog4/internal/entryfile"
	"github.com/tokuhirom/blog4/internal/entryindex"
	"github.com/tokuhirom/blog4/internal/entryrepo"
)

const (
	// 編集が idleDelay 止まるか、書き続けて maxDelay たつとコミットする
	idleDelay  = time.Minute
	maxDelay   = 5 * time.Minute
	retryDelay = time.Minute

	pollInterval  = 5 * time.Second
	commitTimeout = 25 * time.Second

	// tokenWarningPeriod より期限が近いトークンは、管理画面で警告する
	tokenWarningPeriod = 14 * 24 * time.Hour

	// 記事の Token は、編集していない版なら blob の ID、編集した版なら乱数
	fileTokenPrefix  = "file:"
	draftTokenPrefix = "draft:"

	// unreadableSHA は、読めないファイルの前の版を編集したことを表す。どの blob の ID とも
	// 一致しないので、コミットするときに必ず競合になり、壊れたファイルを黙って上書きしない。
	unreadableSHA = "unreadable"
)

// draft.problem の値
const (
	problemNone     = ""
	problemRetry    = "retry"
	problemRejected = "rejected"
	problemConflict = "conflict"
)

// Repository は記事リポジトリへの書き込み。entryrepo.Client が実装する。
type Repository interface {
	WriteFile(ctx context.Context, name string, content []byte, baseSHA, message string) (entryrepo.Commit, error)
	DeleteFile(ctx context.Context, name, baseSHA, message string) (entryrepo.Commit, error)
	TokenExpiry() *time.Time
}

// Git は GitHub の記事リポジトリを正本とする Store。
// 編集はまず SQLite の下書きに保存し、Run が少し遅れてコミットする。
type Git struct {
	db       *sql.DB
	syncer   *entryindex.Syncer
	repo     Repository
	location *time.Location
	amazon   *admindb.Queries
	now      func() time.Time
	wake     chan struct{}

	syncErrMu sync.Mutex
	syncErr   error

	// OnPublish は、公開された記事の画像の生成と更新通知をする。published_at が入った後に呼ぶ。
	OnPublish func(ctx context.Context, path string)
}

var (
	_ Store  = (*Git)(nil)
	_ Syncer = (*Git)(nil)
)

// NewGit creates a new Git. db は entryindex.Open で開いたもの。
func NewGit(db *sql.DB, syncer *entryindex.Syncer, repo Repository, location *time.Location) *Git {
	syncer.TrackPublications = true
	return &Git{
		db:       db,
		syncer:   syncer,
		repo:     repo,
		location: location,
		amazon:   admindb.New(db),
		now:      time.Now,
		wake:     make(chan struct{}, 1),
	}
}

type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

type scanner interface{ Scan(dest ...any) error }

// draft は draft テーブルの 1 行
type draft struct {
	entryfile.Entry
	path           string
	deleted        bool
	baseSHA        string
	sentSHA        string
	token          string
	version        int64
	pending        bool
	pendingSince   time.Time
	commitAt       *time.Time
	problem        string
	problemMessage string
}

// state は 1 記事について分かっていることのすべて
type state struct {
	path string
	// committed は取り込み済みの内容。なければ nil。
	committed *entryfile.Entry
	// fileSHA はリポジトリにあるファイルの blob の ID。なければ空。
	fileSHA   string
	fileError string
	draft     *draft
}

func (s state) pending() bool { return s.draft != nil && s.draft.pending }

// baseSHA は committed の版を表す ID
func (s state) baseSHA() string {
	if s.fileError != "" {
		return unreadableSHA
	}
	return s.fileSHA
}

// current は編集画面に出す内容と Token を返す。記事がなければ nil。
func (s state) current() (*entryfile.Entry, string) {
	if s.pending() {
		if s.draft.deleted {
			return nil, ""
		}
		return &s.draft.Entry, s.draft.token
	}
	if s.committed == nil {
		return nil, ""
	}
	if s.draft != nil && s.draft.baseSHA == s.baseSHA() {
		return s.committed, s.draft.token
	}
	return s.committed, fileTokenPrefix + s.baseSHA()
}

// baseOf は、今の版ではない token が指す版を返す。下書きがあるか、分からなければ空。
func (s state) baseOf(token string) string {
	if s.pending() {
		return ""
	}
	if sha, ok := strings.CutPrefix(token, fileTokenPrefix); ok {
		return sha
	}
	if s.draft != nil && s.draft.token == token {
		return s.draft.baseSHA
	}
	return ""
}

const draftColumns = `path, title, body, visibility, format, published_at, last_edited_at, created_at, image, deleted,
	base_sha, sent_sha, token, version, pending, pending_since_ms, commit_at_ms, problem, problem_message`

func scanDraft(row scanner) (*draft, error) {
	var d draft
	var published, edited, created sql.NullTime
	var since int64
	var commitAt sql.NullInt64
	err := row.Scan(&d.path, &d.Title, &d.Body, &d.Visibility, &d.Format, &published, &edited, &created, &d.Image, &d.deleted,
		&d.baseSHA, &d.sentSHA, &d.token, &d.version, &d.pending, &since, &commitAt, &d.problem, &d.problemMessage)
	if err != nil {
		return nil, err
	}
	d.PublishedAt, d.LastEditedAt, d.CreatedAt = timePointer(published), timePointer(edited), timePointer(created)
	d.pendingSince = time.UnixMilli(since)
	if commitAt.Valid {
		t := time.UnixMilli(commitAt.Int64)
		d.commitAt = &t
	}
	return &d, nil
}

func (g *Git) saveDraft(ctx context.Context, tx *sql.Tx, d *draft) error {
	var commitAt any
	if d.commitAt != nil {
		commitAt = d.commitAt.UnixMilli()
	}
	_, err := tx.ExecContext(ctx, "INSERT OR REPLACE INTO draft ("+draftColumns+") VALUES (?"+strings.Repeat(", ?", 18)+")",
		d.path, d.Title, d.Body, d.Visibility, d.Format,
		g.localTime(d.PublishedAt), g.localTime(d.LastEditedAt), g.localTime(d.CreatedAt), d.Image, d.deleted,
		d.baseSHA, d.sentSHA, d.token, d.version, d.pending, d.pendingSince.UnixMilli(), commitAt, d.problem, d.problemMessage)
	if err != nil {
		return fmt.Errorf("failed to save draft of %s: %w", d.path, err)
	}
	return nil
}

func (g *Git) localTime(t *time.Time) any {
	if t == nil {
		return nil
	}
	return t.In(g.location).Truncate(time.Second)
}

// entryTime は記事に書く現在時刻を返す
func (g *Git) entryTime() *time.Time {
	t := g.now().In(g.location).Truncate(time.Second)
	return &t
}

func timePointer(t sql.NullTime) *time.Time {
	if !t.Valid {
		return nil
	}
	return &t.Time
}

func nullTime(t *time.Time) sql.NullTime {
	if t == nil {
		return sql.NullTime{}
	}
	return sql.NullTime{Time: *t, Valid: true}
}

const committedQuery = `SELECT entry.path, title, body, visibility, format, published_at, last_edited_at, entry.created_at,
	COALESCE(entry_image.url, '')
	FROM entry LEFT JOIN entry_image ON (entry.path = entry_image.path)`

func scanCommitted(row scanner) (string, *entryfile.Entry, error) {
	var path string
	var e entryfile.Entry
	var published, edited, created sql.NullTime
	if err := row.Scan(&path, &e.Title, &e.Body, &e.Visibility, &e.Format, &published, &edited, &created, &e.Image); err != nil {
		return "", nil, err
	}
	e.PublishedAt, e.LastEditedAt, e.CreatedAt = timePointer(published), timePointer(edited), timePointer(created)
	return path, &e, nil
}

func (g *Git) load(ctx context.Context, q querier, path string) (state, error) {
	s := state{path: path}
	d, err := scanDraft(q.QueryRowContext(ctx, "SELECT "+draftColumns+" FROM draft WHERE path = ?", path))
	switch {
	case err == nil:
		s.draft, s.path = d, d.path
	case !errors.Is(err, sql.ErrNoRows):
		return state{}, fmt.Errorf("failed to get draft of %s: %w", path, err)
	}
	committedPath, committed, err := scanCommitted(q.QueryRowContext(ctx, committedQuery+" WHERE entry.path = ?", path))
	switch {
	case err == nil:
		// パスは大文字と小文字を区別しないが、ファイル名は区別するので、保存されている綴りを使う
		s.committed, s.path = committed, committedPath
	case !errors.Is(err, sql.ErrNoRows):
		return state{}, fmt.Errorf("failed to get entry %s: %w", path, err)
	}
	name, err := entryfile.FilePath(s.path)
	if err != nil {
		return state{}, ErrNotFound
	}
	err = q.QueryRowContext(ctx, "SELECT blob_sha, error FROM entry_file WHERE file_path = ?", name).Scan(&s.fileSHA, &s.fileError)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return state{}, fmt.Errorf("failed to get file of %s: %w", path, err)
	}
	return s, nil
}

func (g *Git) inTx(ctx context.Context, f func(*sql.Tx) error) error {
	tx, err := g.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := f(tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit transaction: %w", err)
	}
	return nil
}

func (g *Git) wakeUp() {
	select {
	case g.wake <- struct{}{}:
	default: // すでに起こしてある
	}
}

func (g *Git) ListEntries(ctx context.Context) ([]admindb.AdminListAllEntriesRow, error) {
	// 2 つの問い合わせの間にコミットされると、記事が抜けたり重なったりする
	tx, err := g.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var list []admindb.AdminListAllEntriesRow
	add := func(path string, e *entryfile.Entry) {
		list = append(list, admindb.AdminListAllEntriesRow(toRow(path, e)))
	}
	err = eachRow(ctx, tx, committedQuery+" WHERE entry.path NOT IN (SELECT path FROM draft WHERE pending = 1)", func(row scanner) error {
		path, e, err := scanCommitted(row)
		if err == nil {
			add(path, e)
		}
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("failed to list entries: %w", err)
	}
	err = eachRow(ctx, tx, "SELECT "+draftColumns+" FROM draft WHERE pending = 1 AND deleted = 0", func(row scanner) error {
		d, err := scanDraft(row)
		if err == nil {
			add(d.path, &d.Entry)
		}
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("failed to list drafts: %w", err)
	}
	slices.SortFunc(list, func(a, b admindb.AdminListAllEntriesRow) int {
		if c := b.LastEditedAt.Time.Compare(a.LastEditedAt.Time); c != 0 {
			return c
		}
		return strings.Compare(b.Path, a.Path)
	})
	return list, nil
}

func eachRow(ctx context.Context, q querier, query string, f func(scanner) error, args ...any) error {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		if err := f(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

func toRow(path string, e *entryfile.Entry) admindb.AdminGetEntryByPathRow {
	return admindb.AdminGetEntryByPathRow{
		Path:         path,
		Title:        e.Title,
		Body:         e.Body,
		Visibility:   admindb.EntryVisibility(e.Visibility),
		Format:       admindb.EntryFormat(e.Format),
		PublishedAt:  nullTime(e.PublishedAt),
		LastEditedAt: nullTime(e.LastEditedAt),
		CreatedAt:    nullTime(e.CreatedAt),
		UpdatedAt:    nullTime(e.LastEditedAt),
		ImageUrl:     sql.NullString{String: e.Image, Valid: e.Image != ""},
	}
}

func (g *Git) GetEntry(ctx context.Context, path string) (Entry, error) {
	s, err := g.load(ctx, g.db, path)
	if err != nil {
		return Entry{}, err
	}
	e, token := s.current()
	if e == nil {
		return Entry{}, ErrNotFound
	}
	return Entry{Path: s.path, Title: e.Title, Body: e.Body, Visibility: e.Visibility, Token: token}, nil
}

func (g *Git) CreateEntry(ctx context.Context, path, title, body string) error {
	return g.inTx(ctx, func(tx *sql.Tx) error {
		s, err := g.load(ctx, tx, path)
		if err != nil {
			return err
		}
		if e, _ := s.current(); e != nil || s.fileSHA != "" || s.pending() {
			return fmt.Errorf("entry %s already exists", path)
		}
		now := g.entryTime()
		d := g.newDraft(s, entryfile.Entry{
			Title:        title,
			Body:         body,
			Visibility:   entryfile.VisibilityPrivate,
			Format:       entryfile.FormatMarkdown,
			CreatedAt:    now,
			LastEditedAt: now,
		})
		d.token = draftTokenPrefix + rand.Text()
		d.commitAt = g.after(d, idleDelay)
		if err := checkTitle(ctx, tx, path, title, true); err != nil {
			return err
		}
		return g.saveDraft(ctx, tx, d)
	})
}

// newDraft は e を内容とする、コミット待ちの下書きを作る。token と commitAt は呼び出し側が決める。
func (g *Git) newDraft(s state, e entryfile.Entry) *draft {
	d := &draft{Entry: e, path: s.path, baseSHA: s.baseSHA(), version: 1, pending: true, pendingSince: g.now()}
	if s.draft != nil {
		d.version = s.draft.version + 1
	}
	return d
}

// after は delay 後のコミット時刻を返す。書き続けていても maxDelay より先にはしない。
func (g *Git) after(d *draft, delay time.Duration) *time.Time {
	t := g.now().Add(delay)
	if limit := d.pendingSince.Add(maxDelay); delay > 0 && t.After(limit) {
		t = limit
	}
	return &t
}

// checkTitle は、ほかの記事が title を使っていれば RejectedError を返す
func checkTitle(ctx context.Context, q querier, path, title string, includeDrafts bool) error {
	query := "SELECT EXISTS (SELECT 1 FROM entry WHERE title = ?1 AND path <> ?2)"
	if includeDrafts {
		query += " OR EXISTS (SELECT 1 FROM draft WHERE title = ?1 AND path <> ?2 AND pending = 1 AND deleted = 0)"
	}
	var used bool
	if err := q.QueryRowContext(ctx, query, title, path).Scan(&used); err != nil {
		return fmt.Errorf("failed to check title: %w", err)
	}
	if used {
		return &RejectedError{Message: duplicateTitleMessage}
	}
	return nil
}

func (g *Git) UpdateTitle(ctx context.Context, path, title, token string) (string, error) {
	return g.edit(ctx, path, token, true, func(e *entryfile.Entry) {
		if e.Title != title {
			e.Title, e.LastEditedAt = title, g.entryTime()
		}
	}, idleDelay)
}

func (g *Git) UpdateBody(ctx context.Context, path, body, token string) (string, error) {
	return g.edit(ctx, path, token, true, func(e *entryfile.Entry) {
		if e.Body != body {
			e.Body, e.LastEditedAt = body, g.entryTime()
		}
	}, idleDelay)
}

// UpdateVisibility はコミットまで済ませてから戻る。GitHub に書き込めなくても、変更は下書きに残り、
// 後で自動的にコミットされる。画像の生成と更新通知は Run がするので、published は常に false。
func (g *Git) UpdateVisibility(ctx context.Context, path, visibility, token string) (string, bool, error) {
	if visibility != entryfile.VisibilityPublic && visibility != entryfile.VisibilityPrivate {
		return "", false, &RejectedError{Message: "公開設定の値が正しくありません。"}
	}
	newToken, err := g.edit(ctx, path, token, false, func(e *entryfile.Entry) {
		if visibility == entryfile.VisibilityPublic && e.Visibility != visibility && e.PublishedAt == nil {
			e.PublishedAt = g.entryTime()
		}
		e.Visibility = visibility
	}, 0)
	if err != nil {
		return "", false, err
	}
	if err := g.commit(ctx, path); err != nil {
		slog.Error("failed to commit visibility, will retry", slog.String("path", path), slog.Any("error", err))
	}
	return newToken, false, nil
}

// edit は利用者の編集を下書きに保存し、新しい Token を返す。
//
// 編集画面を開いた後に GitHub 側の版が進んでいても、acceptStale が true なら、開いたときの版への
// 編集として受け取る。コミットするときに競合になるので、書いた内容も GitHub 側の内容も失われない。
func (g *Git) edit(ctx context.Context, path, token string, acceptStale bool, change func(*entryfile.Entry), delay time.Duration) (string, error) {
	if !strings.HasPrefix(token, fileTokenPrefix) && !strings.HasPrefix(token, draftTokenPrefix) {
		return "", ErrInvalidToken
	}
	var newToken string
	err := g.inTx(ctx, func(tx *sql.Tx) error {
		s, err := g.load(ctx, tx, path)
		if err != nil {
			return err
		}
		current, currentToken := s.current()
		if current == nil {
			return ErrNotFound
		}
		edited := *current
		change(&edited)
		if edited.Equal(*current) {
			newToken = currentToken
			return nil
		}
		base := s.baseSHA()
		if token != currentToken {
			base = s.baseOf(token)
			if !acceptStale || base == "" {
				return ErrConflict
			}
		}
		if edited.Title != current.Title {
			if err := checkTitle(ctx, tx, s.path, edited.Title, true); err != nil {
				return err
			}
		}

		d := s.draft
		if s.pending() {
			d.Entry = edited
			d.version++
		} else {
			d = g.newDraft(s, edited)
			d.baseSHA = base
		}
		d.token = draftTokenPrefix + rand.Text()
		newToken = d.token
		if d.problem != problemConflict {
			d.problem, d.problemMessage = problemNone, ""
			d.commitAt = g.after(d, delay)
		}
		return g.saveDraft(ctx, tx, d)
	})
	return newToken, err
}

// amend は、利用者の編集ではない変更 (画像や published_at) を加える。
// 開いたままの編集画面が保存を続けられるように、Token は変えない。
func (g *Git) amend(ctx context.Context, path string, change func(*entryfile.Entry), delay time.Duration) error {
	return g.inTx(ctx, func(tx *sql.Tx) error {
		s, err := g.load(ctx, tx, path)
		if err != nil {
			return err
		}
		current, token := s.current()
		if current == nil {
			return ErrNotFound
		}
		edited := *current
		change(&edited)
		if edited.Equal(*current) {
			return nil
		}
		d := s.draft
		if s.pending() {
			d.Entry = edited
			d.version++
		} else {
			d = g.newDraft(s, edited)
			d.token = token
		}
		if d.problem == problemNone {
			d.commitAt = g.after(d, delay)
		}
		return g.saveDraft(ctx, tx, d)
	})
}

// DeleteEntry はコミットまで済ませてから戻る。GitHub に書き込めなければ、後で自動的にコミットされる。
func (g *Git) DeleteEntry(ctx context.Context, path string) error {
	err := g.inTx(ctx, func(tx *sql.Tx) error {
		s, err := g.load(ctx, tx, path)
		if err != nil {
			return err
		}
		current, _ := s.current()
		if current == nil {
			return ErrNotFound
		}
		d := s.draft
		if s.pending() {
			d.version++
		} else {
			d = g.newDraft(s, *current)
		}
		d.deleted = true
		d.token = draftTokenPrefix + rand.Text()
		d.problem, d.problemMessage = problemNone, ""
		d.commitAt = g.after(d, 0)
		return g.saveDraft(ctx, tx, d)
	})
	if err != nil {
		return err
	}
	if err := g.commit(ctx, path); err != nil {
		slog.Error("failed to commit deletion, will retry", slog.String("path", path), slog.Any("error", err))
	}
	return nil
}

func (g *Git) AdminGetEntryByPath(ctx context.Context, path string) (admindb.AdminGetEntryByPathRow, error) {
	s, err := g.load(ctx, g.db, path)
	if err != nil {
		return admindb.AdminGetEntryByPathRow{}, err
	}
	e, _ := s.current()
	if e == nil {
		return admindb.AdminGetEntryByPathRow{}, sql.ErrNoRows
	}
	return toRow(s.path, e), nil
}

func (g *Git) GetEntryImageByPath(ctx context.Context, path string) (admindb.EntryImage, error) {
	row, err := g.AdminGetEntryByPath(ctx, path)
	if err != nil {
		return admindb.EntryImage{}, err
	}
	if !row.ImageUrl.Valid {
		return admindb.EntryImage{}, sql.ErrNoRows
	}
	return admindb.EntryImage{Path: row.Path, Url: row.ImageUrl}, nil
}

func (g *Git) InsertEntryImage(ctx context.Context, arg admindb.InsertEntryImageParams) (int64, error) {
	if err := g.amend(ctx, arg.Path, func(e *entryfile.Entry) { e.Image = arg.Url.String }, 0); err != nil {
		return 0, err
	}
	g.wakeUp()
	return 1, nil
}

// DeleteEntryImageByPath は、続けて新しい画像を入れるときに 1 コミットで済むように、少し待ってコミットする
func (g *Git) DeleteEntryImageByPath(ctx context.Context, path string) (int64, error) {
	if err := g.amend(ctx, path, func(e *entryfile.Entry) { e.Image = "" }, idleDelay); err != nil {
		return 0, err
	}
	return 1, nil
}

// GetEntryImageNotProcessedEntries は、まとめて画像を決める処理のためのもので、管理画面は使わない
func (g *Git) GetEntryImageNotProcessedEntries(context.Context) ([]admindb.Entry, error) {
	return nil, errors.ErrUnsupported
}

func (g *Git) GetAmazonImageUrlByAsin(ctx context.Context, asin string) (sql.NullString, error) {
	return g.amazon.GetAmazonImageUrlByAsin(ctx, asin)
}

func (g *Git) CreateSession(ctx context.Context, arg admindb.CreateSessionParams) error {
	if _, err := g.db.ExecContext(ctx, "DELETE FROM admin_session WHERE expires_at_ms <= ?", g.now().UnixMilli()); err != nil {
		return fmt.Errorf("failed to delete expired sessions: %w", err)
	}
	_, err := g.db.ExecContext(ctx, "INSERT INTO admin_session (session_id, username, expires_at_ms) VALUES (?, ?, ?)",
		arg.SessionID, arg.Username, arg.ExpiresAt.UnixMilli())
	return err
}

func (g *Git) GetSession(ctx context.Context, sessionID string) (admindb.AdminSession, error) {
	session := admindb.AdminSession{SessionID: sessionID}
	var expiresAt int64
	err := g.db.QueryRowContext(ctx, "SELECT username, expires_at_ms FROM admin_session WHERE session_id = ? AND expires_at_ms > ?",
		sessionID, g.now().UnixMilli()).Scan(&session.Username, &expiresAt)
	if err != nil {
		return admindb.AdminSession{}, err
	}
	session.ExpiresAt = time.UnixMilli(expiresAt)
	return session, nil
}

// UpdateSessionLastAccessed does nothing: nothing reads the last access time.
func (g *Git) UpdateSessionLastAccessed(context.Context, string) error { return nil }
