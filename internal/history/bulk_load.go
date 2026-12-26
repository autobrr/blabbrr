package history

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
)

const (
	maxSharedNames = 8192
	minNameUses    = 64
)

type BulkLine struct {
	room     domain.BufferID
	at       domain.UnixMilli
	kind     string
	nick     string
	folded   string
	text     string
	style    any
	role     string
	flags    int
	unread   bool
	compress bool
}

func NewBulkLine(draft Draft, unread bool) (BulkLine, error) {
	if draft.MsgID != "" || draft.ClientTag != "" || draft.Reply != (ReplyTarget{}) || draft.Speaker != "" || draft.Origin != (domain.Origin{}) {
		return BulkLine{}, errors.New("a bulk import cannot store message IDs, replies or relays")
	}
	style, err := messageStyle(draft.Text, draft.Style)
	if err != nil {
		return BulkLine{}, err
	}
	return BulkLine{room: draft.Buffer, at: draft.Time, kind: string(draft.Kind), nick: draft.Nick, folded: domain.Fold(draft.Nick),
		text: draft.Text, style: style, role: string(draft.Role), flags: draftFlags(draft), unread: unread}, nil
}

func (l *BulkLine) styleText() string {
	switch style := l.style.(type) {
	case string:
		return style
	case []byte:
		return string(style)
	}
	return ""
}

type bulkRoom struct {
	seen, through int64
	last, read    domain.MessageID
	unread        bool
}

type bulkLoad struct {
	*Bulk
	first   domain.MessageID
	cutoff  domain.UnixMilli
	rooms   map[domain.BufferID]*bulkRoom
	names   sharedNames
	tables  []string
	rows    int64
	objects []schemaObject
}

type schemaObject struct{ kind, name, sql string }

type bulkStripe struct {
	first domain.MessageID
	lines []BulkLine
}

func (b *Bulk) Load(ctx context.Context, plan BulkPlan, feed func(ctx context.Context, emit func(BulkLine) error) error) error {
	if b.loaded || b.tx == nil {
		return errors.New("a bulk import loads its messages once")
	}
	b.loaded = true
	load := &bulkLoad{Bulk: b}
	if err := load.prepare(ctx, plan); err != nil {
		return fmt.Errorf("prepare the import: %w", err)
	}
	if err := load.run(ctx, feed); err != nil {
		return err
	}
	if err := load.finish(ctx); err != nil {
		return fmt.Errorf("finish the import: %w", err)
	}
	return nil
}

func (l *bulkLoad) prepare(ctx context.Context, plan BulkPlan) error {
	compressible, err := l.compressible(ctx)
	if err != nil {
		return err
	}
	l.rooms = make(map[domain.BufferID]*bulkRoom, len(plan.Lines))
	if l.options.Compression != nil {
		l.cutoff = domain.UnixMilli(time.Now().AddDate(0, 0, -l.options.Compression.Days).UnixMilli())
	}
	for id, lines := range plan.Lines {
		room := &bulkRoom{}
		if compressible[id] {
			room.through = lines - int64(l.options.Compression.Recent)
		}
		l.rooms[id] = room
	}
	var head domain.MessageID
	if err := l.tx.QueryRowContext(ctx, "SELECT coalesce((SELECT seq FROM sqlite_sequence WHERE name='message_log'),0)").Scan(&head); err != nil {
		return err
	}
	var blocks domain.MessageID
	if err := l.tx.QueryRowContext(ctx, "SELECT coalesce(max(id),0) FROM history_blocks").Scan(&blocks); err != nil {
		return err
	}
	l.first = 1
	if head = max(head, blocks); head > 0 {
		l.first = ((head-1)/blockSpan+1)*blockSpan + 1
	}
	rows, err := l.tx.QueryContext(ctx, `SELECT type,name,sql FROM sqlite_schema WHERE sql IS NOT NULL AND
 (tbl_name='message_log' AND type IN ('index','trigger') OR type='table' AND name IN ('message_log','history_blocks','history_block_counts','history_block_filters','history_block_masks')) ORDER BY rowid`)
	if err != nil {
		return err
	}
	objects, err := collect(rows, func(row *sql.Rows) (schemaObject, error) {
		var object schemaObject
		return object, row.Scan(&object.kind, &object.name, &object.sql)
	})
	if err != nil {
		return err
	}
	for _, object := range objects {
		if object.kind == "table" {
			l.tables = append(l.tables, object.sql)
			continue
		}
		l.objects = append(l.objects, object)
		if _, err := l.tx.ExecContext(ctx, "DROP "+object.kind+" "+object.name); err != nil {
			return fmt.Errorf("set %s aside: %w", object.name, err)
		}
	}
	slices.SortStableFunc(l.objects, func(x, y schemaObject) int { return cmp.Compare(x.kind, y.kind) })
	if l.names, err = shareNames(ctx, l.tx, plan.Nicks); err != nil {
		return fmt.Errorf("collect repeated names: %w", err)
	}
	err = l.tx.Commit()
	l.tx = nil
	return err
}

