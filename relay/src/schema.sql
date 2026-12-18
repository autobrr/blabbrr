PRAGMA journal_mode = WAL;
PRAGMA synchronous = NORMAL;
PRAGMA foreign_keys = ON;
PRAGMA secure_delete = ON;
PRAGMA cache_size = -2048;

CREATE TABLE IF NOT EXISTS accounts (
    public_key TEXT PRIMARY KEY,
    blocked INTEGER NOT NULL DEFAULT 0,
    day INTEGER NOT NULL DEFAULT -1,
    accepted INTEGER NOT NULL DEFAULT 0,
    second INTEGER NOT NULL DEFAULT 0,
    buckets BLOB NOT NULL DEFAULT (zeroblob(60)) CHECK (length(buckets) = 60)
) STRICT;

CREATE TABLE IF NOT EXISTS devices (
    id TEXT PRIMARY KEY,
    secret_hash BLOB NOT NULL,
    platform TEXT NOT NULL CHECK (platform IN ('apple','google')),
    token TEXT NOT NULL,
    public_key TEXT NOT NULL REFERENCES accounts(public_key),
    revision INTEGER NOT NULL DEFAULT 0,
    created INTEGER NOT NULL,
    last_used INTEGER
) STRICT;
CREATE INDEX IF NOT EXISTS binding ON devices(public_key);

CREATE TABLE IF NOT EXISTS totals (
    day INTEGER PRIMARY KEY,
    accepted INTEGER NOT NULL DEFAULT 0,
    refused INTEGER NOT NULL DEFAULT 0,
    failures INTEGER NOT NULL DEFAULT 0
) STRICT;

CREATE TABLE IF NOT EXISTS active (
    day INTEGER NOT NULL,
    version TEXT NOT NULL,
    country TEXT NOT NULL,
    accounts INTEGER NOT NULL,
    PRIMARY KEY (day, version, country)
) STRICT;
