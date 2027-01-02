// Package entrystore は管理画面が使う記事とログイン状態の保存先。記事の正本は GitHub の記事リポジトリ。
package entrystore

import "errors"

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
	AIWritten  bool
	Token      string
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
	// FilePath は GitHub にある記事ファイルのパス。まだ GitHub になければ空。
	FilePath string `json:"-"`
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
