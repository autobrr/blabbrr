package history

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
)

const (
	unreadCountCap   = 1000
	maxPageSize      = 400
	newestPossibleID = domain.MessageID(1 << 62)
)

const (
	mentionsExcluded = `coalesce(mentions_excluded, kind = 'server')`
	excludedRooms    = `(SELECT id FROM buffers WHERE ` + mentionsExcluded + `)`
	leftOut          = `(m.buffer_id IN ` + excludedRooms + ` AND m.command IS NOT 'INVITE')`
)

var messageSelect = fmt.Sprintf(`SELECT m.id, m.buffer_id, m.ts, `+messageKind+`, `+messageNick+`, coalesce(m.text,''),
	CASE WHEN m.flags & %[1]d != 0 AND `+leftOut+` THEN m.flags & ~%[1]d ELSE m.flags END,
	coalesce(m.client_tag, ''), coalesce(m.reply_to, 0), coalesce(m.reply_kind, ''), m.reply_lead,
	coalesce(r.speaker, `+originalNick+`, ''), coalesce(substr(`+originalText+`, r.cut + 1, 160), ''), coalesce(m.style,''), coalesce(m.role, ''),
	coalesce(m.speaker, ''), m.cut,r.id IS NULL,coalesce(m.block_id,0),
	coalesce(m.msgid, ''), coalesce(m.userhost, ''), coalesce(m.account, ''), coalesce(m.command, ''), coalesce(m.reply_msgid, ''), coalesce(m.echoed_ts, 0), coalesce(m.echoed_after, 0)`, flagHighlight)

const replyJoin = ` LEFT JOIN message_log r ON r.id = m.reply_to AND r.buffer_id = m.buffer_id`
const messageFrom = ` FROM message_log m` + replyJoin

type queryer interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

type cursorKind int

const (
	cursorLatest cursorKind = iota
	cursorBefore
	cursorAfter
	cursorAround
	cursorUnread
)

type Cursor struct {
	kind cursorKind
	id   domain.MessageID
}

func Latest() Cursor                            { return Cursor{kind: cursorLatest} }
func Before(id domain.MessageID) Cursor         { return Cursor{kind: cursorBefore, id: id} }
func After(id domain.MessageID) Cursor          { return Cursor{kind: cursorAfter, id: id} }
func Around(id domain.MessageID) Cursor         { return Cursor{kind: cursorAround, id: id} }
func UnreadBoundary(id domain.MessageID) Cursor { return Cursor{kind: cursorUnread, id: id} }

type Page struct {
	Messages  []domain.Message `json:"messages"`
	HasOlder  bool             `json:"hasOlder"`
	HasNewer  bool             `json:"hasNewer"`
	OlderTime domain.UnixMilli `json:"olderTs,omitzero"`
	Head      domain.MessageID `json:"head"`
}

const bufferFrom = ` FROM buffers b JOIN networks n ON n.id = b.network_id AND NOT b.deleting`

var mentionsInBuffer = fmt.Sprintf(`CASE WHEN b.kind = 'query' AND b.id IN `+excludedRooms+` THEN 0
	ELSE (SELECT count(*) FROM (SELECT 1 FROM message_log m WHERE m.buffer_id = b.id AND m.id > max(b.read_upto, b.mentions_upto) AND m.flags & %d != 0 AND m.flags & %d = 0 AND NOT `+leftOut+` LIMIT %d)) END`, flagHighlight, flagMentionRead, unreadCountCap)

var readMentionsInBuffer = fmt.Sprintf(`(SELECT json_group_array(id ORDER BY id) FROM message_log WHERE buffer_id = b.id AND id > max(b.read_upto, b.mentions_upto) AND flags & %d != 0 AND flags & %d != 0)`, flagHighlight, flagMentionRead)

