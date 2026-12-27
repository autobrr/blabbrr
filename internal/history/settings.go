package history

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/s0up4200/blabbrr/internal/domain"
)

func (s *Store) MentionWords(ctx context.Context) ([]string, error) {
	rows, err := s.writer.QueryContext(ctx, `SELECT word FROM mention_words ORDER BY position`)
	if err != nil {
		return nil, fmt.Errorf("load the mention words: %w", err)
	}
	return collect(rows, func(rows *sql.Rows) (string, error) {
		var word string
		err := rows.Scan(&word)
		return word, err
	})
}

func (s *Store) SaveMentionWords(ctx context.Context, words []string) error {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin saving the mention words: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM mention_words`); err != nil {
		return fmt.Errorf("clear the mention words: %w", err)
	}
	for position, word := range words {
		if _, err := tx.ExecContext(ctx, `INSERT INTO mention_words (position, word) VALUES (?, ?)`, position, word); err != nil {
			return fmt.Errorf("save the mention word %q: %w", word, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit the mention words: %w", err)
	}
	return nil
}

func (r *Reader) Unflagged(ctx context.Context, limit int) ([]domain.Message, error) {
	return queryMessages(ctx, r.db,
		messageSelect+messageFrom+` WHERE `+messageKind+` IN (?, ?, ?) AND m.flags & ? = 0 AND m.command IS NOT 'INVITE' AND NOT `+leftOut+` AND `+liveRooms+` ORDER BY m.id DESC LIMIT ?`,
		domain.KindMessage, domain.KindAction, domain.KindNotice, flagSelf|flagHighlight, max(limit, 1))
}

func (s *Store) PreferencesDocument(ctx context.Context) ([]byte, error) {
	var document string
	err := s.writer.QueryRowContext(ctx, `SELECT document FROM preferences WHERE id = 1`).Scan(&document)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load the preferences: %w", err)
	}
	return []byte(document), nil
}

func (s *Store) SavePreferencesDocument(ctx context.Context, document []byte) error {
	_, err := s.writer.ExecContext(ctx,
		`INSERT INTO preferences (id, document) VALUES (1, ?) ON CONFLICT (id) DO UPDATE SET document = excluded.document`, string(document))
	if err != nil {
		return fmt.Errorf("save the preferences: %w", err)
	}
	return nil
}

func (s *Store) AutoAway(ctx context.Context) (domain.AutoAway, error) {
	var away domain.AutoAway
	err := s.writer.QueryRowContext(ctx, `SELECT enabled, message, delay FROM auto_away WHERE id = 1`).Scan(&away.Enabled, &away.Message, &away.Delay)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.AutoAway{}, nil
	}
	if err != nil {
		return domain.AutoAway{}, fmt.Errorf("load the auto away setting: %w", err)
	}
	return away, nil
}

func (s *Store) SaveAutoAway(ctx context.Context, away domain.AutoAway) error {
	_, err := s.writer.ExecContext(ctx, `INSERT INTO auto_away (id, enabled, message, delay) VALUES (1, ?, ?, ?)
        ON CONFLICT (id) DO UPDATE SET enabled = excluded.enabled, message = excluded.message, delay = excluded.delay`,
		away.Enabled, away.Message, away.Delay)
	if err != nil {
		return fmt.Errorf("save the auto away setting: %w", err)
	}
	return nil
}
