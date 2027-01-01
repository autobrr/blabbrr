package history

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"

	"github.com/s0up4200/blabbrr/internal/domain"
)

type bulkShard struct {
	file                string
	last                domain.MessageID
	firstText, lastText domain.MessageID
	uses                []int64
	err                 error
}

type bulkBlock struct {
	source blockSource
	packed compressedBlock
	room   domain.BufferID
	rows   []int
}

func (b *bulkBlock) id() domain.MessageID { return b.source.lines[0].id }

func (l *bulkLoad) build(ctx context.Context, stripe bulkStripe) bulkShard {
	shard := bulkShard{
		file: filepath.Join(l.folder, "messages-"+strconv.FormatInt(int64(stripe.first), 10)+".db"),
		last: stripe.first + domain.MessageID(len(stripe.lines)) - 1,
		uses: make([]int64, len(l.names.known)),
	}
	if err := ctx.Err(); err != nil {
		shard.err = err
		return shard
	}
	blocks, err := packStripe(stripe)
	if err == nil {
		err = l.fillShard(ctx, stripe, blocks, &shard)
	}
	if err != nil {
		shard.err = fmt.Errorf("pack imported messages: %w", err)
	}
	return shard
}

func packStripe(stripe bulkStripe) ([]*bulkBlock, error) {
	open := make(map[domain.BufferID]*bulkBlock)
	var blocks []*bulkBlock
	seal := func(block *bulkBlock) error {
		if len(block.rows) == 0 {
			return nil
		}
		var err error
		block.packed, err = encodeBlock(block.source.lines)
		if err != nil {
			return err
		}
		if block.packed.storageSize() < block.packed.raw {
			blocks = append(blocks, block)
		}
		return nil
	}
	for i := range stripe.lines {
		line := &stripe.lines[i]
		if !line.compress {
			continue
		}
		block := open[line.room]
		if block == nil {
			block = &bulkBlock{room: line.room}
			open[line.room] = block
		}
		if block.add(stripe.first+domain.MessageID(i), i, line) {
			continue
		}
		if err := seal(block); err != nil {
			return nil, err
		}
		block = &bulkBlock{room: line.room}
		block.add(stripe.first+domain.MessageID(i), i, line)
		open[line.room] = block
	}
	for _, block := range open {
		if err := seal(block); err != nil {
			return nil, err
		}
	}
	slices.SortFunc(blocks, func(x, y *bulkBlock) int { return int(x.source.through - y.source.through) })
	return blocks, nil
}

func (b *bulkBlock) add(id domain.MessageID, row int, line *BulkLine) bool {
	if !b.source.appendLine(line.room, blockLine{id: id, text: line.text, style: line.styleText()}, line.at, int64(line.at)/1000,
		false, line.flags&protectedFlags == 0, line.flags&flagLink != 0) {
		return false
	}
	b.rows = append(b.rows, row)
	return true
}

func (l *bulkLoad) fillShard(ctx context.Context, stripe bulkStripe, blocks []*bulkBlock, shard *bulkShard) (err error) {
	db, err := openShard(shard.file)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	for _, table := range l.tables {
		if _, err := db.ExecContext(ctx, table); err != nil {
			return err
		}
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer rollback(tx)
	owners, err := writeBlocks(ctx, tx, blocks, len(stripe.lines))
	if err != nil {
		return err
	}
	insert, err := tx.PrepareContext(ctx, `INSERT INTO message_log(id,buffer_id,ts,kind,nick,nick_folded,text,flags,style,role,block_id,original_bytes)
 VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		return err
	}
	defer insert.Close()
	for i := range stripe.lines {
		line := &stripe.lines[i]
		id := stripe.first + domain.MessageID(i)
		var text, style, block, size any = line.text, line.style, nil, nil
		if owners[i] != 0 {
			text, style, block, size = nil, nil, owners[i], len(line.text)+len(line.styleText())
		} else if line.flags&flagConversational != 0 {
			if shard.firstText == 0 {
				shard.firstText = id
			}
			shard.lastText = id
		}
		if _, err := insert.ExecContext(ctx, id, line.room, line.at, l.names.field(line.kind, shard.uses), l.names.field(line.nick, shard.uses),
			l.names.field(line.folded, shard.uses), text, line.flags, style, nullable(line.role), block, size); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	number := int64(stripe.first-1) / blockSpan
	raw, count := 0, 0
	for _, block := range blocks {
		raw += block.packed.raw
		count += len(block.rows)
	}
	if count < minGroupMessages {
		return nil
	}
	group := newGroup(number, newMasks(len(blocks), raw))
	for _, block := range blocks {
		group.add(int64(block.id()), block.source.lines)
	}
	summary := group.finish()
	return saveGroup(ctx, db, number, summary, group.masks, 0)
}

func writeBlocks(ctx context.Context, tx *sql.Tx, blocks []*bulkBlock, lines int) ([]domain.MessageID, error) {
	owners := make([]domain.MessageID, lines)
	for _, block := range blocks {
		source := &block.source
		if _, err := tx.ExecContext(ctx, `INSERT INTO history_blocks(id,buffer_id,first_id,last_id,min_ts,max_ts,records,raw_bytes,summary,data)
 VALUES(?,?,?,?,?,?,?,?,?,?)`, block.id(), block.room, block.id(), source.through, source.oldest, source.newest, len(source.lines), block.packed.raw, block.packed.filter, block.packed.data); err != nil {
			return nil, err
		}
		counts, err := source.counts.encode()
		if err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO history_block_counts VALUES(?,?)", block.id(), counts); err != nil {
			return nil, err
		}
		for _, row := range block.rows {
			owners[row] = block.id()
		}
	}
	return owners, nil
}
