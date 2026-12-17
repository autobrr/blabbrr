ALTER TABLE sessions ADD COLUMN sign_in_id TEXT;
ALTER TABLE sessions ADD COLUMN method TEXT NOT NULL DEFAULT 'password';
ALTER TABLE sessions ADD COLUMN stamp TEXT NOT NULL DEFAULT '';
CREATE UNIQUE INDEX sessions_sign_in_id ON sessions (sign_in_id);
