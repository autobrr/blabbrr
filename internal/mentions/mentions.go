package mentions

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	MaxWords = 50
	MinRunes = 2
	MaxRunes = 64
)

type Rule struct {
	words  []string
	folded []string
}

type Match struct {
	Word  string
	Start int
	End   int
}

func NewRule(words []string) (Rule, error) {
	var rule Rule
	seen := make(map[string]bool, len(words))
	for _, raw := range words {
		word := strings.Join(strings.Fields(raw), " ")
		if word == "" {
			continue
		}
		switch length := utf8.RuneCountInString(word); {
		case length < MinRunes:
			return Rule{}, fmt.Errorf("%q is too short: a word needs at least %d characters, or it pings on almost every message", word, MinRunes)
		case length > MaxRunes:
			return Rule{}, fmt.Errorf("a word can be at most %d characters", MaxRunes)
		}
		folded := fold(word)
		if seen[folded] {
			continue
		}
		seen[folded] = true
		rule.words = append(rule.words, word)
		rule.folded = append(rule.folded, folded)
	}
	if len(rule.words) > MaxWords {
		return Rule{}, fmt.Errorf("you can keep at most %d words", MaxWords)
	}
	return rule, nil
}

func (r Rule) Words() []string {
	return append([]string{}, r.words...)
}

func (r Rule) Find(text, nick string) (Match, bool) {
	haystack := fold(text)
	if nick != "" {
		if start, found := wholeIndex(haystack, fold(nick)); found {
			return Match{Word: nick, Start: start, End: start + len(nick)}, true
		}
	}
	for index, needle := range r.folded {
		if start, found := wholeIndex(haystack, needle); found {
			return Match{Word: r.words[index], Start: start, End: start + len(needle)}, true
		}
	}
	return Match{}, false
}

func wholeIndex(haystack, needle string) (int, bool) {
	for offset := 0; offset+len(needle) <= len(haystack); {
		index := strings.Index(haystack[offset:], needle)
		if index < 0 {
			return 0, false
		}
		start, end := offset+index, offset+index+len(needle)
		before, _ := utf8.DecodeLastRuneInString(haystack[:start])
		after, _ := utf8.DecodeRuneInString(haystack[end:])
		if !wordRune(before) && !wordRune(after) {
			return start, true
		}
		offset = start + 1
	}
	return 0, false
}

func wordRune(char rune) bool {
	return unicode.IsLetter(char) || unicode.IsNumber(char) || unicode.IsMark(char) || strings.ContainsRune("-_{}|^`", char)
}

func fold(text string) string {
	var out strings.Builder
	out.Grow(len(text))
	for index := 0; index < len(text); {
		char, size := utf8.DecodeRuneInString(text[index:])
		lower := foldRune(char)
		if char == utf8.RuneError || utf8.RuneLen(lower) != size {
			out.WriteString(text[index : index+size])
		} else {
			out.WriteRune(lower)
		}
		index += size
	}
	return out.String()
}

func foldRune(char rune) rune {
	switch char {
	case '[':
		return '{'
	case ']':
		return '}'
	case '\\':
		return '|'
	case '~':
		return '^'
	}
	return unicode.ToLower(char)
}
