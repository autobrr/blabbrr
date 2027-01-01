package backlog

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/ircconn"
)

var quasselTables = []string{"coreinfo", "quasseluser", "network", "buffer", "sender", "backlog"}

type quassel struct {
	tx            *sql.Tx
	user, network int64
	postgres      bool
	reversed      map[int64]bool
}

func OpenQuassel(ctx context.Context, path string, selection Selection) (*Snapshot, error) {
	return sqliteSnapshot(ctx, path, "Quassel", quasselTables, func(tx *sql.Tx) (*Snapshot, error) {
		return inspectQuassel(ctx, tx, selection, 32)
	})
}

func inspectQuassel(ctx context.Context, tx *sql.Tx, selection Selection, version int) (*Snapshot, error) {
	if err := quasselSchema(ctx, tx, version); err != nil {
		return nil, err
	}
	owner, err := choose(ctx, tx, "user", "SELECT userid,username FROM quasseluser ORDER BY userid", selection.User)
	if err != nil {
		return nil, err
	}
	network, err := choose(ctx, tx, "network", "SELECT networkid,networkname FROM network WHERE userid=$1 ORDER BY networkid", selection.Network, owner.ID)
	if err != nil {
		return nil, err
	}
	a := history.Archive{Format: "quassel", Owner: owner.ID, Network: network.ID, Name: network.Name, Nick: "quassel"}
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM backlog l
 LEFT JOIN buffer b ON b.bufferid=l.bufferid
 LEFT JOIN network n ON n.networkid=b.networkid AND n.userid=b.userid
 LEFT JOIN quasseluser u ON u.userid=n.userid WHERE u.userid IS NULL`).Scan(&a.Unassigned); err != nil {
		return nil, fmt.Errorf("count messages without a valid owner: %w", err)
	}
	rows, err := tx.QueryContext(ctx, `SELECT b.bufferid,b.buffername,b.buffertype,b.lastseenmsgid FROM buffer b
 JOIN network n ON n.networkid=b.networkid AND n.userid=b.userid
 WHERE b.userid=$1 AND n.networkid=$2 ORDER BY b.bufferid`, a.Owner, a.Network)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var r history.ArchiveRoom
		var kind int
		if err := rows.Scan(&r.ID, &r.Name, &kind, &r.ReadThrough); err != nil {
			return nil, err
		}
		r.Kind, r.Name = quasselKind(kind, r.Name)
		a.Rooms = append(a.Rooms, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return &Snapshot{Archive: a, ArchiveSource: &quassel{tx: tx, user: a.Owner, network: a.Network, postgres: version == 31, reversed: make(map[int64]bool)}}, nil
}

func quasselSchema(ctx context.Context, tx *sql.Tx, version int) error {
	var schema int
	if err := tx.QueryRowContext(ctx, "SELECT value FROM coreinfo WHERE key='schemaversion'").Scan(&schema); err != nil || schema != version {
		return fmt.Errorf("expected Quassel schema %d, found %d", version, schema)
	}
	return quasselLayout(ctx, tx, version)
}

func quasselKind(kind int, name string) (domain.BufferKind, string) {
	switch kind {
	case 1:
		return domain.BufferServer, domain.ServerBufferName
	case 2:
		return domain.BufferChannel, name
	case 4:
		return domain.BufferQuery, name
	}
	return "", name
}

func quasselLayout(ctx context.Context, tx *sql.Tx, version int) error {
	id, stamp, num := "INTEGER", "INTEGER", "INTEGER"
	if version == 31 {
		id, stamp, num = "INT8", "TIMESTAMP", "INT4"
	}
	for _, entry := range []struct {
		query string
		types []string
	}{
		{"SELECT messageid,time,bufferid,type,flags,senderid,senderprefixes,message FROM backlog LIMIT 0", []string{id, stamp, num, num, num, id, "TEXT", "TEXT"}},
		{"SELECT senderid,sender FROM sender LIMIT 0", []string{id, "TEXT"}},
		{"SELECT userid,username FROM quasseluser LIMIT 0", []string{num, "TEXT"}},
		{"SELECT networkid,userid,networkname FROM network LIMIT 0", []string{num, num, "TEXT"}},
		{"SELECT bufferid,userid,networkid,buffername,buffertype,lastseenmsgid FROM buffer LIMIT 0", []string{num, num, num, "TEXT", num, id}},
	} {
		if err := checkColumns(ctx, tx, version, entry.query, entry.types); err != nil {
			return err
		}
	}
	return nil
}
func checkColumns(ctx context.Context, tx *sql.Tx, version int, query string, types []string) error {
	rows, err := tx.QueryContext(ctx, query)
	if err != nil {
		return fmt.Errorf("unexpected Quassel schema %d columns: %w", version, err)
	}
	defer rows.Close()
	columns, err := rows.ColumnTypes()
	if err != nil {
		return err
	}
	for i, col := range columns {
		if want := types[i]; !strings.EqualFold(col.DatabaseTypeName(), want) {
			return fmt.Errorf("unexpected Quassel %s column. Need %s for schema %d", col.Name(), want, version)
		}
	}
	return rows.Err()
}

const quasselRoom = ` FROM backlog l JOIN buffer b ON b.bufferid=l.bufferid
 JOIN network n ON n.networkid=b.networkid AND n.userid=b.userid
 LEFT JOIN sender s ON s.senderid=l.senderid
 WHERE b.bufferid=$1 AND b.userid=$2 AND b.networkid=$3`

const quasselColumns = `SELECT l.messageid,l.time,l.type,l.flags,
 CASE WHEN length(s.sender)<=1024 THEN s.sender END,
 CASE WHEN length(l.senderprefixes)<=128 THEN l.senderprefixes END,
 CASE WHEN length(l.message)<=1048576 THEN l.message END`

const quasselLines = quasselColumns + ",l.bufferid" + quasselRoom

func (q *quassel) ReadRoom(ctx context.Context, room history.ArchiveRoom, yield func(history.ArchiveLine) error) error {
	args := []any{room.ID, q.user, q.network}
	reversed, known := q.reversed[room.ID]
	if !known {
		err := q.tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM
 (SELECT l.time > lag(l.time) OVER (ORDER BY l.messageid DESC) AS later`+quasselRoom+`) AS times WHERE later)`, args...).Scan(&reversed)
		if err != nil {
			return err
		}
		q.reversed[room.ID] = reversed
	}
	each := func(_ int64, line history.ArchiveLine) error { return yield(line) }
	if reversed {
		return q.read(ctx, quasselLines+q.byTime(), args, each)
	}
	return q.pages(ctx, quasselLines, args, each)
}

