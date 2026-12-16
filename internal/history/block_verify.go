package history

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/s0up4200/blabbrr/internal/domain"
)

type blockHeader struct {
	id             int64
	room           domain.BufferID
	first, last    domain.MessageID
	oldest, latest domain.UnixMilli
}

func verifyBlocks(ctx context.Context, db *sql.DB) error {
	if err := verifyBlockKeys(ctx, db); err != nil {
		return err
	}
	var missing bool
	if err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM message_log
 WHERE (block_id IS NULL)!=(text IS NOT NULL) OR (block_id IS NULL)!=(original_bytes IS NULL)
 OR (block_id IS NOT NULL AND style IS NOT NULL))
 OR EXISTS(SELECT 1 FROM history_blocks WHERE id<=0)
 OR (SELECT count(*) FROM message_log WHERE block_id IS NOT NULL) != (SELECT coalesce(sum(records),0) FROM history_blocks)`).Scan(&missing); err != nil {
		return fmt.Errorf("check payload locations: %w", err)
	}
	if missing {
		return errors.New("inconsistent history payloads")
	}
	var header blockHeader
	for {
		var data, summary, counts []byte
		var recordCount, size int
		err := db.QueryRowContext(ctx, `SELECT id,buffer_id,data,summary,records,raw_bytes,first_id,last_id,min_ts,max_ts,
 (SELECT summary FROM history_block_counts WHERE block_id=history_blocks.id) FROM history_blocks WHERE id>? ORDER BY id LIMIT 1`, header.id).Scan(&header.id, &header.room, &data, &summary, &recordCount, &size, &header.first, &header.last, &header.oldest, &header.latest, &counts)
		if errors.Is(err, sql.ErrNoRows) {
			return verifyGroups(ctx, db)
		}
		if err != nil {
			return fmt.Errorf("read history block: %w", err)
		}
		lines, err := decodeBlock(data)
		if err != nil {
			return fmt.Errorf("check block %d: %w", header.id, err)
		}
		if len(lines) != recordCount || lines[0].id != header.first || lines[len(lines)-1].id != header.last ||
			(header.first-1)/blockSpan != (header.last-1)/blockSpan || !bytes.Equal(blockFilter(lines), summary) || size != uncompressedSize(lines) {
			return fmt.Errorf("check block %d directory: %w", header.id, errBlock)
		}
		if err := header.checkRows(ctx, db, lines, counts); err != nil {
			return err
		}
	}
}

func (h blockHeader) checkRows(ctx context.Context, db *sql.DB, lines []blockLine, stored []byte) error {
	rows, err := db.QueryContext(ctx, `SELECT id,buffer_id,ts,original_bytes,coalesce(received,ts/1000),received IS NOT NULL,flags & ?1=0 AND client_tag IS NULL, flags & ?3!=0 FROM message_log WHERE buffer_id=?4 AND id BETWEEN ?5 AND ?6 AND block_id=?2 ORDER BY id`, protectedFlags, h.id, flagLink, h.room, h.first, h.last)
	if err != nil {
		return fmt.Errorf("find compressed messages: %w", err)
	}
	defer rows.Close()
	var i int
	var counts blockCounts
	var latest domain.UnixMilli
	for rows.Next() {
		var message domain.MessageID
		var buffer domain.BufferID
		var ts domain.UnixMilli
		var n int
		var received int64
		var live, eligible, link bool
		if err := rows.Scan(&message, &buffer, &ts, &n, &received, &live, &eligible, &link); err != nil {
			return fmt.Errorf("read compressed header: %w", err)
		}
		if i >= len(lines) || buffer != h.room || message != lines[i].id || n != len(lines[i].text)+len(lines[i].style) {
			return fmt.Errorf("check message %d in block %d: %w", message, h.id, errBlock)
		}
		counts.add(buffer, message, ts, received, live, eligible, link, n)
		if i == 0 {
			latest = ts
		}
		latest = max(latest, ts)
		i++
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("check compressed headers: %w", err)
	}
	if i != len(lines) || counts.Oldest != h.oldest || latest != h.latest {
		return fmt.Errorf("check block %d bounds: %w", h.id, errBlock)
	}
	var actual blockCounts
	if stored != nil && (!actual.decode(stored) || actual != counts) {
		return fmt.Errorf("check block %d retention counts: %w", h.id, errBlock)
	}
	return nil
}
