CREATE INDEX messages_bookmarked ON messages (id) WHERE flags & 16 != 0;
