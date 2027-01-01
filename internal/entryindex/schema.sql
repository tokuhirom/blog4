-- 記事リポジトリの写しと、管理画面の作業データ。
-- draft より前の表はすべて作り直せる。draft はコミットするまでここにしかないが、
-- 数分でコミットされるので、バックアップはしない。
-- db/admin と db/public のクエリのコードも、このファイルから生成する。

CREATE TABLE IF NOT EXISTS entry
(
    path           TEXT PRIMARY KEY COLLATE NOCASE NOT NULL,
    title          TEXT UNIQUE COLLATE NOCASE      NOT NULL,
    body           TEXT                            NOT NULL,
    visibility     TEXT                            NOT NULL,
    format         TEXT                            NOT NULL,
    published_at   DATETIME,
    last_edited_at DATETIME,
    created_at     DATETIME,
    updated_at     DATETIME,
    ai_written     BOOLEAN                         NOT NULL DEFAULT FALSE
);
CREATE INDEX IF NOT EXISTS entry_published_at ON entry (published_at);

CREATE TABLE IF NOT EXISTS entry_image
(
    path       TEXT PRIMARY KEY COLLATE NOCASE NOT NULL REFERENCES entry (path) ON DELETE CASCADE,
    url        TEXT,
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP
);

-- 本文にある、ほかの記事へのリンク。dst_path の記事があるとは限らない。
CREATE TABLE IF NOT EXISTS entry_reference
(
    src_path TEXT COLLATE NOCASE NOT NULL REFERENCES entry (path) ON DELETE CASCADE,
    dst_path TEXT COLLATE NOCASE NOT NULL,
    PRIMARY KEY (src_path, dst_path)
);
CREATE INDEX IF NOT EXISTS entry_reference_dst_path ON entry_reference (dst_path);

CREATE TABLE IF NOT EXISTS amazon_cache
(
    asin             TEXT PRIMARY KEY NOT NULL,
    title            TEXT,
    image_medium_url TEXT,
    link             TEXT             NOT NULL,
    created_at       DATETIME DEFAULT CURRENT_TIMESTAMP
);

-- 取り込んだファイル。error があるファイルは取り込めておらず、次のコミットでもう一度読む。
CREATE TABLE IF NOT EXISTS entry_file
(
    file_path TEXT PRIMARY KEY NOT NULL,
    blob_sha  TEXT             NOT NULL,
    error     TEXT             NOT NULL DEFAULT ''
);

CREATE TABLE IF NOT EXISTS sync_state
(
    id         INTEGER PRIMARY KEY CHECK (id = 1),
    commit_sha TEXT NOT NULL
);

-- 公開されたばかりで、画像の生成と更新通知がまだの記事
CREATE TABLE IF NOT EXISTS entry_publication
(
    path TEXT PRIMARY KEY COLLATE NOCASE NOT NULL
);

-- 管理画面で編集した記事。pending = 1 の行がコミット待ちで、entry より新しい。
-- コミットした後も、開いたままの編集画面の token を確かめるために行を残す。
-- *_ms は UNIX 時間 (ミリ秒)。
CREATE TABLE IF NOT EXISTS draft
(
    path             TEXT PRIMARY KEY COLLATE NOCASE NOT NULL,
    title            TEXT COLLATE NOCASE             NOT NULL,
    body             TEXT                            NOT NULL,
    visibility       TEXT                            NOT NULL,
    format           TEXT                            NOT NULL,
    published_at     DATETIME,
    last_edited_at   DATETIME,
    created_at       DATETIME,
    image            TEXT                            NOT NULL,
    deleted          INTEGER                         NOT NULL DEFAULT 0,
    -- 編集を始めた版の blob の ID。リポジトリにまだない記事は空。
    base_sha         TEXT                            NOT NULL,
    -- 最後に送った内容の blob の ID。応答を受け取れなかったコミットを、他人の変更と見分ける。
    sent_sha         TEXT                            NOT NULL DEFAULT '',
    token            TEXT                            NOT NULL,
    version          INTEGER                         NOT NULL,
    pending          INTEGER                         NOT NULL,
    pending_since_ms INTEGER                         NOT NULL,
    -- コミットする時刻。NULL なら、人が対処するまでコミットしない。
    commit_at_ms     INTEGER,
    problem          TEXT                            NOT NULL DEFAULT '',
    problem_message  TEXT                            NOT NULL DEFAULT '',
    ai_written       BOOLEAN                         NOT NULL DEFAULT FALSE
);
CREATE INDEX IF NOT EXISTS draft_commit_at ON draft (commit_at_ms) WHERE pending = 1;

CREATE TABLE IF NOT EXISTS admin_session
(
    session_id    TEXT PRIMARY KEY NOT NULL,
    username      TEXT             NOT NULL,
    expires_at_ms INTEGER          NOT NULL
);
