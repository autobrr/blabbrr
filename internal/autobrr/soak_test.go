package autobrr

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
)

func (f fixture) feedID(t testing.TB) domain.BufferID {
	t.Helper()
	status, err := f.store.Reader().Storage(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, room := range status.Rooms {
		if room.Name == "#feed" {
			return room.ID
		}
	}
	t.Fatal("no feed")
	return 0
}

func TestAutobrrKeepsLiveOrderWhileHistoryIsCompressed(t *testing.T) {
	f := start(t)
	ctx := t.Context()
	feed := f.feedID(t)
	const old = 1536
	archive := func(i int) string { return fmt.Sprintf("archive.%08d.web.dl.1080p", i) }
	var target, through domain.MessageID
	const size = old + history.DefaultRecentMessages
	for start := 0; start < size; start += 64 {
		end := min(start+64, size)
		for i := start; i < end; i++ {
			f.server.Say("Bot[", "#feed", archive(i))
		}
		last := archive(end - 1)
		f.waitFor(t, func(m domain.Message) bool {
			switch m.Text {
			case archive(3):
				target = m.ID
			case archive(old - 1):
				through = m.ID
			}
			return m.Text == last
		})
	}
	reader := f.store.Reader()
	options := history.CompactOptions{Days: history.DefaultCompressionDays, Recent: history.DefaultRecentMessages, All: true}
	jobs, err := reader.CompressionJobs(ctx, options, time.Now().AddDate(0, 0, options.Days+1))
	if err != nil || len(jobs) != 1 || jobs[0].Buffer != feed || jobs[0].Through != through || through == 0 || target == 0 {
		t.Fatalf("compression jobs %+v: %v", jobs, err)
	}
	for batch := range 3 {
		p := f.attach(t, f.password)
		for n := range 8 {
			f.server.Say("Bot[", "#feed", fmt.Sprintf("live.%d.%d", batch, n))
		}
		result, err := f.store.Seal(ctx, jobs[0])
		if err != nil || result.Records < 1 || result.Stored >= result.Raw {
			t.Fatalf("compression %+v: %v", result, err)
		}
		for n := range 8 {
			p.expect(t, fmt.Sprintf(" PRIVMSG #feed :live.%d.%d\r\n", batch, n))
		}
		p.send(t, "QUIT")
		p.closed(t)
		before := fmt.Sprintf("offline.%d", batch)
		f.server.Say("Bot[", "#feed", before)
		f.waitFor(t, func(m domain.Message) bool { return m.Text == before })
		found, err := reader.Search(ctx, history.SearchRequest{Scope: feed, Text: archive(3), Limit: 2})
		if err != nil || len(found.Hits) != 1 || found.Hits[0].ID != target {
			t.Fatalf("lost archived release during reconnect: %+v %v", found, err)
		}
	}
	p := f.attach(t, f.password)
	f.server.Say("Bot[", "#feed", "final")
	p.expect(t, " PRIVMSG #feed :final\r\n")
	if health := f.chat.Ingestion(); health.Failures != 0 || health.Interruptions != 0 {
		t.Fatalf("delivery %+v", health)
	}
}

func BenchmarkAutobrrWhileSearchingAndExpiring(b *testing.B) {
	f := start(b)
	f.events.Close()
	ctx, cancel := context.WithCancel(b.Context())
	defer cancel()
	reader := f.store.Reader()
	feed := f.feedID(b)
	const keep = 1200
	preview, err := f.chat.PreviewRetention(ctx, history.RetentionChange{Buffer: feed, Rule: &history.Retention{Count: keep}})
	if err != nil {
		b.Fatal(err)
	}
	if err := f.chat.ConfirmRetention(ctx, preview.Confirmation); err != nil {
		b.Fatal(err)
	}
	workers, live := errgroup.WithContext(ctx)
	workers.Go(func() error { return f.chat.Maintain(live) })
	workers.Go(func() error {
		tick := time.NewTicker(2 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-live.Done():
				return nil
			case <-tick.C:
				page, err := reader.Search(live, history.SearchRequest{Scope: feed, Text: "generated", Limit: 40})
				if err != nil && live.Err() == nil {
					return err
				}
				for i, message := range page.Hits {
					if message.Buffer != feed || !strings.Contains(message.Text, "generated.") || i > 0 && message.ID >= page.Hits[i-1].ID {
						return fmt.Errorf("incorrect search hit at %d", message.ID)
					}
				}
			}
		}
	})
	defer func() {
		cancel()
		if err := workers.Wait(); err != nil {
			b.Error(err)
		}
	}()
	join := func() peer {
		p := f.connect(b, f.password)
		p.expect(b, " 001 ", " 005 ", " 376 ")
		p.send(b, "JOIN #feed")
		p.expect(b, " JOIN #feed", " 353 ", " 366 ")
		return p
	}
	p := join()
	var delays [4001]int
	var total, epoch int
	var expired int64
	for b.Loop() {
		if epoch > 0 && epoch%129 == 0 {
			if err := p.SetDeadline(time.Now().Add(4 * time.Second)); err != nil {
				b.Fatal(err)
			}
			p.send(b, "QUIT")
			p.closed(b)
			p = join()
		}
		start := time.Now()
		rate := 10
		if epoch%51 == 50 {
			rate = 100
		}
		for i := range rate {
			wait := time.Until(start.Add(time.Second * time.Duration(i+1) / time.Duration(rate)))
			if wait > 0 {
				select {
				case <-live.Done():
					b.Fatal(live.Err())
				case <-time.After(wait):
				}
			}
			total++
			text := fmt.Sprintf("generated.%d.release.1080p", total)
			sent := time.Now()
			f.server.Say("Bot[", "#feed", text)
			if err := p.SetDeadline(sent.Add(4 * time.Second)); err != nil {
				b.Fatal(err)
			}
			for {
				line, err := p.read.ReadString('\n')
				if err != nil {
					b.Fatalf("line %d: %v", total, err)
				}
				if strings.HasPrefix(line, "PING ") {
					p.send(b, "PONG :blabbrr")
					continue
				}
				if !strings.HasSuffix(line, " PRIVMSG #feed :"+text+"\r\n") {
					b.Fatalf("unexpected delivery at %d", total)
				}
				delays[min(4000, 1+time.Since(sent).Milliseconds())]++
				break
			}
		}
		epoch++
		result, err := reader.Search(ctx, history.SearchRequest{Scope: feed, Text: fmt.Sprintf("generated.%d.", total), Limit: 5})
		if err != nil || len(result.Hits) != 1 {
			b.Fatalf("missing indexed message %d: %v", total, err)
		}
		page, err := reader.Page(ctx, feed, history.Latest(), 100)
		if err != nil || len(page.Messages) == 0 || page.Messages[len(page.Messages)-1].ID != result.Hits[0].ID {
			b.Fatalf("history and search disagree at %d: %v", total, err)
		}
		if epoch%60 == 0 {
			s, err := reader.Storage(ctx, nil)
			if err != nil {
				b.Fatal(err)
			}
			health := f.chat.Ingestion()
			if s.Expired < expired || s.Expired > int64(total) || int64(total)-s.Expired > keep+1600 || health.Failures != 0 || health.Interruptions != 0 {
				b.Fatalf("messages %d, expired %d, ingestion %+v", total, s.Expired, health)
			}
			expired = s.Expired
		}
	}
	b.ReportMetric(float64(total), "lines")
	b.ReportMetric(float64(expired), "expired")
	var seen int
	for ms, n := range delays {
		seen += n
		if seen*100 >= total*99 {
			b.ReportMetric(float64(ms), "p99-ms")
			break
		}
	}
}
