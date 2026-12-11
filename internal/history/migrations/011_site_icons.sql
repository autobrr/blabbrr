CREATE TABLE site_icons (
    site       TEXT PRIMARY KEY,
    png        BLOB,
    hash       TEXT NOT NULL DEFAULT '',
    tone       TEXT NOT NULL DEFAULT '',
    fetched_at INTEGER NOT NULL DEFAULT 0,
    failures   INTEGER NOT NULL DEFAULT 0,
    retry_at   INTEGER NOT NULL DEFAULT 0
);
