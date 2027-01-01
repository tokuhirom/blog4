package entrystore

import (
	"context"
	"fmt"

	"github.com/tokuhirom/blog4/internal/entryindex"
)

// ListedEntry は一覧に出す記事
type ListedEntry struct {
	Path, Title, Body, Visibility, Image string
}

// listedAt は一覧の並び順に使う日時。リポジトリに直接書いた記事には last_edited_at がないことがあり、
// そのままだと NULL が最後に並ぶので、公開日時、作成日時の順で代わりに使う。%[1]s は表の名前。
const listedAt = "COALESCE(%[1]s.last_edited_at, %[1]s.published_at, %[1]s.created_at) AS listed_at"

// ListEntries は query に一致する記事を offset 件目から limit 件まで返す。コミット待ちの下書きがあれば、
// 記事の代わりに下書きを使う。
//
// タイトルに語を含むものを先に、同点なら listedAt の新しい順に並べる。query が空なら全件を新しい順に返す。
func (g *Git) ListEntries(ctx context.Context, query string, limit, offset int) ([]ListedEntry, error) {
	var with, score, fromHits, isEntry, isDraft string
	hits, args := entryindex.SearchHits(query)
	if hits == "" {
		score = "0 AS score"
		fromHits, isEntry, isDraft = "%s", "", ""
	} else {
		with = "WITH hit AS MATERIALIZED (" + hits + ")"
		score = "hit.score"
		// CROSS JOIN は、SQLite に索引の側から順に調べさせる
		fromHits = "hit CROSS JOIN %[1]s ON (%[1]s.path = hit.path)"
		isEntry, isDraft = " AND hit.is_draft = 0", " AND hit.is_draft = 1"
	}
	entries := []ListedEntry{}
	err := eachRow(ctx, g.db, with+`
		SELECT path, title, body, visibility, image FROM (
			SELECT entry.path, title, body, visibility, COALESCE(entry_image.url, '') AS image, `+fmt.Sprintf(listedAt, "entry")+`, `+score+`
			FROM `+fmt.Sprintf(fromHits, "entry")+` LEFT JOIN entry_image ON (entry.path = entry_image.path)
			WHERE entry.path NOT IN (SELECT path FROM draft WHERE pending = 1)`+isEntry+`
			UNION ALL
			SELECT draft.path, title, body, visibility, image, `+fmt.Sprintf(listedAt, "draft")+`, `+score+`
			FROM `+fmt.Sprintf(fromHits, "draft")+`
			WHERE pending = 1 AND deleted = 0`+isDraft+`
		) ORDER BY score DESC, listed_at DESC, path COLLATE BINARY DESC LIMIT ? OFFSET ?`,
		func(row scanner) error {
			var e ListedEntry
			err := row.Scan(&e.Path, &e.Title, &e.Body, &e.Visibility, &e.Image)
			entries = append(entries, e)
			return err
		}, append(args, limit, offset)...)
	if err != nil {
		return nil, fmt.Errorf("failed to list entries: %w", err)
	}
	return entries, nil
}
