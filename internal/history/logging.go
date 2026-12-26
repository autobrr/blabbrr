package history

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"

	"github.com/s0up4200/blabbrr/internal/domain"
)

var (
	ErrLogging      = errors.New("history: invalid event logging rule")
	ErrStaleLogging = errors.New("history: event logging changed. Reload the latest choices")
)

type EventRule map[string]string

type Logging struct {
	Revision int64                          `json:"revision"`
	All      EventRule                      `json:"all"`
	Networks map[domain.NetworkID]EventRule `json:"networks"`
	Rooms    map[domain.BufferID]EventRule  `json:"rooms"`
}

type LoggingChange struct {
	Revision int64            `json:"revision"`
	Network  domain.NetworkID `json:"network"`
	Buffer   domain.BufferID  `json:"buffer"`
	Rule     EventRule        `json:"rule"`
}

func (r EventRule) valid() bool {
	if r == nil {
		return false
	}
	for kind, setting := range r {
		if domain.EventBit(domain.MessageKind(kind)) == 0 || setting != "save" && setting != "skip" {
			return false
		}
	}
	return true
}

func (p Logging) Skips(network domain.NetworkID, room domain.BufferID, kind domain.MessageKind) bool {
	if domain.EventBit(kind) == 0 {
		return false
	}
	if choice := p.Rooms[room][string(kind)]; choice != "" {
		return choice == "skip"
	}
	if choice := p.Networks[network][string(kind)]; choice != "" {
		return choice == "skip"
	}
	return p.All[string(kind)] == "skip"
}

func (r *Reader) Logging(ctx context.Context) (Logging, error) {
	return readLogging(ctx, r.db)
}

func readLogging(ctx context.Context, db queryer) (Logging, error) {
	rows, err := db.QueryContext(ctx, `
 SELECT event_revision,0,0,coalesce(event_logging,'{}') FROM history_settings
 UNION ALL SELECT 0,id,0,event_logging FROM networks WHERE event_logging IS NOT NULL AND name!=`+removedNetworks+`
 UNION ALL SELECT 0,0,id,event_logging FROM buffers WHERE event_logging IS NOT NULL AND NOT deleting`)
	if err != nil {
		return Logging{}, fmt.Errorf("read event logging settings: %w", err)
	}
	defer rows.Close()
	prefs := Logging{Networks: make(map[domain.NetworkID]EventRule), Rooms: make(map[domain.BufferID]EventRule)}
	for rows.Next() {
		var revision int64
		var network domain.NetworkID
		var buffer domain.BufferID
		var raw string
		if err := rows.Scan(&revision, &network, &buffer, &raw); err != nil {
			return Logging{}, err
		}
		var rule EventRule
		if err := json.Unmarshal([]byte(raw), &rule); err != nil || !rule.valid() {
			return Logging{}, ErrLogging
		}
		switch {
		case network != 0:
			prefs.Networks[network] = rule
		case buffer != 0:
			prefs.Rooms[buffer] = rule
		default:
			prefs.All, prefs.Revision = rule, revision
		}
	}
	if err := rows.Err(); err != nil {
		return Logging{}, err
	}
	if prefs.All == nil {
		return Logging{}, ErrLogging
	}
	return prefs, nil
}

func (s *Store) SetLogging(ctx context.Context, c LoggingChange) (Logging, error) {
	if !c.Rule.valid() || c.Revision < 0 || c.Network < 0 || c.Buffer < 0 || c.Network != 0 && c.Buffer != 0 {
		return Logging{}, ErrLogging
	}
	var rule any
	if len(c.Rule) > 0 {
		raw, err := json.Marshal(c.Rule)
		if err != nil {
			return Logging{}, err
		}
		rule = string(raw)
	}
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return Logging{}, err
	}
	defer rollback(tx)
	result, err := tx.ExecContext(ctx, "UPDATE history_settings SET event_revision=event_revision+1 WHERE event_revision=?", c.Revision)
	if err != nil {
		return Logging{}, err
	}
	if ok, err := changedOne(result, "update event logging version"); err != nil {
		return Logging{}, err
	} else if !ok {
		return Logging{}, ErrStaleLogging
	}
	switch {
	case c.Buffer != 0:
		result, err = tx.ExecContext(ctx, "UPDATE buffers SET event_logging=? WHERE id=? AND NOT deleting", rule, c.Buffer)
	case c.Network != 0:
		result, err = tx.ExecContext(ctx, "UPDATE networks SET event_logging=? WHERE id=? AND name!="+removedNetworks, rule, c.Network)
	default:
		result, err = tx.ExecContext(ctx, "UPDATE history_settings SET event_logging=?", rule)
	}
	if err != nil {
		return Logging{}, fmt.Errorf("save event logging settings: %w", err)
	}
	if ok, err := changedOne(result, "save event logging"); err != nil {
		return Logging{}, err
	} else if !ok {
		return Logging{}, ErrNotFound
	}
	updated, err := readLogging(ctx, tx)
	if err != nil {
		return Logging{}, err
	}
	return updated, tx.Commit()
}
