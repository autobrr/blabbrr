package history

import (
	"context"
	"database/sql"
	"fmt"
	"maps"
	"math/rand/v2"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"modernc.org/sqlite"

	"github.com/s0up4200/blabbrr/internal/domain"
)

type keptLine struct {
	id, block int64
	dated     bool
}

type simulatedHistory struct {
	*testing.T
	random   *rand.Rand
	path     string
	store    *Store
	networks []domain.NetworkID
	rooms    []domain.BufferID
	clock    time.Time
	window   int64
	revision int64
	lines    int
	removed  map[string]int
}

func (h *simulatedHistory) open() {
	h.Helper()
	store, err := Open(h.Context(), h.path)
	if err != nil {
		h.Fatal(err)
	}
	h.store, h.window = store, 0
}

func (h *simulatedHistory) reopen() {
	h.Helper()
	if err := h.store.Close(h.Context()); err != nil {
		h.Fatal(err)
	}
	h.open()
}

func (h *simulatedHistory) exec(query string, args ...any) {
	h.Helper()
	if _, err := h.store.writer.ExecContext(h.Context(), query, args...); err != nil {
		h.Fatal(query, err)
	}
}

func (h *simulatedHistory) append(room domain.BufferID, count int) []domain.Message {
	h.Helper()
	drafts := make([]Draft, count)
	for i := range drafts {
		h.lines++
		if room == 0 || h.random.IntN(10) == 0 {
			room = h.rooms[h.random.IntN(len(h.rooms))]
		}
		drafts[i] = line(room, 0, "ivy", fmt.Sprintf("release number %d of the evening", h.lines))
		switch h.random.IntN(12) {
		case 0:
			drafts[i].Self = true
		case 1:
			drafts[i].Highlight = true
		case 2:
			drafts[i].ClientTag = fmt.Sprint("tag", h.lines)
		}
	}
	messages, err := h.store.Append(h.Context(), drafts...)
	if err != nil {
		h.Fatal(err)
	}
	h.exec(`DELETE FROM receipt_windows WHERE first_id>=?`, messages[0].ID)
	for _, message := range messages {
		if h.random.IntN(12) == 0 {
			h.bookmark(message.ID, true)
		}
	}
	return messages
}

func (h *simulatedHistory) bookmark(id domain.MessageID, on bool) {
	h.Helper()
	if err := h.store.Bookmark(h.Context(), id, on); err != nil {
		h.Fatal(err)
	}
}

func (h *simulatedHistory) past(limit time.Duration) time.Time {
	return h.clock.Add(-time.Duration(h.random.Int64N(int64(limit))))
}

func (h *simulatedHistory) days() int {
	return []int{1, 3, 7, 30}[h.random.IntN(4)]
}

func (h *simulatedHistory) receive(count int) {
	h.Helper()
	received := h.clock
	if h.random.IntN(5) == 0 {
		received = received.Add(time.Duration(h.random.IntN(12)-6) * time.Hour)
	}
	messages := h.append(0, count)
	if window := received.Unix() / 300 * 300; window != h.window {
		h.exec(`INSERT INTO receipt_windows(first_id,started) VALUES(?,?)`, messages[0].ID, window)
		h.window = window
	}
	for _, message := range messages {
		sent := received
		if h.random.IntN(4) == 0 {
			sent = h.past(40 * 24 * time.Hour)
		}
		h.exec(`UPDATE message_log SET received=?,ts=? WHERE id=?`, received.Unix(), sent.UnixMilli(), message.ID)
	}
}

func (h *simulatedHistory) importLines(count int) {
	h.Helper()
	sent := h.clock.UnixMilli()
	for _, message := range h.append(h.rooms[h.random.IntN(len(h.rooms))], count) {
		switch h.random.IntN(8) {
		case 0:
			sent = int64(h.random.IntN(4000)) - 2000
		case 1, 2:
			sent = h.clock.Add(-time.Duration(h.days())*24*time.Hour).UnixMilli() + int64(h.random.IntN(5)-2)*500
		case 3, 4, 5:
			sent = h.past(40 * 24 * time.Hour).UnixMilli()
		}
		h.exec(`UPDATE message_log SET received=NULL,ts=? WHERE id=?`, sent, message.ID)
	}
}