func (l *bulkLoad) run(parent context.Context, feed func(context.Context, func(BulkLine) error) error) error {
	ctx, cancel := context.WithCancelCause(parent)
	defer cancel(nil)
	workers := max(l.options.Workers, 1)
	queue := make(chan func() bulkShard, workers-1)
	spare := make(chan []BulkLine, workers)
	var builders, writer sync.WaitGroup
	writer.Go(func() {
		for build := range queue {
			shard := build()
			err := shard.err
			if err == nil {
				err = ctx.Err()
			}
			if err == nil {
				err = l.copyShard(ctx, shard)
			}
			if err != nil {
				cancel(err)
			}
		}
	})
	stripe := bulkStripe{first: l.first}
	next := l.first
	submit := func() error {
		if len(stripe.lines) == 0 {
			return nil
		}
		full := stripe
		build := sync.OnceValue(func() bulkShard {
			shard := l.build(ctx, full)
			clear(full.lines)
			select {
			case spare <- full.lines[:0]:
			default:
			}
			return shard
		})
		select {
		case queue <- build:
		case <-ctx.Done():
			return context.Cause(ctx)
		}
		builders.Go(func() { build() })
		stripe = bulkStripe{first: next}
		select {
		case stripe.lines = <-spare:
		default:
		}
		return nil
	}
	err := feed(ctx, func(line BulkLine) error {
		room := l.rooms[line.room]
		if room == nil {
			return errors.New("a message belongs to a conversation outside the import plan")
		}
		room.seen++
		room.last = next
		room.unread = room.unread || line.unread
		if !room.unread {
			room.read = next
		}
		line.compress = room.seen <= room.through && line.at < l.cutoff
		stripe.lines = append(stripe.lines, line)
		l.rows++
		next++
		if (next-1)%blockSpan == 0 {
			return submit()
		}
		return nil
	})
	if err == nil {
		err = submit()
	}
	if err != nil {
		cancel(err)
	}
	close(queue)
	writer.Wait()
	builders.Wait()
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	return nil
}

func (l *bulkLoad) copyShard(ctx context.Context, shard bulkShard) (err error) {
	if l.options.CheckSpace != nil {
		size, err := fileSize(l.file)
		if err != nil {
			return err
		}
		pending := int64(shard.last-l.first+1) * bulkIndexBytes
		if err := l.options.CheckSpace(ImportSpace{Database: size + pending, Additional: pending + bulkShardBytes}); err != nil {
			return err
		}
	}
	if _, err := l.db.ExecContext(ctx, "ATTACH ? AS shard", shard.file); err != nil {
		return fmt.Errorf("open imported messages: %w", err)
	}
	defer func() {
		_, failure := l.db.ExecContext(context.WithoutCancel(ctx), "DETACH shard")
		err = errors.Join(err, failure, os.Remove(shard.file))
	}()
	tx, err := l.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer rollback(tx)
	if _, err := tx.ExecContext(ctx, `INSERT INTO main.message_log SELECT * FROM shard.message_log;
 INSERT INTO main.history_blocks SELECT * FROM shard.history_blocks;
 INSERT INTO main.history_block_counts SELECT * FROM shard.history_block_counts;
 INSERT INTO main.history_block_filters SELECT * FROM shard.history_block_filters;
 INSERT INTO main.history_block_masks SELECT * FROM shard.history_block_masks;`); err != nil {
		return fmt.Errorf("copy imported messages: %w", err)
	}
	search := appender{tx: tx, firstText: shard.firstText, lastText: shard.lastText}
	if err := search.index(ctx); err != nil {
		return err
	}
	for i, count := range shard.uses {
		l.names.uses[i] += count
	}
	return tx.Commit()
}

func (l *bulkLoad) finish(ctx context.Context) (err error) {
	steps := make([]string, 0, len(l.objects)+4)
	for _, object := range l.objects {
		steps = append(steps, object.sql)
	}
	if len(l.names.known) > 0 && !slices.ContainsFunc(l.objects, func(object schemaObject) bool { return object.name == "count_known_sender" }) {
		steps = append(steps, trackNames)
	}
	if l.options.Compression != nil {
		steps = append(steps, "CREATE INDEX IF NOT EXISTS messages_hot ON message_log (id) WHERE block_id IS NULL", "CREATE INDEX IF NOT EXISTS messages_hot_rooms ON message_log (buffer_id) WHERE block_id IS NULL")
	}
	settings := fmt.Sprintf("PRAGMA threads=%d; PRAGMA cache_size=-65536; ", min(l.options.Workers, 4))
	if _, err := l.db.ExecContext(ctx, settings+"PRAGMA temp_store_directory='"+strings.ReplaceAll(l.folder, "'", "''")+"'"); err != nil {
		return fmt.Errorf("choose the sort folder: %w", err)
	}
	defer func() {
		_, failure := l.db.ExecContext(context.WithoutCancel(ctx), "PRAGMA temp_store_directory=''")
		err = errors.Join(err, failure)
	}()
	for i, step := range steps {
		if l.options.Indexing != nil {
			l.options.Indexing(i, len(steps))
		}
		if _, err := l.db.ExecContext(ctx, step); err != nil {
			return fmt.Errorf("index imported messages: %w", err)
		}
	}
	tx, err := l.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer rollback(tx)
	state, err := compressionStatus(ctx, tx)
	if err != nil {
		return err
	}
	if l.options.Compression != nil {
		if err := createCompressionIndexes(ctx, tx); err != nil {
			return err
		}
	} else if state.incremental {
		if _, err := tx.ExecContext(ctx, "INSERT INTO messages_plain(id,buffer_id) SELECT id,buffer_id FROM message_log WHERE id>=? AND block_id IS NULL", l.first); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM history_group_queue WHERE stripe>=?", (l.first-1)/blockSpan); err != nil {
		return err
	}
	if err := l.names.save(ctx, tx); err != nil {
		return err
	}
	for id, room := range l.rooms {
		if _, err := tx.ExecContext(ctx, "UPDATE buffers SET read_upto=? WHERE id=?", room.read, id); err != nil {
			return fmt.Errorf("save the read position of conversation %d: %w", id, err)
		}
	}
	var stored int64
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM message_log WHERE id>=?", l.first).Scan(&stored); err != nil {
		return err
	}
	if stored != l.rows {
		return fmt.Errorf("stored %d of %d messages", stored, l.rows)
	}
	return tx.Commit()
}