// A room without chat lowers the average that SQLite keeps for messages_buffer.
// Without INDEXED BY it then picks that index and reads every counted message.
var unreadInBuffer = fmt.Sprintf(`CASE WHEN EXISTS (SELECT 1 FROM message_log WHERE buffer_id = b.id AND id > b.read_upto AND flags & %[3]d != 0 AND (id <= b.mentions_upto OR flags & %[4]d != 0))
	THEN (SELECT count(*) FROM (SELECT 1 FROM message_log WHERE buffer_id = b.id AND id > b.read_upto AND flags & %[1]d = %[2]d AND (id > b.mentions_upto OR flags & %[3]d = 0) AND flags & %[4]d = 0 LIMIT %[5]d))
	ELSE (SELECT count(*) FROM (SELECT 1 FROM message_log INDEXED BY messages_unread WHERE buffer_id = b.id AND id > b.read_upto AND flags & %[1]d = %[2]d LIMIT %[5]d)) END`,
	flagConversational|flagSelf, flagConversational, flagHighlight, flagMentionRead, unreadCountCap)

var bufferSelect = fmt.Sprintf(`SELECT b.id, b.network_id, b.name, b.kind, b.muted OR n.muted, b.muted_until, b.pinned, b.position, b.closed, b.read_upto, b.mentions_upto, b.read_version, b.state_version,
	coalesce((SELECT max(id) FROM message_log WHERE buffer_id = b.id), 0),
	CASE WHEN b.kind = 'query' THEN coalesce((SELECT ts FROM message_log WHERE id = (SELECT max(id) FROM message_log WHERE buffer_id = b.id)), 0) ELSE 0 END,
	%s,
	%s,
	%s,
	b.topic, b.topic_style, b.topic_by, b.topic_at, b.previews,b.history_version,b.added_version,b.expired_through,
	coalesce(b.mentions_excluded, b.kind = 'server'), b.mentions_version, b.mentions_through`,
	unreadInBuffer, mentionsInBuffer, readMentionsInBuffer) + bufferFrom

func (r *Reader) UnreadMentions(ctx context.Context) (int, error) {
	var total int
	err := r.db.QueryRowContext(ctx, `SELECT coalesce(sum(`+mentionsInBuffer+`), 0)`+bufferFrom+
		` WHERE NOT b.muted AND NOT n.muted AND b.muted_until <= ?`, time.Now().UnixMilli()).Scan(&total)
	if err != nil {
		return 0, fmt.Errorf("count unread mentions: %w", err)
	}
	return total, nil
}

