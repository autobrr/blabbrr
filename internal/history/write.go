package history

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
)

const (
	flagSelf = 1 << iota
	flagHighlight
	flagLink
	flagConversational
	flagBookmark
	flagMentionRead
)

const (
	replySnippetRunes   = 160
	quotedReplyLookback = 200
)

type ReplyTarget struct {
	ID          domain.MessageID
	MsgID       string
	Nick        string
	QuotePrefix string
	Within      time.Duration
	Lead        int
}

type Draft struct {
	Buffer    domain.BufferID
	Time      domain.UnixMilli
	Kind      domain.MessageKind
	Nick      string
	Text      string
	Style     []domain.Span
	Role      domain.Role
	Self      bool
	Highlight bool
	MsgID     string
	ClientTag string
	Reply     ReplyTarget
	Speaker   string
	Cut       int
	// Origin keeps the IRC framing. Its Command is stored only when it
	// differs from the one the kind implies.
	Origin domain.Origin
}

func (d Draft) origin() domain.Origin {
	origin := d.Origin
	origin.Command = cmp.Or(origin.Command, d.Kind.Command())
	return origin
}

func (d Draft) author() string {
	if speaker, _ := relayedBy(d); speaker != "" {
		return speaker
	}
	return d.Nick
}

func (s *Store) SaveNetwork(ctx context.Context, config domain.NetworkConfig) (domain.Network, error) {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return domain.Network{}, fmt.Errorf("begin saving network %q: %w", config.Name, err)
	}
	defer rollback(tx)
	var id domain.NetworkID
	if err := tx.QueryRowContext(ctx, `SELECT id FROM networks WHERE name = ?`, config.Name).Scan(&id); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return domain.Network{}, fmt.Errorf("find network %q: %w", config.Name, err)
	}
	saved, err := writeNetwork(ctx, tx, s.keys, id, config, "")
	if err != nil {
		return domain.Network{}, err
	}
	if err := tx.Commit(); err != nil {
		return domain.Network{}, fmt.Errorf("commit network %q: %w", config.Name, err)
	}
	return saved, nil
}

func (s *Store) UpdateNetwork(ctx context.Context, network domain.Network, confirmed AutobrrRevision) error {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin updating network %q: %w", network.Config.Name, err)
	}
	defer rollback(tx)
	if network.ID == 0 {
		return ErrNotFound
	}
	if _, err := writeNetwork(ctx, tx, s.keys, network.ID, network.Config, confirmed); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit network %q: %w", network.Config.Name, err)
	}
	return nil
}

func (s *Store) OrderBuffers(ctx context.Context, id domain.BufferID, order domain.BuffersOrdered) error {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin conversation order: %w", err)
	}
	defer rollback(tx)
	var network domain.NetworkID
	var kind string
	err = tx.QueryRowContext(ctx, `SELECT network_id, kind FROM buffers WHERE id = ? AND NOT closed AND kind != 'server'`, id).Scan(&network, &kind)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("find conversation %d: %w", id, err)
	}
	seen := make(map[domain.BufferID]bool, len(order.Buffers))
	for index, room := range order.Buffers {
		if seen[room] {
			return ErrNotFound
		}
		seen[room] = true
		result, err := tx.ExecContext(ctx, `UPDATE buffers SET pinned = ?, position = ?
            WHERE id = ? AND network_id = ? AND kind = ? AND NOT closed AND (id = ? OR pinned = ?)`,
			order.Pinned, index+1, room, network, kind, id, order.Pinned)
		if err != nil {
			return fmt.Errorf("place conversation %d: %w", room, err)
		}
		if matched, err := result.RowsAffected(); err != nil || matched == 0 {
			return errors.Join(ErrNotFound, err)
		}
	}
	if !seen[id] {
		return ErrNotFound
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit conversation order: %w", err)
	}
	return nil
}

