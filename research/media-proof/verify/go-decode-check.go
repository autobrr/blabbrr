//go:build ignore

package main

import (
	"fmt"
	"image"
	_ "image/png"
	"os"
	"path/filepath"
	"strings"

	_ "golang.org/x/image/webp"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: go run go-decode-check.go <dir> [dir...]")
		os.Exit(2)
	}
	total := 0
	failed := 0
	for _, dir := range os.Args[1:] {
		entries, err := os.ReadDir(dir)
		if err != nil {
			fmt.Fprintf(os.Stderr, "read %s: %v\n", dir, err)
			failed++
			continue
		}
		for _, e := range entries {
			name := e.Name()
			if !strings.HasSuffix(name, ".webp") && !strings.HasSuffix(name, ".png") {
				continue
			}
			total++
			p := filepath.Join(dir, name)
			f, err := os.Open(p)
			if err != nil {
				fmt.Fprintf(os.Stderr, "FAIL open %s: %v\n", p, err)
				failed++
				continue
			}
			img, fmtName, err := image.Decode(f)
			_ = f.Close()
			if err != nil {
				fmt.Fprintf(os.Stderr, "FAIL decode %s: %v\n", p, err)
				failed++
				continue
			}
			b := img.Bounds()
			if b.Dx() <= 0 || b.Dy() <= 0 {
				fmt.Fprintf(os.Stderr, "FAIL empty bounds %s (%s)\n", p, fmtName)
				failed++
			}
		}
	}
	fmt.Printf("Go x/image decoder verified %d files (%d failures)\n", total, failed)
	if failed > 0 {
		os.Exit(1)
	}
}
