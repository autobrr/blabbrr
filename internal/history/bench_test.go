package history

import (
	"context"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
)

const (
	benchMessages = 300_000
	benchBatch    = 2_000
	rareWord      = "hardlinks"
	commonWord    = "1080p"
)

type benchRooms struct {
	announce domain.BufferID
	lounge   domain.BufferID
	help     domain.BufferID
	head     domain.MessageID
}

var benchChat = []string{
	"anyone else seeing slow announces today",
	"my ratio finally crossed two, only took a year",
	"is cross-seed worth setting up for a small library",
	"just moved everything to docker, wish me luck",
	"how long do you seed before you delete",
	"the client keeps stalling at the very end of one torrent",
	"freeleech starts tonight, clear some disk space",
	"does the new filter take a regex in the release name field",
}

func openBenchStore(tb testing.TB) (*Store, benchRooms) {
	tb.Helper()
	ctx := tb.Context()
	store, err := Open(ctx, filepath.Join(tb.TempDir(), "bench.db"))
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() {
		if err := store.Close(context.WithoutCancel(ctx)); err != nil {
			tb.Error(err)
		}
	})
	network, err := store.SaveNetwork(ctx, domain.NetworkConfig{Name: "bench", Address: "127.0.0.1:1", Nick: "reader"})
	if err != nil {
		tb.Fatal(err)
	}
	forgetReservedIDs(tb, store.writer)
	var rooms benchRooms
	for name, room := range map[string]*domain.BufferID{"#announce": &rooms.announce, "#lounge": &rooms.lounge, "#help": &rooms.help} {
		buffer, _, err := store.EnsureBuffer(ctx, network.ID, name, domain.BufferChannel, false)
		if err != nil {
			tb.Fatal(err)
		}
		*room = buffer.ID
	}

	return store, rooms
}

func seedBenchStore(tb testing.TB) (*Store, benchRooms) {
	tb.Helper()
	ctx := tb.Context()
	store, rooms := openBenchStore(tb)
	random := rand.New(rand.NewPCG(7, 11))
	moment := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	drafts := make([]Draft, 0, benchBatch)
	for index := range benchMessages {
		moment = moment.Add(90 * time.Second)
		draft := Draft{Time: domain.UnixMilli(moment.UnixMilli()), Kind: domain.KindMessage, Nick: "nick" + strconv.Itoa(random.IntN(40))}
		switch roll := random.IntN(100); {
		case roll < 60:
			draft.Buffer = rooms.announce
			quality := "720p"
			if random.IntN(10) < 7 {
				quality = commonWord
			}
			draft.Nick = "announcer"
			draft.Text = fmt.Sprintf("New Torrent: Quiet.Harbor.%d.%s.WEB-DL.x%d-GRP - Size: %d GB", 1950+random.IntN(76), quality, 264+random.IntN(2), 1+random.IntN(60))
		case roll < 85:
			draft.Buffer = rooms.lounge
			draft.Text = benchChat[random.IntN(len(benchChat))]
			if random.IntN(100) == 0 {
				draft.Text = "what do you all use for " + rareWord + " across two pools"
			}
			if random.IntN(5000) == 0 {
				draft.Text = "grabbed the " + commonWord + " one in the end"
			}
		default:
			draft.Buffer = rooms.help
			draft.Text = benchChat[random.IntN(len(benchChat))] + " " + strings.Repeat("?", random.IntN(3))
		}
		draft.Highlight = (index+1)%50_000 == 0
		if (index+1)%40_000 == 0 {
			draft.Text += " https://example.test/news"
		}
		drafts = append(drafts, draft)
		if len(drafts) == benchBatch || index == benchMessages-1 {
			stored, err := store.Append(ctx, drafts...)
			if err != nil {
				tb.Fatal(err)
			}
			rooms.head = stored[len(stored)-1].ID
			drafts = drafts[:0]
		}
	}
	return store, rooms
}