func (r *Reader) MentionRead(ctx context.Context, id domain.MessageID) (bool, error) {
	var read bool
	if err := r.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM message_log WHERE id = ? AND flags & ? != 0)`, id, flagMentionRead).Scan(&read); err != nil {
		return false, fmt.Errorf("load mention %d: %w", id, err)
	}
	return read, nil
}

func (r *Reader) Buffers(ctx context.Context) ([]domain.Buffer, error) {
	return listBuffers(ctx, r.db, ` ORDER BY b.network_id, b.kind = 'server' DESC, b.folded`)
}

func listBuffers(ctx context.Context, db queryer, suffix string, args ...any) ([]domain.Buffer, error) {
	rows, err := db.QueryContext(ctx, bufferSelect+suffix, args...)
	if err != nil {
		return nil, fmt.Errorf("list buffers: %w", err)
	}
	buffers, err := collect(rows, func(rows *sql.Rows) (domain.Buffer, error) { return scanBuffer(rows) })
	if err != nil {
		return nil, fmt.Errorf("list buffers: %w", err)
	}
	if buffers == nil {
		return []domain.Buffer{}, nil
	}
	return buffers, nil
}

func (r *Reader) BufferName(ctx context.Context, network domain.NetworkID, name string) (string, error) {
	var stored string
	err := r.db.QueryRowContext(ctx, `SELECT name FROM buffers WHERE network_id = ? AND folded = ?`, network, domain.Fold(name)).Scan(&stored)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("load buffer name: %w", err)
	}
	return stored, nil
}

func (r *Reader) OpenQuery(ctx context.Context, network domain.NetworkID, nick string) (domain.BufferID, bool, error) {
	var id domain.BufferID
	err := r.db.QueryRowContext(ctx, `SELECT id FROM buffers WHERE network_id = ? AND folded = ? AND kind = ? AND NOT closed AND NOT deleting`, network, domain.Fold(nick), domain.BufferQuery).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("find open private chat %q: %w", nick, err)
	}
	return id, true, nil
}

func (r *Reader) BufferMeta(ctx context.Context, id domain.BufferID) (domain.Buffer, error) {
	buffer := domain.Buffer{ID: id}
	err := r.db.QueryRowContext(ctx, `SELECT b.network_id, b.name, b.kind, b.previews, b.closed, b.muted OR n.muted, b.muted_until, b.read_upto, b.mentions_upto,
			coalesce(b.mentions_excluded, b.kind = 'server'), b.mentions_through`+bufferFrom+` WHERE b.id = ?`, id).
		Scan(&buffer.Network, &buffer.Name, &buffer.Kind, &buffer.Previews, &buffer.Closed, &buffer.Muted, &buffer.MutedUntil, &buffer.ReadUpTo, &buffer.MentionsUpTo, &buffer.MentionsExcluded, &buffer.MentionsThrough)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Buffer{}, ErrNotFound
	}
	if err != nil {
		return domain.Buffer{}, fmt.Errorf("load buffer metadata %d: %w", id, err)
	}
	buffer.Muted = buffer.Muted || buffer.MutedUntil > domain.UnixMilli(time.Now().UnixMilli())
	return buffer, nil
}

func (r *Reader) Bookmarks(ctx context.Context) ([]domain.MessageID, error) {
	rows, err := r.db.QueryContext(ctx, fmt.Sprintf(`SELECT m.id FROM message_log m WHERE m.flags & %d != 0 AND `+liveRooms+` ORDER BY m.id`, flagBookmark))
	if err != nil {
		return nil, fmt.Errorf("list bookmarks: %w", err)
	}
	return collect(rows, func(rows *sql.Rows) (domain.MessageID, error) {
		var id domain.MessageID
		return id, rows.Scan(&id)
	})
}

func (r *Reader) Buffer(ctx context.Context, id domain.BufferID) (domain.Buffer, error) {
	return loadBuffer(ctx, r.db, id)
}

func (r *Reader) Head(ctx context.Context) (domain.MessageID, error) {
	return appendHead(ctx, r.db)
}

func appendHead(ctx context.Context, db queryer) (domain.MessageID, error) {
	var head domain.MessageID
	if err := db.QueryRowContext(ctx, `SELECT coalesce((SELECT seq FROM sqlite_sequence WHERE name='message_log'),0)`).Scan(&head); err != nil {
		return 0, fmt.Errorf("read head: %w", err)
	}
	return head, nil
}

func (r *Reader) Message(ctx context.Context, id domain.MessageID) (domain.Message, error) {
	messages, err := queryMessages(ctx, r.db, messageSelect+messageFrom+` WHERE m.id = ? AND `+liveRooms, id)
	if err != nil {
		return domain.Message{}, err
	}
	if len(messages) == 0 {
		return domain.Message{}, ErrNotFound
	}
	return messages[0], nil
}

var byClientTag = messageSelect + messageFrom + ` WHERE (m.client_tag = ? OR m.client_tag GLOB ?) AND ` + liveRooms + ` ORDER BY m.id`

func (r *Reader) ByClientTag(ctx context.Context, tag string) ([]domain.Message, error) {
	if tag == "" {
		return nil, nil
	}
	return queryMessages(ctx, r.db, byClientTag, tag, tag+"#[0-9]*")
}

func (r *Reader) DeletedClientTag(ctx context.Context, tag string) (bool, error) {
	var deleted bool
	err := r.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM message_log m JOIN buffers b ON b.id = m.buffer_id WHERE m.client_tag = ? AND b.deleting)`, tag).Scan(&deleted)
	if err != nil {
		return false, fmt.Errorf("look up a client tag among deleted messages: %w", err)
	}
	return deleted, nil
}

