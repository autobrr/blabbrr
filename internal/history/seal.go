package history

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
)

const blockSpan = 262144

var ErrSealChanged = errors.New("messages changed during compression")

type SealRequest struct {
	Buffer          domain.BufferID
	Through         domain.MessageID
	Cutoff          time.Time
	Revision        int64
	after           *domain.MessageID
	waitForBlock    bool
	incremental     bool
	recent          int
	requireAnnounce func(string, string) string
}

type SealResult struct {
	Next        domain.MessageID
	Records     int
	Raw, Stored int
	skipped     bool
}

type blockSource struct {
	used           int
	bucket         int64
	counts         blockCounts
	lines          []blockLine
	oldest, newest domain.UnixMilli
	through        domain.MessageID
	boundary       bool
	skipped        bool
}

func (s *Store) Seal(ctx context.Context, request SealRequest) (SealResult, error) {
	source, err := readBlock(ctx, s.reader, request)
	if err != nil || source.through == 0 {
		return SealResult{}, err
	}
	if request.waitForBlock && source.skipped && len(source.lines) == 0 {
		return SealResult{Next: source.through, skipped: true}, nil
	}
	if request.waitForBlock && !source.boundary && len(source.lines) < maxBlockRows/2 && source.used < maxBlockSize/2 {
		if source.skipped {
			return SealResult{Next: source.lines[0].id - 1, skipped: true}, nil
		}
		return SealResult{}, nil
	}
	var block compressedBlock
	if len(source.lines) > 0 {
		block, err = encodeBlock(source.lines)
		if err != nil {
			return SealResult{}, err
		}
	}
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return SealResult{}, fmt.Errorf("begin compression: %w", err)
	}
	defer rollback(tx)
	if request.waitForBlock {
		if !s.maintenanceReady() {
			return SealResult{}, ErrSealChanged
		}
		through, err := recentBoundary(ctx, tx, request.Buffer, request.recent)
		if err != nil {
			return SealResult{}, err
		}
		if through < request.Through {
			return SealResult{}, ErrSealChanged
		}
	}
	var revision int64
	if err := tx.QueryRowContext(ctx, "SELECT revision FROM history_settings").Scan(&revision); err != nil {
		return SealResult{}, fmt.Errorf("read storage revision: %w", err)
	}
	if revision != request.Revision {
		return SealResult{}, ErrSealChanged
	}
	if request.requireAnnounce != nil {
		var room RoomRetention
		var address string
		err := tx.QueryRowContext(ctx, `SELECT b.name,b.channel_type,coalesce(json_extract(n.config,'$.config.address'),'')
		 FROM buffers b JOIN networks n ON n.id=b.network_id WHERE b.id=? AND b.kind=?`, request.Buffer, domain.BufferChannel).Scan(&room.Name, &room.Type, &address)
		if errors.Is(err, sql.ErrNoRows) {
			return SealResult{}, ErrSealChanged
		}
		if err != nil {
			return SealResult{}, fmt.Errorf("read compression channel: %w", err)
		}
		room.DetectedBy = request.requireAnnounce(address, room.Name)
		if !room.announce() {
			return SealResult{}, ErrSealChanged
		}
	}
	current, err := readBlock(ctx, tx, request)
	if err != nil {
		return SealResult{}, err
	}
	if source.skipped != current.skipped || source.through != current.through || source.oldest != current.oldest || source.newest != current.newest || !slices.Equal(source.lines, current.lines) {
		return SealResult{}, ErrSealChanged
	}
	result := SealResult{Next: source.through, skipped: source.skipped || request.after != nil}
	if block.storageSize() < block.raw {
		if err := installBlock(ctx, tx, request.Buffer, current, block, indexedRows); err != nil {
			return SealResult{}, err
		}
		result.Records = len(source.lines)
		result.Raw = block.raw
		result.Stored = block.storageSize()
	}
	if !result.skipped {
		if _, err := tx.ExecContext(ctx, "UPDATE buffers SET sealed_through=? WHERE id=?", result.Next, request.Buffer); err != nil {
			return SealResult{}, fmt.Errorf("record compression progress: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return SealResult{}, fmt.Errorf("commit compressed messages: %w", err)
	}
	s.wrote(result.Records)
	return result, nil
}

func oldEnough(ts domain.UnixMilli, received int64, live bool, cutoff time.Time) bool {
	if live {
		return received < cutoff.Unix()
	}
	return int64(ts) < cutoff.UnixMilli()
}

func readBlock(ctx context.Context, db queryer, request SealRequest) (blockSource, error) {
	const columns = `SELECT m.id,m.ts,coalesce(m.received,m.ts/1000),m.text,coalesce(m.style,''),m.received IS NOT NULL,m.flags & ?4=0 AND m.client_tag IS NULL,m.flags & ?5!=0 `
	const limits = ` WHERE p.buffer_id=?1 AND p.id>coalesce(?6,(SELECT sealed_through FROM buffers WHERE id=?1)) AND p.id<=?2 AND m.block_id IS NULL ORDER BY p.id LIMIT ?3`
	query := columns + "FROM message_log m" + strings.ReplaceAll(limits, "p.", "m.")
	if request.incremental {
		query = columns + "FROM messages_plain p CROSS JOIN message_log m ON m.id=p.id" + limits
	}
	rows, err := db.QueryContext(ctx, query,
		request.Buffer, request.Through, maxBlockRows, protectedFlags, flagLink, request.after)
	if err != nil {
		return blockSource{}, fmt.Errorf("read compressible records: %w", err)
	}
	defer rows.Close()
	var result blockSource

	for rows.Next() {
		var line blockLine
		var ts domain.UnixMilli
		var received int64
		var live, eligible, link bool
		if err := rows.Scan(&line.id, &ts, &received, &line.text, &line.style, &live, &eligible, &link); err != nil {
			return blockSource{}, fmt.Errorf("read message payload: %w", err)
		}
		if !oldEnough(ts, received, live, request.Cutoff) {
			if request.after != nil || request.waitForBlock {
				if len(result.lines) == 0 {
					result.skipped = true
					result.through = line.id
					continue
				}
				result.boundary = true
			}
			break
		}
		if !result.appendLine(request.Buffer, line, ts, received, live, eligible, link) {
			break
		}
	}
	if err := rows.Err(); err != nil {
		return blockSource{}, fmt.Errorf("collect compressible records: %w", err)
	}
	return result, nil
}

func (s *blockSource) appendLine(room domain.BufferID, line blockLine, ts domain.UnixMilli, received int64, live, eligible, link bool) bool {
	size := len(line.text) + len(line.style) + 24
	if len(s.lines) >= maxBlockRows || s.used+16+size > maxBlockSize {
		s.boundary = true
		if len(s.lines) == 0 {
			s.through = line.id
		}
		return false
	}
	period := received / (30 * 24 * 60 * 60)
	if len(s.lines) == 0 {
		s.bucket = period
		s.oldest, s.newest = ts, ts
	} else if (line.id-1)/blockSpan != (s.lines[0].id-1)/blockSpan || period != s.bucket {
		s.boundary = true
		return false
	}
	s.oldest = min(s.oldest, ts)
	s.newest = max(s.newest, ts)
	s.counts.add(room, line.id, ts, received, live, eligible, link, len(line.text)+len(line.style))
	s.lines = append(s.lines, line)
	s.through = line.id
	s.used += size
	return true
}

// blockRows is where the messages of a new block stand.
type blockRows int

const (
	// collectedRows are pointed at their block later, all at once.
	collectedRows blockRows = iota
	indexedRows
	// unindexedRows have not reached the search index.
	unindexedRows
)

func installBlock(ctx context.Context, tx *sql.Tx, room domain.BufferID, source blockSource, block compressedBlock, rows blockRows) error {
	ids := make([]domain.MessageID, len(source.lines))
	for i, line := range source.lines {
		ids[i] = line.id
	}
	encoded, err := json.Marshal(ids)
	if err != nil {
		return fmt.Errorf("encode block IDs: %w", err)
	}
	first, last := ids[0], ids[len(ids)-1]
	key, err := availableBlockKey(ctx, tx)
	if err != nil {
		return fmt.Errorf("find reusable block key: %w", err)
	}
	var id int64
	if err := tx.QueryRowContext(ctx, `INSERT INTO history_blocks(id,buffer_id,first_id,last_id,min_ts,max_ts,records,raw_bytes,summary,data)
 VALUES(?,?,?,?,?,?,?,?,?,?) RETURNING id`, key, room, first, last, source.oldest, source.newest, len(ids), block.raw, block.filter, block.data).Scan(&id); err != nil {
		return fmt.Errorf("install history block: %w", err)
	}
	counts, err := source.counts.encode()
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO history_block_counts VALUES (?,?)", id, counts); err != nil {
		return fmt.Errorf("store block counts: %w", err)
	}
	const members = ` WHERE id IN (SELECT value FROM json_each(?)) AND block_id IS NULL`
	if rows == collectedRows {
		if _, err := tx.ExecContext(ctx, `INSERT INTO compact_rows SELECT value,? FROM json_each(?)`, id, string(encoded)); err != nil {
			return fmt.Errorf("collect compressed message identifiers: %w", err)
		}
		return nil
	}
	if rows == indexedRows {
		if err := removePostings(ctx, tx, first, last, members, string(encoded)); err != nil {
			return err
		}
	}
	result, err := tx.ExecContext(ctx, `UPDATE message_log SET block_id=?,text=NULL,style=NULL,
 original_bytes=length(CAST(text AS BLOB))+coalesce(length(CAST(style AS BLOB)),0)`+members, id, string(encoded))
	if err != nil {
		return fmt.Errorf("publish compressed messages: %w", err)
	}
	if n, err := result.RowsAffected(); err != nil || n != int64(len(ids)) {
		return ErrSealChanged
	}
	return nil
}

