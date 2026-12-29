-- 記事リポジトリの写し。すべてリポジトリから作り直せるので、バックアップもスキーマの移行もしない。
-- 列は db/init/01-schema.sql にそろえ、db/public のクエリをそのまま使う。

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
    updated_at     DATETIME
);
CREATE INDEX IF NOT EXISTS entry_published_at ON entry (published_at);

CREATE TABLE IF NOT EXISTS entry_image
(
    path       TEXT PRIMARY KEY COLLATE NOCASE NOT NULL REFERENCES entry (path) ON DELETE CASCADE,
    url        TEXT,
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS entry_link
(
    src_path  TEXT COLLATE NOCASE NOT NULL REFERENCES entry (path) ON DELETE CASCADE,
    dst_title TEXT COLLATE NOCASE NOT NULL,
    PRIMARY KEY (src_path, dst_title)
);
CREATE INDEX IF NOT EXISTS entry_link_dst_title ON entry_link (dst_title);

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
