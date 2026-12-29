// Package entrystore は管理画面が使う記事とログイン状態の保存先。
// DB を正本とする Database と、GitHub の記事リポジトリを正本とする Git がある。
package entrystore

import (
	"context"
	"database/sql"
	"errors"

	"github.com/tokuhirom/blog4/db/admin/admindb"
)

var (
	ErrNotFound = errors.New("entry not found")
	// ErrConflict は、渡された Token の後に記事が変わっていたことを表す
	ErrConflict     = errors.New("entry was updated elsewhere")
	ErrInvalidToken = errors.New("invalid token")
)

// RejectedError は、何度やり直しても保存できない値だったことを表す。Message は利用者に見せる。
type RejectedError struct{ Message string }

func (e *RejectedError) Error() string { return e.Message }

const duplicateTitleMessage = "同じタイトルの記事がすでにあります。"

// Entry は編集画面に出す記事。Token は版を表し、保存するときに付けて返す。
type Entry struct {
	Path       string
	Title      string
	Body       string
	Visibility string
	Token      string
}

// Store は管理画面が使う操作。更新系は、保存後の Token を返す。
//
// 更新系は token が古ければ ErrConflict を返す。ただし、保存したい値がすでに入っていれば成功とする。
// 応答を受け取れなかった保存を、クライアントがやり直すことがあるため。
type Store interface {
	ListEntries(ctx context.Context) ([]admindb.AdminListAllEntriesRow, error)
	GetEntry(ctx context.Context, path string) (Entry, error)
	// CreateEntry は非公開の記事を作る
	CreateEntry(ctx context.Context, path, title, body string) error
	UpdateTitle(ctx context.Context, path, title, token string) (string, error)
	UpdateBody(ctx context.Context, path, body, token string) (string, error)
	// UpdateVisibility の published は、画像の生成と更新通知を呼び出し側がするべきかを表す
	UpdateVisibility(ctx context.Context, path, visibility, token string) (newToken string, published bool, err error)
	DeleteEntry(ctx context.Context, path string) error

	// 画像を決めるサービス (internal.EntryImageService と ogimage.Service) が使う操作
	AdminGetEntryByPath(ctx context.Context, path string) (admindb.AdminGetEntryByPathRow, error)
	GetEntryImageByPath(ctx context.Context, path string) (admindb.EntryImage, error)
	InsertEntryImage(ctx context.Context, arg admindb.InsertEntryImageParams) (int64, error)
	DeleteEntryImageByPath(ctx context.Context, path string) (int64, error)
	GetEntryImageNotProcessedEntries(ctx context.Context) ([]admindb.Entry, error)
	GetAmazonImageUrlByAsin(ctx context.Context, asin string) (sql.NullString, error)

	CreateSession(ctx context.Context, arg admindb.CreateSessionParams) error
	// GetSession は、セッションがないか期限切れなら sql.ErrNoRows を返す
	GetSession(ctx context.Context, sessionID string) (admindb.AdminSession, error)
	UpdateSessionLastAccessed(ctx context.Context, sessionID string) error
}

// SyncState は記事が GitHub に反映されているかを表す
type SyncState string

const (
	SyncStateSynced  SyncState = "synced"
	SyncStatePending SyncState = "pending"
	// SyncStateRetrying は、反映に失敗して自動でやり直していることを表す
	SyncStateRetrying SyncState = "retrying"
	// SyncStateRejected は、記事を直すまで反映できないことを表す
	SyncStateRejected SyncState = "rejected"
	// SyncStateConflict は、GitHub 側も変わっていて、どちらを残すか選ぶ必要があることを表す
	SyncStateConflict SyncState = "conflict"
)

// SyncStatus は 1 記事の反映状況。Remote は競合したときだけ入り、GitHub 側で消されていれば nil。
type SyncStatus struct {
	State   SyncState   `json:"state"`
	Message string      `json:"message,omitempty"`
	Remote  *RemoteFile `json:"remote,omitempty"`
}

// RemoteFile は競合した相手の内容
type RemoteFile struct {
	Title string `json:"title"`
	Body  string `json:"body"`
}

// Problem は人が対処しないと直らない問題。Path は編集画面を開ける記事だけに入る。
type Problem struct {
	Path    string `json:"path,omitempty"`
	Name    string `json:"name"`
	Message string `json:"message"`
}

// Syncer は GitHub への反映状況を扱う。GitHub を正本とする Store だけが実装する。
type Syncer interface {
	SyncStatus(ctx context.Context, path string) (SyncStatus, error)
	// CommitNow は待ち時間を置かずに反映を始めさせる。反映が終わるのは待たない。
	CommitNow(ctx context.Context, path string) error
	// Resolve は競合を解消する。keepDraft が false なら編集した内容を捨て、GitHub 側の内容に戻す。
	Resolve(ctx context.Context, path string, keepDraft bool) error
	Problems(ctx context.Context) ([]Problem, error)
}
