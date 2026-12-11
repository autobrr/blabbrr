CREATE TABLE account (
    id            INTEGER PRIMARY KEY CHECK (id = 1),
    username      TEXT NOT NULL CHECK (username <> ''),
    password_hash TEXT NOT NULL CHECK (password_hash <> ''),
    stamp         TEXT NOT NULL CHECK (stamp <> '')
);

DELETE FROM sessions;
