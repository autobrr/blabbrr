package history

import (
	"context"
	"database/sql"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
)

func (w *roomWriter) packSaved(ctx context.Context) error {
	through, err := recentBoundary(ctx, w.job.db, w.id, DefaultRecentMessages)
	if err != nil {
		return err
	}
	if !w.room.filling() {
		through = min(through, w.first-1)
	}
	var after domain.MessageID
	req := SealRequest{Buffer: w.id, Cutoff: w.job.cutoff, Through: through, after: &after}
	for after < through {
		if err := w.job.space(8 * maxBlockSize); err != nil {
			return err
		}
		tx, err := w.job.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if err := packPlain(ctx, tx, req, indexedRows); err != nil {
			rollback(tx)
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

func (b *Batch) packNewNetworks(ctx context.Context) error {
	if len(b.networks) == 0 {
		return nil
	}
	if err := b.Compression.validate(); err != nil {
		return err
	}
	if err := createCompressionIndexes(ctx, b.tx); err != nil {
		return err
	}
	cutoff := time.Now().UTC().AddDate(0, 0, -b.Compression.Days)
	for _, network := range b.networks {
		rows, err := b.tx.QueryContext(ctx, `SELECT b.id,b.kind,b.name,b.channel_type,coalesce(json_extract(n.config,'$.config.address'),'')
 FROM buffers b JOIN networks n ON n.id=b.network_id WHERE n.id=?`, network)
		if err != nil {
			return err
		}
		rooms, err := collect(rows, func(row *sql.Rows) (domain.BufferID, error) {
			var policy RoomRetention
			var address string
			if err := row.Scan(&policy.ID, &policy.Kind, &policy.Name, &policy.Type, &address); err != nil {
				return 0, err
			}
			if b.Compression.compresses(policy, address) {
				return policy.ID, nil
			}
			return 0, nil
		})
		if err != nil {
			return err
		}
		for _, room := range rooms {
			if room == 0 {
				continue
			}
			through, err := recentBoundary(ctx, b.tx, room, b.Compression.Recent)
			if err != nil {
				return err
			}
			var after domain.MessageID
			req := SealRequest{Buffer: room, Cutoff: cutoff, Through: through, after: &after}
			for after < through {
				if err := packPlain(ctx, b.tx, req, unindexedRows); err != nil {
					return err
				}
				if err := b.measure(ctx); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (o CompactOptions) compresses(room RoomRetention, address string) bool {
	if o.All {
		return true
	}
	if room.Kind != domain.BufferChannel {
		return false
	}
	room.DetectedBy = o.AnnounceSource(address, room.Name)
	return room.announce()
}

func packPlain(ctx context.Context, tx *sql.Tx, req SealRequest, rows blockRows) error {
	for i := 0; i < 8; i++ {
		source, err := readBlock(ctx, tx, req)
		if err != nil {
			return err
		}
		if source.through == 0 {
			*req.after = req.Through
			return nil
		}
		*req.after = source.through
		if len(source.lines) == 0 {
			continue
		}
		block, err := encodeBlock(source.lines)
		if err != nil {
			return err
		}
		if block.storageSize() < block.raw {
			if err := installBlock(ctx, tx, req.Buffer, source, block, rows); err != nil {
				return err
			}
		}
	}
	return nil
}
