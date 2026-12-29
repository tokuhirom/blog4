// Package entryrepo は GitHub の記事リポジトリを読み書きする。
package entryrepo

import (
	"bytes"
	"context"
	"crypto/sha1" //nolint:gosec // git の blob の ID に使われる
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/tokuhirom/blog4/internal/entryfile"
)

const (
	defaultBaseURL = "https://api.github.com"
	requestTimeout = 60 * time.Second
)

// Client は GitHub REST API で 1 つのブランチを操作する
type Client struct {
	httpClient *http.Client
	baseURL    string
	repo       string
	branch     string
	token      string

	tokenExpiry atomic.Pointer[time.Time]
}

// NewClient creates a new Client. repo is "owner/name".
func NewClient(repo, branch, token string) *Client {
	return &Client{
		httpClient: &http.Client{Timeout: requestTimeout},
		baseURL:    defaultBaseURL,
		repo:       repo,
		branch:     branch,
		token:      token,
	}
}

type object struct {
	SHA string `json:"sha"`
}

type treeEntry struct {
	Path string `json:"path"`
	Type string `json:"type"`
	SHA  string `json:"sha"`
}

// requirePrivate は、非公開の記事を公開リポジトリに送らないための確認
func (c *Client) requirePrivate(ctx context.Context) error {
	var repo struct {
		Private bool `json:"private"`
	}
	if err := c.do(ctx, http.MethodGet, "", nil, &repo); err != nil {
		return fmt.Errorf("failed to get repository %s: %w", c.repo, err)
	}
	if !repo.Private {
		return fmt.Errorf("repository %s is not private", c.repo)
	}
	return nil
}

// treeOf はコミットの tree の ID を返す
func (c *Client) treeOf(ctx context.Context, commitSHA string) (string, error) {
	var commit struct {
		Tree object `json:"tree"`
	}
	if err := c.do(ctx, http.MethodGet, "/git/commits/"+commitSHA, nil, &commit); err != nil {
		return "", fmt.Errorf("failed to get commit %s: %w", commitSHA, err)
	}
	return commit.Tree.SHA, nil
}

// entryBlobs は記事ファイルのパスと blob の ID を返す
func (c *Client) entryBlobs(ctx context.Context, treeSHA string) (map[string]string, error) {
	var tree struct {
		Tree      []treeEntry `json:"tree"`
		Truncated bool        `json:"truncated"`
	}
	if err := c.do(ctx, http.MethodGet, "/git/trees/"+treeSHA+"?recursive=1", nil, &tree); err != nil {
		return nil, fmt.Errorf("failed to list files: %w", err)
	}
	if tree.Truncated {
		return nil, errors.New("the repository has too many files to list at once")
	}
	blobs := make(map[string]string)
	for _, entry := range tree.Tree {
		if _, ok := entryfile.EntryPath(entry.Path); ok && entry.Type == "blob" {
			blobs[entry.Path] = entry.SHA
		}
	}
	return blobs, nil
}

// BlobSHA は git がファイルの内容に付ける ID を返す。
//
// 方式は SHA-1 か SHA-256 で、リポジトリを作るときに決まる。同じリポジトリの ID ならどれでも
// 方式が分かるので、like に渡されたコミットか blob の ID の長さで見分ける。
func BlobSHA(content []byte, like string) string {
	hash := sha1.New() //nolint:gosec // git の仕様
	if len(like) == hex.EncodedLen(sha256.Size) {
		hash = sha256.New()
	}
	hash.Write([]byte("blob " + strconv.Itoa(len(content)) + "\x00"))
	hash.Write(content)
	return hex.EncodeToString(hash.Sum(nil))
}

// do は JSON を送り、JSON の応答を out に入れる。out が nil なら応答は捨てる。
func (c *Client) do(ctx context.Context, method, path string, body, out any) error {
	resp, err := c.request(ctx, method, path, "application/vnd.github+json", body)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if out == nil {
		return nil
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("failed to decode response: %w", err)
	}
	return nil
}

// request は成功した応答だけを返す。呼び出し側が Body を閉じる。
func (c *Client) request(ctx context.Context, method, path, accept string, body any) (*http.Response, error) {
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("failed to encode request: %w", err)
		}
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+"/repos/"+c.repo+path, reader)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	c.recordTokenExpiry(resp.Header)
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		defer func() { _ = resp.Body.Close() }()
		var apiError struct {
			Message string `json:"message"`
		}
		_ = json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&apiError)
		return nil, &statusError{code: resp.StatusCode, status: resp.Status, message: apiError.Message}
	}
	return resp, nil
}
