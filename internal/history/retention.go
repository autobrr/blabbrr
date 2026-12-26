package history

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
)

var (
	ErrRetention      = errors.New("history: invalid retention setting")
	ErrStaleRetention = errors.New("history: settings changed, preview again")
)

type Retention struct {
	Days           int  `json:"days"`
	Count          int  `json:"count"`
	IncludeEarlier bool `json:"includeEarlier"`
}

func (r Retention) Forever() bool { return r.Days == 0 && r.Count == 0 }

type RetentionChange struct {
	Resume  bool             `json:"resume"`
	Network domain.NetworkID `json:"network"`
	Buffer  domain.BufferID  `json:"buffer"`
	Rule    *Retention       `json:"rule"`
}

func (c RetentionChange) validate() error {
	if c.Resume {
		if c.Buffer != 0 || c.Network != 0 || c.Rule != nil {
			return ErrRetention
		}
		return nil
	}
	if c.Buffer < 0 || c.Network < 0 || c.Buffer != 0 && c.Network != 0 {
		return ErrRetention
	}
	if c.Rule == nil {
		if c.Buffer == 0 && c.Network == 0 {
			return fmt.Errorf("%w: the default cannot inherit", ErrRetention)
		}
		return nil
	}
	r := *c.Rule
	if r.Days < 0 || r.Days > 36500 || r.Count < 0 || r.Count > 1_000_000_000 || r.Forever() && r.IncludeEarlier {
		return ErrRetention
	}
	return nil
}

type NetworkRetention struct {
	ID      domain.NetworkID `json:"id"`
	Name    string           `json:"name"`
	Rule    *Retention       `json:"rule"`
	address string
}

type RoomRetention struct {
	ID         domain.BufferID   `json:"id"`
	Network    domain.NetworkID  `json:"network"`
	Name       string            `json:"name"`
	Kind       domain.BufferKind `json:"kind"`
	Type       string            `json:"type"`
	DetectedBy string            `json:"detectedBy"`
	Rule       *Retention        `json:"rule"`
	Effective  Retention         `json:"effective"`
	Source     string            `json:"source"`
	Closed     bool              `json:"closed"`
}

type Storage struct {
	Logging         Logging            `json:"logging"`
	PendingWALPages int64              `json:"pendingWalPages,omitempty"`
	FileBytes       int64              `json:"fileBytes"`
	WALBytes        int64              `json:"walBytes"`
	Paused          bool               `json:"paused"`
	Revision        int64              `json:"revision"`
	Default         Retention          `json:"default"`
	Networks        []NetworkRetention `json:"networks"`
	Rooms           []RoomRetention    `json:"rooms"`
	DatabaseBytes   int64              `json:"databaseBytes"`
	ReusableBytes   int64              `json:"reusableBytes"`
	Expired         int64              `json:"expired"`
	LastCheck       int64              `json:"lastCheck"`
	// Deleting counts deleted conversations whose history is still being removed.
	Deleting int `json:"deleting,omitempty"`
}

