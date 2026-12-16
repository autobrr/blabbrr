CREATE TABLE IF NOT EXISTS cipher_keys (
    network_id INTEGER NOT NULL REFERENCES networks (id) ON DELETE CASCADE,
    folded     TEXT    NOT NULL,
    secret     TEXT    NOT NULL,
    mode       TEXT    NOT NULL,
    exchanged  INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (network_id, folded)
) WITHOUT ROWID;