func (r *Reader) Distance(ctx context.Context, target domain.Message, limit int) (int, error) {
	var count int
	err := r.db.QueryRowContext(ctx,
		`SELECT count(*) FROM (SELECT 1 FROM message_log WHERE buffer_id = ? AND id > ? AND flags & ? != 0 LIMIT ?)`,
		target.Buffer, target.ID, flagConversational, limit).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("measure reply distance: %w", err)
	}
	return count, nil
}

func (r *Reader) Page(ctx context.Context, buffer domain.BufferID, cursor Cursor, limit int) (Page, error) {
	limit = min(max(limit, 1), maxPageSize)
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return Page{}, fmt.Errorf("open history page: %w", err)
	}
	defer rollback(tx)
	head, err := appendHead(ctx, tx)
	if err != nil {
		return Page{}, err
	}
	var deleting bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM buffers WHERE id = ? AND deleting)`, buffer).Scan(&deleting); err != nil {
		return Page{}, fmt.Errorf("check the conversation of a history page: %w", err)
	}
	if deleting {
		return Page{}, ErrNotFound
	}
	var messages []domain.Message
	switch cursor.kind {
	case cursorLatest:
		messages, err = older(ctx, tx, buffer, newestPossibleID, limit)
	case cursorBefore:
		messages, err = older(ctx, tx, buffer, cursor.id, limit)
	case cursorAfter:
		messages, err = newer(ctx, tx, buffer, cursor.id, limit)
	case cursorAround, cursorUnread:
		messages, err = around(ctx, tx, buffer, cursor, limit)
	}
	if err != nil {
		return Page{}, err
	}
	if len(messages) == 0 {
		return Page{Messages: []domain.Message{}, Head: head}, nil
	}
	page := Page{Messages: messages, Head: head}
	precedes, err := older(ctx, tx, buffer, messages[0].ID, 1)
	if err != nil {
		return Page{}, err
	}
	if len(precedes) > 0 {
		page.HasOlder = true
		page.OlderTime = precedes[0].Time
	}
	err = tx.QueryRowContext(ctx,
		`SELECT EXISTS (SELECT 1 FROM message_log WHERE buffer_id = ? AND id > ?)`, buffer, messages[len(messages)-1].ID).Scan(&page.HasNewer)
	if err != nil {
		return Page{}, fmt.Errorf("probe newer messages: %w", err)
	}
	return page, nil
}

func older(ctx context.Context, tx queryer, buffer domain.BufferID, before domain.MessageID, limit int) ([]domain.Message, error) {
	messages, err := queryMessages(ctx, tx,
		messageSelect+messageFrom+` WHERE m.buffer_id = ? AND m.id < ? ORDER BY m.id DESC LIMIT ?`, buffer, before, limit)
	slices.Reverse(messages)
	return messages, err
}

func newer(ctx context.Context, tx queryer, buffer domain.BufferID, after domain.MessageID, limit int) ([]domain.Message, error) {
	return queryMessages(ctx, tx,
		messageSelect+messageFrom+` WHERE m.buffer_id = ? AND m.id > ? ORDER BY m.id LIMIT ?`, buffer, after, limit)
}

func around(ctx context.Context, tx queryer, buffer domain.BufferID, cursor Cursor, limit int) ([]domain.Message, error) {
	target := cursor.id
	half := max(limit/2, 1)
	before, err := older(ctx, tx, buffer, target+1, half)
	if err != nil {
		return nil, err
	}
	if cursor.kind == cursorAround && (len(before) == 0 || before[len(before)-1].ID != target) {
		return nil, ErrNotFound
	}
	after, err := newer(ctx, tx, buffer, target, half)
	if err != nil {
		return nil, err
	}
	return append(before, after...), nil
}

func (r *Reader) Since(ctx context.Context, after domain.MessageID, limit int) ([]domain.Message, bool, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, false, fmt.Errorf("open replay: %w", err)
	}
	defer rollback(tx)
	var gap bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM buffers WHERE expired_through>?)`, after).Scan(&gap); err != nil {
		return nil, false, fmt.Errorf("check retained history: %w", err)
	}
	if gap {
		return nil, false, nil
	}
	reserved, err := reservedAfter(ctx, tx, after)
	if err != nil {
		return nil, false, err
	}
	var messages []domain.Message
	for _, skipped := range append(reserved, idRange{first: newestPossibleID}) {
		missed, err := queryMessages(ctx, tx, messageSelect+messageFrom+` WHERE m.id > ? AND m.id < ? AND `+liveRooms+` ORDER BY m.id LIMIT ?`,
			after, skipped.first, limit+1-len(messages))
		if err != nil {
			return nil, false, err
		}
		messages = append(messages, missed...)
		if len(messages) > limit {
			return nil, false, nil
		}
		after = skipped.last
	}
	return messages, true, nil
}

