package history

import (
	"context"
	"database/sql"
	"encoding/binary"
	"fmt"
	"hash/crc32"

	"github.com/s0up4200/blabbrr/internal/domain"
)

type blockCounts struct {
	Room                   domain.BufferID
	First, Last, LastLink  domain.MessageID
	Oldest                 domain.UnixMilli
	MinReceipt, MaxReceipt int64
	Records                int64
	All, Live              eligibility
}

type eligibility struct {
	Eligible, Bytes int64
	OldestKept      domain.UnixMilli
}

func (c *blockCounts) add(room domain.BufferID, id domain.MessageID, ts domain.UnixMilli, received int64, live, eligible, link bool, n int) {
	if c.Records == 0 {
		c.Room, c.First, c.Oldest = room, id, ts
		c.MinReceipt, c.MaxReceipt = received, received
	}
	c.Last = id
	if link {
		c.LastLink = id
	}
	c.Oldest = min(c.Oldest, ts)
	c.MinReceipt = min(c.MinReceipt, received)
	c.MaxReceipt = max(c.MaxReceipt, received)
	c.All.add(ts, n, c.Records, eligible)
	c.Live.add(ts, n, c.Records, live && eligible)
	c.Records++
}

func (s *eligibility) add(ts domain.UnixMilli, n int, previous int64, eligible bool) {
	if eligible {
		s.Eligible++
		s.Bytes += int64(n)
		return
	}
	if s.Eligible == previous || ts < s.OldestKept {
		s.OldestKept = ts
	}
}

func (b compressedBlock) storageSize() int {
	return len(b.data) + len(b.filter) + binary.Size(blockCounts{}) + 4
}

func (c *blockCounts) encode() ([]byte, error) {
	data, err := binary.Append(nil, binary.LittleEndian, c)
	if err != nil {
		return nil, fmt.Errorf("encode block counts: %w", err)
	}
	return binary.LittleEndian.AppendUint32(data, crc32.ChecksumIEEE(data)), nil
}

func (c *blockCounts) decode(data []byte) bool {
	n := len(data) - 4
	if n != binary.Size(c) || crc32.ChecksumIEEE(data[:n]) != binary.LittleEndian.Uint32(data[n:]) {
		return false
	}
	_, err := binary.Decode(data[:n], binary.LittleEndian, c)
	return err == nil
}

type previewTotal struct {
	*RoomImpact
	haveOldest bool
}

func (out *previewTotal) keep(ts domain.UnixMilli) {
	if !out.haveOldest || ts < out.Oldest {
		out.Oldest = ts
		out.haveOldest = true
	}
}

func (out *previewTotal) include(counts *blockCounts, limits retentionLimits) bool {
	switch {
	case counts.Last <= limits.through || limits.cutoff > 0 && counts.MaxReceipt <= limits.cutoff:
		part := counts.Live
		if limits.earlier {
			part = counts.All
		}
		out.Expiring += part.Eligible
		out.Protected += counts.Records - part.Eligible
		out.PayloadBytes += part.Bytes
		if counts.Records > part.Eligible {
			out.keep(part.OldestKept)
		}
		return true
	case counts.First > limits.through && (limits.cutoff <= 0 || counts.MinReceipt > limits.cutoff):
		out.keep(counts.Oldest)
		return true
	}
	return false
}

func previewRoom(ctx context.Context, tx *sql.Tx, limits retentionLimits, head domain.MessageID, impact *RoomImpact) error {
	total := previewTotal{RoomImpact: impact}
	var through domain.MessageID
	if err := tx.QueryRowContext(ctx, "SELECT coalesce(max(last_id),0) FROM history_blocks WHERE buffer_id=? AND last_id<=?", limits.buffer, head).Scan(&through); err != nil {
		return fmt.Errorf("find compressed messages: %w", err)
	}
	if through != 0 {
		if err := previewBlocks(ctx, tx, limits, through, &total); err != nil {
			return err
		}
		scope := "AND block_id IS NULL"
		p, err := compressionStatus(ctx, tx)
		if err != nil {
			return err
		}
		if p.usePlainIndex() {
			scope = "AND id IN (SELECT id FROM messages_plain WHERE buffer_id=?1 AND id>?6 AND id<=?7 ORDER BY id LIMIT ?8)"
		}
		if err := previewRows(ctx, tx, limits, 0, through, &total, scope); err != nil {
			return err
		}
	}
	return previewRows(ctx, tx, limits, through, head, &total, "")
}