func (r *Reader) Storage(ctx context.Context, detect func(string, string) string) (Storage, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return Storage{}, fmt.Errorf("read storage: %w", err)
	}
	defer rollback(tx)
	current, err := storage(ctx, tx, detect)
	if err != nil {
		return Storage{}, err
	}
	current.Logging, err = readLogging(ctx, tx)
	if err != nil {
		return Storage{}, err
	}
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM buffers WHERE deleting`).Scan(&current.Deleting); err != nil {
		return Storage{}, fmt.Errorf("count deleted conversations: %w", err)
	}
	current.Paused = clockGap(current.LastCheck, time.Now())
	current.FileBytes, err = fileSize(r.path)
	if err != nil {
		return Storage{}, err
	}
	current.PendingWALPages = r.waitingPages.Load()
	current.WALBytes, err = fileSize(r.path + "-wal")
	return current, err
}

func fileSize(path string) (int64, error) {
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("read history file size: %w", err)
	}
	return info.Size(), nil
}

func clockGap(previous int64, now time.Time) bool {
	if previous == 0 {
		return false
	}
	delta := now.Sub(time.Unix(previous, 0))
	return delta < -time.Minute || delta > maxClockGap
}

func storage(ctx context.Context, db queryer, detect func(string, string) string) (Storage, error) {
	var current Storage
	var policy string
	if err := db.QueryRowContext(ctx, `SELECT revision,retention,expired,last_check FROM history_settings`).Scan(&current.Revision, &policy, &current.Expired, &current.LastCheck); err != nil {
		return Storage{}, fmt.Errorf("read retention defaults: %w", err)
	}
	if err := json.Unmarshal([]byte(policy), &current.Default); err != nil {
		return Storage{}, fmt.Errorf("decode default retention: %w", err)
	}
	if err := db.QueryRowContext(ctx, `SELECT page_count*page_size,freelist_count*page_size FROM pragma_page_count,pragma_page_size,pragma_freelist_count`).Scan(&current.DatabaseBytes, &current.ReusableBytes); err != nil {
		return Storage{}, fmt.Errorf("read database usage: %w", err)
	}
	networks, err := db.QueryContext(ctx, `SELECT id,name,coalesce(json_extract(config,'$.config.address'),''),retention
 FROM networks WHERE name!=`+removedNetworks+` ORDER BY position,id`)
	if err != nil {
		return Storage{}, fmt.Errorf("list network retention: %w", err)
	}
	parents := make(map[domain.NetworkID]NetworkRetention)
	current.Networks, err = collect(networks, func(row *sql.Rows) (NetworkRetention, error) {
		var network NetworkRetention
		var raw *string
		if err := row.Scan(&network.ID, &network.Name, &network.address, &raw); err != nil {
			return network, err
		}
		if raw != nil {
			if err := json.Unmarshal([]byte(*raw), &network.Rule); err != nil {
				return network, err
			}
		}
		parents[network.ID] = network
		return network, nil
	})
	if err != nil {
		return Storage{}, fmt.Errorf("read network retention: %w", err)
	}
	buffers, err := db.QueryContext(ctx, `SELECT id,network_id,name,kind,channel_type,retention,closed FROM buffers WHERE NOT deleting ORDER BY network_id,kind,folded`)
	if err != nil {
		return Storage{}, fmt.Errorf("list conversation retention: %w", err)
	}
	current.Rooms, err = collect(buffers, func(row *sql.Rows) (RoomRetention, error) {
		var room RoomRetention
		var raw *string
		if err := row.Scan(&room.ID, &room.Network, &room.Name, &room.Kind, &room.Type, &raw, &room.Closed); err != nil {
			return room, err
		}
		if raw != nil {
			if err := json.Unmarshal([]byte(*raw), &room.Rule); err != nil {
				return room, err
			}
		}
		parent := parents[room.Network]
		if detect != nil && room.Kind == domain.BufferChannel {
			room.DetectedBy = detect(parent.address, room.Name)
		}
		room.Effective, room.Source = effective(current.Default, parent.Rule, room.Rule)
		return room, nil
	})
	if err != nil {
		return Storage{}, fmt.Errorf("read conversation retention: %w", err)
	}
	return current, nil
}

func effective(fallback Retention, network, room *Retention) (Retention, string) {
	switch {
	case room != nil:
		return *room, "buffer"
	case network != nil:
		return *network, "network"
	default:
		return fallback, "default"
	}
}

func (s *Store) SetChannelType(ctx context.Context, buffer domain.BufferID, kind string) error {
	if kind != "auto" && kind != "chat" && kind != "announce" {
		return ErrRetention
	}
	result, err := s.writer.ExecContext(ctx, `UPDATE buffers SET channel_type=? WHERE id=? AND kind='channel' AND NOT deleting`, kind, buffer)
	if err != nil {
		return fmt.Errorf("save channel type: %w", err)
	}
	ok, err := changedOne(result, "save channel type")
	if err != nil {
		return err
	}
	if !ok {
		return ErrNotFound
	}
	return nil
}

func (s *Store) SetRetention(ctx context.Context, change RetentionChange, revision int64, now time.Time) error {
	if err := change.validate(); err != nil {
		return err
	}
	var value any
	if change.Rule != nil {
		encoded, err := json.Marshal(change.Rule)
		if err != nil {
			return fmt.Errorf("encode retention: %w", err)
		}
		value = string(encoded)
	}
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin retention change: %w", err)
	}
	defer rollback(tx)
	var last int64
	if err := tx.QueryRowContext(ctx, "SELECT last_check FROM history_settings").Scan(&last); err != nil {
		return fmt.Errorf("check the retention clock: %w", err)
	}
	if change.Resume && !clockGap(last, now) {
		return ErrStaleRetention
	}
	if change.Resume || !clockGap(last, now) {
		last = now.Unix()
	}
	result, err := tx.ExecContext(ctx, `UPDATE history_settings SET revision=revision+1,last_check=? WHERE revision=?`, last, revision)
	if err != nil {
		return fmt.Errorf("advance retention version: %w", err)
	}
	ok, err := changedOne(result, "advance retention version")
	if err != nil {
		return err
	}
	if !ok {
		return ErrStaleRetention
	}
	switch {
	case change.Resume:
		return tx.Commit()
	case change.Buffer != 0:
		result, err = tx.ExecContext(ctx, `UPDATE buffers SET retention=? WHERE id=? AND NOT deleting`, value, change.Buffer)
	case change.Network != 0:
		result, err = tx.ExecContext(ctx, `UPDATE networks SET retention=? WHERE id=?`, value, change.Network)
	default:
		result, err = tx.ExecContext(ctx, `UPDATE history_settings SET retention=? WHERE id=1`, value)
	}
	if err != nil {
		return fmt.Errorf("set retention: %w", err)
	}
	ok, err = changedOne(result, "set retention")
	if err != nil {
		return err
	}
	if !ok {
		return ErrNotFound
	}
	return tx.Commit()
}