var mentionsBefore = messageSelect + messageFrom + ` WHERE m.flags & ? != 0 AND m.id < ? AND ` + liveRooms + ` AND NOT ` + leftOut + ` ORDER BY m.id DESC LIMIT ?`

func (r *Reader) Mentions(ctx context.Context, before domain.MessageID, limit int) ([]domain.Message, error) {
	if before <= 0 {
		before = newestPossibleID
	}
	limit = min(max(limit, 1), maxPageSize)
	return queryMessages(ctx, r.db, mentionsBefore, flagHighlight, before, limit)
}

func loadBuffer(ctx context.Context, db queryer, id domain.BufferID) (domain.Buffer, error) {
	return scanBuffer(db.QueryRowContext(ctx, bufferSelect+` WHERE b.id = ?`, id))
}

func scanBuffer(row interface{ Scan(...any) error }) (domain.Buffer, error) {
	var buffer domain.Buffer
	var kind, topicStyle, previews, readMentions string
	err := row.Scan(&buffer.ID, &buffer.Network, &buffer.Name, &kind, &buffer.Muted, &buffer.MutedUntil, &buffer.Pinned, &buffer.Position, &buffer.Closed, &buffer.ReadUpTo, &buffer.MentionsUpTo, &buffer.ReadVersion, &buffer.StateVersion, &buffer.Newest, &buffer.NewestAt, &buffer.Unread, &buffer.Mentions, &readMentions,
		&buffer.Topic.Text, &topicStyle, &buffer.Topic.By, &buffer.Topic.At, &previews, &buffer.HistoryVersion, &buffer.HistoryAdded, &buffer.ExpiredThrough,
		&buffer.MentionsExcluded, &buffer.MentionsVersion, &buffer.MentionsThrough)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Buffer{}, ErrNotFound
	}
	if err != nil {
		return domain.Buffer{}, fmt.Errorf("load buffer: %w", err)
	}
	if err := json.Unmarshal([]byte(readMentions), &buffer.ReadMentions); err != nil {
		return domain.Buffer{}, fmt.Errorf("load read mentions: %w", err)
	}
	if buffer.ExpiredThrough > 0 && buffer.ExpiredThrough < buffer.MentionsThrough {
		buffer.RemovedThrough, buffer.ExpiredThrough = buffer.ExpiredThrough, buffer.MentionsThrough
	}
	buffer.Muted = buffer.Muted || buffer.MutedUntil > domain.UnixMilli(time.Now().UnixMilli())
	buffer.Kind = domain.BufferKind(kind)
	buffer.Previews = domain.PreviewChoice(previews)
	if topicStyle != "" && json.Unmarshal([]byte(topicStyle), &buffer.Topic.Style) != nil {
		buffer.Topic.Style = nil
	}
	return buffer, nil
}