func forgetBlockLines(ctx context.Context, tx *sql.Tx, id int64, removed []domain.MessageID) error {
	var data []byte
	if err := tx.QueryRowContext(ctx, `SELECT data FROM history_blocks WHERE id=?`, id).Scan(&data); err != nil {
		return fmt.Errorf("read expiring block: %w", err)
	}
	cachedBlock(data).Store(nil)
	lines, err := decodeBlock(data)
	if err != nil {
		return err
	}
	original := len(lines)
	lines = slices.DeleteFunc(lines, func(l blockLine) bool { return slices.Contains(removed, l.id) })
	if len(lines)+len(removed) != original {
		return errBlock
	}
	if len(lines) == 0 {
		if _, err := tx.ExecContext(ctx, "DELETE FROM history_blocks WHERE id=?", id); err != nil {
			return fmt.Errorf("remove empty history block: %w", err)
		}
		return nil
	}
	b, err := encodeBlock(lines)
	if err != nil {
		return err
	}
	last := lines[len(lines)-1].id
	if _, err := tx.ExecContext(ctx, `UPDATE history_blocks SET first_id=?1,last_id=?2,records=?3,raw_bytes=?4,summary=?5,data=?6,
 (min_ts,max_ts)=(SELECT min(ts),max(ts) FROM message_log WHERE buffer_id=history_blocks.buffer_id AND id BETWEEN ?1 AND ?2 AND block_id=?7) WHERE id=?7`, lines[0].id, last, len(lines), b.raw, b.filter, b.data, id); err != nil {
		return fmt.Errorf("repack history block: %w", err)
	}
	return nil
}