func (h *simulatedHistory) renumberReceivedLines(count int) {
	h.Helper()
	oldest := h.clock
	messages := h.append(h.rooms[h.random.IntN(len(h.rooms))], count)
	for _, message := range messages {
		received := h.past(20 * 24 * time.Hour)
		if received.Before(oldest) {
			oldest = received
		}
		h.exec(`UPDATE message_log SET received=?,ts=? WHERE id=?`, received.Unix(), received.UnixMilli(), message.ID)
	}
	h.exec(`INSERT INTO receipt_windows(first_id,started) VALUES(?,?)`, messages[0].ID, oldest.Unix()/300*300)
	h.reopen()
}

func (h *simulatedHistory) compress() {
	h.Helper()
	head, err := h.store.Reader().Head(h.Context())
	if err != nil {
		h.Fatal(err)
	}
	for _, room := range h.rooms {
		request := SealRequest{Buffer: room, Revision: h.revision, Through: head - domain.MessageID(h.random.IntN(30)), Cutoff: h.past(10 * 24 * time.Hour)}
		for range 64 {
			result, err := h.store.Seal(h.Context(), request)
			if err != nil {
				h.Fatal(err)
			}
			if result.Next == 0 {
				break
			}
		}
	}
}

func (h *simulatedHistory) advance() {
	h.Helper()
	h.clock = h.clock.Add([]time.Duration{-50 * time.Second, time.Second, time.Minute, time.Hour, 26 * time.Hour, 47 * time.Hour}[h.random.IntN(6)])
	var checked int64
	if err := h.store.writer.QueryRowContext(h.Context(), `SELECT last_check FROM history_settings`).Scan(&checked); err != nil {
		h.Fatal(err)
	}
	if h.clock.Unix() < checked {
		h.clock = time.Unix(checked-int64(h.random.IntN(60)), 0)
	}
}

func (h *simulatedHistory) changeRule() {
	h.Helper()
	rule := Retention{IncludeEarlier: h.random.IntN(4) > 0}
	switch h.random.IntN(6) {
	case 0:
		rule = Retention{}
	case 1:
		rule.Count = 1 + h.random.IntN(60)
	case 2:
		rule.Count, rule.Days = 1+h.random.IntN(120), h.days()
	case 3:
		rule.Days = 36500
	default:
		rule.Days = h.days()
	}
	change := RetentionChange{Rule: &rule}
	switch h.random.IntN(3) {
	case 0:
		change.Network = h.networks[h.random.IntN(len(h.networks))]
	case 1:
		change.Buffer = h.rooms[h.random.IntN(len(h.rooms))]
	}
	if err := h.store.SetRetention(h.Context(), change, h.revision, h.clock); err != nil {
		h.Fatal(err)
	}
	h.revision++
}

func (h *simulatedHistory) saved() map[domain.MessageID]keptLine {
	h.Helper()
	rows, err := h.store.writer.QueryContext(h.Context(), `SELECT id,coalesce(block_id,0),received IS NOT NULL FROM message_log`)
	if err != nil {
		h.Fatal(err)
	}
	lines, err := collect(rows, func(row *sql.Rows) (line keptLine, err error) {
		return line, row.Scan(&line.id, &line.block, &line.dated)
	})
	if err != nil {
		h.Fatal(err)
	}
	saved := make(map[domain.MessageID]keptLine, len(lines))
	for _, line := range lines {
		saved[domain.MessageID(line.id)] = line
	}
	return saved
}

func (h *simulatedHistory) dueByReadingEveryLine() []domain.MessageID {
	h.Helper()
	ctx := h.Context()
	tx, err := h.store.writer.BeginTx(ctx, nil)
	if err != nil {
		h.Fatal(err)
	}
	defer rollback(tx)
	settings, err := storage(ctx, tx, nil)
	if err != nil {
		h.Fatal(err)
	}
	var last, legacy domain.MessageID
	if err := tx.QueryRowContext(ctx, `SELECT coalesce(max(id),0),(SELECT legacy_head FROM history_settings) FROM message_log`).Scan(&last, &legacy); err != nil {
		h.Fatal(err)
	}
	var due []domain.MessageID
	for _, room := range settings.Rooms {
		rule := room.Effective
		if rule.Forever() {
			continue
		}
		limits, err := thresholds(ctx, tx, rule, room.ID, h.clock, last)
		if err != nil {
			h.Fatal(err)
		}
		rows, err := tx.QueryContext(ctx, `SELECT id FROM message_log WHERE buffer_id=?1
 AND (id<=?2 OR ?3>0 AND CASE WHEN received IS NULL THEN ts/1000 ELSE received END<=?3)
 AND flags & ?4=0 AND client_tag IS NULL AND (?5 OR received IS NOT NULL AND id>?6)`,
			room.ID, limits.through, limits.cutoff, flagBookmark|flagSelf|flagHighlight, rule.IncludeEarlier, legacy)
		if err != nil {
			h.Fatal(err)
		}
		ids, err := collect(rows, func(row *sql.Rows) (id domain.MessageID, err error) { return id, row.Scan(&id) })
		if err != nil {
			h.Fatal(err)
		}
		due = append(due, ids...)
	}
	slices.Sort(due)
	return due
}

