package entryfile

import (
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

// ExportResult は書き出した件数
type ExportResult struct {
	Public  int
	Private int
}

// Export は DB の全記事を dir に書き出し、読み戻した内容が DB と一致することを確かめる。
//
// dir にすでに記事があれば失敗する。replace が true なら、それらを消してから書き出す。
// DB にない記事ファイルが残らないようにするため、上書きはしない。
func Export(ctx context.Context, queries *admindb.Queries, dir string, replace bool) (ExportResult, error) {
	rows, err := queries.AdminListAllEntries(ctx)
	if err != nil {
		return ExportResult{}, fmt.Errorf("failed to list entries: %w", err)
	}

	// 書けない記事が 1 件でもあれば、既存のファイルに触る前にまとめて報告する
	entries := make(map[string]Entry, len(rows))
	contents := make(map[string][]byte, len(rows))
	var result ExportResult
	var errs []error
	for _, row := range rows {
		entry := fromRow(row)
		filePath, err := FilePath(row.Path)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		content, err := Marshal(entry)
		if err != nil {
			errs = append(errs, fmt.Errorf("failed to convert %s: %w", row.Path, err))
			continue
		}
		entries[filePath] = entry
		contents[filePath] = content
		if entry.Visibility == VisibilityPublic {
			result.Public++
		} else {
			result.Private++
		}
	}
	if err := errors.Join(errs...); err != nil {
		return ExportResult{}, err
	}

	if err := prepareDir(filepath.Join(dir, Dir), replace); err != nil {
		return ExportResult{}, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return ExportResult{}, fmt.Errorf("failed to create %s: %w", dir, err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".gitattributes"), []byte(gitAttributes), 0o600); err != nil {
		return ExportResult{}, fmt.Errorf("failed to write .gitattributes: %w", err)
	}
	for filePath, content := range contents {
		name := filepath.Join(dir, filepath.FromSlash(filePath))
		if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
			return ExportResult{}, fmt.Errorf("failed to create directory for %s: %w", filePath, err)
		}
		if err := os.WriteFile(name, content, 0o600); err != nil {
			return ExportResult{}, fmt.Errorf("failed to write %s: %w", filePath, err)
		}
	}

	if err := verify(dir, entries); err != nil {
		return ExportResult{}, fmt.Errorf("exported files do not match the database: %w", err)
	}
	return result, nil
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
func verify(dir string, want map[string]Entry) error {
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
		got, err := Unmarshal(data)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", filePath, err))
		} else if entry, ok := want[filePath]; !ok || !got.Equal(entry) {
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
