package history

import (
	"bytes"
	"cmp"
	"context"
	"database/sql/driver"
	"encoding/json/v2"
	"fmt"
	"hash/crc32"
	"maps"
	"slices"
	"sync/atomic"

	"modernc.org/sqlite"

	"github.com/s0up4200/blabbrr/internal/domain"
)

const (
	messageText  = `coalesce(m.text, blabbrr_payload((SELECT data FROM history_blocks h WHERE h.id=m.block_id), m.id))`
	originalText = `CASE WHEN r.block_id IS NULL THEN r.text ELSE blabbrr_payload((SELECT data FROM history_blocks h WHERE h.id=r.block_id), r.id) END`
)

type decodedBlock struct {
	data  []byte
	lines []blockLine
}

var recentBlocks [64]atomic.Pointer[decodedBlock]

func payload(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
	data, _ := args[0].([]byte)
	id, _ := args[1].(int64)
	b, err := loadBlock(data)
	if err != nil {
		return nil, fmt.Errorf("read message %d: %w", id, err)
	}
	line, err := b.find(domain.MessageID(id))
	return line.text, err
}

func (b *decodedBlock) find(id domain.MessageID) (blockLine, error) {
	i, ok := slices.BinarySearchFunc(b.lines, id, func(line blockLine, target domain.MessageID) int { return cmp.Compare(line.id, target) })
	if !ok {
		return blockLine{}, fmt.Errorf("missing message %d: %w", id, errBlock)
	}
	return b.lines[i], nil
}

type pendingPayload struct {
	index          int
	speaker        string
	cut, replyLead int
}
type pagePayloads map[int64][]pendingPayload

func (p pagePayloads) fill(ctx context.Context, db queryer, messages []domain.Message) error {
	ids, err := json.Marshal(slices.Collect(maps.Keys(p)))
	if err != nil {
		return fmt.Errorf("list compressed message blocks: %w", err)
	}
	rows, err := db.QueryContext(ctx, "SELECT id,data FROM history_blocks WHERE id IN (SELECT value FROM json_each(?))", string(ids))
	if err != nil {
		return fmt.Errorf("read compressed messages: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var block int64
		var data []byte
		if err := rows.Scan(&block, &data); err != nil {
			return fmt.Errorf("read compressed messages: %w", err)
		}
		b, err := loadBlock(data)
		if err != nil {
			return fmt.Errorf("read compressed block %d: %w", block, err)
		}
		for _, ref := range p[block] {
			msg := &messages[ref.index]
			line, err := b.find(msg.ID)
			if err != nil {
				return err
			}
			msg.Text = line.text
			msg.Style = readMessageStyle(msg.Text, []byte(line.style))
			if msg.Reply != nil {
				msg.Reply.Body = replyBody(msg.Text, ref.replyLead)
			}
			*msg = msg.Relayed(ref.speaker, ref.cut)
		}
		delete(p, block)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("read compressed messages: %w", err)
	}
	if len(p) != 0 {
		return fmt.Errorf("missing compressed message blocks: %w", errBlock)
	}
	return nil
}

func clearBlocks() {
	for i := range recentBlocks {
		recentBlocks[i].Store(nil)
	}
}

func cachedBlock(data []byte) *atomic.Pointer[decodedBlock] {
	return &recentBlocks[crc32.ChecksumIEEE(data)%uint32(len(recentBlocks))]
}

func loadBlock(data []byte) (*decodedBlock, error) {
	slot := cachedBlock(data)
	b := slot.Load()
	if b == nil || !bytes.Equal(b.data, data) {
		lines, err := decodeBlock(data)
		if err != nil {
			return nil, err
		}
		b = &decodedBlock{data: bytes.Clone(data), lines: lines}
		slot.Store(b)
	}
	return b, nil
}