func (h *simulatedHistory) expire(stopAfter int) (finished bool) {
	h.Helper()
	jobs, err := h.store.Reader().Due(h.Context(), h.clock)
	if err != nil {
		h.Fatal(err)
	}
	for queue := jobs; len(queue) > 0; stopAfter-- {
		if stopAfter == 0 {
			return false
		}
		job := queue[0]
		queue = queue[1:]
		batch, found, err := job.Next(h.Context())
		if err != nil {
			h.Fatal(err)
		}
		if !found {
			continue
		}
		if _, removed, err := h.store.PruneStep(h.Context(), batch, h.clock); err != nil || removed != len(batch.ids) {
			h.Fatalf("removed %d of %d messages (%v)", removed, len(batch.ids), err)
		}
		queue = append(queue, job)
	}
	if err := h.store.FinishExpiry(h.Context(), jobs, h.clock); err != nil {
		h.Fatal(err)
	}
	return true
}

func (h *simulatedHistory) checkExpiry() {
	h.Helper()
	before, due := h.saved(), h.dueByReadingEveryLine()
	for !h.expire(1 + h.random.IntN(40)) {
		h.reopen()
	}
	after := h.saved()
	var removed []domain.MessageID
	for id, line := range before {
		if _, kept := after[id]; kept {
			continue
		}
		removed = append(removed, id)
		h.removed[fmt.Sprintf("compressed %t, received %t", line.block != 0, line.dated)]++
	}
	slices.Sort(removed)
	if !slices.Equal(removed, due) {
		h.Fatalf("at %v expiry removed %v, want %v", h.clock, removed, due)
	}
}

func TestExpiryRemovesWhatReadingEveryLineFinds(t *testing.T) {
	histories := 24
	if testing.Short() {
		histories = 6
	}
	removed := make([]map[string]int, histories)
	t.Run("histories", func(t *testing.T) {
		for seed := range histories {
			t.Run(strconv.Itoa(seed), func(t *testing.T) {
				t.Parallel()
				h := &simulatedHistory{T: t, random: rand.New(rand.NewPCG(uint64(seed), 7)), path: filepath.Join(t.TempDir(), "history.db"), clock: time.Unix(1_790_000_123, 0), removed: make(map[string]int)}
				removed[seed] = h.removed
				h.open()
				t.Cleanup(func() {
					if err := h.store.Close(context.WithoutCancel(t.Context())); err != nil {
						t.Error(err)
					}
				})
				for n := range 2 {
					network, err := h.store.SaveNetwork(t.Context(), domain.NetworkConfig{Name: fmt.Sprint("net", n), Address: "127.0.0.1:1", Nick: "reader"})
					if err != nil {
						t.Fatal(err)
					}
					h.networks = append(h.networks, network.ID)
					for _, name := range []string{"#lounge", "#help"} {
						room, _, err := h.store.EnsureBuffer(t.Context(), network.ID, name, domain.BufferChannel, false)
						if err != nil {
							t.Fatal(err)
						}
						h.rooms = append(h.rooms, room.ID)
					}
				}
				h.exec(`UPDATE search_ranges SET last_id=150`)
				if h.random.IntN(3) > 0 {
					h.importLines(60)
					h.exec(`UPDATE history_settings SET legacy_head=(SELECT max(id) FROM message_log)`)
				}
				for range 30 {
					h.receive(1 + h.random.IntN(8))
					h.clock = h.clock.Add(time.Duration(h.random.IntN(20*60)) * time.Minute)
				}
				h.compress()
				h.changeRule()
				for range 16 {
					switch h.random.IntN(8) {
					case 0, 6, 7:
						h.importLines(1 + h.random.IntN(120))
					case 1:
						h.renumberReceivedLines(1 + h.random.IntN(30))
					case 2, 3:
						h.compress()
					case 4:
						h.changeRule()
					case 5:
						for _, id := range slices.Sorted(maps.Keys(h.saved())) {
							if h.random.IntN(4) == 0 {
								h.bookmark(id, h.random.IntN(3) == 0)
							}
						}
					}
					h.receive(1 + h.random.IntN(20))
					h.checkExpiry()
					h.advance()
				}
				if err := verifyIndexes(t.Context(), h.store.writer); err != nil {
					t.Fatal(err)
				}
			})
		}
	})
	total := make(map[string]int)
	for _, counts := range removed {
		for kind, n := range counts {
			total[kind] += n
		}
	}
	t.Log(total)
	if len(total) != 4 {
		t.Fatalf("the histories did not cover compressed and loose lines with and without a receipt time: %v", total)
	}
}

