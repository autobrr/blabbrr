package history

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/s0up4200/blabbrr/internal/domain"
)

func TestHistoryBlocks(t *testing.T) {
	lines := make([]blockLine, 0, maxBlockRows)
	for i := range maxBlockRows {
		lines = append(lines, blockLine{id: domain.MessageID(2*i + 1), text: "Example.2026 Ωß 水 ÉX_abc 1080p.group \\ [1%] _ * \x0307", style: "\x00\x01\xff"})
	}
	b, err := encodeBlock(lines)
	if err != nil {
		t.Fatal(err)
	}
	if b.raw > maxBlockSize || len(b.data) >= b.raw {
		t.Fatalf("payload size %d/%d", len(b.data), b.raw)
	}
	for _, term := range []string{"", "_", "eXaMPLE", " Ωß 水 ", "éx_abc", "ωß", "1080p.Group", "p.GRoUP \\", "1%] _", "* \x0307"} {
		if !filterMayMatch(b.filter, []string{term}, nil) {
			t.Errorf("filter discarded %q", term)
		}
	}
	if filterMayMatch(b.filter, []string{"missing-phrase"}, nil) {
		t.Error("could not rule out a missing phrase")
	}
	b.filter[13] ^= 1
	if !filterMayMatch(b.filter, []string{"missing-phrase"}, nil) || !filterMayMatch(nil, []string{"missing-phrase"}, nil) {
		t.Error("untrusted filter skipped a block")
	}
	for _, i := range []int{0, len(b.data) / 2, len(b.data) - 1} {
		damaged := slices.Clone(b.data)
		damaged[i] ^= 0x40
		if _, err := decodeBlock(damaged); !errors.Is(err, errBlock) {
			t.Fatalf("corruption at %d: %v", i, err)
		}
	}
	for _, invalid := range [][]blockLine{nil, append(lines, blockLine{id: 9999}), {{id: 2}, {id: 2}}, {{id: 0}}, {{id: 1, text: strings.Repeat("x", maxBlockSize)}}} {
		if _, err := encodeBlock(invalid); !errors.Is(err, errBlock) {
			t.Error("encoded a malformed or oversized block")
		}
	}
}

func FuzzHistoryBlock(f *testing.F) {
	f.Add("Release.group.2025.10.13.S01E01", []byte{0, 255}, 1, 13)
	f.Add("Æß中文 #feed", []byte{}, 0, 7)
	f.Fuzz(func(t *testing.T, text string, style []byte, from, to int) {
		if len(text)+len(style) > maxBlockSize-64 {
			return
		}
		lines := []blockLine{{id: 1, text: text, style: string(style)}}
		b, err := encodeBlock(lines)
		if err != nil {
			t.Fatal(err)
		}
		a, z := int(uint(from)%uint(len(text)+1)), int(uint(to)%uint(len(text)+1))
		term := text[min(a, z):max(a, z)]
		if hasWords(text, term) && !filterMayMatch(b.filter, nil, []string{term}) {
			t.Fatal("word discarded")
		}
		if !filterMayMatch(b.filter, []string{term}, nil) {
			t.Fatal("substring discarded")
		}
		if _, err := decodeBlock(style); err != nil && !errors.Is(err, errBlock) {
			t.Fatal(err)
		}
	})
}

func TestShortSearchCanRejectAnEntireBlock(t *testing.T) {
	for _, size := range []int{1, 32, 256} {
		lines := make([]blockLine, size)
		for i := range lines {
			lines[i] = blockLine{id: domain.MessageID(i + 1), text: "the quick brown fox.1080p.text"}
		}
		summary := blockFilter(lines)
		for _, term := range []string{"z", "HT", "Ωζ", "ω", "QX"} {
			if filterMayMatch(summary, []string{term}, nil) {
				t.Errorf("%d lines: short miss %q forced a decode", size, term)
			}
		}
		for _, term := range []string{"o", "tH", "k b", "0P", "ICK", "eXt", "1080p"} {
			if !filterMayMatch(summary, []string{term}, nil) {
				t.Errorf("%d lines: possible hit %q incorrectly skipped", size, term)
			}
		}
		if size < 32 && len(summary) > 512 {
			t.Errorf("tiny directory took %d bytes", len(summary))
		}
	}
}

func TestBlockSkipsSubstringsWhenWholeWordsCannotMatch(t *testing.T) {
	summary := blockFilter([]blockLine{{id: 2, text: "sTaRK/åäö BENT.1080p.WEB.rip.Film-test 新しい1994 foo3_this 1994 b0_23 ñ BÉTA"}})
	for _, q := range []string{"1080", "Webr", "ri", "b0", "23", "foo3", "filmz", "star"} {
		if filterMayMatch(summary, []string{q}, []string{q}) {
			t.Errorf("%q should skip this block", q)
		}
	}
	for _, q := range []string{"stark", "BENT", "1080p", "film", "1994", "b0_23", "foo3_this", "ÅÄÖ", "BÉTA", "BENT.1080p.WEB", "新しい1994"} {
		if !filterMayMatch(summary, nil, []string{q}) {
			t.Errorf("%q skipped an existing word", q)
		}
	}
	summary[0] ^= 13
	if !filterMayMatch(summary, nil, []string{"missing"}) {
		t.Fatal("damaged summary hid a possible match")
	}
}
