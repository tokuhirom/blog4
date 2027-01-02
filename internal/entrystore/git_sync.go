package entrystore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/tokuhirom/blog4/internal/entryfile"
	"github.com/tokuhirom/blog4/internal/entryindex"
	"github.com/tokuhirom/blog4/internal/entryrepo"
)

// Run は ctx が終わるまで、下書きのコミット、GitHub 側の変更の取り込み、公開時の処理を続ける
func (g *Git) Run(ctx context.Context) {
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()
	lastSync := time.Now()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-g.wake:
		}
		if g.syncRequested.Swap(false) || time.Since(lastSync) >= entryindex.SyncInterval {
			lastSync = time.Now()
			err := g.syncer.Sync(ctx)
			g.setSyncError(err)
			if err != nil {
				slog.Error("failed to sync entries", slog.Any("error", err))
			}
		}
		g.commitDue(ctx)
		g.finishPublications(ctx)
	}
}

// RequestSync は、次の定期確認を待たずに GitHub 側の変更を取り込むよう Run に頼む。完了は待たない。
func (g *Git) RequestSync() {
	g.syncRequested.Store(true)
	g.wakeUp()
}

func (g *Git) setSyncError(err error) {
	g.syncErrMu.Lock()
	defer g.syncErrMu.Unlock()
	g.syncErr = err
}

func (g *Git) paths(ctx context.Context, query string, args ...any) ([]string, error) {
	var paths []string
	err := eachRow(ctx, g.db, query, func(row scanner) error {
		var path string
		err := row.Scan(&path)
		paths = append(paths, path)
		return err
	}, args...)
	return paths, err
}

func (g *Git) commitDue(ctx context.Context) {
	paths, err := g.paths(ctx, "SELECT path FROM draft WHERE pending = 1 AND commit_at_ms <= ? ORDER BY commit_at_ms", g.now().UnixMilli())
	if err != nil {
		slog.Error("failed to list drafts to commit", slog.Any("error", err))
		return
	}
	for _, path := range paths {
		if err := g.commit(ctx, path); err != nil {
			slog.Error("failed to commit entry, will retry", slog.String("path", path), slog.Any("error", err))
		}
	}
}

// finishPublications は、公開されたばかりの記事に published_at と画像を入れ、更新を通知する。
// 管理画面からでも、リポジトリへの直接のコミットでも、公開されればここを通る。
func (g *Git) finishPublications(ctx context.Context) {
	paths, err := g.paths(ctx, "SELECT path FROM entry_publication")
	if err != nil {
		slog.Error("failed to list published entries", slog.Any("error", err))
		return
	}
	for _, path := range paths {
		if err := g.finishPublication(ctx, path); err != nil {
			slog.Error("failed to finish publication", slog.String("path", path), slog.Any("error", err))
		}
	}
}

func (g *Git) finishPublication(ctx context.Context, path string) error {
	s, err := g.load(ctx, g.db, path)
	if err != nil {
		return err
	}
	if s.pending() && s.draft.problem == problemRetry {
		return nil // GitHub に書き込めるようになってから続ける
	}
	// すぐ非公開に戻されたり、消されたりしていれば何もしない
	if current, _ := s.current(); current != nil && current.Visibility == entryfile.VisibilityPublic {
		err := g.amend(ctx, path, func(e *entryfile.Entry) {
			if e.PublishedAt == nil {
				e.PublishedAt = g.entryTime()
			}
		}, 0)
		if err != nil {
			return err
		}
		if s.committed != nil && s.committed.PublishedAt == nil {
			if err := g.commit(ctx, path); err != nil {
				return err // published_at がないとフィードに正しく出ないので、通知する前にやり直す
			}
		}
		if g.OnPublish != nil {
			g.OnPublish(ctx, path)
		}
	}
	if _, err := g.db.ExecContext(ctx, "DELETE FROM entry_publication WHERE path = ?", path); err != nil {
		return fmt.Errorf("failed to finish publication: %w", err)
	}
	return nil
}

// commit は path の下書きを GitHub に書き込む。下書きがなければ何もしない。
// 人が対処しないと書き込めないときは、理由を下書きに記録して nil を返す。
func (g *Git) commit(ctx context.Context, path string) error {
	// 書き込みの途中で画面を閉じられても、結果は必ず記録する
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), commitTimeout)
	defer cancel()
	err := g.syncer.Exclusive(func(w entryindex.Writer) error {
		var err error
		// 書き込む前に GitHub 側が変わっていたら、取り込んでから 1 度だけやり直す
		for range 2 {
			if err = g.tryCommit(ctx, w, path); !errors.Is(err, entryrepo.ErrStale) {
				return err
			}
			if syncErr := w.Sync(ctx); syncErr != nil {
				return errors.Join(err, syncErr)
			}
		}
		return err
	})
	if err == nil {
		g.wakeUp() // 公開されていれば、続きの処理をすぐ始める
		return nil
	}
	recordCtx, cancelRecord := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancelRecord()
	_, recordErr := g.db.ExecContext(recordCtx, `UPDATE draft SET commit_at_ms = ?, problem = ?, problem_message = ?
		WHERE path = ? AND pending = 1 AND problem IN ('', ?)`,
		g.now().Add(retryDelay).UnixMilli(), problemRetry, err.Error(), path, problemRetry)
	return errors.Join(err, recordErr)
}

