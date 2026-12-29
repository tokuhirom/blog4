package entryfile

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/tokuhirom/blog4/db/admin/admindb"
)

// 改行コードの自動変換を止める。変換されると本文が DB の内容と変わってしまう。
const gitAttributes = Dir + "/** -text\n"

// Counts は記事の件数
type Counts struct {
	Public  int
	Private int
}

// Files は記事ファイルの内容。キーは記事リポジトリのルートから見たパス。
type Files map[string][]byte

// Load は DB の全記事を記事ファイルにする。
// 変換できない記事が 1 件でもあれば、すべてまとめて報告して失敗する。
func Load(ctx context.Context, queries *admindb.Queries) (Files, Counts, error) {
	rows, err := queries.AdminListAllEntries(ctx)
	if err != nil {
		return nil, Counts{}, fmt.Errorf("failed to list entries: %w", err)
	}

	files := make(Files, len(rows))
	var counts Counts
	var errs []error
	for _, row := range rows {
		filePath, content, err := convert(row)
		if err != nil {
			errs = append(errs, fmt.Errorf("failed to convert %s: %w", row.Path, err))
			continue
		}
		files[filePath] = content
		if row.Visibility == admindb.EntryVisibilityPublic {
			counts.Public++
		} else {
			counts.Private++
		}
	}
	if err := errors.Join(errs...); err != nil {
		return nil, Counts{}, err
	}
	return files, counts, nil
}

// convert は記事をファイルにし、読み戻して DB の内容と一致することを確かめる
func convert(row admindb.AdminListAllEntriesRow) (string, []byte, error) {
	filePath, err := FilePath(row.Path)
	if err != nil {
		return "", nil, err
	}
	entry := fromRow(row)
	content, err := Marshal(entry)
	if err != nil {
		return "", nil, err
	}
	got, err := Unmarshal(content)
	if err != nil {
		return "", nil, fmt.Errorf("converted file cannot be read back: %w", err)
	}
	if !got.Equal(entry) {
		return "", nil, errors.New("converted file does not match the database")
	}
	return filePath, content, nil
}

// Export は DB の全記事を dir に書き出し、ディスク上の内容を確かめる。
//
// dir にすでに記事があれば失敗する。replace が true なら、それらを消してから書き出す。
// DB にない記事ファイルが残らないようにするため、上書きはしない。
func Export(ctx context.Context, queries *admindb.Queries, dir string, replace bool) (Counts, error) {
	files, counts, err := Load(ctx, queries)
	if err != nil {
		return Counts{}, err
	}

	if err := prepareDir(filepath.Join(dir, Dir), replace); err != nil {
		return Counts{}, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return Counts{}, fmt.Errorf("failed to create %s: %w", dir, err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".gitattributes"), []byte(gitAttributes), 0o600); err != nil {
		return Counts{}, fmt.Errorf("failed to write .gitattributes: %w", err)
	}
	for filePath, content := range files {
		name := filepath.Join(dir, filepath.FromSlash(filePath))
		if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
			return Counts{}, fmt.Errorf("failed to create directory for %s: %w", filePath, err)
		}
		if err := os.WriteFile(name, content, 0o600); err != nil {
			return Counts{}, fmt.Errorf("failed to write %s: %w", filePath, err)
		}
	}

	if err := verify(dir, files); err != nil {
		return Counts{}, fmt.Errorf("exported files do not match the database: %w", err)
	}
	return counts, nil
}

func prepareDir(entriesDir string, replace bool) error {
	if replace {
		if err := os.RemoveAll(entriesDir); err != nil {
			return fmt.Errorf("failed to remove existing entries: %w", err)
		}
	}
	existing, err := os.ReadDir(entriesDir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("failed to read %s: %w", entriesDir, err)
	}
	if len(existing) > 0 {
		return fmt.Errorf("%s is not empty", entriesDir)
	}
	return nil
}

// verify はディスク上の記事ファイルが want と過不足なく一致することを確かめる
func verify(dir string, want Files) error {
	seen := 0
	var errs []error
	err := filepath.WalkDir(filepath.Join(dir, Dir), func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(dir, name)
		if err != nil {
			return err
		}
		filePath := filepath.ToSlash(rel)
		data, err := os.ReadFile(name)
		if err != nil {
			return err
		}
		seen++
		if content, ok := want[filePath]; !ok || !bytes.Equal(data, content) {
			errs = append(errs, fmt.Errorf("%s: content differs", filePath))
		}
		return nil
	})
	if err != nil && (len(want) > 0 || !errors.Is(err, fs.ErrNotExist)) {
		return err
	}
	if seen != len(want) {
		errs = append(errs, fmt.Errorf("%d files for %d entries", seen, len(want)))
	}
	return errors.Join(errs...)
}

func fromRow(row admindb.AdminListAllEntriesRow) Entry {
	return Entry{
		Title:        row.Title,
		Visibility:   string(row.Visibility),
		Format:       string(row.Format),
		CreatedAt:    timePtr(row.CreatedAt),
		PublishedAt:  timePtr(row.PublishedAt),
		LastEditedAt: timePtr(row.LastEditedAt),
		Image:        row.ImageUrl.String,
		Body:         row.Body,
	}
}

func timePtr(t sql.NullTime) *time.Time {
	if !t.Valid {
		return nil
	}
	return &t.Time
}
