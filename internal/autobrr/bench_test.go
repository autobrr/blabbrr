package autobrr

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func BenchmarkAutobrrDelivery(b *testing.B) {
	for _, rate := range []int{100, 1000, 2000} {
		b.Run(strconv.Itoa(rate), func(b *testing.B) {
			f := start(b)
			p := f.connect(b, f.password)
			p.expect(b, " 001 ", " 005 ", " 376 ")
			p.send(b, "JOIN #feed")
			p.expect(b, " JOIN #feed", " 353 ", " 366 ")
			samples := make([]time.Duration, min(6*rate, 6000))
			var p99 time.Duration
			for b.Loop() {
				stream(b, f, p, rate, samples)
				slices.Sort(samples)
				p99 = max(p99, samples[len(samples)*99/100])
			}
			b.ReportMetric(float64(p99.Microseconds()), "worst-p99-us")
			b.ReportMetric(float64(len(samples)), "lines/op")
		})
	}
}

func stream(b *testing.B, f fixture, p peer, rate int, samples []time.Duration) {
	b.Helper()
	ctx, cancel := context.WithTimeout(b.Context(), 20*time.Second)
	defer cancel()
	deadline, _ := ctx.Deadline()
	if err := p.SetDeadline(deadline); err != nil {
		b.Fatal(err)
	}
	sent := make(chan time.Time, len(samples))
	body := func(i int) string { return fmt.Sprintf("\x0304Release\x0f :: example.%08d.web.dl.1080p", i) }
	go func() {
		started := time.Now()
		for i := range samples {
			if delay := time.Until(started.Add(time.Second * time.Duration(i) / time.Duration(rate))); delay > 0 {
				select {
				case <-time.After(delay):
				case <-ctx.Done():
					return
				}
			}
			select {
			case sent <- time.Now():
			case <-ctx.Done():
				return
			}
			f.server.Say("Bot[", "#feed", body(i))
		}
	}()
	for i := range samples {
		line, err := p.read.ReadString('\n')
		if err != nil || !strings.HasSuffix(line, " PRIVMSG #feed :"+body(i)+"\r\n") {
			b.Fatalf("bad or missing line %d: %q, %v", i, line, err)
		}
		samples[i] = time.Since(<-sent)
	}
}