func (g *Git) tryCommit(ctx context.Context, w entryindex.Writer, path string) error {
	s, err := g.load(ctx, g.db, path)
	if err != nil {
		return err
	}
	if !s.pending() {
		return nil
	}
	d := s.draft
	name, err := entryfile.FilePath(s.path)
	if err != nil {
		return err
	}
	if d.deleted {
		return g.commitDeletion(ctx, w, s, name)
	}

	base := d.baseSHA
	if d.sentSHA != "" && d.sentSHA == s.fileSHA {
		base = s.fileSHA // 前に送ったコミットは、応答を受け取れなかっただけで成功していた
	}
	if base != s.fileSHA {
		message := "GitHub 側でもこの記事が変更されています。"
		switch {
		case s.fileSHA == "":
			message = "GitHub 側でこの記事が削除されています。"
		case s.fileError != "":
			message = "GitHub 側のファイルを読み込めません: " + s.fileError
		}
		return g.block(ctx, d, problemConflict, message)
	}
	var rejected *RejectedError
	if err := checkTitle(ctx, g.db, s.path, d.Title, false); errors.As(err, &rejected) {
		return g.block(ctx, d, problemRejected, rejected.Message)
	} else if err != nil {
		return err
	}
	if s.committed != nil && s.fileError == "" && sameContent(*s.committed, d.Entry) {
		return g.inTx(ctx, func(tx *sql.Tx) error { return finishDraft(ctx, tx, g.now(), d, s.fileSHA) })
	}

	content, err := entryfile.Marshal(d.Entry)
	if err != nil {
		return g.block(ctx, d, problemRejected, err.Error())
	}
	head, err := w.Commit(ctx)
	if err != nil {
		return err
	}
	// 応答を受け取れなくても次に見分けられるように、送る前に記録する
	if _, err := g.db.ExecContext(ctx, "UPDATE draft SET base_sha = ?, sent_sha = ? WHERE path = ?",
		base, entryrepo.BlobSHA(content, head), d.path); err != nil {
		return fmt.Errorf("failed to record commit of %s: %w", path, err)
	}
	commit, err := g.repo.WriteFile(ctx, name, content, base, commitMessage(s.committed, d.Entry))
	if err != nil {
		return err
	}
	return w.Apply(ctx, name, content, commit, func(tx *sql.Tx) error { return finishDraft(ctx, tx, g.now(), d, commit.BlobSHA) })
}

// commitDeletion は、GitHub 側が変わっていても消す。消した内容は履歴に残る。
func (g *Git) commitDeletion(ctx context.Context, w entryindex.Writer, s state, name string) error {
	remove := func(tx *sql.Tx) error {
		return deleteDraft(ctx, tx, s.path)
	}
	if s.fileSHA == "" && s.draft.sentSHA != "" {
		// 応答を受け取れなかったコミットでファイルができているかもしれない
		if err := w.Sync(ctx); err != nil {
			return err
		}
		var err error
		if s, err = g.load(ctx, g.db, s.path); err != nil {
			return err
		}
	}
	if s.fileSHA == "" {
		return g.inTx(ctx, remove)
	}
	commit, err := g.repo.DeleteFile(ctx, name, s.fileSHA, "削除: "+s.draft.Title)
	if err != nil {
		return err
	}
	return w.Apply(ctx, name, nil, commit, remove)
}

// finishDraft は d をコミット済みにする。コミットしている間に編集されていれば、続きはコミット待ちのまま残す。
func finishDraft(ctx context.Context, tx *sql.Tx, now time.Time, d *draft, blobSHA string) error {
	_, err := tx.ExecContext(ctx, `UPDATE draft SET base_sha = ?1, sent_sha = '', problem = '', problem_message = '',
		pending = version <> ?2, pending_since_ms = ?3, commit_at_ms = CASE WHEN version <> ?2 THEN commit_at_ms END
		WHERE path = ?4`, blobSHA, d.version, now.UnixMilli(), d.path)
	if err != nil {
		return fmt.Errorf("failed to finish draft of %s: %w", d.path, err)
	}
	return nil
}

