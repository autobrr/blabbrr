CREATE TABLE push_keys (
    id      INTEGER PRIMARY KEY CHECK (id = 1),
    private TEXT NOT NULL,
    public  TEXT NOT NULL
);

CREATE TABLE push_devices (
    endpoint TEXT PRIMARY KEY,
    p256dh   TEXT    NOT NULL,
    auth     TEXT    NOT NULL,
    added    INTEGER NOT NULL
);
