package backlog

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/ircconn"
	"github.com/s0up4200/blabbrr/internal/mentions"
)

const (
	sojuTime  = "2006-01-02T15:04:05.000Z"
	sojuRooms = `,r.timestamp
 FROM MessageTarget t JOIN Network n ON n.id=t.network
 LEFT JOIN ReadReceipt r ON r.network=t.network AND r.target=t.target
 WHERE n.id=? AND n.user=? ORDER BY t.id`
)

type soju struct {
	tx            *sql.Tx
	user, network int64
	nick          string
}

func OpenSoju(ctx context.Context, path string, selection Selection) (*Snapshot, error) {
	return sqliteSnapshot(ctx, path, "soju", []string{"User", "Network", "MessageTarget", "Message", "ReadReceipt"}, func(tx *sql.Tx) (*Snapshot, error) {
		account, err := choose(ctx, tx, "user", "SELECT id,username FROM User ORDER BY id", selection.User)
		if err != nil {
			return nil, err
		}
		network, err := choose(ctx, tx, "network", "SELECT id,coalesce(name,'') FROM Network WHERE user=? ORDER BY id", selection.Network, account.ID)
		if err != nil {
			return nil, err
		}
		archive := history.Archive{Format: "soju", Owner: account.ID, Network: network.ID, Name: network.Name}
		if archive.Name == "" {
			archive.Name = fmt.Sprintf("soju %d", network.ID)
		}
		err = tx.QueryRowContext(ctx, `SELECT coalesce(nullif(n.nick,''),nullif(u.nick,''),u.username)
 FROM Network n JOIN User u ON u.id=n.user WHERE n.id=? AND n.user=?`, network.ID, account.ID).Scan(&archive.Nick)
		if err != nil {
			return nil, fmt.Errorf("read soju network: %w", err)
		}
		source := &soju{tx: tx, user: archive.Owner, network: archive.Network, nick: archive.Nick}
		query := "SELECT t.id,t.target,0" + sojuRooms
		if muted, err := sojuMutes(ctx, tx); err != nil {
			return nil, err
		} else if muted {
			query = "SELECT t.id,t.target,t.muted" + sojuRooms
		}
		rows, err := tx.QueryContext(ctx, query, network.ID, account.ID)
		if err != nil {
			return nil, fmt.Errorf("read soju conversation list: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var room history.ArchiveRoom
			var read sql.NullString
			if err := rows.Scan(&room.ID, &room.Name, &room.Muted, &read); err != nil {
				return nil, err
			}
			room.Kind = roomKind(room.Name)
			if read.Valid {
				when, err := time.Parse(sojuTime, read.String)
				if err != nil {
					return nil, fmt.Errorf("invalid read time for conversation %d", room.ID)
				}
				upto := domain.UnixMilli(when.UnixMilli())
				room.ReadBefore = &upto
			}
			archive.Rooms = append(archive.Rooms, room)
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
		return &Snapshot{Archive: archive, ArchiveSource: source}, nil
	})
}

func sojuMutes(ctx context.Context, tx *sql.Tx) (bool, error) {
	var mutes bool
	err := tx.QueryRowContext(ctx, "SELECT count(*) FROM pragma_table_info('MessageTarget') WHERE name='muted'").Scan(&mutes)
	if err != nil {
		return false, fmt.Errorf("read soju conversation columns: %w", err)
	}
	return mutes, nil
}

func (s *soju) ReadRoom(ctx context.Context, room history.ArchiveRoom, yield func(history.ArchiveLine) error) error {
	rows, err := s.tx.QueryContext(ctx, `SELECT m.id,m.time,CASE WHEN length(CAST(m.raw AS BLOB))<=1048576 THEN m.raw END
 FROM Message m JOIN MessageTarget t ON t.id=m.target JOIN Network n ON n.id=t.network
 WHERE m.target=? AND t.network=? AND n.user=? ORDER BY m.time,m.id`, room.ID, s.network, s.user)
	if err != nil {
		return fmt.Errorf("read soju messages: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var line history.ArchiveLine
		var stamp, raw sql.NullString
		if err := rows.Scan(&line.ID, &stamp, &raw); err != nil {
			return errors.New("invalid soju message ID or content")
		}
		if when, err := time.Parse(sojuTime, stamp.String); err == nil {
			line.Time = domain.UnixMilli(when.UnixMilli())
			if raw.Valid && validText(raw.String) {
				s.decode(&line, room, raw.String)
			}
		}
		if err := yield(line); err != nil {
			return err
		}
	}
	return rows.Err()
}

func (s *soju) decode(line *history.ArchiveLine, room history.ArchiveRoom, raw string) {
	decoded, ok := ircconn.ArchiveLine(raw, room.Name, s.nick)
	if !ok {
		return
	}
	line.Kind, line.Nick, line.Self = decoded.Kind, decoded.Nick, decoded.Self
	line.Style, line.Text, line.Origin.Aside = decoded.Style, decoded.Text, decoded.Aside
	line.AudienceUnknown = room.Kind == domain.BufferChannel && decoded.WithoutTarget(room.Name, time.UnixMilli(int64(line.Time)))
	if len(decoded.MsgID) <= 512 && validText(decoded.MsgID) {
		line.MsgID = decoded.MsgID
	}
	if line.Kind == domain.KindMode {
		archiveMode(line)
	}
	if len(decoded.ReplyTo) <= 512 && validText(decoded.ReplyTo) {
		line.Reply.MsgID = decoded.ReplyTo
	}
	if line.Kind.Conversational() && !line.Self {
		if room.Kind == domain.BufferQuery {
			line.Highlight = true
		} else if s.nick != "" {
			_, line.Highlight = mentions.Rule{}.Find(decoded.Said(), s.nick)
		}
	}
}