func (q *quassel) byTime() string {
	if q.postgres {
		return " ORDER BY date_trunc('milliseconds',l.time),l.messageid"
	}
	return " ORDER BY l.time,l.messageid"
}

func (q *quassel) pages(ctx context.Context, query string, args []any, yield func(int64, history.ArchiveLine) error) error {
	next := query + " AND l.messageid>$" + strconv.Itoa(len(args)+1) + " ORDER BY l.messageid LIMIT 4096"
	first := query + " ORDER BY l.messageid LIMIT 4096"
	var last int64
	for {
		count := 0
		page, params := first, args
		if last != 0 {
			page, params = next, append(slices.Clone(args), last)
		}
		err := q.read(ctx, page, params, func(room int64, line history.ArchiveLine) error {
			if line.ID <= last {
				return errors.New("expected unique positive Quassel message IDs in order")
			}
			last = line.ID
			count++
			return yield(room, line)
		})
		if err != nil || count < 4096 {
			return err
		}
	}
}

func (q *quassel) read(ctx context.Context, query string, args []any, yield func(int64, history.ArchiveLine) error) error {
	rows, err := q.tx.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var line history.ArchiveLine
		var room int64
		var stamp any
		var kind, flags sql.NullInt64
		var mask, prefixes, text sql.NullString
		if err := rows.Scan(&line.ID, &stamp, &kind, &flags, &mask, &prefixes, &text, &room); err != nil {
			return errors.New("unreadable Quassel message")
		}
		at, dated := quasselTime(stamp)
		line.Time = at
		if dated && kind.Valid && flags.Valid && mask.Valid && text.Valid && validText(mask.String) && validText(text.String) {
			nick, _, _ := strings.Cut(mask.String, "!")
			decodeQuassel(&line, kind.Int64, flags.Int64, nick, prefixes.String, text.String)
		}
		if err := yield(room, line); err != nil {
			return err
		}
	}
	return rows.Err()
}

func decodeQuassel(line *history.ArchiveLine, kind, flags int64, nick, prefixes, text string) {
	line.Self = flags&1 != 0
	line.Highlight = flags&2 != 0
	line.Nick = nick
	for _, p := range []struct {
		symbol rune
		role   domain.Role
	}{{'~', domain.RoleOwner}, {'&', domain.RoleAdmin}, {'@', domain.RoleOp}, {'%', domain.RoleHalfop}, {'+', domain.RoleVoice}} {
		if strings.ContainsRune(prefixes, p.symbol) {
			line.Role = p.role
			break
		}
	}
	switch kind {
	case 1:
		line.Kind = domain.KindMessage
	case 2, 1024, 2048, 131072:
		line.Kind = domain.KindNotice
	case 4:
		line.Kind = domain.KindAction
	case 8:
		line.Kind = domain.KindNick
	case 16:
		line.Kind = domain.KindMode
		modes, args, has := strings.Cut(text, " ")
		if has && !strings.HasPrefix(modes, "+") && !strings.HasPrefix(modes, "-") {
			text = args
		}
		line.Text = ircconn.Plain(text)
		archiveMode(line)
		return
	case 32:
		line.Kind = domain.KindJoin
		text = ""
	case 64:
		line.Kind = domain.KindPart
	case 128, 512:
		line.Kind = domain.KindQuit
	case 256:
		line.Kind = domain.KindKick
	case 4096:
		line.Kind = domain.KindError
	case 16384:
		line.Kind = domain.KindTopic
	case 32768, 65536:
		list := strings.Split(text, "#:#")
		if len(list) < 2 {
			return
		}
		users := list[:len(list)-1]
		for i, who := range users {
			users[i], _, _ = strings.Cut(who, "!")
		}
		line.Nick = strings.Join(users, ", ")
		text = list[len(list)-1]
		line.Kind = domain.KindQuit
		if kind == 32768 {
			line.Kind = domain.KindJoin
		}
	default:
		return
	}
	if line.Kind.Conversational() || line.Kind == domain.KindTopic {
		line.Text, line.Style = ircconn.Styled(text)
	} else {
		line.Text = ircconn.Plain(text)
	}
}
