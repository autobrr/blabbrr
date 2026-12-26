package backlog

import (
	"cmp"
	"container/heap"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/guard"
	"github.com/s0up4200/blabbrr/internal/history"
)

const (
	maxReaders    = 8
	spanRows      = 32768
	spanPieces    = 8
	maxCrossing   = 4 * spanRows
	surveyedNicks = 1 << 18
)

type QuasselHistory struct {
	Rows, Bytes int64
	Rooms       map[int64]QuasselCount
	Nicks       map[string]int64

	account *QuasselAccount
	readers chan *sql.Tx
	spans   []quasselSpan
	senders map[int64]string
}

type QuasselCount struct {
	Known, Unknown int64
}

type quasselSpan struct {
	from, to    int64
	first, last domain.UnixMilli
	rows        int64
}

type surveyPart struct {
	rows, bytes int64
	rooms       map[int64]QuasselCount
	senders     map[int64]int64
	pieces      []quasselSpan
}

func (a *QuasselAccount) History(ctx context.Context, rooms []QuasselRoom, readers int, progress func(done, total int64)) (_ *QuasselHistory, err error) {
	h := &QuasselHistory{account: a, Rooms: make(map[int64]QuasselCount, len(rooms)), Nicks: make(map[string]int64)}
	for _, room := range rooms {
		h.Rooms[room.ID] = QuasselCount{}
	}
	readers = min(max(readers, 1), maxReaders)
	h.readers = make(chan *sql.Tx, readers)
	defer func() {
		if err != nil {
			err = errors.Join(err, h.Close())
		}
	}()
	for range readers {
		tx, err := a.snapshot.more(ctx)
		if err != nil {
			return nil, fmt.Errorf("open another Quassel reader: %w", err)
		}
		if err := h.giveBack(tx); err != nil {
			return nil, err
		}
	}
	if err := h.survey(ctx, progress); err != nil {
		return nil, fmt.Errorf("measure Quassel history: %w", err)
	}
	return h, nil
}

func (h *QuasselHistory) Close() error {
	var err error
	for range len(h.readers) {
		tx := <-h.readers
		if failure := tx.Rollback(); !errors.Is(failure, sql.ErrTxDone) {
			err = errors.Join(err, failure)
		}
	}
	return err
}

func (h *QuasselHistory) borrow(work func(*sql.Tx) error) (err error) {
	tx := <-h.readers
	defer func() { err = errors.Join(err, h.giveBack(tx)) }()
	return work(tx)
}

func (h *QuasselHistory) giveBack(tx *sql.Tx) error {
	select {
	case h.readers <- tx:
		return nil
	default:
		return errors.Join(errors.New("returned one Quassel reader too many"), tx.Rollback())
	}
}