func BenchmarkSearch(b *testing.B) {
	store, rooms := seedBenchStore(b)
	for id := domain.MessageID(62_003); id <= rooms.head; id += 62_003 {
		if err := store.Bookmark(b.Context(), id, true); err != nil {
			b.Fatal(err)
		}
	}
	reader := store.Reader()
	cases := []struct {
		name  string
		text  string
		scope domain.BufferID
	}{
		{"rare word, everywhere", rareWord, 0},
		{"rare word, in its channel", rareWord, rooms.lounge},
		{"rare word and a nick, in its channel", rareWord + " from:nick7", rooms.lounge},
		{"common word, everywhere", commonWord, 0},
		{"common word, in its channel", commonWord, rooms.announce},
		{"common word, in a channel where it is rare", commonWord, rooms.lounge},
		{"common word, in a channel that never has it", commonWord, rooms.help},
		{"two-letter word, in a channel", "do", rooms.lounge},
		{"word nobody said, everywhere", "zyzzyvas", 0},
		{"nick only, in a channel", "from:nick7", rooms.lounge},
		{"no such nick, everywhere", "from:missing", 0},
		{"mentions, everywhere", "is:mention", 0},
		{"links, everywhere", "has:link", 0},
		{"common word, in a named channel", commonWord + " in:#help", 0},
		{"common word, by an occasional speaker", commonWord + " from:nick7", 0},
		{"common word, in mentions", commonWord + " is:mention", 0},
		{"common word, bookmarked", commonWord + " is:bookmark", 0},
		{"first day", "before:2026-01-02", 0},
	}
	for _, search := range cases {
		b.Run(search.name, func(b *testing.B) {
			hits := 0
			for b.Loop() {
				result, err := reader.Search(b.Context(), SearchRequest{Text: search.text, Scope: search.scope, Limit: 40})
				if err != nil {
					b.Fatal(err)
				}
				hits = len(result.Hits)
			}
			b.ReportMetric(float64(hits), "hits")
		})
	}
}

func BenchmarkPage(b *testing.B) {
	store, rooms := seedBenchStore(b)
	reader := store.Reader()
	cases := []struct {
		name   string
		cursor Cursor
	}{
		{"newest page", Latest()},
		{"page deep in history", Before(rooms.head / 3)},
		{"page around an old message", Around(rooms.head / 2)},
		{"page forward from an old message", After(rooms.head / 4)},
	}
	for _, page := range cases {
		b.Run(page.name, func(b *testing.B) {
			for b.Loop() {
				got, err := reader.Page(b.Context(), rooms.announce, page.cursor, 100)
				if err != nil {
					b.Fatal(err)
				}
				if len(got.Messages) == 0 {
					b.Fatal("the page came back empty")
				}
			}
		})
	}
}

func BenchmarkAnnounceHistory(b *testing.B) {
	ctx := b.Context()
	store, rooms := openBenchStore(b)
	var drafts [64]Draft
	count := 0
	b.ReportAllocs()
	for b.Loop() {
		for i := range drafts {
			count++
			title := "Quiet.Harbor." + strconv.Itoa(1990+count%36) + ".1080p.WEB-DL.x264-GRP"
			url := "https://tracker.example.invalid/torrents.php?id=" + strconv.Itoa(count)
			drafts[i] = Draft{
				Buffer: rooms.announce, Time: 1_750_000_000_000 + domain.UnixMilli(count),
				Kind: domain.KindMessage, Nick: "Announcer",
				Text: "NEW " + title + " " + url,
				Style: []domain.Span{
					{Text: "NEW ", Bold: true, Fg: "#00cc44"},
					{Text: title, Bold: true},
					{Text: " "},
					{Text: url, Fg: "#0000ff", Underline: true},
				},
			}
		}
		if _, err := store.Append(ctx, drafts[:]...); err != nil {
			b.Fatal(err)
		}
	}
	var size int64
	if err := store.writer.QueryRowContext(ctx, "SELECT page_count * page_size FROM pragma_page_count, pragma_page_size").Scan(&size); err != nil {
		b.Fatal(err)
	}
	b.ReportMetric(float64(size)/float64(count), "db-bytes/line")
	b.ReportMetric(float64(count)/b.Elapsed().Seconds(), "lines/s")
}

func seedBusyRooms(b *testing.B) (*Store, []Draft) {
	b.Helper()
	ctx := b.Context()
	store, existing := openBenchStore(b)
	reader := store.Reader()
	meta, err := reader.BufferMeta(ctx, existing.announce)
	if err != nil {
		b.Fatal(err)
	}
	batch := make([]Draft, 400)
	for i := range batch {
		room, _, err := store.EnsureBuffer(ctx, meta.Network, "#room"+strconv.Itoa(i), domain.BufferChannel, false)
		if err != nil {
			b.Fatal(err)
		}
		batch[i] = Draft{Buffer: room.ID, Kind: domain.KindMessage, Nick: "bot", Text: "incoming"}
	}
	for i := range 256 {
		for j := range batch {
			batch[j].Time = 1_750_000_000_000 + domain.UnixMilli(i)
			batch[j].Highlight = i%32 == 0
		}
		if _, err := store.Append(ctx, batch...); err != nil {
			b.Fatal(err)
		}
	}
	return store, batch
}

