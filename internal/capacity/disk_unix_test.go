//go:build linux || darwin

package capacity

import (
	"crypto/rand"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestPendingUploadCountsOnlyUnallocatedBlocksAgainstFreeSpace(t *testing.T) {
	const unit = 4096
	b, err := ForDatabase(t.Context(), filepath.Join(t.TempDir(), "blabbrr.db"), Limits{Reserve: 64 * unit, Uploads: 26 * unit})
	if err != nil {
		t.Fatal(err)
	}
	free := int64(100 * unit)
	b.free = func(string) (*int64, int64, error) { return &free, 4096, nil }
	first, err := b.Reserve(25 * unit)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Finish(0)
	file, err := os.CreateTemp(t.TempDir(), "staged")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	first.Track(file)
	free -= 20 * unit
	if _, err := b.Reserve(unit); !errors.Is(err, ErrSpace) {
		t.Fatalf("credited an empty file for unrelated volume usage: %v", err)
	}
	if _, err := io.CopyN(file, rand.Reader, 20*unit); err != nil {
		t.Fatal(err)
	}
	if err := file.Sync(); err != nil {
		t.Fatal(err)
	}
	report, err := b.Report()
	if err != nil || report.State() != "low" || report.Pending != 25*unit || report.Files != 0 || *report.Free != free {
		t.Fatalf("unexpected usage during upload: %+v %v", report, err)
	}
	if !report.CanGrowHistory(11*unit) || report.CanGrowHistory(11*unit+1) {
		t.Fatal("history growth ignored the outstanding upload blocks")
	}
	if _, err := b.Reserve(unit + 1); !errors.Is(err, ErrSpace) {
		t.Fatalf("released logical quota before completion: %v", err)
	}
	second, err := b.Reserve(unit)
	if err != nil {
		t.Fatal("counted the written 20 blocks twice", err)
	}
	second.Finish(unit)
}
