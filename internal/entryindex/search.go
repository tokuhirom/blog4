package entryindex

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/tokuhirom/blog4/internal/dataimage"
)

// 全文検索の索引。FTS5 の標準のトークナイザーは日本語を単語に分けられず、trigram は 2 文字以下の語を
// 探せないので、隣り合う 2 文字ずつに区切ったもの (bigram) を入れる。経緯は adr/002 にある。
//
// search_index の rowid は search_doc の id。記事と、編集中の下書きを別々に入れ、どちらを見せるかは
// 検索する側が選ぶ。sqlc が読めない構文なので schema.sql には書かない。
const searchSchema = `
DROP TABLE IF EXISTS search_index;
DROP TABLE IF EXISTS search_doc;
CREATE TABLE search_doc
(
    id       INTEGER PRIMARY KEY,
    is_draft INTEGER             NOT NULL,
    path     TEXT COLLATE NOCASE NOT NULL,
    UNIQUE (is_draft, path)
);
CREATE VIRTUAL TABLE search_index USING fts5(title, body, tokenize = 'ascii', content = '', contentless_delete = 1);`

// rebuildSearch は索引を作り直す。索引を更新しない古い版を動かした後でも正しくなるように、起動のたびに行う。
func rebuildSearch(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, searchSchema); err != nil {
		return fmt.Errorf("failed to create search index: %w", err)
	}
	type doc struct {
		isDraft           bool
		path, title, body string
	}
	rows, err := tx.QueryContext(ctx, "SELECT 0, path, title, body FROM entry UNION ALL SELECT 1, path, title, body FROM draft")
	if err != nil {
		return fmt.Errorf("failed to list entries to index: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var docs []doc
	for rows.Next() {
		var d doc
		if err := rows.Scan(&d.isDraft, &d.path, &d.title, &d.body); err != nil {
			return fmt.Errorf("failed to list entries to index: %w", err)
		}
		docs = append(docs, d)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("failed to list entries to index: %w", err)
	}
	for _, d := range docs {
		if err := indexDoc(ctx, tx, d.isDraft, d.path, d.title, d.body); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit transaction: %w", err)
	}
	return nil
}

// IndexDraft は下書きを検索の索引に入れる。すでにあれば置き換える。
func IndexDraft(ctx context.Context, tx *sql.Tx, path, title, body string) error {
	return indexDoc(ctx, tx, true, path, title, body)
}

// UnindexDraft は下書きを検索の索引から消す
func UnindexDraft(ctx context.Context, tx *sql.Tx, path string) error {
	return unindexDoc(ctx, tx, true, path)
}

func indexDoc(ctx context.Context, tx *sql.Tx, isDraft bool, path, title, body string) error {
	var id int64
	err := tx.QueryRowContext(ctx, `INSERT INTO search_doc (is_draft, path) VALUES (?, ?)
		ON CONFLICT DO UPDATE SET path = excluded.path RETURNING id`, isDraft, path).Scan(&id)
	if err == nil {
		_, err = tx.ExecContext(ctx, "INSERT OR REPLACE INTO search_index (rowid, title, body) VALUES (?, ?, ?)",
			id, bigrams(title), bigrams(dataimage.Strip(body)))
	}
	if err != nil {
		return fmt.Errorf("failed to index %s: %w", path, err)
	}
	return nil
}

func unindexDoc(ctx context.Context, tx *sql.Tx, isDraft bool, path string) error {
	for _, query := range []string{
		"DELETE FROM search_index WHERE rowid = (SELECT id FROM search_doc WHERE is_draft = ? AND path = ?)",
		"DELETE FROM search_doc WHERE is_draft = ? AND path = ?",
	} {
		if _, err := tx.ExecContext(ctx, query, isDraft, path); err != nil {
			return fmt.Errorf("failed to remove %s from the search index: %w", path, err)
		}
	}
	return nil
}

// bigrams は s を小文字にし、隣り合う 2 文字ずつのトークンに区切る。
//
// 文字は 16 進数にする。そのままでは、トークナイザーが空白や記号を区切りとみなして捨ててしまう。
// 最後の文字も 1 文字の語で見つかるように、終わりの印と組にする。
func bigrams(s string) string {
	s = strings.ToLower(s)
	var b strings.Builder
	b.Grow(len(s) * 13)
	prev := rune(-1)
	for _, r := range s {
		if prev >= 0 {
			fmt.Fprintf(&b, "%06x%06x ", prev, r)
		}
		prev = r
	}
	if prev >= 0 {
		fmt.Fprintf(&b, "%06x%06x", prev, utf8.MaxRune)
	}
	return b.String()
}

// maxSearchTerms より後ろの語は無視する。SQLite が 1 つの文でつなげられる SELECT の数に限りがある。
const maxSearchTerms = 50

// SearchHits は query に一致する記事と下書きを返す SELECT 文と、その引数を返す。query に語がなければ空を返す。
//
// 空白で区切ったすべての語を、タイトルか本文に部分文字列として含むものが一致する。大文字と小文字は区別しない。
// 列は is_draft, path, score で、タイトルに含むほど score が大きい。
// 非公開の記事や下書きも含むので、見せてよいものだけを呼び出し側が選ぶ。
func SearchHits(query string) (string, []any) {
	var terms []string
	for _, term := range strings.Fields(strings.ToLower(query)) {
		if len(terms) < maxSearchTerms && !slices.Contains(terms, term) {
			terms = append(terms, term)
		}
	}
	if len(terms) == 0 {
		return "", nil
	}
	var selects []string
	var args []any
	for i, term := range terms {
		phrase := searchPhrase(term)
		selects = append(selects,
			fmt.Sprintf("SELECT rowid AS id, %d AS term, 10 AS score FROM search_index WHERE search_index MATCH ?", i),
			fmt.Sprintf("SELECT rowid, %d, 1 FROM search_index WHERE search_index MATCH ?", i))
		args = append(args, "title : "+phrase, "body : "+phrase)
	}
	return `SELECT is_draft, path, SUM(score) AS score
		FROM (` + strings.Join(selects, " UNION ALL ") + `) JOIN search_doc USING (id)
		GROUP BY id HAVING COUNT(DISTINCT term) = ?`, append(args, len(terms))
}

// searchPhrase は、小文字の term を部分文字列として含むものを探す FTS5 の検索式を返す
func searchPhrase(term string) string {
	runes := []rune(term)
	if len(runes) == 1 {
		return fmt.Sprintf(`"%06x" *`, runes[0])
	}
	tokens := make([]string, 0, len(runes))
	for i := range len(runes) - 1 {
		tokens = append(tokens, fmt.Sprintf("%06x%06x", runes[i], runes[i+1]))
	}
	return `"` + strings.Join(tokens, " ") + `"`
}