func (s *Store) OrderNetworks(ctx context.Context, order []domain.NetworkID) error {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin network order: %w", err)
	}
	defer rollback(tx)
	for index, id := range order {
		result, err := tx.ExecContext(ctx, `UPDATE networks SET position = ? WHERE id = ?`, index+1, id)
		if err != nil {
			return fmt.Errorf("place network %d: %w", id, err)
		}
		if changed, err := result.RowsAffected(); err != nil || changed == 0 {
			return errors.Join(ErrNotFound, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit network order: %w", err)
	}
	return nil
}

func (s *Store) DeleteNetwork(ctx context.Context, id domain.NetworkID) error {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin network delete: %w", err)
	}
	defer rollback(tx)
	if err := removePostings(ctx, tx, 1, newestPossibleID, `WHERE buffer_id IN (SELECT id FROM buffers WHERE network_id=?)`, id); err != nil {
		return fmt.Errorf("drop the text index of network %d: %w", id, err)
	}
	result, err := tx.ExecContext(ctx, `DELETE FROM networks WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("delete network %d: %w", id, err)
	}
	if changed, err := result.RowsAffected(); err != nil || changed == 0 {
		return errors.Join(ErrNotFound, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit network delete: %w", err)
	}
	clearBlocks()
	return nil
}

func (s *Store) SetTopic(ctx context.Context, id domain.BufferID, topic domain.Topic) (domain.Buffer, bool, error) {
	style, err := encodeStyle(topic.Style)
	if err != nil {
		return domain.Buffer{}, false, err
	}
	if style == nil {
		style = ""
	}
	result, err := s.writer.ExecContext(ctx,
		`UPDATE buffers SET topic = ?1, topic_style = ?2, topic_by = ?3, topic_at = ?4
		 WHERE id = ?5 AND (topic, topic_style, topic_by, topic_at) IS NOT (?1, ?2, ?3, ?4)`,
		topic.Text, style, topic.By, topic.At, id)
	if err != nil {
		return domain.Buffer{}, false, fmt.Errorf("set the topic of buffer %d: %w", id, err)
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return domain.Buffer{}, false, fmt.Errorf("set the topic of buffer %d: %w", id, err)
	}
	buffer, err := loadBuffer(ctx, s.writer, id)
	return buffer, changed > 0, err
}

func (s *Store) CloseQuery(ctx context.Context, id domain.BufferID) (domain.Buffer, error) {
	result, err := s.writer.ExecContext(ctx, `UPDATE buffers SET closed = 1,
		read_upto = (SELECT coalesce(max(id), 0) FROM message_log WHERE buffer_id = buffers.id)
		WHERE id = ? AND kind = 'query'`, id)
	if err != nil {
		return domain.Buffer{}, fmt.Errorf("close private chat %d: %w", id, err)
	}
	if matched, err := result.RowsAffected(); err != nil || matched == 0 {
		return domain.Buffer{}, errors.Join(ErrNotFound, err)
	}
	return loadBuffer(ctx, s.writer, id)
}

func (s *Store) LeaveChannels(ctx context.Context, network domain.Network, names []string, confirmed AutobrrRevision) ([]domain.Buffer, error) {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin leaving channels %q: %w", names, err)
	}
	defer rollback(tx)
	if network.ID == 0 {
		return nil, ErrNotFound
	}
	if _, err := writeNetwork(ctx, tx, s.keys, network.ID, network.Config, confirmed); err != nil {
		return nil, err
	}
	var closed []domain.Buffer
	for _, name := range names {
		var id domain.BufferID
		err := tx.QueryRowContext(ctx, `UPDATE buffers SET closed = 1
			WHERE network_id = ? AND folded = ? AND kind = 'channel' RETURNING id`, network.ID, domain.Fold(name)).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("close channel %q: %w", name, err)
		}
		buffer, err := loadBuffer(ctx, tx, id)
		if err != nil {
			return nil, err
		}
		closed = append(closed, buffer)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit leaving channels %q: %w", names, err)
	}
	return closed, nil
}

func (s *Store) SetBufferClosed(ctx context.Context, id domain.BufferID, closed bool) (domain.Buffer, error) {
	if _, err := s.writer.ExecContext(ctx, `UPDATE buffers SET closed = ? WHERE id = ?`, closed, id); err != nil {
		return domain.Buffer{}, fmt.Errorf("mark buffer %d closed=%v: %w", id, closed, err)
	}
	return loadBuffer(ctx, s.writer, id)
}

func (s *Store) Networks(ctx context.Context) ([]domain.Network, error) {
	rows, err := s.writer.QueryContext(ctx, `SELECT id, config, muted, position FROM networks ORDER BY position, id`)
	if err != nil {
		return nil, fmt.Errorf("list networks: %w", err)
	}
	defer rows.Close()
	var networks []domain.Network
	for rows.Next() {
		var (
			id       domain.NetworkID
			blob     string
			muted    bool
			position int
		)
		if err := rows.Scan(&id, &blob, &muted, &position); err != nil {
			return nil, fmt.Errorf("scan network: %w", err)
		}
		config, _, err := openNetwork(s.keys, id, blob)
		if err != nil {
			return nil, err
		}
		networks = append(networks, domain.Network{ID: id, Config: config, Muted: muted, Position: position})
	}
	return networks, rows.Err()
}

func (s *Store) EnsureBuffer(ctx context.Context, network domain.NetworkID, name string, kind domain.BufferKind, muted bool) (domain.Buffer, bool, error) {
	folded := domain.Fold(name)
	result, err := s.writer.ExecContext(ctx,
		`INSERT INTO buffers (network_id, name, folded, kind, muted) VALUES (?, ?, ?, ?, ?)
		 ON CONFLICT (network_id, folded) DO NOTHING`, network, name, folded, string(kind), muted)
	if err != nil {
		return domain.Buffer{}, false, fmt.Errorf("ensure buffer %q: %w", name, err)
	}
	inserted, err := result.RowsAffected()
	if err != nil {
		return domain.Buffer{}, false, fmt.Errorf("ensure buffer %q: %w", name, err)
	}
	var id domain.BufferID
	if err := s.writer.QueryRowContext(ctx,
		`SELECT id FROM buffers WHERE network_id = ? AND folded = ?`, network, folded).Scan(&id); err != nil {
		return domain.Buffer{}, false, fmt.Errorf("load buffer %q: %w", name, err)
	}
	buffer, err := loadBuffer(ctx, s.writer, id)
	return buffer, inserted > 0, err
}

var ErrAppendRolledBack = errors.New("history: append rolled back")

func (s *Store) Append(ctx context.Context, drafts ...Draft) ([]domain.Message, error) {
	if len(drafts) == 0 {
		return nil, nil
	}
	if s.maintainAfter.Load() != 0 {
		begin := time.Now()
		s.deferMaintenance(begin, len(drafts))
		defer func() {
			if time.Since(begin) >= 50*time.Millisecond {
				s.deferMaintenance(time.Now().Add(time.Minute), 0)
			}
		}()
	}
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin append: %w", err)
	}
	defer rollback(tx)
	rows := appender{received: time.Now().Unix(), tx: tx, message: tx.StmtContext(ctx, s.insert)}
	messages := make([]domain.Message, 0, len(drafts))
	for _, draft := range drafts {
		message, err := rows.add(ctx, draft)
		if err != nil {
			return nil, rollbackAppend(tx, err)
		}
		messages = append(messages, message)
	}
	window := rows.received / 300 * 300
	changedWindow := s.receiptWindow.Load() != window
	if changedWindow {
		s.receiptWindow.Store(-int64(messages[0].ID))
		if _, err := tx.ExecContext(ctx, "INSERT INTO receipt_windows (first_id,started) VALUES (?,?)", messages[0].ID, window); err != nil {
			return nil, rollbackAppend(tx, fmt.Errorf("open receipt window: %w", err))
		}
	}
	if err := rows.index(ctx); err != nil {
		return nil, rollbackAppend(tx, err)
	}
	if err := leaveOut(ctx, tx, messages); err != nil {
		return nil, rollbackAppend(tx, err)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit append: %w", err)
	}
	s.wrote(len(messages))
	if changedWindow {
		s.receiptWindow.CompareAndSwap(-int64(messages[0].ID), window)
	}
	return messages, nil
}

func leaveOut(ctx context.Context, tx *sql.Tx, messages []domain.Message) error {
	for index := range messages {
		message := &messages[index]
		if !message.Highlight {
			continue
		}
		if err := tx.QueryRowContext(ctx, `SELECT NOT `+leftOut+` FROM message_log m WHERE m.id = ?`, message.ID).Scan(&message.Highlight); err != nil {
			return fmt.Errorf("apply the mention choice to message %d: %w", message.ID, err)
		}
	}
	return nil
}

func rollbackAppend(tx *sql.Tx, cause error) error {
	if err := tx.Rollback(); err != nil {
		return errors.Join(cause, fmt.Errorf("roll back append: %w", err))
	}
	return fmt.Errorf("%w: %w", ErrAppendRolledBack, cause)
}

type appender struct {
	assigned            domain.MessageID
	labels              importNames
	received            int64
	tx                  *sql.Tx
	message             *sql.Stmt
	firstText, lastText domain.MessageID
}

const (
	messageColumns = "buffer_id, ts, kind, nick, nick_folded, text, flags, msgid, client_tag, reply_to, reply_kind, reply_lead, style, role, speaker, cut, received, userhost, account, command, reply_msgid"
	messageValues  = `?, ?, ?, ?, ` + nameParameter + `, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, nullif(?,0), ?, ?, ?, ?`
	insertMessage  = "INSERT INTO message_log (" + messageColumns + ") VALUES (" + messageValues + ")"
	importMessage  = "INSERT INTO message_log (" + messageColumns + ",id) VALUES (" + messageValues + ",?)"
)

func (a *appender) add(ctx context.Context, draft Draft) (domain.Message, error) {
	reply, err := resolveReply(ctx, a.tx, draft)
	if err != nil {
		return domain.Message{}, err
	}
	var replyTo, replyKind any
	lead := 0
	if reply != nil {
		replyTo, replyKind = reply.To, string(reply.Certainty)
		if reply.Certainty != domain.ReplyAddressed {
			lead = draft.Reply.Lead
		}
		reply.Body = replyBody(draft.Text, lead)
	}
	style, err := messageStyle(draft.Text, draft.Style)
	if err != nil {
		return domain.Message{}, err
	}
	speaker, cut := relayedBy(draft)
	origin := draft.Origin
	if origin.Command == draft.Kind.Command() {
		origin.Command = ""
	}
	args := [22]any{draft.Buffer, draft.Time, string(draft.Kind), draft.Nick,
		domain.Fold(draft.author()), draft.Text, draftFlags(draft), nullable(draft.MsgID), nullable(draft.ClientTag), replyTo, replyKind, lead, style, nullable(string(draft.Role)),
		nullable(speaker), cut, a.received, nullable(origin.User), nullable(origin.Account), nullable(origin.Command), nullable(origin.ReplyTo), a.assigned}
	n := 21
	if a.assigned != 0 {
		if len(a.labels) > 0 {
			args[2] = a.labels.field(string(draft.Kind))
			args[3] = a.labels.field(draft.Nick)
			args[4] = a.labels.field(domain.Fold(draft.author()))
		}
		n++
	}
	result, err := a.message.ExecContext(ctx, args[:n]...)
	if err != nil {
		return domain.Message{}, fmt.Errorf("append message: %w", err)
	}
	id, err := result.LastInsertId()
	if err != nil {
		return domain.Message{}, fmt.Errorf("append message id: %w", err)
	}
	if draft.Kind.Conversational() {
		if a.firstText == 0 {
			a.firstText = domain.MessageID(id)
		}
		a.lastText = domain.MessageID(id)
	}
	return domain.Message{
		ID:        domain.MessageID(id),
		Buffer:    draft.Buffer,
		Time:      draft.Time,
		Kind:      draft.Kind,
		Nick:      draft.Nick,
		Text:      draft.Text,
		Self:      draft.Self,
		Highlight: draft.Highlight,
		ClientTag: draft.ClientTag,
		Reply:     reply,
		Style:     draft.Style,
		Role:      draft.Role,
		MsgID:     draft.MsgID,
		Origin:    draft.origin(),
	}.Relayed(speaker, cut), nil
}

func (s *Store) MuteBuffer(ctx context.Context, buffer domain.BufferID, muted bool, until domain.UnixMilli) (domain.Buffer, error) {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return domain.Buffer{}, fmt.Errorf("begin mute buffer: %w", err)
	}
	defer rollback(tx)
	result, err := tx.ExecContext(ctx, `UPDATE buffers SET muted = ?, muted_until = ? WHERE id = ?`, muted, until, buffer)
	if err != nil {
		return domain.Buffer{}, fmt.Errorf("mute buffer %d: %w", buffer, err)
	}
	if matched, err := result.RowsAffected(); err != nil || matched == 0 {
		return domain.Buffer{}, errors.Join(ErrNotFound, err)
	}
	loaded, err := loadBuffer(ctx, tx, buffer)
	if err != nil {
		return domain.Buffer{}, err
	}
	if err := tx.Commit(); err != nil {
		return domain.Buffer{}, fmt.Errorf("commit mute buffer: %w", err)
	}
	return loaded, nil
}

func (s *Store) ChoosePreviews(ctx context.Context, buffer domain.BufferID, choice domain.PreviewChoice) (domain.Buffer, error) {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return domain.Buffer{}, fmt.Errorf("begin choose previews: %w", err)
	}
	defer rollback(tx)
	result, err := tx.ExecContext(ctx, `UPDATE buffers SET previews = ? WHERE id = ?`, string(choice), buffer)
	if err != nil {
		return domain.Buffer{}, fmt.Errorf("choose previews for buffer %d: %w", buffer, err)
	}
	if matched, err := result.RowsAffected(); err != nil || matched == 0 {
		return domain.Buffer{}, errors.Join(ErrNotFound, err)
	}
	loaded, err := loadBuffer(ctx, tx, buffer)
	if err != nil {
		return domain.Buffer{}, err
	}
	if err := tx.Commit(); err != nil {
		return domain.Buffer{}, fmt.Errorf("commit choose previews: %w", err)
	}
	return loaded, nil
}

func (s *Store) ExcludeMentions(ctx context.Context, buffer domain.BufferID, excluded bool) (loaded domain.Buffer, changed bool, err error) {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return domain.Buffer{}, false, fmt.Errorf("begin exclude mentions: %w", err)
	}
	defer rollback(tx)
	result, err := tx.ExecContext(ctx, `UPDATE buffers
		SET mentions_excluded = ?1, mentions_version = mentions_version + 1, history_version = history_version + 1,
		    mentions_through = (SELECT coalesce(max(id), 0) FROM message_log)
		WHERE id = ?2 AND kind IN ('query', 'server') AND NOT deleting AND `+mentionsExcluded+` != ?1`, excluded, buffer)
	if err != nil {
		return domain.Buffer{}, false, fmt.Errorf("exclude the mentions of buffer %d: %w", buffer, err)
	}
	updated, err := result.RowsAffected()
	if err != nil {
		return domain.Buffer{}, false, fmt.Errorf("exclude the mentions of buffer %d: %w", buffer, err)
	}
	loaded, err = loadBuffer(ctx, tx, buffer)
	if err != nil {
		return domain.Buffer{}, false, err
	}
	if err := tx.Commit(); err != nil {
		return domain.Buffer{}, false, fmt.Errorf("commit exclude mentions: %w", err)
	}
	return loaded, updated > 0, nil
}

func (s *Store) MuteNetwork(ctx context.Context, network domain.NetworkID, muted bool) ([]domain.Buffer, error) {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin mute network: %w", err)
	}
	defer rollback(tx)
	result, err := tx.ExecContext(ctx, `UPDATE networks SET muted = ? WHERE id = ?`, muted, network)
	if err != nil {
		return nil, fmt.Errorf("mute network %d: %w", network, err)
	}
	if matched, err := result.RowsAffected(); err != nil || matched == 0 {
		return nil, errors.Join(ErrNotFound, err)
	}
	buffers, err := listBuffers(ctx, tx, ` WHERE b.network_id = ? ORDER BY b.id`, network)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit mute network: %w", err)
	}
	return buffers, nil
}

func (s *Store) Bookmark(ctx context.Context, id domain.MessageID, saved bool) error {
	flag := 0
	if saved {
		flag = flagBookmark
	}
	result, err := s.writer.ExecContext(ctx, `UPDATE message_log SET flags = (flags & ~?) | ? WHERE id = ? AND flags & ? != 0`,
		flagBookmark, flag, id, flagConversational)
	if err != nil {
		return fmt.Errorf("save bookmark: %w", err)
	}
	if matched, err := result.RowsAffected(); err != nil || matched == 0 {
		return errors.Join(ErrNotFound, err)
	}
	return nil
}

func (s *Store) SetRead(ctx context.Context, buffer domain.BufferID, change domain.ReadChange) (domain.ReadState, error) {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return domain.ReadState{}, fmt.Errorf("begin mark read: %w", err)
	}
	defer rollback(tx)
	if err := setMentionsRead(ctx, tx, buffer, change); err != nil {
		return domain.ReadState{}, err
	}
	var result sql.Result
	if change.MentionsUpTo > 0 {
		if change.MentionsUpTo, err = readVisibleMentions(ctx, tx, buffer, change); err != nil {
			return domain.ReadState{}, err
		}
	}
	switch {
	case change.MentionsUpTo > 0:
		result, err = tx.ExecContext(ctx, `UPDATE buffers
			SET mentions_upto = CASE WHEN ? IS NULL OR read_version = ?
				THEN max(mentions_upto, min(?, (SELECT coalesce(max(id), 0) FROM message_log WHERE buffer_id = buffers.id)))
				ELSE mentions_upto END
			WHERE id = ?`, change.ReadVersion, change.ReadVersion, change.MentionsUpTo, buffer)
	case change.From > 0:
		result, err = tx.ExecContext(ctx, `UPDATE buffers
			SET read_upto = (SELECT coalesce(max(id), 0) FROM message_log WHERE buffer_id = buffers.id AND id < ?),
			    mentions_upto = min(mentions_upto, ? - 1),
			    read_version = read_version + 1
			WHERE id = ? AND EXISTS (
				SELECT 1 FROM message_log WHERE buffer_id = buffers.id AND id = ? AND flags & ? = ?
			)`, change.From, change.From, buffer, change.From, flagConversational|flagSelf, flagConversational)
	default:
		result, err = tx.ExecContext(ctx, `UPDATE buffers
			SET read_upto = CASE WHEN ? IS NULL OR read_version = ?
				THEN max(read_upto, min(?, (SELECT coalesce(max(id), 0) FROM message_log WHERE buffer_id = buffers.id)))
				ELSE read_upto END
			WHERE id = ?`, change.ReadVersion, change.ReadVersion, change.UpTo, buffer)
	}
	if err != nil {
		return domain.ReadState{}, fmt.Errorf("mark read: %w", err)
	}
	if matched, err := result.RowsAffected(); err != nil || matched == 0 {
		return domain.ReadState{}, errors.Join(ErrNotFound, err)
	}
	loaded, err := loadBuffer(ctx, tx, buffer)
	if err != nil {
		return domain.ReadState{}, err
	}
	if err := tx.Commit(); err != nil {
		return domain.ReadState{}, fmt.Errorf("commit mark read: %w", err)
	}
	return domain.ReadState{Buffer: buffer, ReadVersion: loaded.ReadVersion, ReadUpTo: loaded.ReadUpTo, MentionsUpTo: loaded.MentionsUpTo, ReadMentions: loaded.ReadMentions, Unread: loaded.Unread, Mentions: loaded.Mentions}, nil
}

func readVisibleMentions(ctx context.Context, tx *sql.Tx, buffer domain.BufferID, change domain.ReadChange) (domain.MessageID, error) {
	const unread = ` m.buffer_id = ?1 AND m.id <= ?2 AND m.id > (SELECT max(read_upto, mentions_upto) FROM buffers WHERE id = ?1) AND m.flags & ?3 != 0 AND m.flags & ?4 = 0 AND `
	var hidden domain.MessageID
	err := tx.QueryRowContext(ctx, `SELECT coalesce((SELECT m.id FROM message_log m WHERE`+unread+leftOut+` ORDER BY m.id LIMIT 1), 0)`,
		buffer, change.MentionsUpTo, flagHighlight, flagMentionRead).Scan(&hidden)
	if err != nil {
		return 0, fmt.Errorf("find the unread lines left out of mentions: %w", err)
	}
	if hidden == 0 {
		return change.MentionsUpTo, nil
	}
	if _, err := tx.ExecContext(ctx, `UPDATE message_log AS m SET flags = flags | ?4 WHERE`+unread+`NOT `+leftOut+`
		AND (?5 IS NULL OR EXISTS (SELECT 1 FROM buffers WHERE id = ?1 AND read_version = ?5))`,
		buffer, change.MentionsUpTo, flagHighlight, flagMentionRead, change.ReadVersion); err != nil {
		return 0, fmt.Errorf("mark the visible mentions read: %w", err)
	}
	return hidden - 1, nil
}

func setMentionsRead(ctx context.Context, tx *sql.Tx, buffer domain.BufferID, change domain.ReadChange) error {
	var err error
	switch {
	case len(change.Mentions) > 0:
		ids, encodeErr := json.Marshal(change.Mentions)
		if encodeErr != nil {
			return fmt.Errorf("encode read mentions: %w", encodeErr)
		}
		_, err = tx.ExecContext(ctx, `UPDATE message_log SET flags = flags | ?
			WHERE id IN (SELECT value FROM json_each(?)) AND buffer_id = ? AND flags & ? != 0
			AND (? IS NULL OR EXISTS (SELECT 1 FROM buffers WHERE id = ? AND read_version = ?))`,
			flagMentionRead, string(ids), buffer, flagHighlight, change.ReadVersion, buffer, change.ReadVersion)
	case change.From > 0:
		_, err = tx.ExecContext(ctx, `UPDATE message_log SET flags = flags & ~?
			WHERE buffer_id = ? AND id >= ? AND flags & ? = ?`,
			flagMentionRead, buffer, change.From, flagHighlight|flagMentionRead, flagHighlight|flagMentionRead)
	}
	if err != nil {
		return fmt.Errorf("mark mentions: %w", err)
	}
	return nil
}

func draftFlags(draft Draft) int {
	flags := 0
	if draft.Self {
		flags |= flagSelf
	}
	if draft.Highlight {
		flags |= flagHighlight
	}
	if draft.Kind.Conversational() {
		flags |= flagConversational
		if strings.Contains(draft.Text, "https://") || strings.Contains(draft.Text, "http://") {
			flags |= flagLink
		}
	}
	return flags
}

func relayedBy(draft Draft) (string, int) {
	if draft.Speaker == "" || draft.Cut <= 0 || draft.Cut >= len(draft.Text) {
		return "", 0
	}
	return draft.Speaker, draft.Cut
}

func nullable(value string) any {
	if value == "" {
		return nil
	}
	return value
}

const candidateColumns = `id, coalesce(speaker, ` + messageNick + `), substr(` + messageText + `, cut + 1), ts`

type replyCandidate struct {
	id   domain.MessageID
	nick string
	text string
	ts   domain.UnixMilli
}

func (c replyCandidate) reply(certainty domain.ReplyCertainty) *domain.Reply {
	return &domain.Reply{To: c.id, Nick: c.nick, Snippet: truncateRunes(c.text, replySnippetRunes), Certainty: certainty}
}

func resolveReply(ctx context.Context, tx *sql.Tx, draft Draft) (*domain.Reply, error) {
	target := draft.Reply
	switch {
	case target.ID != 0:
		return oneCandidate(ctx, tx, domain.ReplyExplicit,
			`SELECT `+candidateColumns+` FROM message_log m WHERE id = ? AND buffer_id = ?`, target.ID, draft.Buffer)
	case target.MsgID != "":
		return oneCandidate(ctx, tx, domain.ReplyTagged,
			`SELECT `+candidateColumns+` FROM message_log m WHERE buffer_id = ? AND msgid = ? ORDER BY id DESC LIMIT 1`, draft.Buffer, target.MsgID)
	case target.Nick == "" || domain.Fold(target.Nick) == domain.Fold(draft.author()):
		return nil, nil
	case target.QuotePrefix != "":
		return quotedCandidate(ctx, tx, draft)
	default:
		return addressedCandidate(ctx, tx, draft)
	}
}

func oneCandidate(ctx context.Context, tx *sql.Tx, certainty domain.ReplyCertainty, query string, args ...any) (*domain.Reply, error) {
	var candidate replyCandidate
	err := tx.QueryRowContext(ctx, query, args...).Scan(&candidate.id, &candidate.nick, &candidate.text, &candidate.ts)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("resolve reply: %w", err)
	}
	return candidate.reply(certainty), nil
}

func addressedCandidate(ctx context.Context, tx *sql.Tx, draft Draft) (*domain.Reply, error) {
	var candidate replyCandidate
	err := tx.QueryRowContext(ctx,
		`SELECT `+candidateColumns+` FROM message_log m
		 WHERE buffer_id = ? AND nick_folded = `+nameParameter+` AND flags & ? != 0
		 ORDER BY id DESC LIMIT 1`, draft.Buffer, domain.Fold(draft.Reply.Nick), flagConversational).
		Scan(&candidate.id, &candidate.nick, &candidate.text, &candidate.ts)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("resolve addressed reply: %w", err)
	}
	if draft.Reply.Within > 0 && int64(draft.Time-candidate.ts) > draft.Reply.Within.Milliseconds() {
		return nil, nil
	}
	return candidate.reply(domain.ReplyAddressed), nil
}

func quotedCandidate(ctx context.Context, tx *sql.Tx, draft Draft) (*domain.Reply, error) {
	rows, err := tx.QueryContext(ctx,
		`SELECT `+candidateColumns+` FROM message_log m
		 WHERE buffer_id = ? AND nick_folded = `+nameParameter+` AND flags & ? != 0
		 ORDER BY id DESC LIMIT ?`, draft.Buffer, domain.Fold(draft.Reply.Nick), flagConversational, quotedReplyLookback)
	if err != nil {
		return nil, fmt.Errorf("resolve quoted reply: %w", err)
	}
	defer rows.Close()
	var newest *replyCandidate
	for rows.Next() {
		var candidate replyCandidate
		if err := rows.Scan(&candidate.id, &candidate.nick, &candidate.text, &candidate.ts); err != nil {
			return nil, fmt.Errorf("scan quoted reply: %w", err)
		}
		if newest == nil {
			newest = &candidate
		}
		said := candidate.text
		if draft.Origin.Aside != "" {
			said = strings.TrimPrefix(said, draft.Origin.Aside+": ")
		}
		if strings.HasPrefix(said, draft.Reply.QuotePrefix) {
			return candidate.reply(domain.ReplyQuoted), rows.Err()
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("resolve quoted reply: %w", err)
	}
	if newest == nil {
		return nil, nil
	}
	return newest.reply(domain.ReplyAddressed), nil
}

func encodeStyle(spans []domain.Span) (any, error) {
	if len(spans) == 0 {
		return nil, nil
	}
	encoded, err := json.Marshal(spans)
	if err != nil {
		return nil, fmt.Errorf("encode message style: %w", err)
	}
	return string(encoded), nil
}

func replyBody(text string, lead int) string {
	if lead <= 0 || lead >= len(text) {
		return ""
	}
	return text[lead:]
}

func truncateRunes(text string, limit int) string {
	count := 0
	for index := range text {
		if count == limit {
			return text[:index]
		}
		count++
	}
	return text
}
