package history

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
)

const (
	nameParameter = `(SELECT coalesce((SELECT cast(id as blob) FROM history_names WHERE name=input),input) FROM (SELECT ? AS input))`
	messageNick   = `CASE typeof(m.nick) WHEN 'blob' THEN (SELECT name FROM history_names WHERE id=cast(m.nick AS integer)) ELSE m.nick END`
	originalNick  = `CASE typeof(r.nick) WHEN 'blob' THEN (SELECT name FROM history_names WHERE id=cast(r.nick AS integer)) ELSE r.nick END`
	messageKind   = `CASE typeof(m.kind) WHEN 'blob' THEN (SELECT name FROM history_names WHERE id=cast(m.kind AS integer)) ELSE m.kind END`
)

const trackNames = `
 CREATE TRIGGER count_known_sender AFTER INSERT ON message_log WHEN typeof(NEW.nick_folded)='blob' BEGIN
  UPDATE history_names SET uses=uses+1 WHERE id=cast(NEW.nick_folded AS integer);
 END;
 CREATE TRIGGER replace_known_sender AFTER UPDATE OF nick_folded ON message_log WHEN NEW.nick_folded!=OLD.nick_folded BEGIN
  UPDATE history_names SET uses=uses+1 WHERE typeof(NEW.nick_folded)='blob' AND id=cast(NEW.nick_folded AS integer);
  UPDATE history_names SET uses=uses-1 WHERE typeof(OLD.nick_folded)='blob' AND id=cast(OLD.nick_folded AS integer);
  DELETE FROM history_names WHERE id=cast(OLD.nick_folded AS integer) AND uses=0;
 END;
 CREATE TRIGGER remove_known_sender AFTER DELETE ON message_log BEGIN
  UPDATE history_names SET uses=uses-1 WHERE typeof(OLD.nick)='blob' AND id=cast(OLD.nick AS integer);
  UPDATE history_names SET uses=uses-1 WHERE typeof(OLD.kind)='blob' AND id=cast(OLD.kind AS integer);
  UPDATE history_names SET uses=uses-1 WHERE typeof(OLD.nick_folded)='blob' AND id=cast(OLD.nick_folded AS integer);
  DELETE FROM history_names WHERE id IN (cast(OLD.nick AS integer),cast(OLD.kind AS integer),cast(OLD.nick_folded AS integer)) AND uses=0;
 END;
`

const useSharedNames = `UPDATE message_log SET
  nick=CASE WHEN block_id IS NOT NULL THEN coalesce((SELECT cast(id AS blob) FROM history_names WHERE name=nick),nick) ELSE nick END,
  nick_folded=coalesce((SELECT cast(id AS blob) FROM history_names WHERE name=nick_folded),nick_folded),
  kind=CASE WHEN block_id IS NOT NULL THEN coalesce((SELECT cast(id AS blob) FROM history_names WHERE name=kind),kind) ELSE kind END;
`

func shareLabels(ctx context.Context, db *sql.DB) error {
	_, err := db.ExecContext(ctx, `
 DROP TRIGGER IF EXISTS count_known_sender;
 DROP TRIGGER IF EXISTS replace_known_sender;
 DROP TRIGGER IF EXISTS remove_known_sender;
 DROP INDEX messages_buffer_nick;
 DROP INDEX messages_nick;
 DROP INDEX messages_buffer;
 WITH sample AS MATERIALIZED (
 SELECT nick,nick_folded,kind FROM message_log WHERE block_id IS NOT NULL ORDER BY id DESC LIMIT 65536)
 INSERT OR IGNORE INTO history_names(name) SELECT val FROM (
 SELECT nick AS val FROM sample WHERE typeof(nick)='text' UNION ALL
 SELECT nick_folded FROM sample WHERE typeof(nick_folded)='text' UNION ALL
 SELECT kind FROM sample WHERE typeof(kind)='text')
 GROUP BY val HAVING count(*)>=16 ORDER BY count(*) DESC,val LIMIT (SELECT max(0,8192-count(*)) FROM history_names);
`+useSharedNames+` CREATE INDEX messages_buffer ON message_log(buffer_id);
 CREATE INDEX messages_buffer_nick ON message_log(buffer_id,nick_folded);
 CREATE INDEX messages_nick ON message_log(nick_folded);
`+trackNames)
	if err != nil {
		return fmt.Errorf("share repeated message labels: %w", err)
	}
	return checkLabels(ctx, db, true)
}