func (h *QuasselHistory) survey(ctx context.Context, progress func(done, total int64)) error {
	var lowest, highest sql.NullInt64
	if err := h.borrow(func(tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, "SELECT (SELECT min(messageid) FROM backlog),(SELECT max(messageid) FROM backlog)").Scan(&lowest, &highest)
	}); err != nil || !lowest.Valid {
		return err
	}
	if lowest.Int64 <= 0 {
		return errors.New("expected positive Quassel message IDs")
	}
	group, running := errgroup.WithContext(ctx)
	senders := make(map[int64]int64)
	rooms := maps.Clone(h.Rooms)
	var merging guard.Mutex
	var chunks [][]quasselSpan
	furthest := lowest.Int64
	merge := func(part surveyPart) {
		merging.Lock()
		defer merging.Unlock()
		h.Rows += part.rows
		h.Bytes += part.bytes
		for room, count := range part.rooms {
			total := rooms[room]
			rooms[room] = QuasselCount{Known: total.Known + count.Known, Unknown: total.Unknown + count.Unknown}
		}
		for id, count := range part.senders {
			senders[id] += count
		}
		chunks = append(chunks, part.pieces)
		if progress != nil {
			furthest = max(furthest, min(part.pieces[0].to, highest.Int64+1))
			progress(furthest-lowest.Int64, highest.Int64-lowest.Int64+1)
		}
	}
	group.SetLimit(cap(h.readers))
	for from := lowest.Int64; ; {
		var next sql.NullInt64
		if err := h.borrow(func(tx *sql.Tx) error {
			return tx.QueryRowContext(running, "SELECT min(messageid) FROM backlog WHERE messageid>=$1", from).Scan(&next)
		}); err != nil {
			group.Go(func() error { return err })
			break
		}
		if !next.Valid {
			break
		}
		start := next.Int64
		if start > math.MaxInt64-spanRows {
			group.Go(func() error { return errors.New("the Quassel message IDs are too high") })
			break
		}
		to := start + spanRows
		group.Go(func() error {
			return h.borrow(func(tx *sql.Tx) error {
				part, err := h.surveySpan(running, tx, start, to)
				if err == nil && part.rows > 0 {
					merge(part)
				}
				return err
			})
		})
		from = to
	}
	if err := group.Wait(); err != nil {
		return err
	}
	h.Rooms, h.spans = rooms, joinSpans(chunks)
	return h.borrow(func(tx *sql.Tx) error { return h.countNicks(ctx, tx, senders) })
}

func (h *QuasselHistory) surveySpan(ctx context.Context, tx *sql.Tx, from, to int64) (surveyPart, error) {
	rows, err := tx.QueryContext(ctx, `SELECT time,bufferid,type,senderid,coalesce(octet_length(message),0)
 FROM backlog WHERE messageid>=$1 AND messageid<$2`, from, to)
	if err != nil {
		return surveyPart{}, err
	}
	defer rows.Close()
	part := surveyPart{rooms: make(map[int64]QuasselCount), senders: make(map[int64]int64)}
	times := make([]domain.UnixMilli, 0, spanRows)
	for rows.Next() {
		var stamp any
		var room, kind, sender sql.NullInt64
		var size int64
		if err := rows.Scan(&stamp, &room, &kind, &sender, &size); err != nil {
			return surveyPart{}, errors.New("unreadable Quassel message")
		}
		if _, wanted := h.Rooms[room.Int64]; !wanted || !room.Valid {
			continue
		}
		count := part.rooms[room.Int64]
		part.rows++
		part.bytes += size
		if at, ok := quasselTime(stamp); ok && quasselKnown(kind.Int64) {
			count.Known++
			times = append(times, at)
			part.senders[sender.Int64]++
		} else {
			count.Unknown++
		}
		part.rooms[room.Int64] = count
	}
	if err := rows.Err(); err != nil {
		return surveyPart{}, err
	}
	part.pieces = cutSpan(from, to, times)
	return part, nil
}

func (h *QuasselHistory) countNicks(ctx context.Context, tx *sql.Tx, senders map[int64]int64) error {
	rows, err := tx.QueryContext(ctx, "SELECT senderid,sender FROM sender WHERE length(sender)<=1024")
	if err != nil {
		return err
	}
	defer rows.Close()
	h.senders = make(map[int64]string, len(senders))
	shared := make(map[string]string)
	for rows.Next() {
		var id int64
		var mask string
		if err := rows.Scan(&id, &mask); err != nil {
			return err
		}
		count := senders[id]
		if count == 0 || !validText(mask) {
			continue
		}
		name, _, _ := strings.Cut(mask, "!")
		nick, repeated := shared[name]
		if !repeated {
			nick = strings.Clone(name)
			shared[nick] = nick
		}
		h.senders[id] = nick
		if _, known := h.Nicks[nick]; known || len(h.Nicks) < surveyedNicks {
			h.Nicks[nick] += count
		}
	}
	return rows.Err()
}