type sharedNames struct {
	known map[string]sharedName
	ids   []int64
	uses  []int64
}

type sharedName struct {
	at  int
	key []byte
}

func shareNames(ctx context.Context, tx *sql.Tx, nicks map[string]int64) (sharedNames, error) {
	names := sharedNames{known: make(map[string]sharedName)}
	rows, err := tx.QueryContext(ctx, "SELECT id,name FROM history_names")
	if err != nil {
		return names, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			return names, err
		}
		names.add(name, id)
	}
	if err := rows.Err(); err != nil {
		return names, err
	}
	totals := make(map[string]int64, len(nicks))
	for nick, count := range nicks {
		totals[nick] += count
		totals[domain.Fold(nick)] += count
	}
	for _, kind := range []domain.MessageKind{domain.KindMessage, domain.KindAction, domain.KindNotice, domain.KindJoin, domain.KindPart, domain.KindQuit,
		domain.KindKick, domain.KindNick, domain.KindTopic, domain.KindMode, domain.KindError} {
		if len(nicks) > 0 {
			totals[string(kind)] += minNameUses
		}
	}
	maps.DeleteFunc(totals, func(name string, count int64) bool {
		_, known := names.known[name]
		return known || count < minNameUses || len(name) < 4 || len(name) > 128
	})
	picked := slices.SortedFunc(maps.Keys(totals), func(x, y string) int {
		return cmp.Or(cmp.Compare(totals[y], totals[x]), cmp.Compare(x, y))
	})
	picked = picked[:min(len(picked), max(0, maxSharedNames-len(names.known)))]
	insert, err := tx.PrepareContext(ctx, "INSERT INTO history_names(name) VALUES(?) RETURNING id")
	if err != nil {
		return names, err
	}
	defer insert.Close()
	for _, name := range picked {
		var id int64
		if err := insert.QueryRowContext(ctx, name).Scan(&id); err != nil {
			return names, err
		}
		names.add(name, id)
	}
	if len(names.known) == 0 {
		return names, nil
	}
	_, err = tx.ExecContext(ctx, useSharedNames+` WITH refs(id) AS MATERIALIZED (
 SELECT cast(nick AS INTEGER) FROM message_log WHERE typeof(nick)='blob' UNION ALL
 SELECT cast(nick_folded AS INTEGER) FROM message_log WHERE typeof(nick_folded)='blob' UNION ALL
 SELECT cast(kind AS INTEGER) FROM message_log WHERE typeof(kind)='blob'),
 counts AS MATERIALIZED (SELECT id,count(*) AS uses FROM refs GROUP BY id)
 UPDATE history_names SET uses=coalesce((SELECT counts.uses FROM counts WHERE counts.id=history_names.id),0)`)
	return names, err
}

func (n *sharedNames) add(name string, id int64) {
	n.known[name] = sharedName{at: len(n.ids), key: strconv.AppendInt(nil, id, 10)}
	n.ids = append(n.ids, id)
	n.uses = append(n.uses, 0)
}

func (n *sharedNames) field(text string, uses []int64) any {
	name, ok := n.known[text]
	if !ok {
		return text
	}
	uses[name.at]++
	return name.key
}

func (n *sharedNames) save(ctx context.Context, tx *sql.Tx) error {
	for i, count := range n.uses {
		if count == 0 {
			continue
		}
		if _, err := tx.ExecContext(ctx, "UPDATE history_names SET uses=uses+? WHERE id=?", count, n.ids[i]); err != nil {
			return fmt.Errorf("count repeated names: %w", err)
		}
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM history_names WHERE uses=0"); err != nil {
		return fmt.Errorf("remove unused names: %w", err)
	}
	return nil
}
