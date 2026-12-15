package history

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"

	"github.com/s0up4200/blabbrr/internal/domain"
)

type SavedChannel struct {
	Name   string
	Closed bool
}

func (r *Reader) SavedChannels(ctx context.Context, id domain.NetworkID) ([]SavedChannel, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT name,closed FROM buffers WHERE network_id=? AND kind=? ORDER BY folded`, id, domain.BufferChannel)
	if err != nil {
		return nil, fmt.Errorf("read saved channels: %w", err)
	}
	channels, err := collect(rows, func(row *sql.Rows) (SavedChannel, error) {
		var ch SavedChannel
		err := row.Scan(&ch.Name, &ch.Closed)
		return ch, err
	})
	if err != nil {
		return nil, fmt.Errorf("read saved channels: %w", err)
	}
	return channels, nil
}

func (s *Store) SaveDirect(ctx context.Context, id domain.NetworkID, config domain.NetworkConfig) (domain.Network, []domain.Buffer, error) {
	blob, err := json.Marshal(storedNetwork{Config: config, Secrets: config.Secrets})
	if err != nil {
		return domain.Network{}, nil, fmt.Errorf("encode direct network: %w", err)
	}
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return domain.Network{}, nil, fmt.Errorf("begin connection change: %w", err)
	}
	defer rollback(tx)
	var row *sql.Row
	if id == 0 {
		row = tx.QueryRowContext(ctx, `INSERT INTO networks(name,config,position) VALUES(?,?,(SELECT coalesce(max(position),0)+1 FROM networks)) RETURNING id,muted,position`, config.Name, string(blob))
	} else {
		row = tx.QueryRowContext(ctx, `UPDATE networks SET config=? WHERE id=? AND name=? RETURNING id,muted,position`, string(blob), id, config.Name)
	}
	saved := domain.Network{Config: config}
	if err := row.Scan(&saved.ID, &saved.Muted, &saved.Position); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return domain.Network{}, nil, ErrNotFound
		}
		return domain.Network{}, nil, fmt.Errorf("save direct connection: %w", err)
	}
	var changed []domain.Buffer
	open := func(name string, kind domain.BufferKind) error {
		folded := domain.Fold(name)
		if id != 0 {
			var closed bool
			err := tx.QueryRowContext(ctx, `SELECT closed FROM buffers WHERE network_id=? AND folded=? AND kind=?`, id, folded, kind).Scan(&closed)
			if err == nil && !closed {
				return nil
			}
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return fmt.Errorf("check direct conversation: %w", err)
			}
		}
		var buffer domain.BufferID
		err := tx.QueryRowContext(ctx, `INSERT INTO buffers(network_id,name,folded,kind,muted) VALUES(?,?,?,?,0)
 ON CONFLICT(network_id,folded) DO UPDATE SET closed=0 WHERE kind=excluded.kind RETURNING id`, saved.ID, name, folded, kind).Scan(&buffer)
		if err != nil {
			return fmt.Errorf("open direct conversation: %w", err)
		}
		room, err := loadBuffer(ctx, tx, buffer)
		if err != nil {
			return err
		}
		changed = append(changed, room)
		return nil
	}
	if err := open(domain.ServerBufferName, domain.BufferServer); err != nil {
		return domain.Network{}, nil, err
	}
	for _, ch := range config.Channels {
		if err := open(ch.Name, domain.BufferChannel); err != nil {
			return domain.Network{}, nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return domain.Network{}, nil, fmt.Errorf("commit direct connection: %w", err)
	}
	return saved, changed, nil
}