func checkLabels(ctx context.Context, db *sql.DB, recount bool) error {
	var entries, tracking int
	if err := db.QueryRowContext(ctx, `SELECT count(*),(SELECT count(*) FROM sqlite_schema WHERE type='trigger' AND tbl_name='message_log' AND name IN ('count_known_sender','replace_known_sender','remove_known_sender')) FROM history_names`).Scan(&entries, &tracking); err != nil {
		return fmt.Errorf("read label directory: %w", err)
	}
	if entries > 8192 || entries > 0 && tracking != 3 {
		return errors.New("inconsistent history name directory")
	}
	if entries == 0 {
		var broken bool
		if err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM message_log WHERE typeof(nick)!='text' OR typeof(nick_folded)!='text' OR typeof(kind)!='text')`).Scan(&broken); err != nil {
			return fmt.Errorf("check plain message labels: %w", err)
		}
		if broken {
			return errors.New("missing history name directory")
		}
		return nil
	}
	counts, err := countLabels(ctx, db, entries)
	if err != nil {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("check history names: %w", err)
	}
	defer rollback(tx)
	for id, n := range counts {
		if recount {
			if _, err := tx.ExecContext(ctx, "UPDATE history_names SET uses=? WHERE id=?", n, id); err != nil {
				return fmt.Errorf("count history names: %w", err)
			}
		} else {
			var existing int64
			if err := tx.QueryRowContext(ctx, "SELECT uses FROM history_names WHERE id=?", id).Scan(&existing); err != nil {
				return fmt.Errorf("check history name %d: %w", id, err)
			}
			if n != existing || existing < 1 {
				return fmt.Errorf("history name %d has an inconsistent reference count", id)
			}
		}
	}
	if recount {
		if _, err := tx.ExecContext(ctx, "DELETE FROM history_names WHERE uses=0"); err != nil {
			return fmt.Errorf("remove unused history names: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("finish history name counts: %w", err)
	}
	return nil
}

func countLabels(ctx context.Context, db *sql.DB, entries int) (map[int64]int64, error) {
	names, err := db.QueryContext(ctx, "SELECT id,name FROM history_names")
	if err != nil {
		return nil, fmt.Errorf("read shared labels: %w", err)
	}
	counts := make(map[int64]int64, entries)
	keys := make(map[string]int64, entries)
	folded := make(map[string]bool, entries)
	defer names.Close()
	for names.Next() {
		var id int64
		var name string
		if err := names.Scan(&id, &name); err != nil {
			return nil, fmt.Errorf("read a shared label: %w", err)
		}
		if id < 1 {
			return nil, errors.New("invalid history name identifier")
		}
		keys[strconv.FormatInt(id, 10)] = id
		counts[id] = 0
		folded[name] = true
	}
	if err := names.Err(); err != nil {
		return nil, fmt.Errorf("list shared labels: %w", err)
	}
	rows, err := db.QueryContext(ctx, "SELECT nick,nick_folded,kind FROM message_log")
	if err != nil {
		return nil, fmt.Errorf("read label references: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var names [3]any
		if err := rows.Scan(&names[0], &names[1], &names[2]); err != nil {
			return nil, fmt.Errorf("read a message label: %w", err)
		}
		for i, name := range names {
			switch value := name.(type) {
			case string:
				if i == 1 && folded[value] {
					return nil, errors.New("inconsistent sender lookup key")
				}
			case []byte:
				id, ok := keys[string(value)]
				if !ok {
					return nil, errors.New("missing shared message label")
				}
				counts[id]++
			default:
				return nil, errors.New("invalid message label")
			}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("scan message labels: %w", err)
	}
	return counts, nil
}
