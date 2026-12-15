package history

import (
	"context"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/s0up4200/blabbrr/internal/domain"
)

type syntheticArchive struct{ messages, rooms int }

func (f syntheticArchive) ReadRoom(ctx context.Context, r ArchiveRoom, yield func(ArchiveLine) error) error {
	random := rand.New(rand.NewPCG(uint64(r.ID), 100))
	for i := int(r.ID) - 1; i < f.messages; i += f.rooms {
		if err := ctx.Err(); err != nil {
			return err
		}
		m := ArchiveLine{ID: int64(i)*3 + 1<<54}
		m.Time = domain.UnixMilli(1600000000000 + int64(i)*1500)
		m.Kind = domain.KindMessage
		m.Nick = "user" + strconv.Itoa(random.IntN(512))
		switch {
		case i%23 == 1:
			m.Kind = domain.KindQuit
			m.Text = "Quit"
		case i%17 == 0:
			m.Kind = domain.KindJoin
		case i%5 < 3:
			m.Nick = "announcer"
			m.Text = fmt.Sprintf("New release %016X S%02dE%02d 1080p WEB %d MiB https://tracker.invalid/view/%d", random.Uint64(), random.IntN(40), random.IntN(30), random.IntN(1024), i)
		default:
			m.Text = benchChat[random.IntN(len(benchChat))] + " " + strconv.Itoa(i)
		}
		if err := yield(m); err != nil {
			return err
		}
	}
	return nil
}

func BenchmarkImportHistory(b *testing.B) {
	ctx := b.Context()
	f := syntheticArchive{messages: b.N, rooms: min(400, b.N)}
	a := Archive{Format: "synthetic", Owner: 42, Network: 1, Name: "Example"}
	for i := range f.rooms {
		a.Rooms = append(a.Rooms, ArchiveRoom{ID: int64(i + 1), Name: fmt.Sprintf("#room%d", i), Kind: domain.BufferChannel})
	}
	dir := b.TempDir()
	path := filepath.Join(dir, "archive.db")
	var peak int64
	measure := func(int64) error {
		var current int64
		for _, suffix := range []string{"", "-wal", "-shm"} {
			if info, err := os.Stat(path + suffix); err == nil {
				current += info.Size()
			}
		}
		peak = max(peak, current)
		return nil
	}
	p, err := PreviewImport(ctx, "", a, f, ImportOptions{Compress: true})
	if err != nil {
		b.Fatal(err)
	}
	if p.Report.Total.Added != int64(b.N) {
		b.Fatalf("count: %d", p.Report.Total.Added)
	}
	if _, err := p.Write(ctx, CopyOptions{Target: path, CheckSpace: measure}); err != nil {
		b.Fatal(err)
	}
	b.StopTimer()
	info, err := os.Stat(path)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportMetric(float64(p.Report.Estimate)/float64(b.N), "estimated-B/row")
	b.ReportMetric(float64(info.Size())/float64(b.N), "stored-B/row")
	b.ReportMetric(float64(info.Size()), "stored-B")
	b.ReportMetric(float64(max(peak, info.Size())), "peak-B")
}