func queryMessages(ctx context.Context, db queryer, query string, args ...any) ([]domain.Message, error) {
	if pool, ok := db.(*sql.DB); ok {
		tx, err := pool.BeginTx(ctx, nil)
		if err != nil {
			return nil, fmt.Errorf("open message snapshot: %w", err)
		}
		defer rollback(tx)
		db = tx
	}
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("query messages: %w", err)
	}
	var pending pagePayloads
	var messages []domain.Message
	defer rows.Close()
	for rows.Next() {
		message, err := pending.scan(rows, len(messages))
		if err != nil {
			return nil, fmt.Errorf("query messages: %w", err)
		}
		messages = append(messages, message)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("query messages: %w", err)
	}
	if len(pending) > 0 {
		if err := pending.fill(ctx, db, messages); err != nil {
			return nil, err
		}
	}
	return messages, nil
}

func (pending *pagePayloads) scan(rows *sql.Rows, index int) (domain.Message, error) {
	var (
		message      domain.Message
		kind         string
		flags        int
		replyTo      domain.MessageID
		replyKind    string
		replyLead    int
		replyNick    string
		replySnippet string
		replyMissing bool
		block        int64
		style        []byte
		role         string
		speaker      string
		cut          int
	)
	err := rows.Scan(&message.ID, &message.Buffer, &message.Time, &kind, &message.Nick, &message.Text, &flags,
		&message.ClientTag, &replyTo, &replyKind, &replyLead, &replyNick, &replySnippet, &style, &role, &speaker, &cut, &replyMissing, &block,
		&message.MsgID, &message.Origin.User, &message.Origin.Account, &message.Origin.Command, &message.Origin.ReplyTo, &message.Echoed.At, &message.Echoed.After)
	if err != nil {
		return domain.Message{}, err
	}
	message.Kind = domain.MessageKind(kind)
	message.Origin.Command = cmp.Or(message.Origin.Command, message.Kind.Command())
	message.Role = domain.Role(role)
	message.Self = flags&flagSelf != 0
	message.Unconfirmed = flags&flagUnconfirmed != 0
	message.Highlight = flags&flagHighlight != 0
	message.Bookmarked = flags&flagBookmark != 0
	message.AudienceUnknown = flags&flagAudienceUnknown != 0
	if replyTo != 0 {
		message.Reply = &domain.Reply{
			To: replyTo, Unavailable: replyMissing, Nick: replyNick, Snippet: replySnippet, Certainty: domain.ReplyCertainty(replyKind),
		}
	}
	if block != 0 {
		if *pending == nil {
			*pending = make(pagePayloads)
		}
		(*pending)[block] = append((*pending)[block], pendingPayload{index, speaker, cut, replyLead})
		return message, nil
	}
	message.Style = readMessageStyle(message.Text, style)
	if message.Reply != nil {
		message.Reply.Body = replyBody(message.Text, replyLead)
	}
	return message.Relayed(speaker, cut), nil
}

