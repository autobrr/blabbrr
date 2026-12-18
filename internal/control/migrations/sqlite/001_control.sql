CREATE TABLE users (
    id            TEXT PRIMARY KEY,
    username      TEXT NOT NULL UNIQUE CHECK (username <> ''),
    password_hash TEXT NOT NULL CHECK (password_hash <> ''),
    stamp         TEXT NOT NULL CHECK (stamp <> ''),
    role          TEXT NOT NULL CHECK (role IN ('admin', 'user')),
    disabled      BOOLEAN NOT NULL DEFAULT FALSE,
    created_at    BIGINT NOT NULL
);

CREATE TABLE sessions (
    token          TEXT PRIMARY KEY,
    sign_in_id     TEXT NOT NULL UNIQUE,
    user_id        TEXT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    stamp          TEXT NOT NULL,
    method         TEXT NOT NULL CHECK (method IN ('password', 'oidc')),
    issuer         TEXT NOT NULL DEFAULT '',
    subject        TEXT NOT NULL DEFAULT '',
    verified_email TEXT NOT NULL DEFAULT '',
    data           BLOB NOT NULL,
    expiry         BIGINT NOT NULL
);

CREATE INDEX sessions_user ON sessions (user_id);
CREATE INDEX sessions_expiry ON sessions (expiry);

CREATE TABLE oidc_identities (
    issuer     TEXT NOT NULL,
    subject    TEXT NOT NULL,
    user_id    TEXT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    created_at BIGINT NOT NULL,
    PRIMARY KEY (issuer, subject)
);

CREATE INDEX oidc_identities_user ON oidc_identities (user_id);

CREATE TABLE irc_tokens (
    id           TEXT PRIMARY KEY,
    user_id      TEXT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    name         TEXT NOT NULL CHECK (name <> ''),
    token_hash   TEXT NOT NULL UNIQUE,
    created_at   BIGINT NOT NULL,
    last_used_at BIGINT
);

CREATE INDEX irc_tokens_user ON irc_tokens (user_id);

-- A user whose password changed while the autobrr grants in their tenant
-- were not yet revoked. stamp is the password stamp that the revocation
-- answers, so finishing an earlier one cannot clear a later one.
CREATE TABLE autobrr_revocations (
    user_id TEXT PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    stamp   TEXT NOT NULL
);

CREATE TABLE meta (
    name  TEXT PRIMARY KEY,
    value TEXT NOT NULL
);
