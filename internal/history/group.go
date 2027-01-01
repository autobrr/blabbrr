package history

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"strings"
	"sync"
)

const (
	groupSymbols     = 37
	groupPairs       = 256 * 256
	groupTriples     = groupSymbols * groupSymbols * groupSymbols
	groupFours       = groupTriples * groupSymbols
	groupBytes       = (256 + groupPairs + groupTriples + groupFours + 7) / 8
	minGroupMessages = 4096
)

func groupSymbol(c byte) int {
	switch {
	case c >= 'a' && c <= 'z':
		return int(c - 'a')
	case c >= '0' && c <= '9':
		return int(c-'0') + 26
	default:
		return groupSymbols - 1
	}
}

func groupPositions(text string, yield func(int) bool) bool {
	var last byte
	var run int
	for i := range len(text) {
		c := text[i]
		if !yield(int(c)) || i > 0 && !yield(256+int(last)*256+int(c)) {
			return false
		}
		next := run*groupSymbols + groupSymbol(c)
		if i > 1 && !yield(256+groupPairs+next%groupTriples) {
			return false
		}
		if i > 2 && !yield(256+groupPairs+groupTriples+next) {
			return false
		}
		run = next % groupTriples
		last = c
	}
	return true
}

var groupScratch = sync.Pool{New: func() any { return new([groupBytes + 4]byte) }}

func packedGroupMayMatch(data []byte, terms []string) bool {
	if len(data) == 0 {
		return true
	}
	buf := groupScratch.Get().(*[groupBytes + 4]byte)
	defer groupScratch.Put(buf)
	return groupMayMatch(unpackGroup(data, buf[:0]), terms)
}

func unpackGroup(data, dst []byte) []byte {
	if len(data) == 0 || len(data) > groupBytes+1024 {
		return nil
	}
	d, err := decoder()
	if err != nil {
		return nil
	}
	raw, err := d.DecodeAll(data, dst)
	if err != nil {
		return nil
	}
	return raw
}

func groupMayMatch(data []byte, terms []string) bool {
	if len(data) != groupBytes+4 || binary.LittleEndian.Uint32(data[groupBytes:]) != crc32.ChecksumIEEE(data[:groupBytes]) {
		return true
	}
	for _, term := range terms {
		if !groupPositions(term, func(i int) bool { return data[i/8]&(1<<(i%8)) != 0 }) {
			return false
		}
	}
	return true
}

var errIndexDeferred = errors.New("deferred compressed search update")

func groupFilter(ctx context.Context, db queryer, stripe int64, ready func() bool) ([]byte, blockMasks, int, error) {
	masks, err := prepareMasks(ctx, db, stripe)
	if err != nil {
		return nil, blockMasks{}, 0, err
	}
	rows, err := db.QueryContext(ctx, "SELECT id,data FROM history_blocks WHERE last_id>? AND last_id<=? ORDER BY last_id", stripe*blockSpan, (stripe+1)*blockSpan)
	if err != nil {
		return nil, blockMasks{}, 0, fmt.Errorf("read compressed search group: %w", err)
	}
	defer rows.Close()
	group := newGroup(stripe, masks)
	for rows.Next() {
		if ready != nil && !ready() {
			return nil, blockMasks{}, 0, errIndexDeferred
		}
		var id int64
		var raw []byte
		if err := rows.Scan(&id, &raw); err != nil {
			return nil, blockMasks{}, 0, fmt.Errorf("read compressed group data: %w", err)
		}
		lines, err := decodeBlock(raw)
		if err != nil {
			return nil, blockMasks{}, 0, err
		}
		group.add(id, lines)
	}
	if err := rows.Err(); err != nil {
		return nil, blockMasks{}, 0, fmt.Errorf("scan compressed group data: %w", err)
	}
	summary := group.finish()
	return summary, group.masks, group.total, nil
}

type groupBuilder struct {
	stripe int64
	data   []byte
	masks  blockMasks
	total  int
}

func newGroup(stripe int64, masks blockMasks) *groupBuilder {
	return &groupBuilder{stripe: stripe, masks: masks, data: make([]byte, groupBytes, groupBytes+4)}
}

func (g *groupBuilder) add(id int64, lines []blockLine) {
	g.total += len(lines)
	probe := g.masks.add(id)
	for _, line := range lines {
		text := strings.ToLower(line.text)
		groupPositions(text, func(i int) bool { g.data[i/8] |= 1 << (i % 8); return true })
		if probe != nil {
			gramPositions(text, g.masks.size-g.masks.size/8, probe)
			wordPositions(text, g.masks.size, probe)
		}
	}
}

func (g *groupBuilder) finish() []byte {
	if g.masks.stride > 0 {
		g.masks.catalog = binary.LittleEndian.AppendUint32(g.masks.catalog, maskCRC(g.stripe, -1, g.masks.catalog))
	}
	return binary.LittleEndian.AppendUint32(g.data, crc32.ChecksumIEEE(g.data))
}

func indexGroups(ctx context.Context, db *sql.DB) error {
	var after int64
	for {
		var last int64
		err := db.QueryRowContext(ctx, "SELECT last_id FROM history_blocks WHERE last_id>? ORDER BY last_id LIMIT 1", after).Scan(&last)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("find compressed group: %w", err)
		}
		stripe := (last - 1) / blockSpan
		after = (stripe + 1) * blockSpan
		summary, masks, n, err := groupFilter(ctx, db, stripe, nil)
		if err != nil {
			return err
		}
		if n >= minGroupMessages {
			if err := saveGroup(ctx, db, stripe, summary, masks, 0); err != nil {
				return fmt.Errorf("index compressed group: %w", err)
			}
		}
	}
}

func saveGroup(ctx context.Context, db *sql.DB, stripe int64, summary []byte, masks blockMasks, revision int64) error {
	e, err := encoder()
	if err != nil {
		return err
	}
	if len(summary) > 0 {
		summary = e.EncodeAll(summary, nil)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer rollback(tx)
	if revision > 0 {
		var current int64
		err = tx.QueryRowContext(ctx, "DELETE FROM history_group_queue WHERE revision=? AND stripe=? RETURNING revision", revision, stripe).Scan(&current)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("complete compressed search update: %w", err)
		}
		if len(summary) == 0 {
			return tx.Commit()
		}
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM history_block_filters WHERE stripe=?", stripe); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO history_block_filters(stripe,summary,catalog) VALUES(?,?,?)", stripe, summary, masks.catalog); err != nil {
		return err
	}
	if err := masks.save(ctx, tx, stripe); err != nil {
		return err
	}
	return tx.Commit()
}

func verifyGroups(ctx context.Context, db *sql.DB) error {
	var scratch []byte
	var after int64 = -1
	for {
		var stripe int64
		var summary, catalog []byte
		err := db.QueryRowContext(ctx, "SELECT stripe,summary,catalog FROM history_block_filters WHERE stripe>? ORDER BY stripe LIMIT 1", after).Scan(&stripe, &summary, &catalog)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read compressed group filter: %w", err)
		}
		expected, masks, n, err := groupFilter(ctx, db, stripe, nil)
		if err != nil {
			return err
		}
		if scratch == nil {
			scratch = make([]byte, 0, groupBytes+4)
		}
		if n == 0 || !bytes.Equal(expected, unpackGroup(summary, scratch)) || !bytes.Equal(masks.catalog, catalog) {
			return fmt.Errorf("check compressed group %d: %w", stripe, errBlock)
		}
		if err := masks.verify(ctx, db, stripe); err != nil {
			return fmt.Errorf("check group masks: %w", err)
		}
		after = stripe
	}
}
