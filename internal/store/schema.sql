CREATE TABLE IF NOT EXISTS files (
    id         INTEGER PRIMARY KEY,
    path       TEXT    NOT NULL UNIQUE,
    ext        TEXT    NOT NULL,
    size       INTEGER NOT NULL,
    mtime_ns   INTEGER NOT NULL,
    hash       INTEGER NOT NULL,
    content    TEXT    NOT NULL DEFAULT '',
    indexed_at INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_files_ext ON files(ext);

CREATE VIRTUAL TABLE IF NOT EXISTS files_fts USING fts5(
    content,
    path UNINDEXED,
    content='files',
    content_rowid='id',
    tokenize='unicode61 remove_diacritics 2'
);

CREATE TRIGGER IF NOT EXISTS files_ai AFTER INSERT ON files BEGIN
    INSERT INTO files_fts(rowid, content, path)
    VALUES (new.id, new.content, new.path);
END;

CREATE TRIGGER IF NOT EXISTS files_ad AFTER DELETE ON files BEGIN
    INSERT INTO files_fts(files_fts, rowid, content, path)
    VALUES ('delete', old.id, old.content, old.path);
END;

CREATE TRIGGER IF NOT EXISTS files_au AFTER UPDATE OF content, path ON files BEGIN
    INSERT INTO files_fts(files_fts, rowid, content, path)
    VALUES ('delete', old.id, old.content, old.path);
    INSERT INTO files_fts(rowid, content, path)
    VALUES (new.id, new.content, new.path);
END;
