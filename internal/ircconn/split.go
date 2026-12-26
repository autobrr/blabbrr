package ircconn

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

func Split(text string, limit int) []string {
	limit = max(limit, utf8.UTFMax)
	var pieces []string
	for line := range strings.SplitSeq(strings.ReplaceAll(text, "\r", ""), "\n") {
		line = strings.TrimRightFunc(line, unicode.IsSpace)
		for len(line) > limit {
			cut := wrapPoint(line, limit)
			if piece := strings.TrimRight(line[:cut], " "); piece != "" {
				pieces = append(pieces, piece)
			}
			line = strings.TrimLeft(line[cut:], " ")
		}
		if line != "" {
			pieces = append(pieces, line)
		}
	}
	return pieces
}

func wrapPoint(line string, limit int) int {
	indent := len(line) - len(strings.TrimLeft(line, " "))
	if space := strings.LastIndexByte(line[:limit+1], ' '); space > indent {
		return space
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(line[cut]) {
		cut--
	}
	return cut
}
