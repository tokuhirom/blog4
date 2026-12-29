package entrystore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/go-sql-driver/mysql"

	"github.com/tokuhirom/blog4/db/admin/admindb"
	"github.com/tokuhirom/blog4/internal/entrylink"
)

// MySQL error numbers for values that can never be stored, however often the save is retried.
const (
	mysqlErrDuplicateEntry = 1062
	mysqlErrDataTooLong    = 1406
)

// Database は MySQL を正本とする Store。Token は updated_at。
type Database struct {
	*admindb.Queries
	links *entrylink.Updater
}

var _ Store = (*Database)(nil)

// NewDatabase creates a new Database
func NewDatabase(db *sql.DB) *Database {
	return &Database{Queries: admindb.New(db), links: entrylink.NewUpdater(db)}
}

// rejected は、値そのものが原因のエラーを RejectedError にする。ほかのエラーはそのまま返す。
func rejected(err error) error {
	var mysqlErr *mysql.MySQLError
	if errors.As(err, &mysqlErr) {
		switch mysqlErr.Number {
		case mysqlErrDuplicateEntry:
			return &RejectedError{Message: duplicateTitleMessage}
		case mysqlErrDataTooLong:
			return &RejectedError{Message: "長すぎるため保存できません。"}
		}
	}
	return err
}

func (d *Database) ListEntries(ctx context.Context) ([]admindb.AdminListAllEntriesRow, error) {
	return d.AdminListAllEntries(ctx)
}

func (d *Database) GetEntry(ctx context.Context, path string) (Entry, error) {
	row, err := d.AdminGetEntryByPath(ctx, path)
	if errors.Is(err, sql.ErrNoRows) {
		return Entry{}, ErrNotFound
	}
	if err != nil {
		return Entry{}, fmt.Errorf("failed to get entry %s: %w", path, err)
	}
	return Entry{
		Path:       row.Path,
		Title:      row.Title,
		Body:       row.Body,
		Visibility: string(row.Visibility),
		Token:      row.UpdatedAt.Time.Format(time.RFC3339Nano),
	}, nil
}

func (d *Database) CreateEntry(ctx context.Context, path, title, body string) error {
	if _, err := d.CreateEntryWithBody(ctx, admindb.CreateEntryWithBodyParams{Path: path, Title: title, Body: body}); err != nil {
		return err
	}
	d.updateLinks(ctx, path)
	return nil
}

func (d *Database) UpdateTitle(ctx context.Context, path, title, token string) (string, error) {
	return d.update(ctx, path, token, func(updatedAt sql.NullTime) (int64, error) {
		return d.UpdateEntryTitle(ctx, admindb.UpdateEntryTitleParams{Title: title, Path: path, UpdatedAt: updatedAt})
	}, func(e Entry) bool { return e.Title == title })
}

func (d *Database) UpdateBody(ctx context.Context, path, body, token string) (string, error) {
	return d.update(ctx, path, token, func(updatedAt sql.NullTime) (int64, error) {
		return d.UpdateEntryBody(ctx, admindb.UpdateEntryBodyParams{Body: body, Path: path, UpdatedAt: updatedAt})
	}, func(e Entry) bool { return e.Body == body })
}

func (d *Database) update(ctx context.Context, path, token string, save func(sql.NullTime) (int64, error), isSaved func(Entry) bool) (string, error) {
	updatedAt, err := time.Parse(time.RFC3339Nano, token)
	if err != nil {
		return "", ErrInvalidToken
	}
	rows, err := save(sql.NullTime{Time: updatedAt, Valid: true})
	if err != nil {
		return "", rejected(err)
	}
	d.updateLinks(ctx, path)
	return d.newToken(ctx, path, rows, isSaved)
}

// newToken は保存後の Token を返す。1 行も変わらなかったときは、保存したい値が入っていなければ競合とする。
func (d *Database) newToken(ctx context.Context, path string, rows int64, isSaved func(Entry) bool) (string, error) {
	entry, err := d.GetEntry(ctx, path)
	if err != nil {
		return "", err
	}
	if rows == 0 && !isSaved(entry) {
		return "", ErrConflict
	}
	return entry.Token, nil
}

// updateLinks は関連記事の元になる entry_link を保存済みの内容に合わせる。
// 記事自体は保存できているので、失敗しても保存エラーにはしない (次回の保存か起動時に直る)。
func (d *Database) updateLinks(ctx context.Context, path string) {
	if err := d.links.Update(ctx, path); err != nil {
		slog.Error("failed to update entry links", slog.String("path", path), slog.Any("error", err))
	}
}

func (d *Database) UpdateVisibility(ctx context.Context, path, visibility, token string) (string, bool, error) {
	updatedAt, err := time.Parse(time.RFC3339Nano, token)
	if err != nil {
		return "", false, ErrInvalidToken
	}
	before, err := d.GetEntryVisibility(ctx, path)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, ErrNotFound
	}
	if err != nil {
		return "", false, fmt.Errorf("failed to get visibility: %w", err)
	}
	rows, err := d.Queries.UpdateVisibility(ctx, admindb.UpdateVisibilityParams{
		Visibility: admindb.EntryVisibility(visibility),
		Path:       path,
		UpdatedAt:  sql.NullTime{Time: updatedAt, Valid: true},
	})
	if err != nil {
		return "", false, err
	}

	published := rows > 0 && before.Visibility == admindb.EntryVisibilityPrivate && visibility == string(admindb.EntryVisibilityPublic)
	if published && !before.PublishedAt.Valid {
		if err := d.UpdatePublishedAt(ctx, path); err != nil {
			return "", false, fmt.Errorf("failed to update published_at: %w", err)
		}
	}
	newToken, err := d.newToken(ctx, path, rows, func(e Entry) bool { return e.Visibility == visibility })
	return newToken, published, err
}

func (d *Database) DeleteEntry(ctx context.Context, path string) error {
	rows, err := d.Queries.DeleteEntry(ctx, path)
	if err != nil {
		return err
	}
	if rows == 0 {
		return ErrNotFound
	}
	return nil
}
