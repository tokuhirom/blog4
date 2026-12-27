// Package entrylink は本文の [[リンク]] から entry_link テーブルを作る。
// entry_link は公開ページの関連記事の元データになる。
package entrylink

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/tokuhirom/blog4/db/admin/admindb"
)

// maxTitleLength は entry.title / entry_link.dst_title のカラム長
const maxTitleLength = 300

var wikiLinkPattern = regexp.MustCompile(`\[\[(.+?)]]`)

// Extract は本文中の [[リンク]] のリンク先タイトルを出現順に返す。
// 大文字小文字だけが違うものは重複とみなし、自分自身へのリンクは除く。
func Extract(title, body string) []string {
	seen := map[string]struct{}{strings.ToLower(title): {}}
	var links []string
	for _, match := range wikiLinkPattern.FindAllStringSubmatch(body, -1) {
		link := strings.TrimSpace(match[1])
		if link == "" || utf8.RuneCountInString(link) > maxTitleLength {
			continue // この長さのタイトルを持つ記事は存在しえない
		}
		key := strings.ToLower(link)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		links = append(links, link)
	}
	return links
}

// Updater は entry_link を本文の内容に合わせる
type Updater struct {
	db      *sql.DB
	queries *admindb.Queries
}

// NewUpdater creates a new Updater
func NewUpdater(db *sql.DB) *Updater {
	return &Updater{db: db, queries: admindb.New(db)}
}

// Update は 1 エントリ分の entry_link を、保存されている本文から作り直す
func (u *Updater) Update(ctx context.Context, path string) error {
	tx, err := u.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer func() {
		if err := tx.Rollback(); err != nil && !errors.Is(err, sql.ErrTxDone) {
			slog.Error("failed to rollback transaction", slog.Any("error", err))
		}
	}()
	qtx := u.queries.WithTx(tx)

	entry, err := qtx.GetEntryForLinkUpdate(ctx, path)
	if errors.Is(err, sql.ErrNoRows) {
		return nil // 削除済み。entry_link は外部キーで一緒に消えている
	}
	if err != nil {
		return fmt.Errorf("failed to get entry %s: %w", path, err)
	}

	if _, err := qtx.DeleteEntryLinkByPath(ctx, path); err != nil {
		return fmt.Errorf("failed to delete links of %s: %w", path, err)
	}
	for _, link := range Extract(entry.Title, entry.Body) {
		if _, err := qtx.InsertEntryLink(ctx, admindb.InsertEntryLinkParams{SrcPath: path, DstTitle: link}); err != nil {
			return fmt.Errorf("failed to insert link from %s to %q: %w", path, link, err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit transaction: %w", err)
	}
	return nil
}

// UpdateAll は本文と entry_link が食い違っているエントリだけを更新し、その件数を返す。
// 途中で失敗したエントリがあっても残りは処理する。
func (u *Updater) UpdateAll(ctx context.Context) (int, error) {
	entries, err := u.queries.ListEntryBodies(ctx)
	if err != nil {
		return 0, fmt.Errorf("failed to list entries: %w", err)
	}
	rows, err := u.queries.ListAllEntryLinks(ctx)
	if err != nil {
		return 0, fmt.Errorf("failed to list entry links: %w", err)
	}
	stored := make(map[string][]string)
	for _, row := range rows {
		stored[row.SrcPath] = append(stored[row.SrcPath], row.DstTitle)
	}

	updated := 0
	var errs []error
	for _, entry := range entries {
		if sameLinks(Extract(entry.Title, entry.Body), stored[entry.Path]) {
			continue
		}
		if err := u.Update(ctx, entry.Path); err != nil {
			errs = append(errs, err)
			continue
		}
		updated++
	}
	return updated, errors.Join(errs...)
}

// sameLinks は順序と大文字小文字を無視してリンクの集合を比べる。
// どちらの引数にも重複がないことを前提にする。
func sameLinks(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	set := make(map[string]struct{}, len(a))
	for _, link := range a {
		set[strings.ToLower(link)] = struct{}{}
	}
	for _, link := range b {
		if _, ok := set[strings.ToLower(link)]; !ok {
			return false
		}
	}
	return true
}
