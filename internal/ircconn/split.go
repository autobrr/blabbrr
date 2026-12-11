package ircconn

import (
	"strings"
	"unicode/utf8"
)

func Split(text string, limit int) []string {
	limit = max(limit, utf8.UTFMax)
	var pieces []string
	for line := range strings.SplitSeq(strings.ReplaceAll(text, "\r", ""), "\n") {
		line = strings.TrimSpace(line)
		for len(line) > limit {
			cut := wrapPoint(line, limit)
			pieces = append(pieces, strings.TrimRight(line[:cut], " "))
			line = strings.TrimLeft(line[cut:], " ")
		}
		if line != "" {
			pieces = append(pieces, line)
		}
	}
	return pieces
}

func wrapPoint(line string, limit int) int {
	if space := strings.LastIndexByte(line[:limit+1], ' '); space > 0 {
		return space
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(line[cut]) {
		cut--
	}
	return cut
}