func collect[T any](rows *sql.Rows, scan func(*sql.Rows) (T, error)) ([]T, error) {
	defer rows.Close()
	var items []T
	for rows.Next() {
		item, err := scan(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (r *Reader) MsgID(ctx context.Context, id domain.MessageID) (string, error) {
	var msgid string
	err := r.db.QueryRowContext(ctx, `SELECT coalesce(msgid, '') FROM message_log WHERE id = ?`, id).Scan(&msgid)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("read msgid: %w", err)
	}
	return msgid, nil
}

// Position is a place in the order history is read in: by the time each
// line was sent, and among lines sent in the same millisecond by the order
// they were stored in. Lines keep the time the network gave them, so a line
// stored later can come earlier.
type Position struct {
	At domain.UnixMilli
	ID domain.MessageID
}

// Before reports whether p comes before q.
func (p Position) Before(q Position) bool {
	return p.At < q.At || (p.At == q.At && p.ID < q.ID)
}

// StartOf is the position just before every line sent at t.
func StartOf(t domain.UnixMilli) Position { return Position{At: t} }

// EndOf is the position just after every line sent at t.
func EndOf(t domain.UnixMilli) Position { return Position{At: t, ID: newestPossibleID} }

// Span bounds the messages of a Range. Messages lie strictly after After
// and before Before by the order they were stored in, where zero is open.
// They also lie strictly after Since and before Until, each of which counts
// only when its Has flag is set.
type Span struct {
	After, Before      domain.MessageID
	Since, Until       Position
	HasSince, HasUntil bool
}

// Range returns up to limit messages of a buffer within a span, in
// Position order. With nearBefore it keeps the last messages of the span,
// otherwise the first. Unless everything is set, only conversation lines
// count. It reads sealed blocks like any other page.
func (r *Reader) Range(ctx context.Context, buffer domain.BufferID, span Span, limit int, nearBefore, everything bool) ([]domain.Message, error) {
	limit = min(max(limit, 1), maxPageSize)
	before := span.Before
	if before <= 0 {
		before = newestPossibleID
	}
	if span.After >= before-1 || (span.HasSince && span.HasUntil && !span.Since.Before(span.Until)) {
		return []domain.Message{}, nil
	}
	// Time order comes from an index. A span bounded by the order lines
	// were stored in leaves the choice to SQLite, since it can be narrow.
	from := ` FROM message_log m INDEXED BY messages_buffer_time` + replyJoin
	if span.After > 0 || span.Before > 0 {
		from = messageFrom
	}
	where := ` WHERE m.buffer_id = ? AND ` + liveRooms
	args := []any{buffer}
	if span.After > 0 {
		where += ` AND m.id > ?`
		args = append(args, span.After)
	}
	if span.Before > 0 {
		where += ` AND m.id < ?`
		args = append(args, span.Before)
	}
	// Each bound compares the time first, so SQLite can seek to it.
	if span.HasSince {
		where += ` AND m.ts >= ? AND (m.ts > ? OR m.id > ?)`
		args = append(args, span.Since.At, span.Since.At, span.Since.ID)
	}
	if span.HasUntil {
		where += ` AND m.ts <= ? AND (m.ts < ? OR m.id < ?)`
		args = append(args, span.Until.At, span.Until.At, span.Until.ID)
	}
	if !everything {
		where += ` AND m.flags & ? != 0`
		args = append(args, flagConversational)
	}
	order := ` ORDER BY m.ts, m.id`
	if nearBefore {
		order = ` ORDER BY m.ts DESC, m.id DESC`
	}
	messages, err := queryMessages(ctx, r.db, messageSelect+from+where+order+` LIMIT ?`, append(args, limit)...)
	if err != nil {
		return nil, err
	}
	if nearBefore {
		slices.Reverse(messages)
	}
	if messages == nil {
		messages = []domain.Message{}
	}
	return messages, nil
}

// ReadThrough returns the highest message ID a buffer's read marker can move
// to from after so that it covers the lines sent at or before t and no
// unread line sent later. Lines arrive in ID order but keep the time the
// network gave them, so a later line can have a lower ID than an earlier
// one. It returns after when the marker cannot move.
func (r *Reader) ReadThrough(ctx context.Context, buffer domain.BufferID, after domain.MessageID, t domain.UnixMilli) (domain.MessageID, error) {
	id := after
	err := r.db.QueryRowContext(ctx, `SELECT coalesce(max(id), ?2) FROM message_log
		WHERE buffer_id = ?1 AND id > ?2 AND ts <= ?3 AND id < coalesce(
			(SELECT min(id) FROM message_log WHERE buffer_id = ?1 AND id > ?2 AND ts > ?3 AND flags & ?4 = ?5), ?6)`,
		buffer, after, t, flagConversational|flagSelf, flagConversational, newestPossibleID).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("find the read marker for a time: %w", err)
	}
	return id, nil
}

// ByMsgID returns the ID of the message of a buffer that has an IRC msgid.
func (r *Reader) ByMsgID(ctx context.Context, buffer domain.BufferID, msgid string) (domain.MessageID, error) {
	var id domain.MessageID
	err := r.db.QueryRowContext(ctx, `SELECT m.id FROM message_log m WHERE m.buffer_id = ? AND m.msgid = ? AND `+liveRooms+` ORDER BY m.id DESC LIMIT 1`, buffer, msgid).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, fmt.Errorf("find a message by msgid: %w", err)
	}
	return id, nil
}

