CREATE TABLE soju_move_lines (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    network_id INTEGER NOT NULL REFERENCES networks (id) ON DELETE CASCADE,
    nick       TEXT    NOT NULL,
    line       TEXT    NOT NULL
);
CREATE INDEX soju_move_lines_by_network ON soju_move_lines (network_id, id);
