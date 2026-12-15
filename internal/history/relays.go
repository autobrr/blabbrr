package history

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"

	"github.com/s0up4200/blabbrr/internal/domain"
)

const revisedShown = 800

type Relay struct {
	Buffer domain.BufferID
	Nick   string
	Shape  string
	Chosen bool
}

type Unwrap func(text string) (speaker string, cut int, ok bool)

func (s *Store) Relays(ctx context.Context) ([]Relay, error) {
	rows, err := s.writer.QueryContext(ctx, `SELECT buffer_id, nick_folded, shape, chosen FROM relays`)
	if err != nil {
		return nil, fmt.Errorf("list relays: %w", err)
	}
	relays, err := collect(rows, func(rows *sql.Rows) (Relay, error) {
		var relay Relay
		return relay, rows.Scan(&relay.Buffer, &relay.Nick, &relay.Shape, &relay.Chosen)
	})
	if err != nil {
		return nil, fmt.Errorf("list relays: %w", err)
	}
	return relays, nil
}

func (s *Store) Recent(ctx context.Context, buffer domain.BufferID, nick string, limit int) ([]string, error) {
	rows, err := s.writer.QueryContext(ctx,
		`SELECT `+messageText+` FROM message_log m
		 WHERE buffer_id = ? AND nick_folded = `+nameParameter+` AND `+messageKind+` = ? AND speaker IS NULL
		 ORDER BY id DESC LIMIT ?`, buffer, domain.Fold(nick), string(domain.KindMessage), limit)
	if err != nil {
		return nil, fmt.Errorf("read the recent lines of %s: %w", nick, err)
	}
	texts, err := collect(rows, func(rows *sql.Rows) (string, error) {
		var text string
		return text, rows.Scan(&text)
	})
	if err != nil {
		return nil, fmt.Errorf("read the recent lines of %s: %w", nick, err)
	}
	return texts, nil
}

func (s *Store) SaveRelay(ctx context.Context, relay Relay, unwrap Unwrap) ([]domain.Message, error) {
	if relay.Shape != "" && unwrap == nil {
		return nil, fmt.Errorf("save relay %s: a relay needs a way to read its lines", relay.Nick)
	}
	folded := domain.Fold(relay.Nick)
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin relay: %w", err)
	}
	defer rollback(tx)
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO relays (buffer_id, nick_folded, shape, chosen) VALUES (?, ?, ?, ?)
		 ON CONFLICT (buffer_id, nick_folded) DO UPDATE SET shape = excluded.shape, chosen = excluded.chosen`,
		relay.Buffer, folded, relay.Shape, relay.Chosen); err != nil {
		return nil, fmt.Errorf("save relay %s: %w", relay.Nick, err)
	}
	cleared, err := unlabel(ctx, tx, relay.Buffer, folded)
	if err != nil {
		return nil, err
	}
	labelled := []domain.MessageID(nil)
	if relay.Shape != "" {
		if labelled, err = label(ctx, tx, relay.Buffer, folded, unwrap); err != nil {
			return nil, err
		}
	}
	changed := slices.Concat(cleared, labelled)
	slices.Sort(changed)
	changed = slices.Compact(changed)
	if len(changed) > revisedShown {
		changed = changed[len(changed)-revisedShown:]
	}
	revised := []domain.Message{}
	if len(changed) > 0 {
		args := make([]any, len(changed))
		for index, id := range changed {
			args[index] = id
		}
		if revised, err = queryMessages(ctx, tx, messageSelect+messageFrom+` WHERE m.id IN (`+placeholders(len(changed))+`) ORDER BY m.id`, args...); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit relay %s: %w", relay.Nick, err)
	}
	return revised, nil
}

func unlabel(ctx context.Context, tx *sql.Tx, buffer domain.BufferID, folded string) ([]domain.MessageID, error) {
	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT `+messageNick+` FROM message_log m WHERE buffer_id = ? AND speaker IS NOT NULL`, buffer)
	if err != nil {
		return nil, fmt.Errorf("find relays: %w", err)
	}
	names, err := collect(rows, func(rows *sql.Rows) (string, error) {
		var nick string
		return nick, rows.Scan(&nick)
	})
	if err != nil {
		return nil, fmt.Errorf("find relays: %w", err)
	}
	var cleared []domain.MessageID
	for _, nick := range names {
		if domain.Fold(nick) != folded {
			continue
		}
		updated, err := tx.QueryContext(ctx, `UPDATE message_log AS m SET speaker = NULL, cut = 0, nick_folded = `+nameParameter+`
			WHERE buffer_id = ? AND `+messageNick+` = ? AND speaker IS NOT NULL RETURNING id`, folded, buffer, nick)
		if err != nil {
			return nil, fmt.Errorf("restore lines to %s: %w", nick, err)
		}
		ids, err := collect(updated, func(rows *sql.Rows) (domain.MessageID, error) {
			var id domain.MessageID
			return id, rows.Scan(&id)
		})
		if err != nil {
			return nil, fmt.Errorf("restore lines to %s: %w", nick, err)
		}
		cleared = append(cleared, ids...)
	}
	return cleared, nil
}

func label(ctx context.Context, tx *sql.Tx, buffer domain.BufferID, folded string, unwrap Unwrap) ([]domain.MessageID, error) {
	rows, err := tx.QueryContext(ctx,
		`SELECT id, `+messageText+` FROM message_log m WHERE buffer_id = ? AND nick_folded = `+nameParameter+` AND `+messageKind+` = ? AND speaker IS NULL`,
		buffer, folded, string(domain.KindMessage))
	if err != nil {
		return nil, fmt.Errorf("find the lines to relabel: %w", err)
	}
	type said struct {
		id   domain.MessageID
		text string
	}
	lines, err := collect(rows, func(rows *sql.Rows) (said, error) {
		var line said
		return line, rows.Scan(&line.id, &line.text)
	})
	if err != nil {
		return nil, fmt.Errorf("find the lines to relabel: %w", err)
	}
	update, err := tx.PrepareContext(ctx, `UPDATE message_log SET speaker = ?, cut = ?, nick_folded = `+nameParameter+` WHERE id = ?`)
	if err != nil {
		return nil, fmt.Errorf("prepare relabel: %w", err)
	}
	defer update.Close()
	var labelled []domain.MessageID
	for _, line := range lines {
		speaker, cut, ok := unwrap(line.text)
		if !ok || strings.TrimSpace(speaker) == "" || cut <= 0 || cut >= len(line.text) {
			continue
		}
		if _, err := update.ExecContext(ctx, speaker, cut, domain.Fold(speaker), line.id); err != nil {
			return nil, fmt.Errorf("relabel line %d: %w", line.id, err)
		}
		labelled = append(labelled, line.id)
	}
	return labelled, nil
}
