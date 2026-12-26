package history

import (
	"cmp"
	"errors"
	"math"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"modernc.org/sqlite"

	"github.com/s0up4200/blabbrr/internal/domain"
)

func TestRangeReadsLiveRowsAndSealedBlocksAlike(t *testing.T) {
	r := openRooms(t)
	ctx := t.Context()
	var drafts []Draft
	for minute := range 8 {
		draft := line(r.lounge, minute, "zeph", strings.Repeat("the same words again ", 8))
		if minute == 3 {
			draft.Kind, draft.Text = domain.KindJoin, ""
		}
		if minute == 5 {
			draft.MsgID = "up-5"
		}
		drafts = append(drafts, draft)
	}
	stored := r.say(t, drafts...)
	r.say(t, line(r.help, 30, "ivy", "elsewhere"))
	sealed, err := r.store.Seal(ctx, SealRequest{Buffer: r.lounge, Through: stored[4].ID, Cutoff: time.Now().Add(time.Hour)})
	if err != nil || sealed.Records != 5 {
		t.Fatalf("sealed %+v: %v", sealed, err)
	}
	pick := func(after, before domain.MessageID, limit int, nearBefore, everything bool) []domain.MessageID {
		t.Helper()
		messages, err := r.reader.Range(ctx, r.lounge, Span{After: after, Before: before}, limit, nearBefore, everything)
		if err != nil {
			t.Fatal(err)
		}
		for _, message := range messages {
			if message.Kind == domain.KindMessage && !strings.HasPrefix(message.Text, "the same words") {
				t.Fatalf("message %d came back as %q", message.ID, message.Text)
			}
		}
		return ids(messages)
	}
	at := func(indexes ...int) []domain.MessageID {
		out := make([]domain.MessageID, len(indexes))
		for i, index := range indexes {
			out[i] = stored[index].ID
		}
		return out
	}
	if got := pick(0, 0, 3, true, false); !slices.Equal(got, at(5, 6, 7)) {
		t.Fatalf("the newest lines are %v", got)
	}
	if got := pick(stored[1].ID, stored[6].ID, 10, false, false); !slices.Equal(got, at(2, 4, 5)) {
		t.Fatalf("lines between, without events, are %v", got)
	}
	if got := pick(stored[1].ID, stored[6].ID, 2, true, true); !slices.Equal(got, at(4, 5)) {
		t.Fatalf("the lines nearest the end, with events, are %v", got)
	}
	if got := pick(stored[0].ID, 0, 3, false, true); !slices.Equal(got, at(1, 2, 3)) {
		t.Fatalf("the lines after the first, with events, are %v", got)
	}
	if got := pick(stored[4].ID, stored[5].ID, 5, false, true); len(got) != 0 {
		t.Fatalf("an empty range gave %v", got)
	}

	if id, err := r.reader.ByMsgID(ctx, r.lounge, "up-5"); err != nil || id != stored[5].ID {
		t.Fatalf("msgid up-5 is %d: %v", id, err)
	}
	if _, err := r.reader.ByMsgID(ctx, r.help, "up-5"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a msgid of another buffer gave %v", err)
	}
	if ts, err := r.reader.MessageTime(ctx, stored[2].ID); err != nil || ts != stored[2].Time {
		t.Fatalf("a sealed line's time is %d: %v", ts, err)
	}

	lounge, err := r.reader.BufferMeta(ctx, r.lounge)
	if err != nil {
		t.Fatal(err)
	}
	if named, err := r.reader.BufferNamed(ctx, lounge.Network, "#LOUNGE"); err != nil || named.ID != r.lounge {
		t.Fatalf("#LOUNGE is %+v: %v", named, err)
	}
	early, late := domain.UnixMilli(firstMoment.Add(-time.Hour).UnixMilli()), domain.UnixMilli(firstMoment.Add(time.Hour).UnixMilli())
	active, err := r.reader.Active(ctx, lounge.Network, early, late, 10, false)
	if err != nil || len(active) != 2 || active[0].Name != "#lounge" || active[0].Latest != stored[7].Time || active[1].Name != "#help" {
		t.Fatalf("the active conversations are %+v: %v", active, err)
	}
	if newest, err := r.reader.Active(ctx, lounge.Network, late, early, 1, true); err != nil || len(newest) != 1 || newest[0].Name != "#help" {
		t.Fatalf("the newest active conversation is %+v: %v", newest, err)
	}
}