func cutSpan(from, to int64, times []domain.UnixMilli) []quasselSpan {
	if len(times) == 0 {
		return []quasselSpan{{from: from, to: to}}
	}
	slices.Sort(times)
	var cuts []int
	for i := 1; i < len(times); i++ {
		if len(cuts) == spanPieces-1 && gapBefore(times, i) <= gapBefore(times, cuts[0]) {
			continue
		}
		at, _ := slices.BinarySearchFunc(cuts, i, func(have, want int) int { return cmp.Compare(gapBefore(times, have), gapBefore(times, want)) })
		cuts = slices.Insert(cuts, at, i)
		if len(cuts) == spanPieces {
			cuts = slices.Delete(cuts, 0, 1)
		}
	}
	slices.Sort(cuts)
	pieces := make([]quasselSpan, 0, len(cuts)+1)
	start := 0
	for _, end := range append(cuts, len(times)) {
		pieces = append(pieces, quasselSpan{from: from, to: to, first: times[start], last: times[end-1], rows: int64(end - start)})
		start = end
	}
	return pieces
}

func gapBefore(times []domain.UnixMilli, i int) domain.UnixMilli { return times[i] - times[i-1] }

func joinSpans(chunks [][]quasselSpan) []quasselSpan {
	byStart := func(x, y quasselSpan) int { return cmp.Or(cmp.Compare(x.first, y.first), cmp.Compare(x.from, y.from)) }
	pieces := slices.DeleteFunc(slices.Concat(chunks...), func(s quasselSpan) bool { return s.rows == 0 })
	slices.SortFunc(pieces, byStart)
	before := make([]int64, len(pieces)+1)
	for i, piece := range pieces {
		before[i+1] = before[i] + piece.rows
	}
	starting := func(at domain.UnixMilli) int64 {
		i, _ := slices.BinarySearchFunc(pieces, at, func(s quasselSpan, at domain.UnixMilli) int { return cmp.Compare(s.first, at) })
		return before[i]
	}
	joined := make([]quasselSpan, 0, len(chunks))
	for _, chunk := range chunks {
		var open quasselSpan
		for _, piece := range chunk {
			switch {
			case piece.rows == 0:
			case open.rows == 0:
				open = piece
			case starting(piece.first)-starting(open.last+1) <= maxCrossing:
				open.last = piece.last
				open.rows += piece.rows
			default:
				joined = append(joined, open)
				open = piece
			}
		}
		if open.rows > 0 {
			joined = append(joined, open)
		}
	}
	slices.SortFunc(joined, byStart)
	return joined
}

type quasselEntry[T any] struct {
	at    domain.UnixMilli
	id    int64
	value T
}

type quasselRun[T any] []quasselEntry[T]

type quasselMerge[T any] []quasselRun[T]

func (m quasselMerge[T]) Len() int           { return len(m) }
func (m quasselMerge[T]) Less(i, j int) bool { return compareEntries(m[i][0], m[j][0]) < 0 }
func (m quasselMerge[T]) Swap(i, j int)      { m[i], m[j] = m[j], m[i] }
func (m *quasselMerge[T]) Push(run any)      { *m = append(*m, run.(quasselRun[T])) }
func (m *quasselMerge[T]) Pop() any {
	old := *m
	last := old[len(old)-1]
	old[len(old)-1] = nil
	*m = old[:len(old)-1]
	return last
}

func compareEntries[T any](x, y quasselEntry[T]) int {
	return cmp.Or(cmp.Compare(x.at, y.at), cmp.Compare(x.id, y.id))
}

type loadingRun[T any] struct {
	first domain.UnixMilli
	ready chan quasselRun[T]
}

