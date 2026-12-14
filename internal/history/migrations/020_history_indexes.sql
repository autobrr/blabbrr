CREATE INDEX messages_links ON messages (id) WHERE flags & 4 != 0;
CREATE INDEX messages_relayed ON messages (buffer_id, nick) WHERE speaker IS NOT NULL;
CREATE INDEX messages_nick ON messages (nick_folded);
CREATE INDEX messages_time ON messages (ts);
CREATE INDEX messages_unread ON messages (buffer_id) WHERE flags & 9 = 8;
