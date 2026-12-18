-- The id of every deleted user. A deleted user's id never goes to another
-- user, and removed_at stays empty until the user's folder is off the disk,
-- so a crash or a failed removal is retried on the next start.
CREATE TABLE deleted_users (
    user_id    TEXT PRIMARY KEY,
    deleted_at BIGINT NOT NULL,
    removed_at BIGINT
);

CREATE INDEX deleted_users_pending ON deleted_users (removed_at);