func pagesRead(t *testing.T, db *sql.DB) int {
	t.Helper()
	conn, err := db.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	total := 0
	if err := conn.Raw(func(raw any) error {
		for _, counter := range []sqlite.DBStatusOp{sqlite.DBStatusCacheHit, sqlite.DBStatusCacheMiss} {
			n, _, err := raw.(sqlite.DBStatus).Status(counter, false)
			if err != nil {
				return err
			}
			total += n
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return total
}

func TestExpiryCheckDoesNotReadTheHistoryThatStays(t *testing.T) {
	r := openRooms(t)
	ctx := t.Context()
	now := time.Now()
	r.store.reader.SetMaxOpenConns(1)
	check := func() int {
		t.Helper()
		before := pagesRead(t, r.store.reader)
		jobs, err := r.reader.Due(ctx, now)
		if err != nil || len(jobs) == 0 {
			t.Fatalf("%d jobs (%v)", len(jobs), err)
		}
		for _, job := range jobs {
			if batch, found, err := job.Next(ctx); err != nil || found {
				t.Fatalf("expired %v (%v)", batch.ids, err)
			}
		}
		return pagesRead(t, r.store.reader) - before
	}
	if err := r.store.SetRetention(ctx, RetentionChange{Rule: &Retention{Days: 30, IncludeEarlier: true}}, 0, now); err != nil {
		t.Fatal(err)
	}
	say := func(count int) {
		t.Helper()
		drafts := make([]Draft, count)
		for i := range drafts {
			drafts[i] = line(r.lounge, 0, "ivy", "a line that stays for a month")
			drafts[i].Time = domain.UnixMilli(now.UnixMilli())
		}
		for _, message := range r.say(t, drafts...) {
			if message.ID%2 == 0 {
				if _, err := r.store.writer.ExecContext(ctx, `UPDATE message_log SET received=NULL WHERE id=?`, message.ID); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	say(10)
	few := check()
	say(4000)
	if many := check(); many > few+20 {
		t.Fatalf("a check with nothing due read %d pages for 10 messages and %d for 4010", few, many)
	}
}

func TestExpiryPagesThroughMessagesSentAtTheSameMoment(t *testing.T) {
	r := openRooms(t)
	ctx := t.Context()
	now := time.Unix(1_790_000_123, 0)
	if err := r.store.SetRetention(ctx, RetentionChange{Rule: &Retention{Days: 30, IncludeEarlier: true}}, 0, now); err != nil {
		t.Fatal(err)
	}
	const due = 3*expiryBatchSize + 5
	lastDue := now.Add(-30*24*time.Hour).Unix()*1000 + 999
	drafts := make([]Draft, due+1)
	for i := range drafts {
		drafts[i] = line(r.lounge, 0, "ivy", "an imported line")
	}
	var want []domain.MessageID
	for i, message := range r.say(t, drafts...) {
		sent := lastDue
		if i == due {
			sent++
		} else {
			want = append(want, message.ID)
		}
		if _, err := r.store.writer.ExecContext(ctx, `UPDATE message_log SET received=NULL,ts=? WHERE id=?`, sent, message.ID); err != nil {
			t.Fatal(err)
		}
	}
	jobs, err := r.reader.Due(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	var got []domain.MessageID
	for _, job := range jobs {
		for range due {
			batch, found, err := job.Next(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if !found {
				break
			}
			got = append(got, batch.ids...)
		}
	}
	if !slices.Equal(got, want) {
		t.Fatalf("found %v, want %v", got, want)
	}
}
