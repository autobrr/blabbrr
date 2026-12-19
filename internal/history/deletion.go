package history

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"

	"github.com/s0up4200/blabbrr/internal/domain"
)

var (
	// ErrDeleteKind refuses the server conversation of a network.
	ErrDeleteKind = errors.New("only a channel or a private chat can be deleted")
	// ErrDeleteOpen refuses a conversation that is still open, saved on the network or read by autobrr.
	ErrDeleteOpen = errors.New("leave or close the conversation before deleting it")
	// ErrDeleteGranted refuses to drop a channel that autobrr reads from the saved channels.
	ErrDeleteGranted = errors.New("autobrr reads this channel")
)

// liveRooms leaves out the messages of conversations that are being deleted.
const liveRooms = `m.buffer_id NOT IN (SELECT id FROM buffers WHERE deleting)`

const (
	deletionRows   = 64
	deletionBlocks = 2
)

// CheckpointBehind reports that the write-ahead log waits for a checkpoint,
// so background removal should wait too.
func (s *Store) CheckpointBehind() bool {
	return s.waitingPages.Load() > maxPendingPages/2
}

// DeletionSize counts the messages that deleting a conversation removes.
func (r *Reader) DeletionSize(ctx context.Context, id domain.BufferID) (int64, error) {
	var count int64
	err := r.db.QueryRowContext(ctx, `SELECT count(*) FROM message_log WHERE buffer_id=?1 AND EXISTS (SELECT 1 FROM buffers WHERE id=?1 AND NOT deleting)`, id).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("count the messages of conversation %d: %w", id, err)
	}
	if count == 0 {
		if _, err := r.BufferMeta(ctx, id); err != nil {
			return 0, err
		}
	}
	return count, nil
}

// AutobrrChannels lists the channels of a network that autobrr may read.
func (r *Reader) AutobrrChannels(ctx context.Context, network domain.NetworkID) ([]string, error) {
	return autobrrChannels(ctx, r.db, network)
}

func autobrrChannels(ctx context.Context, db queryer, network domain.NetworkID) ([]string, error) {
	var raw string
	err := db.QueryRowContext(ctx, `SELECT channels FROM autobrr_grants WHERE network_id=?`, network).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read the autobrr channels of network %d: %w", network, err)
	}
	var channels []string
	if err := json.Unmarshal([]byte(raw), &channels); err != nil {
		return nil, fmt.Errorf("decode the autobrr channels of network %d: %w", network, err)
	}
	return channels, nil
}

// deleting reports whether a conversation is being deleted. Expiry and event
// cleanup leave its history to the deletion.
func deleting(ctx context.Context, tx *sql.Tx, id domain.BufferID) (bool, error) {
	var gone bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM buffers WHERE id = ? AND deleting)`, id).Scan(&gone)
	if err != nil {
		return false, fmt.Errorf("check the conversation: %w", err)
	}
	return gone, nil
}

// UpdateNetworkUnlessGranted saves a network's settings, unless autobrr reads
// channel. The grant is read in the same transaction as the save, so a grant
// issued meanwhile is refused here rather than revoked by the save.
func (s *Store) UpdateNetworkUnlessGranted(ctx context.Context, network domain.Network, channel string) error {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin updating network %q: %w", network.Config.Name, err)
	}
	defer rollback(tx)
	if network.ID == 0 {
		return ErrNotFound
	}
	if channel != "" {
		granted, err := autobrrChannels(ctx, tx, network.ID)
		if err != nil {
			return err
		}
		folded := domain.Fold(channel)
		if slices.ContainsFunc(granted, func(name string) bool { return domain.Fold(name) == folded }) {
			return ErrDeleteGranted
		}
	}
	if _, err := writeNetwork(ctx, tx, s.keys, network.ID, network.Config); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit network %q: %w", network.Config.Name, err)
	}
	return nil
}

// BeginDeletion takes a hidden conversation out of every list and frees its
// name, so a later join or message starts a new, empty conversation.
// DeleteStep then removes its history in small batches.
func (s *Store) BeginDeletion(ctx context.Context, id domain.BufferID) (domain.Buffer, error) {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return domain.Buffer{}, fmt.Errorf("begin conversation delete: %w", err)
	}
	defer rollback(tx)
	buffer, err := loadBuffer(ctx, tx, id)
	if err != nil {
		return domain.Buffer{}, err
	}
	if buffer.Kind != domain.BufferChannel && buffer.Kind != domain.BufferQuery {
		return domain.Buffer{}, ErrDeleteKind
	}
	if !buffer.Closed {
		return domain.Buffer{}, ErrDeleteOpen
	}
	if buffer.Kind == domain.BufferChannel {
		var blob string
		if err := tx.QueryRowContext(ctx, `SELECT config FROM networks WHERE id=?`, buffer.Network).Scan(&blob); err != nil {
			return domain.Buffer{}, fmt.Errorf("read the network of conversation %d: %w", id, err)
		}
		config, _, err := openNetwork(s.keys, buffer.Network, blob)
		if err != nil {
			return domain.Buffer{}, err
		}
		granted, err := autobrrChannels(ctx, tx, buffer.Network)
		if err != nil {
			return domain.Buffer{}, err
		}
		folded := domain.Fold(buffer.Name)
		saved := slices.ContainsFunc(config.Channels, func(c domain.ChannelConfig) bool { return domain.Fold(c.Name) == folded })
		if saved || slices.ContainsFunc(granted, func(name string) bool { return domain.Fold(name) == folded }) {
			return domain.Buffer{}, ErrDeleteOpen
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE buffers SET deleting=1, folded=char(0)||id WHERE id=?`, id); err != nil {
		return domain.Buffer{}, fmt.Errorf("hide conversation %d for deletion: %w", id, err)
	}
	if err := tx.Commit(); err != nil {
		return domain.Buffer{}, fmt.Errorf("commit conversation delete: %w", err)
	}
	return buffer, nil
}