func ReadQuassel[T any](ctx context.Context, h *QuasselHistory, convert func(room int64, line history.ArchiveLine) (T, error), yield func(T) error) error {
	group, running := errgroup.WithContext(ctx)
	queue := make(chan loadingRun[T], cap(h.readers))
	group.Go(func() error {
		defer close(queue)
		for _, span := range h.spans {
			run := loadingRun[T]{first: span.first, ready: make(chan quasselRun[T], 1)}
			select {
			case queue <- run:
			case <-running.Done():
				return running.Err()
			}
			group.Go(func() error {
				return h.borrow(func(tx *sql.Tx) error {
					entries, err := loadSpan(running, h, tx, span, convert)
					if err != nil {
						return err
					}
					select {
					case run.ready <- entries:
						return nil
					case <-running.Done():
						return running.Err()
					}
				})
			})
		}
		return nil
	})
	group.Go(func() error { return mergeRuns(running, queue, yield) })
	return group.Wait()
}

func mergeRuns[T any](ctx context.Context, queue <-chan loadingRun[T], yield func(T) error) error {
	var open quasselMerge[T]
	next, more := <-queue
	for more || len(open) > 0 {
		for more && (len(open) == 0 || next.first <= open[0][0].at) {
			select {
			case run := <-next.ready:
				if len(run) > 0 {
					heap.Push(&open, run)
				}
			case <-ctx.Done():
				return ctx.Err()
			}
			next, more = <-queue
		}
		if len(open) == 0 {
			continue
		}
		if err := yield(open[0][0].value); err != nil {
			return err
		}
		open[0][0] = quasselEntry[T]{}
		open[0] = open[0][1:]
		if len(open[0]) == 0 {
			heap.Pop(&open)
		} else if len(open) > 1 {
			heap.Fix(&open, 0)
		}
	}
	return ctx.Err()
}

func loadSpan[T any](ctx context.Context, h *QuasselHistory, tx *sql.Tx, span quasselSpan, convert func(int64, history.ArchiveLine) (T, error)) (quasselRun[T], error) {
	query := `SELECT messageid,time,bufferid,type,flags,senderid,
 CASE WHEN length(senderprefixes)<=128 THEN senderprefixes END,
 CASE WHEN length(message)<=1048576 THEN message END
 FROM backlog WHERE messageid>=$1 AND messageid<$2 AND type IN (` + quasselKinds + ") AND "
	args := []any{span.from, span.to}
	if h.account.postgres {
		query += "time>=$3 AND time<$4"
		args = append(args, time.UnixMilli(int64(span.first)).UTC(), time.UnixMilli(int64(span.last)+1).UTC())
	} else {
		query += "+time BETWEEN $3 AND $4"
		args = append(args, int64(span.first), int64(span.last))
	}
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	run := make(quasselRun[T], 0, span.rows)
	for rows.Next() {
		var line history.ArchiveLine
		var stamp any
		var room, kind, flags, sender sql.NullInt64
		var prefixes, text sql.NullString
		if err := rows.Scan(&line.ID, &stamp, &room, &kind, &flags, &sender, &prefixes, &text); err != nil {
			return nil, errors.New("unreadable Quassel message")
		}
		at, dated := quasselTime(stamp)
		if _, wanted := h.Rooms[room.Int64]; !wanted || !room.Valid || !dated {
			continue
		}
		line.Time = at
		if nick, found := h.senders[sender.Int64]; found && sender.Valid && flags.Valid && text.Valid && validText(text.String) {
			decodeQuassel(&line, kind.Int64, flags.Int64, nick, prefixes.String, text.String)
		}
		value, err := convert(room.Int64, line)
		if err != nil {
			return nil, err
		}
		run = append(run, quasselEntry[T]{at: at, id: line.ID, value: value})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	slices.SortFunc(run, compareEntries[T])
	return run, nil
}

func quasselTime(stamp any) (domain.UnixMilli, bool) {
	switch t := stamp.(type) {
	case int64:
		return domain.UnixMilli(t), true
	case time.Time:
		return domain.UnixMilli(t.UnixMilli()), true
	}
	return 0, false
}

const quasselKinds = "1,2,4,8,16,32,64,128,256,512,1024,2048,4096,16384,32768,65536,131072"

func quasselKnown(kind int64) bool {
	return kind > 0 && kind&(kind-1) == 0 && kind <= 131072 && kind != 8192
}
