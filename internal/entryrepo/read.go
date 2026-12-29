package entryrepo

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/tokuhirom/blog4/internal/entryfile"
)

const (
	// maxBlobRequests を超える数のファイルを読むときは、1 件ずつではなくリポジトリ全体をまとめて取得する
	maxBlobRequests = 50

	maxFileSize = 10 << 20
)

// HeadCommit はブランチの先頭のコミットを返す
func (c *Client) HeadCommit(ctx context.Context) (string, error) {
	var ref struct {
		Object object `json:"object"`
	}
	if err := c.do(ctx, http.MethodGet, "/git/ref/heads/"+url.PathEscape(c.branch), nil, &ref); err != nil {
		return "", fmt.Errorf("failed to get branch %s: %w", c.branch, err)
	}
	return ref.Object.SHA, nil
}

// ListEntries はコミットに含まれる記事ファイルのパスと blob の ID を返す
func (c *Client) ListEntries(ctx context.Context, commit string) (map[string]string, error) {
	treeSHA, err := c.treeOf(ctx, commit)
	if err != nil {
		return nil, err
	}
	return c.blobs(ctx, treeSHA, isEntry)
}

// ReadEntries は blobs (パス → blob の ID) の内容を読む。内容は blob の ID と一致することを確かめてある。
func (c *Client) ReadEntries(ctx context.Context, commit string, blobs map[string]string) (entryfile.Files, error) {
	if len(blobs) > maxBlobRequests {
		return c.readArchive(ctx, commit, blobs)
	}
	files := make(entryfile.Files, len(blobs))
	for name, sha := range blobs {
		resp, err := c.request(ctx, http.MethodGet, "/git/blobs/"+sha, "application/vnd.github.raw+json", nil)
		if err != nil {
			return nil, fmt.Errorf("failed to get %s: %w", name, err)
		}
		content, err := readContent(resp.Body, name, sha)
		_ = resp.Body.Close()
		if err != nil {
			return nil, err
		}
		files[name] = content
	}
	return files, nil
}

func (c *Client) readArchive(ctx context.Context, commit string, blobs map[string]string) (entryfile.Files, error) {
	resp, err := c.request(ctx, http.MethodGet, "/tarball/"+commit, "", nil)
	if err != nil {
		return nil, fmt.Errorf("failed to get archive of %s: %w", commit, err)
	}
	defer func() { _ = resp.Body.Close() }()
	gz, err := gzip.NewReader(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to open archive: %w", err)
	}

	files := make(entryfile.Files, len(blobs))
	archive := tar.NewReader(gz)
	for {
		header, err := archive.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("failed to read archive: %w", err)
		}
		// 先頭のディレクトリは GitHub が付けたもの
		_, name, _ := strings.Cut(header.Name, "/")
		sha, ok := blobs[name]
		if !ok || header.Typeflag != tar.TypeReg {
			continue
		}
		if files[name], err = readContent(archive, name, sha); err != nil {
			return nil, err
		}
	}
	if len(files) != len(blobs) {
		return nil, fmt.Errorf("the archive has only %d of %d entries", len(files), len(blobs))
	}
	return files, nil
}

func readContent(r io.Reader, name, sha string) ([]byte, error) {
	content, err := io.ReadAll(io.LimitReader(r, maxFileSize))
	if err != nil {
		return nil, fmt.Errorf("failed to read %s: %w", name, err)
	}
	if BlobSHA(content, sha) != sha {
		return nil, fmt.Errorf("content of %s does not match blob %s", name, sha)
	}
	return content, nil
}