func BenchmarkUnreadAcrossRooms(b *testing.B) {
	ctx := b.Context()
	store, batch := seedBusyRooms(b)
	reader := store.Reader()
	b.ReportAllocs()
	for b.Loop() {
		rooms, err := reader.Buffers(ctx)
		if err != nil {
			b.Fatal(err)
		}
		var active int
		for _, room := range rooms {
			if room.Newest == 0 {
				continue
			}
			if room.Unread != 256 || room.Mentions != 8 {
				b.Fatalf("%s has %d unread and %d mentions", room.Name, room.Unread, room.Mentions)
			}
			active++
		}
		if active != len(batch) {
			b.Fatalf("got %d rooms with messages, want %d", active, len(batch))
		}
	}
}

func seedCompressedRooms(b *testing.B) (*Store, domain.MessageID) {
	b.Helper()
	ctx := b.Context()
	store, batch := seedBusyRooms(b)
	for {
		ready, err := store.prepareCompression(ctx)
		if err != nil {
			b.Fatal(err)
		}
		if ready {
			break
		}
	}
	last := domain.MessageID(256 * len(batch))
	for _, item := range batch {
		sealed, err := store.Seal(ctx, SealRequest{Buffer: item.Buffer, Through: last, Cutoff: time.Now().Add(time.Hour)})
		if err != nil || sealed.Records != 256 {
			b.Fatalf("compressed %d messages: %v", sealed.Records, err)
		}
	}
	return store, last
}

func BenchmarkSearchMissingFromCompressedRooms(b *testing.B) {
	ctx := b.Context()
	store, _ := seedCompressedRooms(b)
	if err := indexGroups(ctx, store.writer); err != nil {
		b.Fatal(err)
	}
	reader := store.Reader()
	req := SearchRequest{Text: "missing phrase", Limit: 40}
	b.ReportAllocs()
	for b.Loop() {
		page, err := reader.Search(ctx, req)
		if err != nil || len(page.Hits) != 0 || page.Next != 0 {
			b.Fatalf("got %d hits, next %d: %v", len(page.Hits), page.Next, err)
		}
	}
}

func BenchmarkSearchAcrossCompressedRooms(b *testing.B) {
	ctx := b.Context()
	store, last := seedCompressedRooms(b)
	reader := store.Reader()
	req := SearchRequest{Text: "incoming", Limit: 40, Before: last/2 + 1}
	b.ReportAllocs()
	for b.Loop() {
		page, err := reader.Search(ctx, req)
		if err != nil || len(page.Hits) != req.Limit || page.Next != req.Before-domain.MessageID(req.Limit) {
			b.Fatalf("got %d hits, next %d: %v", len(page.Hits), page.Next, err)
		}
		for i, m := range page.Hits {
			if m.ID != req.Before-1-domain.MessageID(i) {
				b.Fatalf("unexpected hit %d at position %d", m.ID, i)
			}
		}
	}
}

func BenchmarkSearchAcrossExcludedMessages(b *testing.B) {
	ctx := b.Context()
	store, last := seedCompressedRooms(b)
	reader := store.Reader()
	b.ReportAllocs()
	for b.Loop() {
		req := SearchRequest{Text: "incoming -coming", Limit: 40, Before: last + 1}
		for req.Before != 0 {
			page, err := reader.Search(ctx, req)
			if err != nil || page.Empty || len(page.Hits) != 0 || page.Next >= req.Before {
				b.Fatalf("search before %d got %d hits, next %d, empty %t: %v", req.Before, len(page.Hits), page.Next, page.Empty, err)
			}
			req.Before = page.Next
		}
	}
}

func BenchmarkCompactHistory(b *testing.B) {
	ctx := b.Context()
	store, rooms := seedBenchStore(b)
	source := filepath.Join(b.TempDir(), "source.db")
	if _, err := store.writer.ExecContext(ctx, "UPDATE message_log SET received=?", time.Now().AddDate(0, 0, -30).Unix()); err != nil {
		b.Fatal(err)
	}
	if _, err := store.writer.ExecContext(ctx, "VACUUM INTO ?", source); err != nil {
		b.Fatal(err)
	}
	size := func(file string) float64 {
		b.Helper()
		info, err := os.Stat(file)
		if err != nil {
			b.Fatal(err)
		}
		return float64(info.Size())
	}
	original := size(source)
	target := filepath.Join(b.TempDir(), "copy.db")
	var packed float64
	var total CompactTotals
	for b.Loop() {
		var err error
		total, err = CompactCopy(ctx, source, target, func() error { return nil }, CompactOptions{Days: 7, Recent: 2048, All: true})
		if err != nil {
			b.Fatal(err)
		}
		if total.Messages == 0 || total.Blocks == 0 {
			b.Fatal("no history was compressed")
		}
		packed = size(target)
		if err := os.Remove(target); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportMetric(original/float64(rooms.head), "original-bytes/line")
	b.ReportMetric(packed/float64(rooms.head), "compact-bytes/line")
	b.ReportMetric(float64(total.Messages), "compressed-lines")
	b.ReportMetric(float64(total.Blocks), "blocks")
}