// Lines keep the time the network gave them, so a line stored later can be
// older than one stored before it.
func TestRangeAndReadThroughFollowTimesOutOfOrder(t *testing.T) {
	r := openRooms(t)
	ctx := t.Context()
	at := func(minute int) domain.UnixMilli {
		return domain.UnixMilli(firstMoment.Add(time.Duration(minute) * time.Minute).UnixMilli())
	}
	// A at minute 0, B at minute 2, then C at minute 1.
	stored := r.say(t, line(r.lounge, 0, "zeph", "A"), line(r.lounge, 2, "zeph", "B"), line(r.lounge, 1, "zeph", "C"))
	a, b, c := stored[0].ID, stored[1].ID, stored[2].ID
	pick := func(span Span) []domain.MessageID {
		t.Helper()
		messages, err := r.reader.Range(ctx, r.lounge, span, 10, true, false)
		if err != nil {
			t.Fatal(err)
		}
		return ids(messages)
	}
	half := at(1) + 30_000
	if got := pick(Span{Until: StartOf(half), HasUntil: true}); !slices.Equal(got, []domain.MessageID{a, c}) {
		t.Fatalf("the lines before minute 1.5 are %v, want A and C", got)
	}
	if got := pick(Span{Since: EndOf(half), HasSince: true}); !slices.Equal(got, []domain.MessageID{b}) {
		t.Fatalf("the lines after minute 1.5 are %v, want B", got)
	}
	if got := pick(Span{Since: EndOf(at(0)), HasSince: true, Until: StartOf(at(2)), HasUntil: true}); !slices.Equal(got, []domain.MessageID{c}) {
		t.Fatalf("the lines strictly between minutes 0 and 2 are %v, want C", got)
	}
	if got := pick(Span{After: a, Until: StartOf(half), HasUntil: true}); !slices.Equal(got, []domain.MessageID{c}) {
		t.Fatalf("the lines after A and before minute 1.5 are %v, want C", got)
	}
	if got := pick(Span{Since: EndOf(0), HasSince: true}); len(got) != 3 {
		t.Fatalf("the lines after the epoch are %v", got)
	}

	through := func(after domain.MessageID, t2 domain.UnixMilli) domain.MessageID {
		t.Helper()
		id, err := r.reader.ReadThrough(ctx, r.lounge, after, t2)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	// Reading through minute 1 would cover C, but B is newer, unread and
	// stored first, so the marker stops at A.
	if got := through(a, at(1)); got != a {
		t.Fatalf("reading through minute 1 moves the marker to %d, want A %d", got, a)
	}
	if got := through(0, at(1)); got != a {
		t.Fatalf("reading through minute 1 from nothing moves the marker to %d, want A %d", got, a)
	}
	if got := through(a, at(2)); got != c {
		t.Fatalf("reading through minute 2 moves the marker to %d, want C %d", got, c)
	}
	if got := through(0, at(-1)); got != 0 {
		t.Fatalf("reading before every line moves the marker to %d", got)
	}
	// A newer line of the person's own never counts as unread.
	own := line(r.lounge, 5, "reader", "mine")
	own.Self = true
	later := r.say(t, own, line(r.lounge, 3, "zeph", "D"))
	if got := through(c, at(4)); got != later[1].ID {
		t.Fatalf("an own line held the marker back at %d, want D %d", got, later[1].ID)
	}
}

// Paging one line at a time, by the position of the last line or by the
// time of a line sent alone in its millisecond, brings every line once, in
// the order lines were sent, across sealed blocks and live rows.
func TestRangePagesInTheOrderLinesWereSent(t *testing.T) {
	r := openRooms(t)
	ctx := t.Context()
	// Stored as 0, 2, 1, then two in minute 3 and one in minute 4.
	// Sealing needs enough text to be worth it.
	filler := strings.Repeat(" the same words again", 8)
	say := func(minute int, name string) Draft { return line(r.lounge, minute, "zeph", name+filler) }
	stored := r.say(t, say(0, "A"), say(2, "B"), say(1, "C"), say(3, "D"), say(3, "E"), say(4, "F"))
	if sealed, err := r.store.Seal(ctx, SealRequest{Buffer: r.lounge, Through: stored[2].ID, Cutoff: time.Now().Add(time.Hour)}); err != nil || sealed.Records != 3 {
		t.Fatalf("sealed %+v: %v", sealed, err)
	}
	sent := []string{"A", "C", "B", "D", "E", "F"}
	page := func(span Span, nearBefore bool) domain.Message {
		t.Helper()
		messages, err := r.reader.Range(ctx, r.lounge, span, 1, nearBefore, false)
		if err != nil || len(messages) != 1 {
			t.Fatalf("a page of %+v gave %v: %v", span, messages, err)
		}
		m := messages[0]
		m.Text = strings.TrimSuffix(m.Text, filler)
		return m
	}
	var forward []string
	span := Span{}
	for range sent {
		m := page(span, false)
		forward = append(forward, m.Text)
		span = Span{Since: Position{At: m.Time, ID: m.ID}, HasSince: true}
	}
	if !slices.Equal(forward, sent) {
		t.Fatalf("paging forward gave %v, want %v", forward, sent)
	}
	var backward []string
	span = Span{}
	for range sent {
		m := page(span, true)
		backward = append([]string{m.Text}, backward...)
		span = Span{Until: Position{At: m.Time, ID: m.ID}, HasUntil: true}
	}
	if !slices.Equal(backward, sent) {
		t.Fatalf("paging backward gave %v, want %v", backward, sent)
	}
	// Before B by time comes C, which was stored after B.
	if m := page(Span{Until: StartOf(stored[1].Time), HasUntil: true}, true); m.Text != "C" {
		t.Fatalf("the line before minute 2 is %q, want C", m.Text)
	}
	// Lines sent in the same millisecond keep the order they were stored in.
	if m := page(Span{Since: Position{At: stored[3].Time, ID: stored[3].ID}, HasSince: true, Until: EndOf(stored[3].Time), HasUntil: true}, false); m.Text != "E" {
		t.Fatalf("the line after D in its millisecond is %q, want E", m.Text)
	}
}

// A conversation that had a line in the interval counts even when it had a
// newer one after it, and carries the newest line inside the interval.
func TestActiveCountsLinesInsideTheInterval(t *testing.T) {
	r := openRooms(t)
	ctx := t.Context()
	stored := r.say(t, line(r.lounge, 0, "zeph", "early"), line(r.lounge, 120, "zeph", "late"), line(r.help, 30, "ivy", "middle"))
	lounge, err := r.reader.BufferMeta(ctx, r.lounge)
	if err != nil {
		t.Fatal(err)
	}
	from, to := stored[0].Time-1, stored[0].Time+domain.UnixMilli(time.Hour.Milliseconds())
	active, err := r.reader.Active(ctx, lounge.Network, from, to, 10, false)
	if err != nil || len(active) != 2 || active[0].Name != "#lounge" || active[0].Latest != stored[0].Time || active[1].Name != "#help" {
		t.Fatalf("the conversations active in the first hour are %+v: %v", active, err)
	}
	if later, err := r.reader.Active(ctx, lounge.Network, to, stored[1].Time+1, 10, false); err != nil || len(later) != 1 || later[0].Latest != stored[1].Time {
		t.Fatalf("the conversations active later are %+v: %v", later, err)
	}
}

func TestActiveMatchesTheStoredLinesOverGeneratedRanges(t *testing.T) {
	r := openRooms(t)
	ctx := t.Context()
	lounge, err := r.reader.BufferMeta(ctx, r.lounge)
	if err != nil {
		t.Fatal(err)
	}
	other, err := r.store.SaveNetwork(ctx, domain.NetworkConfig{Name: "other", Address: "127.0.0.1:1", Nick: "reader"})
	if err != nil {
		t.Fatal(err)
	}
	random := rand.New(rand.NewPCG(1, 2))
	const minutes = 16 * activeProbe
	var drafts []Draft
	listed := map[domain.BufferID]string{}
	for i := range 14 {
		network, kind, name := lounge.Network, domain.BufferChannel, "#room"+strconv.Itoa(i)
		switch i {
		case 10, 11:
			kind, name = domain.BufferQuery, "friend"+strconv.Itoa(i)
		case 12:
			kind, name = domain.BufferServer, domain.ServerBufferName
		case 13:
			network = other.ID
		}
		buffer, _, err := r.store.EnsureBuffer(ctx, network, name, kind, false)
		if err != nil {
			t.Fatal(err)
		}
		if i < 12 {
			listed[buffer.ID] = name
		}
		quietAfter := []int{minutes, 0, minutes / 2, minutes - activeProbe, minutes - activeProbe - 1, minutes - 1}[i%6]
		chatty := 1 + random.IntN(100)
		for minute := range minutes {
			draft := line(buffer.ID, minute, "zeph", "chat")
			if i%2 == 1 {
				draft.Time += domain.UnixMilli(random.IntN(3) * 60_000)
			}
			if minute >= quietAfter || random.IntN(100) >= chatty {
				draft.Kind, draft.Text = []domain.MessageKind{domain.KindJoin, domain.KindQuit}[minute%2], ""
			}
			drafts = append(drafts, draft)
		}
	}
	stored := r.say(t, drafts...)

	base := domain.UnixMilli(firstMoment.UnixMilli())
	for round := range 400 {
		moment := func() domain.UnixMilli { return base + domain.UnixMilli((random.IntN(minutes+20)-10)*60_000) }
		from, to, limit, newest := moment(), moment(), 1+random.IntN(14), round%2 == 1
		if round%10 < 2 {
			from, to = 0, base+domain.UnixMilli(minutes*120_000)
		}
		latest := map[domain.BufferID]domain.UnixMilli{}
		for _, m := range stored {
			if _, ok := listed[m.Buffer]; ok && m.Kind.Conversational() && m.Time > min(from, to) && m.Time < max(from, to) {
				latest[m.Buffer] = max(latest[m.Buffer], m.Time)
			}
		}
		var want []Activity
		for id, at := range latest {
			kind := domain.BufferQuery
			if strings.HasPrefix(listed[id], "#") {
				kind = domain.BufferChannel
			}
			want = append(want, Activity{Buffer: id, Name: listed[id], Kind: kind, Latest: at})
		}
		slices.SortFunc(want, func(a, b Activity) int {
			return cmp.Or(cmp.Compare(a.Latest, b.Latest), cmp.Compare(a.Buffer, b.Buffer))
		})
		if newest {
			want = want[max(len(want)-limit, 0):]
		} else {
			want = want[:min(limit, len(want))]
		}
		got, err := r.reader.Active(ctx, lounge.Network, from, to, limit, newest)
		if err != nil || !slices.Equal(got, want) {
			t.Fatalf("from %d to %d, limit %d, newest %v gave\n%+v, want\n%+v: %v", from, to, limit, newest, got, want, err)
		}
	}
}

func TestActiveLooksUpEachConversationOnceInsteadOfJoiningEveryLine(t *testing.T) {
	r := openRooms(t)
	const lookup = "INDEX messages_buffer_time (buffer_id=? AND ts>? AND ts<?)"
	for _, newest := range []bool{false, true} {
		plan := queryPlan(t, r.reader, activeSQL(newest), 1, 0, newestPossibleID, 200)
		steps := map[string]int{}
		for _, step := range plan {
			steps[step]++
		}
		if steps["MATERIALIZE conversations"] != 1 || steps["MATERIALIZE active"] != 1 ||
			steps["SEARCH message_log USING COVERING "+lookup] != 1 || steps["SEARCH message_log USING "+lookup] != 2 {
			t.Errorf("wanted one probe and one read of the rest for each conversation, SQLite used %v", plan)
		}
	}
}

func TestActiveDoesNotReadTheChatBeforeTheNewestLines(t *testing.T) {
	r := openRooms(t)
	ctx := t.Context()
	lounge, err := r.reader.BufferMeta(ctx, r.lounge)
	if err != nil {
		t.Fatal(err)
	}
	r.store.reader.SetMaxOpenConns(1)
	pages := func() (total int) {
		t.Helper()
		conn, err := r.store.reader.Conn(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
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
	said := 0
	read := func(count int) int {
		t.Helper()
		drafts := make([]Draft, count)
		for i := range drafts {
			drafts[i] = line(r.lounge, said, "ivy", "a line of chat")
			said++
		}
		r.say(t, drafts...)
		before := pages()
		active, err := r.reader.Active(ctx, lounge.Network, 0, domain.UnixMilli(math.MaxInt64), 10, false)
		if err != nil || len(active) != 1 {
			t.Fatalf("active conversations are %+v: %v", active, err)
		}
		return pages() - before
	}
	few := read(2 * activeProbe)
	if many := read(5000); many > few+20 {
		t.Fatalf("listing the active conversations read %d pages for %d messages and %d for %d", few, 2*activeProbe, many, said)
	}
}
