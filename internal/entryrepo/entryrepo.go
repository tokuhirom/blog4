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
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/tokuhirom/blog4/db/admin/admindb"
	"github.com/tokuhirom/blog4/internal/entryfile"
)

const (
	defaultBaseURL = "https://api.github.com"
	requestTimeout = 60 * time.Second

	// treeBatchSize は 1 回のリクエストで送るファイル数。全記事を一度に送ると大きすぎるので分ける。
	treeBatchSize = 200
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

// Result は ReplaceEntries が変更した件数。Commit は変更後のブランチの先頭。
type Result struct {
	Commit  string
	Written int
	Deleted int
	// AmazonProducts は一緒に保存した商品情報の件数。商品情報のファイルは Written に 1 件と数える。
	AmazonProducts int
}

type object struct {
	SHA string `json:"sha"`
}

type treeEntry struct {
	Path string `json:"path"`
	Type string `json:"type"`
	SHA  string `json:"sha"`
}

// treeWrite はファイルを作るか書き換える変更
type treeWrite struct {
	Path    string `json:"path"`
	Mode    string `json:"mode"`
	Type    string `json:"type"`
	Content string `json:"content"`
}

// treeDeletion はファイルを消す変更。sha に null を送ると消える。
type treeDeletion struct {
	Path string  `json:"path"`
	Mode string  `json:"mode"`
	Type string  `json:"type"`
	SHA  *string `json:"sha"`
}

// PushAll は DB の全記事と Amazon の商品情報をブランチに反映する。DB は読むだけで変更しない。
func (c *Client) PushAll(ctx context.Context, queries *admindb.Queries, dryRun bool) (Result, entryfile.Counts, error) {
	files, counts, err := entryfile.Load(ctx, queries)
	if err != nil {
		return Result{}, entryfile.Counts{}, err
	}
	amazon, products, err := loadAmazonFile(ctx, queries)
	if err != nil {
		return Result{}, entryfile.Counts{}, err
	}
	if products > 0 {
		files[amazonFile] = amazon
	}
	result, err := c.ReplaceEntries(ctx, files, dryRun)
	result.AmazonProducts = products
	return result, counts, err
}

// ReplaceEntries はブランチの記事ファイルを files と同じ内容にするコミットを 1 つ作る。
// 記事のほかは、files にあるファイルだけを書き換える。違いがなければコミットしない。
func (c *Client) ReplaceEntries(ctx context.Context, files entryfile.Files, dryRun bool) (Result, error) {
	// 接続先の DB を間違えたときに、全記事を消すコミットを作らない
	if !slices.ContainsFunc(slices.Collect(maps.Keys(files)), isEntry) {
		return Result{}, errors.New("there are no entries to push")
	}
	for name, content := range files {
		if !utf8.Valid(content) {
			return Result{}, fmt.Errorf("%s is not valid UTF-8", name)
		}
	}
	if err := c.requirePrivate(ctx); err != nil {
		return Result{}, err
	}

	head, err := c.HeadCommit(ctx)
	if err != nil {
		return Result{}, err
	}
	treeSHA, err := c.treeOf(ctx, head)
	if err != nil {
		return Result{}, err
	}
	current, err := c.blobs(ctx, treeSHA, func(name string) bool { return isEntry(name) || files[name] != nil })
	if err != nil {
		return Result{}, err
	}
	changes, result := diff(current, files, head)
	result.Commit = head
	if dryRun || len(changes) == 0 {
		return result, nil
	}

	for batch := range slices.Chunk(changes, treeBatchSize) {
		var tree object
		err := c.do(ctx, http.MethodPost, "/git/trees", map[string]any{"base_tree": treeSHA, "tree": batch}, &tree)
		if err != nil {
			return Result{}, fmt.Errorf("failed to create tree: %w", err)
		}
		treeSHA = tree.SHA
	}
	// ブランチを動かす前に、送った内容がそのまま保存されたことを確かめる
	saved, err := c.blobs(ctx, treeSHA, func(name string) bool { return isEntry(name) || files[name] != nil })
	if err != nil {
		return Result{}, err
	}
	if rest, _ := diff(saved, files, head); len(rest) > 0 {
		return Result{}, fmt.Errorf("%d entries on GitHub do not match the database", len(rest))
	}

	var commit object
	err = c.do(ctx, http.MethodPost, "/git/commits", map[string]any{
		"message": fmt.Sprintf("DB から記事を取り込む (更新 %d 件、削除 %d 件)", result.Written, result.Deleted),
		"tree":    treeSHA,
		"parents": []string{head},
	}, &commit)
	if err != nil {
		return Result{}, fmt.Errorf("failed to create commit: %w", err)
	}
	// force を付けないので、途中で誰かが push していれば失敗し、その変更は消えない
	err = c.do(ctx, http.MethodPatch, "/git/refs/heads/"+url.PathEscape(c.branch),
		map[string]any{"sha": commit.SHA, "force": false}, nil)
	if err != nil {
		return Result{}, fmt.Errorf("failed to update branch %s: %w", c.branch, err)
	}
	result.Commit = commit.SHA
	return result, nil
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

func isEntry(name string) bool {
	_, ok := entryfile.EntryPath(name)
	return ok
}

// blobs は include が true を返すファイルのパスと blob の ID を返す
func (c *Client) blobs(ctx context.Context, treeSHA string, include func(name string) bool) (map[string]string, error) {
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
		if entry.Type == "blob" && include(entry.Path) {
			blobs[entry.Path] = entry.SHA
		}
	}
	return blobs, nil
}

func diff(current map[string]string, want entryfile.Files, head string) ([]any, Result) {
	var changes []any
	var result Result
	for name, content := range want {
		if current[name] == BlobSHA(content, head) {
			continue
		}
		changes = append(changes, treeWrite{Path: name, Mode: "100644", Type: "blob", Content: string(content)})
		result.Written++
	}
	for name := range current {
		if _, ok := want[name]; !ok {
			changes = append(changes, treeDeletion{Path: name, Mode: "100644", Type: "blob"})
			result.Deleted++
		}
	}
	return changes, result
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
