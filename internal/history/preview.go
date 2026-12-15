package history

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
)

const previewBatchSize = 8192

type RetentionPreview struct {
	Revision int64        `json:"revision"`
	Rooms    []RoomImpact `json:"rooms"`
}

type RoomImpact struct {
	Buffer       domain.BufferID  `json:"buffer"`
	Effective    Retention        `json:"effective"`
	Expiring     int64            `json:"expiring"`
	Protected    int64            `json:"protected"`
	PayloadBytes int64            `json:"payloadBytes"`
	Oldest       domain.UnixMilli `json:"oldest"`
}

func (r *Reader) PreviewRetention(ctx context.Context, change RetentionChange, now time.Time) (RetentionPreview, error) {
	if err := change.validate(); err != nil {
		return RetentionPreview{}, err
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return RetentionPreview{}, fmt.Errorf("read a retention preview: %w", err)
	}
	defer rollback(tx)
	current, err := storage(ctx, tx, nil)
	if err != nil {
		return RetentionPreview{}, err
	}
	var head domain.MessageID
	if err := tx.QueryRowContext(ctx, "SELECT coalesce(max(id),0) FROM message_log").Scan(&head); err != nil {
		return RetentionPreview{}, fmt.Errorf("read preview boundary: %w", err)
	}
	if change.Resume && !clockGap(current.LastCheck, now) {
		return RetentionPreview{}, ErrStaleRetention
	}
	preview := RetentionPreview{Revision: current.Revision}
	found := change.Network == 0 && change.Buffer == 0
	parents := make(map[domain.NetworkID]*Retention, len(current.Networks))
	for _, parent := range current.Networks {
		if parent.ID == change.Network {
			parent.Rule = change.Rule
			found = true
		}
		parents[parent.ID] = parent.Rule
	}
	if !change.Resume && change.Network == 0 && change.Buffer == 0 {
		current.Default = *change.Rule
	}
	for _, room := range current.Rooms {
		switch {
		case change.Buffer != 0:
			if room.ID != change.Buffer {
				continue
			}
			found = true
			room.Rule = change.Rule
		case change.Network != 0:
			if room.Network != change.Network || room.Rule != nil {
				continue
			}
		case !change.Resume && (room.Rule != nil || parents[room.Network] != nil):
			continue
		}
		policy, _ := effective(current.Default, parents[room.Network], room.Rule)
		if change.Resume && policy.Forever() {
			continue
		}
		impact := RoomImpact{Buffer: room.ID, Effective: policy}
		if !policy.Forever() {
			limits, err := thresholds(ctx, tx, policy, room.ID, now, head)
			if err != nil {
				return RetentionPreview{}, err
			}
			if err := previewRoom(ctx, tx, limits, head, &impact); err != nil {
				return RetentionPreview{}, err
			}
		}
		preview.Rooms = append(preview.Rooms, impact)
	}
	if !found {
		return RetentionPreview{}, ErrNotFound
	}
	if err := tx.Commit(); err != nil {
		return RetentionPreview{}, fmt.Errorf("finish preview snapshot: %w", err)
	}
	var revision int64
	if err := r.db.QueryRowContext(ctx, "SELECT revision FROM history_settings").Scan(&revision); err != nil {
		return RetentionPreview{}, fmt.Errorf("check retention preview: %w", err)
	}
	if current.Revision != revision {
		return RetentionPreview{}, ErrStaleRetention
	}
	return preview, nil
}

func previewRows(ctx context.Context, tx *sql.Tx, limits retentionLimits, after, head domain.MessageID, impact *previewTotal, scope string, extra ...any) error {
	for after < head {
		var n, expiring, protected, size int64
		var oldest *domain.UnixMilli
		args := append(limits.args(), after, head, previewBatchSize)
		err := tx.QueryRowContext(ctx, `WITH candidates AS (
 SELECT id,ts,text,style,original_bytes,`+pastLimit+` AS outside,`+canExpire+` AS eligible
 FROM message_log WHERE buffer_id=?1 AND id>?6 AND id<=?7 `+scope+` ORDER BY id LIMIT ?8)
 SELECT count(*),coalesce(max(id),0),count(*) FILTER(WHERE outside AND eligible),
 count(*) FILTER(WHERE outside AND NOT eligible),
 coalesce(sum(coalesce(original_bytes,length(CAST(text AS BLOB))+coalesce(length(CAST(style AS BLOB)),0))) FILTER(WHERE outside AND eligible),0),
 min(ts) FILTER(WHERE NOT outside OR NOT eligible)
 FROM candidates`, append(args, extra...)...).Scan(&n, &after, &expiring, &protected, &size, &oldest)
		if err != nil {
			return fmt.Errorf("preview retention in buffer %d: %w", limits.buffer, err)
		}
		impact.Expiring += expiring
		impact.Protected += protected
		impact.PayloadBytes += size
		if oldest != nil {
			impact.keep(*oldest)
		}
		if n < previewBatchSize {
			break
		}
	}
	return nil
}

const pastLimit = `(id <= ?2 OR (?3>0 AND coalesce(received,ts/1000) <= ?3))`
const protectedFlags = flagBookmark | flagSelf | flagHighlight
const canExpire = `(flags & ?4 = 0 AND client_tag IS NULL AND (received IS NOT NULL OR ?5))`

type retentionLimits struct {
	buffer  domain.BufferID
	through domain.MessageID
	cutoff  int64
	earlier bool
}

func (l retentionLimits) args() []any {
	return []any{l.buffer, l.through, l.cutoff, protectedFlags, l.earlier}
}

func thresholds(ctx context.Context, tx *sql.Tx, rule Retention, id domain.BufferID, now time.Time, head domain.MessageID) (retentionLimits, error) {
	limits := retentionLimits{buffer: id, earlier: rule.IncludeEarlier}
	if rule.Days > 0 {
		limits.cutoff = now.Unix() - int64(rule.Days)*86400
	}
	if rule.Count > 0 && int64(rule.Count) < int64(head) {
		err := tx.QueryRowContext(ctx, `SELECT coalesce((SELECT id FROM message_log WHERE buffer_id=? AND id<=? ORDER BY id DESC LIMIT 1 OFFSET ?),0)`, id, head, rule.Count).Scan(&limits.through)
		if err != nil {
			return retentionLimits{}, fmt.Errorf("find the message count cutoff: %w", err)
		}
	}
	return limits, nil
}