func previewBlocks(ctx context.Context, tx *sql.Tx, limits retentionLimits, through domain.MessageID, total *previewTotal) error {
	var after domain.MessageID
	for after < through {
		rows, err := tx.QueryContext(ctx, `SELECT h.id,h.last_id,c.summary FROM history_blocks h
  LEFT JOIN history_block_counts c ON c.block_id=h.id
 WHERE h.buffer_id=? AND h.last_id>? AND h.last_id<=? ORDER BY h.last_id LIMIT 256`, limits.buffer, after, through)
		if err != nil {
			return fmt.Errorf("find retention counts: %w", err)
		}
		type block struct {
			id   int64
			last domain.MessageID
			data []byte
		}
		blocks, err := collect(rows, func(row *sql.Rows) (block, error) {
			var item block
			err := row.Scan(&item.id, &item.last, &item.data)
			return item, err
		})
		if err != nil {
			return fmt.Errorf("read retention counts: %w", err)
		}
		if len(blocks) == 0 {
			break
		}
		for _, item := range blocks {
			var counts blockCounts
			if !counts.decode(item.data) || counts.Room != limits.buffer || counts.Last != item.last || !total.include(&counts, limits) {
				if err := previewRows(ctx, tx, limits, after, item.last, total, "AND block_id=?9", item.id); err != nil {
					return err
				}
			}
			after = item.last
		}
	}
	return nil
}

func seekRoomLinks(ctx context.Context, tx *sql.Tx, room domain.BufferID, before domain.MessageID) (domain.MessageID, error) {
	rows, err := tx.QueryContext(ctx, `SELECT h.first_id,h.last_id,c.summary FROM history_blocks h
  LEFT JOIN history_block_counts c ON c.block_id=h.id
 WHERE h.buffer_id=? AND h.last_id<? AND h.first_id<? ORDER BY h.last_id DESC LIMIT 64`,
		room, min(newestPossibleID, before+blockSpan), before)
	if err != nil {
		return 0, fmt.Errorf("read link summaries: %w", err)
	}
	defer rows.Close()
	next := before
	for rows.Next() {
		var first, last domain.MessageID
		var data []byte
		if err := rows.Scan(&first, &last, &data); err != nil {
			return 0, fmt.Errorf("read link range: %w", err)
		}
		var counts blockCounts
		if !counts.decode(data) || counts.Room != room || counts.First != first || counts.Last != last {
			break
		}
		if counts.LastLink > 0 {
			next = min(next, counts.LastLink+1)
			break
		}
		next = first
	}
	if err := rows.Err(); err != nil {
		return 0, fmt.Errorf("collect link summaries: %w", err)
	}
	if next >= before {
		return before, nil
	}
	var live domain.MessageID
	p, err := compressionStatus(ctx, tx)
	if err != nil {
		return 0, err
	}
	query := "SELECT coalesce((SELECT id FROM message_log WHERE buffer_id=? AND block_id IS NULL AND id>=? AND id<? ORDER BY id DESC LIMIT 1),0)"
	if p.usePlainIndex() {
		query = "SELECT coalesce((SELECT id FROM messages_plain WHERE buffer_id=? AND id>=? AND id<? ORDER BY id DESC LIMIT 1),0)"
	}
	if err := tx.QueryRowContext(ctx, query, room, next, before).Scan(&live); err != nil {
		return 0, fmt.Errorf("read uncompressed link boundary: %w", err)
	}
	return max(next, live+1), nil
}
