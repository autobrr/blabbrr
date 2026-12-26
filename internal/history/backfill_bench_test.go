package history

import (
	"context"
	"math/rand/v2"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
)

func BenchmarkBackfill(b *testing.B) {
	b.Run("nonstop", func(b *testing.B) { benchmarkBackfill(b, 200_000, 0) })
	b.Run("paced", func(b *testing.B) { benchmarkBackfill(b, 20_000, 4) })
}

func benchmarkBackfill(b *testing.B, lines, rest int) {
	const chats = 40
	for b.Loop() {
		b.StopTimer()
		ctx := b.Context()
		store, _ := openBenchStore(b)
		network, err := store.SaveNetwork(ctx, domain.NetworkConfig{Name: "bouncer", Address: "127.0.0.1:1", Nick: "reader"})
		if err != nil {
			b.Fatal(err)
		}
		live, _, err := store.EnsureBuffer(ctx, network.ID, "#live", domain.BufferChannel, false)
		if err != nil {
			b.Fatal(err)
		}
		working, stop := context.WithCancel(ctx)
		var checkpoints, talk sync.WaitGroup
		checkpoints.Go(func() {
			if err := store.Checkpoint(working, func(err error) { b.Error(err) }); err != nil {
				b.Error(err)
			}
		})
		staging := stageBenchHistory(b, store, network.ID, lines, chats)
		start := time.Now()
		endFetches(b, store, network.ID)
		if err := store.SettleBackfill(ctx, network.ID); err != nil {
			b.Fatal(err)
		}
		b.ReportMetric(time.Since(start).Seconds()*1000, "settle-ms")
		talking, hush := context.WithCancel(ctx)
		var took []time.Duration
		talk.Go(func() {
			for tick := time.Tick(5 * time.Millisecond); talking.Err() == nil; <-tick {
				start := time.Now()
				if _, err := store.Append(ctx, line(live.ID, len(took), "zeph", "live")); err != nil {
					b.Error(err)
				}
				took = append(took, time.Since(start))
			}
		})
		b.StartTimer()
		begin := time.Now()
		for done := false; !done; {
			start := time.Now()
			step, err := store.PlaceBackfill(ctx, network.ID)
			if err != nil {
				b.Fatal(err)
			}
			done = step.Done
			if rest > 0 {
				<-time.After(time.Duration(rest) * time.Since(start))
			}
		}
		placing := time.Since(begin)
		b.StopTimer()
		hush()
		talk.Wait()
		stop()
		checkpoints.Wait()
		slices.Sort(took)
		b.ReportMetric(took[len(took)/2].Seconds()*1000, "live-p50-ms")
		b.ReportMetric(took[len(took)*99/100].Seconds()*1000, "live-p99-ms")
		b.ReportMetric(took[len(took)-1].Seconds()*1000, "live-max-ms")
		b.ReportMetric(float64(lines)/staging.Seconds(), "staged-lines/s")
		b.ReportMetric(float64(lines)/placing.Seconds(), "placed-lines/s")
		b.StartTimer()
	}
}

func stageBenchHistory(b *testing.B, store *Store, network domain.NetworkID, lines, chats int) time.Duration {
	b.Helper()
	const page = 500
	random := rand.New(rand.NewPCG(5, 8))
	var staging time.Duration
	for chat := range chats {
		room, _, err := store.EnsureBuffer(b.Context(), network, "#chat"+strconv.Itoa(chat), domain.BufferChannel, false)
		if err != nil {
			b.Fatal(err)
		}
		var from BackfillPlace
		for at := 0; at < lines/chats; at += page {
			drafts := make([]Draft, page)
			for i := range drafts {
				drafts[i] = said(room.ID, (at+i)*60_000+random.IntN(60_000), "nick"+strconv.Itoa(random.IntN(200)), benchChat[random.IntN(len(benchChat))]+" "+strconv.Itoa(at+i))
				drafts[i].MsgID = "id" + strconv.Itoa(at+i)
				if i%20 == 5 {
					drafts[i].Origin.ReplyTo = "id" + strconv.Itoa(at+i-5)
				}
			}
			through := strconv.Itoa(at + page)
			start := time.Now()
			if err := store.StageBackfill(b.Context(), network, BackfillPage{Buffer: room.ID, After: from, Through: through, Lines: drafts}); err != nil {
				b.Fatal(err)
			}
			staging += time.Since(start)
			from = BackfillPlace{Through: through, page: from.page + 1}
		}
	}
	return staging
}