// DeleteStep removes one batch of a conversation that BeginDeletion hid, and
// the conversation itself once its history is gone. It reports whether any
// conversation still waits for removal.
func (s *Store) DeleteStep(ctx context.Context) (bool, error) {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("begin history removal: %w", err)
	}
	defer rollback(tx)
	var room domain.BufferID
	err = tx.QueryRowContext(ctx, `SELECT id FROM buffers WHERE deleting ORDER BY id LIMIT 1`).Scan(&room)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("find a deleted conversation: %w", err)
	}
	loose, blocks, err := nextDeletion(ctx, tx, room)
	if err != nil {
		return false, err
	}
	removed := 0
	if len(loose) > 0 {
		ids, err := json.Marshal(loose)
		if err != nil {
			return false, err
		}
		const where = ` WHERE buffer_id=? AND id IN (SELECT value FROM json_each(?))`
		if err := removePostings(ctx, tx, loose[0], loose[len(loose)-1], where, room, string(ids)); err != nil {
			return false, fmt.Errorf("remove deleted messages from search: %w", err)
		}
		result, err := tx.ExecContext(ctx, `DELETE FROM message_log`+where, room, string(ids))
		if err != nil {
			return false, fmt.Errorf("remove deleted messages: %w", err)
		}
		n, err := result.RowsAffected()
		if err != nil {
			return false, err
		}
		removed += int(n)
	}
	for _, block := range blocks {
		result, err := tx.ExecContext(ctx, `DELETE FROM message_log WHERE buffer_id=?1 AND block_id=?2
 AND id BETWEEN (SELECT first_id FROM history_blocks WHERE id=?2) AND (SELECT last_id FROM history_blocks WHERE id=?2)`, room, block)
		if err != nil {
			return false, fmt.Errorf("remove a deleted history block: %w", err)
		}
		n, err := result.RowsAffected()
		if err != nil {
			return false, err
		}
		removed += int(n)
		if _, err := tx.ExecContext(ctx, `DELETE FROM history_blocks WHERE id=?`, block); err != nil {
			return false, fmt.Errorf("remove a deleted history block: %w", err)
		}
	}
	if removed == 0 {
		if _, err := tx.ExecContext(ctx, `DELETE FROM buffers WHERE id=? AND deleting`, room); err != nil {
			return false, fmt.Errorf("remove deleted conversation %d: %w", room, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("commit history removal: %w", err)
	}
	if removed == 0 || len(blocks) > 0 {
		clearBlocks()
	}
	s.wrote(removed)
	return true, nil
}

// nextDeletion picks the oldest messages of a deleted conversation: up to
// deletionRows loose messages and whole compressed blocks, at most
// deletionBlocks of them.
func nextDeletion(ctx context.Context, tx *sql.Tx, room domain.BufferID) ([]domain.MessageID, []int64, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id, coalesce(block_id,0) FROM message_log WHERE buffer_id=? ORDER BY id LIMIT ?`, room, deletionRows)
	if err != nil {
		return nil, nil, fmt.Errorf("read deleted messages: %w", err)
	}
	defer rows.Close()
	var loose []domain.MessageID
	var blocks []int64
	for rows.Next() {
		var id domain.MessageID
		var block int64
		if err := rows.Scan(&id, &block); err != nil {
			return nil, nil, err
		}
		if block == 0 {
			loose = append(loose, id)
			continue
		}
		if !slices.Contains(blocks, block) {
			if len(blocks) == deletionBlocks {
				break
			}
			blocks = append(blocks, block)
		}
	}
	return loose, blocks, rows.Err()
}