// BufferNamed returns the buffer of a network with a name, compared the
// way IRC compares names.
func (r *Reader) BufferNamed(ctx context.Context, network domain.NetworkID, name string) (domain.Buffer, error) {
	var id domain.BufferID
	err := r.db.QueryRowContext(ctx, `SELECT id FROM buffers WHERE network_id = ? AND folded = ?`, network, domain.Fold(name)).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Buffer{}, ErrNotFound
	}
	if err != nil {
		return domain.Buffer{}, fmt.Errorf("find buffer %q: %w", name, err)
	}
	return r.BufferMeta(ctx, id)
}

// MessageTime returns when a message was sent.
func (r *Reader) MessageTime(ctx context.Context, id domain.MessageID) (domain.UnixMilli, error) {
	var ts domain.UnixMilli
	err := r.db.QueryRowContext(ctx, `SELECT ts FROM message_log WHERE id = ?`, id).Scan(&ts)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, fmt.Errorf("read message time: %w", err)
	}
	return ts, nil
}

// Activity is when a conversation of a network last had a line.
type Activity struct {
	Buffer domain.BufferID
	Name   string
	Kind   domain.BufferKind
	Latest domain.UnixMilli
}

const activeProbe = 16

func activeSQL(newest bool) string {
	order := `latest, id`
	if newest {
		order = `latest DESC, id DESC`
	}
	const lines = ` FROM message_log INDEXED BY messages_buffer_time WHERE buffer_id = b.id AND `
	probeStart := fmt.Sprintf(`SELECT ts%sts > ?2 AND ts < ?3 ORDER BY ts DESC LIMIT 1 OFFSET %d`, lines, activeProbe)
	probeBackwards := fmt.Sprintf(`SELECT ts%sts >= coalesce(b.probe_start, ?2 + 1) AND ts < ?3 AND flags & %d != 0 ORDER BY ts DESC LIMIT 1`, lines, flagConversational)
	readRestForwards := fmt.Sprintf(`SELECT max(+ts)%sts > ?2 AND ts < b.probe_start AND flags & %d != 0`, lines, flagConversational)
	return fmt.Sprintf(`WITH conversations AS MATERIALIZED (
		SELECT b.id, b.name, b.kind, (%s) AS probe_start
		FROM buffers b WHERE b.network_id = ?1 AND NOT b.deleting AND b.kind IN ('%s', '%s')
	), active AS MATERIALIZED (
		SELECT b.id, b.name, b.kind, coalesce((%s), (%s)) AS latest FROM conversations b
	) SELECT id, name, kind, latest FROM active WHERE latest IS NOT NULL ORDER BY %s LIMIT ?4`,
		probeStart, domain.BufferChannel, domain.BufferQuery, probeBackwards, readRestForwards, order)
}

// Active returns the channels and private conversations of a network that
// had a conversation line strictly between two times, each with the newest
// such line, oldest first. A line sent after the later time does not hide
// the conversation. With newest it keeps the limit conversations active
// last, otherwise those active first.
func (r *Reader) Active(ctx context.Context, network domain.NetworkID, from, to domain.UnixMilli, limit int, newest bool) ([]Activity, error) {
	limit = min(max(limit, 1), maxPageSize)
	rows, err := r.db.QueryContext(ctx, activeSQL(newest), network, min(from, to), max(from, to), limit)
	if err != nil {
		return nil, fmt.Errorf("list active conversations: %w", err)
	}
	active, err := collect(rows, func(rows *sql.Rows) (Activity, error) {
		var a Activity
		var kind string
		err := rows.Scan(&a.Buffer, &a.Name, &kind, &a.Latest)
		a.Kind = domain.BufferKind(kind)
		return a, err
	})
	if err != nil {
		return nil, fmt.Errorf("list active conversations: %w", err)
	}
	if newest {
		slices.Reverse(active)
	}
	return active, nil
}