// block は、人が対処するまでコミットしないようにする。その間に編集されていれば、次のコミットで判断し直す。
func (g *Git) block(ctx context.Context, d *draft, problem, message string) error {
	_, err := g.db.ExecContext(ctx, "UPDATE draft SET commit_at_ms = NULL, problem = ?, problem_message = ? WHERE path = ? AND version = ?",
		problem, message, d.path, d.version)
	if err != nil {
		return fmt.Errorf("failed to record problem of %s: %w", d.path, err)
	}
	slog.Warn("entry cannot be committed", slog.String("path", d.path), slog.String("reason", message))
	return nil
}

// sameContent は、編集日時のほかに違いがないかを返す
func sameContent(a, b entryfile.Entry) bool {
	a.LastEditedAt = b.LastEditedAt
	return a.Equal(b)
}

func commitMessage(before *entryfile.Entry, after entryfile.Entry) string {
	action := "更新"
	switch {
	case before != nil && before.Visibility != after.Visibility && after.Visibility == entryfile.VisibilityPublic:
		action = "公開"
	case before != nil && before.Visibility != after.Visibility:
		action = "非公開に変更"
	case before == nil:
		action = "追加"
	}
	return action + ": " + after.Title
}

func (g *Git) SyncStatus(ctx context.Context, path string) (SyncStatus, error) {
	s, err := g.load(ctx, g.db, path)
	if err != nil {
		return SyncStatus{}, err
	}
	if current, _ := s.current(); current == nil {
		return SyncStatus{}, ErrNotFound
	}
	var filePath string
	if s.fileSHA != "" {
		if filePath, err = entryfile.FilePath(s.path); err != nil {
			return SyncStatus{}, err
		}
	}
	if !s.pending() {
		return SyncStatus{State: SyncStateSynced, FilePath: filePath}, nil
	}
	status := SyncStatus{State: SyncStatePending, Message: s.draft.problemMessage, FilePath: filePath}
	switch s.draft.problem {
	case problemRetry:
		status.State = SyncStateRetrying
	case problemRejected:
		status.State = SyncStateRejected
	case problemConflict:
		status.State = SyncStateConflict
		if s.committed != nil && s.fileError == "" {
			status.Remote = &RemoteFile{Title: s.committed.Title, Body: s.committed.Body}
		}
	}
	return status, nil
}

func (g *Git) CommitNow(ctx context.Context, path string) error {
	_, err := g.db.ExecContext(ctx, "UPDATE draft SET commit_at_ms = ? WHERE path = ? AND pending = 1 AND problem = ''",
		g.now().UnixMilli(), path)
	if err != nil {
		return fmt.Errorf("failed to schedule commit of %s: %w", path, err)
	}
	g.wakeUp()
	return nil
}

func (g *Git) Resolve(ctx context.Context, path string, keepDraft bool) error {
	err := g.syncer.Exclusive(func(entryindex.Writer) error {
		return g.inTx(ctx, func(tx *sql.Tx) error {
			s, err := g.load(ctx, tx, path)
			if err != nil {
				return err
			}
			if !s.pending() || s.draft.problem != problemConflict {
				return ErrConflict // 別の画面で解消されている
			}
			if !keepDraft {
				return deleteDraft(ctx, tx, s.path)
			}
			d := s.draft
			d.baseSHA, d.sentSHA = s.fileSHA, ""
			d.version++
			d.problem, d.problemMessage = problemNone, ""
			d.commitAt = g.after(d, 0)
			return g.saveDraft(ctx, tx, d)
		})
	})
	if err != nil {
		return err
	}
	g.wakeUp()
	return nil
}

func (g *Git) Problems(ctx context.Context) ([]Problem, error) {
	problems := []Problem{}
	g.syncErrMu.Lock()
	if g.syncErr != nil {
		problems = append(problems, Problem{Name: "GitHub", Message: "変更を取り込めていません。自動で再試行しています: " + g.syncErr.Error()})
	}
	g.syncErrMu.Unlock()
	if expiry := g.repo.TokenExpiry(); expiry != nil && expiry.Sub(g.now()) < tokenWarningPeriod {
		problems = append(problems, Problem{Name: "GitHub", Message: fmt.Sprintf("アクセストークンの期限は %s です。新しいトークンに替えてください。",
			expiry.In(g.location).Format("2006-01-02 15:04"))})
	}
	err := eachRow(ctx, g.db, "SELECT path, title, problem_message FROM draft WHERE pending = 1 AND deleted = 0 AND problem <> '' ORDER BY path", func(row scanner) error {
		var p Problem
		err := row.Scan(&p.Path, &p.Name, &p.Message)
		problems = append(problems, p)
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("failed to list drafts with problems: %w", err)
	}
	err = eachRow(ctx, g.db, "SELECT file_path, error FROM entry_file WHERE error <> '' ORDER BY file_path", func(row scanner) error {
		var p Problem
		err := row.Scan(&p.Name, &p.Message)
		p.Message = "読み込めないため、前の版を表示しています: " + p.Message
		problems = append(problems, p)
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("failed to list files with problems: %w", err)
	}
	return problems, nil
}
