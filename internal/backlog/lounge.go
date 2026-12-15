package backlog

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"unicode/utf8"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/lounge/logs"
)

type LoungeSelectionError struct {
	Networks   map[string]int
	Unassigned int64
}

func (e *LoungeSelectionError) Error() string {
	return "choose a network UUID from The Lounge history with --network"
}

type loungeLog struct {
	tx    *sql.Tx
	uuid  string
	hasID bool
	names map[int64][]string
}

func OpenLounge(ctx context.Context, path, uuid string) (*Snapshot, error) {
	return sqliteSnapshot(ctx, path, "The Lounge", []string{"messages"}, func(tx *sql.Tx) (*Snapshot, error) {
		choices, err := loungeNetworks(ctx, tx)
		if err != nil {
			return nil, err
		}
		if choices.Networks[uuid] == 0 {
			return nil, choices
		}
		hasID, err := logs.HasMessageID(ctx, tx)
		if err != nil {
			return nil, err
		}
		src := &loungeLog{tx: tx, uuid: uuid, hasID: hasID, names: make(map[int64][]string)}
		archive := history.Archive{Format: "thelounge", UUID: uuid, Name: uuid, Unassigned: choices.Unassigned}
		for id, n := range choices.Networks {
			if id != uuid {
				archive.OtherNetworks += int64(n)
			}
		}
		if err := src.conversations(ctx, &archive); err != nil {
			return nil, err
		}
		if len(archive.Rooms) == 0 {
			return nil, fmt.Errorf("all %d rows in this network have missing or invalid conversation names", choices.Networks[uuid])
		}
		return &Snapshot{Archive: archive, ArchiveSource: src}, nil
	})
}

func loungeNetworks(ctx context.Context, tx *sql.Tx) (*LoungeSelectionError, error) {
	rows, err := tx.QueryContext(ctx, `SELECT CASE WHEN typeof(network)='text' AND length(CAST(network AS BLOB))<=255 THEN network END,count(*)
 FROM messages GROUP BY network COLLATE BINARY`)
	if err != nil {
		return nil, fmt.Errorf("read The Lounge network list: %w", err)
	}
	defer rows.Close()
	choices := &LoungeSelectionError{Networks: make(map[string]int)}
	for rows.Next() {
		var id sql.NullString
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		if id.String == "" || !validText(id.String) || !utf8.ValidString(id.String) {
			choices.Unassigned += int64(n)
			continue
		}
		choices.Networks[id.String] = n
	}
	return choices, rows.Err()
}

func (s *loungeLog) conversations(ctx context.Context, a *history.Archive) error {
	rows, err := s.tx.QueryContext(ctx, `SELECT CASE WHEN typeof(channel)='text' AND length(CAST(channel AS BLOB))<=1024 THEN channel END,
 count(*),min(rowid),min(rowid) FILTER (WHERE type IS 'notice'),min(rowid) FILTER (WHERE type IS NOT 'notice')
 FROM messages WHERE network=? COLLATE BINARY GROUP BY channel COLLATE BINARY ORDER BY channel COLLATE BINARY`, s.uuid)
	if err != nil {
		return fmt.Errorf("read The Lounge conversations: %w", err)
	}
	defer rows.Close()
	rooms := make(map[string]int64)
	add := func(id int64, name, alias string) {
		folded := domain.Fold(name)
		target, found := rooms[folded]
		if !found {
			target = id
			rooms[folded] = id
			a.Rooms = append(a.Rooms, history.ArchiveRoom{ID: id, Name: name, Kind: roomKind(name)})
		}
		s.names[target] = append(s.names[target], alias)
	}
	for rows.Next() {
		var name sql.NullString
		var n, first int64
		var notice, other sql.NullInt64
		if err := rows.Scan(&name, &n, &first, &notice, &other); err != nil {
			return err
		}
		channel := name.String
		if channel == "" || !validText(channel) || !utf8.ValidString(channel) {
			a.Unassigned += n
			continue
		}
		if domain.IsChannelName(channel) || channel == domain.ServerBufferName {
			add(first, channel, channel)
			continue
		}
		if other.Valid {
			add(other.Int64, channel, channel)
		}
		if notice.Valid {
			add(notice.Int64, domain.ServerBufferName, channel)
		}
	}
	return rows.Err()
}

func (s *loungeLog) ReadRoom(ctx context.Context, room history.ArchiveRoom, yield func(history.ArchiveLine) error) error {
	aliases := s.names[room.ID]
	if len(aliases) == 0 {
		return errors.New("unknown The Lounge conversation")
	}
	const fields = `SELECT rowid,CASE WHEN typeof(time)='integer' THEN time END,
 CASE WHEN length(CAST(type AS BLOB))<=64 THEN type END,
 CASE WHEN length(CAST(msg AS BLOB))<=1048576 THEN msg END,`
	const network = " FROM messages WHERE network=? COLLATE BINARY AND "
	query := fields + "''" + network
	if s.hasID {
		query = fields + logs.MessageID + network
	}
	arg := aliases[0]
	if len(aliases) == 1 {
		query += "channel=? COLLATE BINARY"
	} else {
		names, err := json.Marshal(aliases)
		if err != nil {
			return err
		}
		query += "channel COLLATE BINARY IN (SELECT value FROM json_each(?))"
		arg = string(names)
	}
	switch room.Kind {
	case domain.BufferChannel:
	case domain.BufferQuery:
		query += " AND type IS NOT 'notice'"
	case domain.BufferServer:
		query += " AND (type IS 'notice' OR channel='*')"
	}
	query += " ORDER BY time,rowid"
	rows, err := s.tx.QueryContext(ctx, query, s.uuid, arg)
	if err != nil {
		return fmt.Errorf("read The Lounge messages: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var line history.ArchiveLine
		var at sql.NullInt64
		var kind, body sql.NullString
		var msgid string
		if err := rows.Scan(&line.ID, &at, &kind, &body, &msgid); err != nil {
			return err
		}
		if at.Valid && body.Valid {
			draft, known, _ := logs.Decode(kind.String, body.String, msgid)
			if known && validText(draft.Nick) && validText(draft.Text) {
				line.Draft = draft
				line.Time = domain.UnixMilli(at.Int64)
				if len(line.MsgID) > 512 || !validText(line.MsgID) {
					line.MsgID = ""
				}
				if room.Kind == domain.BufferServer {
					line.Highlight = false
				}
				if line.Kind == domain.KindMode {
					archiveMode(&line)
				}
			}
		}
		if err := yield(line); err != nil {
			return err
		}
	}
	return rows.Err()
}
