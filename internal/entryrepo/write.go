package entryrepo

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// ErrStale は、書き込もうとしたファイルかブランチが、先にほかで変えられていたことを表す
var ErrStale = errors.New("the file was changed on GitHub")

// statusError は GitHub が返したエラー
type statusError struct {
	code    int
	status  string
	message string
}

func (e *statusError) Error() string {
	return fmt.Sprintf("GitHub returned %s: %s", e.status, e.message)
}

// Commit は 1 ファイルを変えたコミット。BlobSHA は変更後の内容の ID で、削除なら空。
type Commit struct {
	SHA     string
	Parent  string
	BlobSHA string
}

// WriteFile はファイル 1 件を書き換えるコミットを作る。baseSHA は書き換える前の blob の ID で、
// 新しいファイルなら空にする。GitHub 側の内容が baseSHA と違えば、何も変えずに ErrStale を返す。
func (c *Client) WriteFile(ctx context.Context, name string, content []byte, baseSHA, message string) (Commit, error) {
	body := map[string]any{"content": content} // []byte は base64 になる
	if baseSHA != "" {
		body["sha"] = baseSHA
	}
	commit, err := c.changeFile(ctx, http.MethodPut, name, message, body)
	if err != nil {
		return Commit{}, err
	}
	if commit.BlobSHA != BlobSHA(content, commit.SHA) {
		return Commit{}, fmt.Errorf("content of %s on GitHub does not match what was sent", name)
	}
	return commit, nil
}

// DeleteFile はファイル 1 件を消すコミットを作る。baseSHA の扱いは WriteFile と同じ。
func (c *Client) DeleteFile(ctx context.Context, name, baseSHA, message string) (Commit, error) {
	return c.changeFile(ctx, http.MethodDelete, name, message, map[string]any{"sha": baseSHA})
}

func (c *Client) changeFile(ctx context.Context, method, name, message string, body map[string]any) (Commit, error) {
	if err := c.requirePrivate(ctx); err != nil {
		return Commit{}, err
	}
	body["message"] = message
	body["branch"] = c.branch

	segments := strings.Split(name, "/")
	for i, segment := range segments {
		segments[i] = url.PathEscape(segment)
	}
	var response struct {
		Content *object `json:"content"`
		Commit  struct {
			SHA     string   `json:"sha"`
			Parents []object `json:"parents"`
		} `json:"commit"`
	}
	err := c.do(ctx, method, "/contents/"+strings.Join(segments, "/"), body, &response)
	var status *statusError
	if errors.As(err, &status) {
		switch status.code {
		case http.StatusConflict:
			return Commit{}, fmt.Errorf("%w: %w", ErrStale, err)
		case http.StatusNotFound:
			// トークンに権限がないときも 404 になるが、リポジトリは読めているのでファイルがない
			return Commit{}, fmt.Errorf("%w: %w", ErrStale, err)
		case http.StatusUnprocessableEntity:
			// sha を付けずに、すでにあるファイルを書こうとした
			if _, ok := body["sha"]; !ok {
				return Commit{}, fmt.Errorf("%w: %w", ErrStale, err)
			}
		}
	}
	if err != nil {
		return Commit{}, fmt.Errorf("failed to change %s: %w", name, err)
	}

	commit := Commit{SHA: response.Commit.SHA}
	if len(response.Commit.Parents) > 0 {
		commit.Parent = response.Commit.Parents[0].SHA
	}
	if response.Content != nil {
		commit.BlobSHA = response.Content.SHA
	}
	return commit, nil
}

// recordTokenExpiry は、期限のあるトークンを使ったときに GitHub が返すヘッダーを読む
func (c *Client) recordTokenExpiry(header http.Header) {
	value := header.Get("GitHub-Authentication-Token-Expiration")
	for _, layout := range []string{"2006-01-02 15:04:05 MST", "2006-01-02 15:04:05 -0700"} {
		if expiry, err := time.Parse(layout, value); err == nil {
			c.tokenExpiry.Store(&expiry)
			return
		}
	}
}

// TokenExpiry はトークンの期限を返す。期限がないか、まだ通信していなければ nil。
func (c *Client) TokenExpiry() *time.Time {
	return c.tokenExpiry.Load()
}
