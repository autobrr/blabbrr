package ircconn

import (
	"strings"
	"unicode/utf8"
)

var windows1252 = [32]rune{
	'€', utf8.RuneError, '‚', 'ƒ', '„', '…', '†', '‡', 'ˆ', '‰', 'Š', '‹', 'Œ', utf8.RuneError, 'Ž', utf8.RuneError,
	utf8.RuneError, '‘', '’', '“', '”', '•', '–', '—', '˜', '™', 'š', '›', 'œ', utf8.RuneError, 'ž', 'Ÿ',
}

func decoded(raw string) string {
	if utf8.ValidString(raw) {
		return raw
	}
	var text strings.Builder
	text.Grow(len(raw) + len(raw)/2)
	for at, char := range raw {
		if char == utf8.RuneError {
			if _, size := utf8.DecodeRuneInString(raw[at:]); size == 1 {
				text.WriteRune(fromLegacy(raw[at]))
				continue
			}
		}
		text.WriteRune(char)
	}
	return text.String()
}

func fromLegacy(octet byte) rune {
	if octet >= 0x80 && octet < 0xa0 {
		return windows1252[octet-0x80]
	}
	return rune(octet)
}
