package relays

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

type Shape string

const (
	None          Shape = ""
	Bracketed     Shape = "bracketed"
	Angled        Shape = "angled"
	Parenthesised Shape = "parenthesised"
	TaggedAngled  Shape = "tagged-angled"
	TaggedColon   Shape = "tagged-colon"
)

var shapes = []Shape{TaggedAngled, Bracketed, Angled, Parenthesised, TaggedColon}

const (
	minLines     = 5
	minSpeakers  = 3
	shareTop     = 4
	shareBottom  = 5
	maxNameRunes = 32
	maxTagRunes  = 24
)

type Line struct {
	Speaker string
	Cut     int
}

func Known(shape string) (Shape, bool) {
	for _, known := range shapes {
		if string(known) == shape {
			return known, true
		}
	}
	return None, false
}

func (s Shape) Read(text string) (Line, bool) {
	switch s {
	case Bracketed:
		return marked(text, 0, '[', ']')
	case Angled:
		return marked(text, 0, '<', '>')
	case Parenthesised:
		return marked(text, 0, '(', ')')
	case TaggedAngled:
		after, ok := tagged(text)
		if !ok {
			return Line{}, false
		}
		return marked(text, after, '<', '>')
	case TaggedColon:
		after, ok := tagged(text)
		if !ok {
			return Line{}, false
		}
		return colon(text, after)
	case None:
	}
	return Line{}, false
}

func Judge(texts []string) (Shape, bool) {
	if len(texts) < minLines {
		return None, false
	}
	best, found := tally{}, false
	for _, shape := range shapes {
		counted := count(shape, texts)
		if !counted.plausible() || counted.reads*shareBottom < len(texts)*shareTop || counted.speakers < minSpeakers {
			continue
		}
		if !found || counted.beats(best) {
			best, found = counted, true
		}
	}
	return best.shape, found
}

func Likeliest(texts []string) (Shape, bool) {
	best := tally{}
	for _, shape := range shapes {
		if counted := count(shape, texts); counted.plausible() && counted.reads > 0 && (best.reads == 0 || counted.beats(best)) {
			best = counted
		}
	}
	return best.shape, best.reads > 0
}

type tally struct {
	shape    Shape
	reads    int
	speakers int
	tags     int
}

func (t tally) plausible() bool {
	return t.shape != TaggedColon || t.tags == 1
}

func (t tally) beats(other tally) bool {
	if t.speakers != other.speakers {
		return t.speakers > other.speakers
	}
	return t.reads > other.reads
}

func count(shape Shape, texts []string) tally {
	speakers, tags := make(map[string]bool), make(map[string]bool)
	counted := tally{shape: shape}
	for _, text := range texts {
		line, ok := shape.Read(text)
		if !ok {
			continue
		}
		counted.reads++
		speakers[strings.ToLower(line.Speaker)] = true
		if tag, _, found := strings.Cut(text, "]"); found {
			tags[strings.ToLower(tag)] = true
		}
	}
	counted.speakers, counted.tags = len(speakers), len(tags)
	return counted
}

func marked(text string, from int, opener, closer byte) (Line, bool) {
	rest := text[from:]
	if len(rest) < 2 || rest[0] != opener {
		return Line{}, false
	}
	end := strings.IndexByte(rest, closer)
	if end < 0 {
		return Line{}, false
	}
	speaker, ok := name(rest[1:end])
	if !ok {
		return Line{}, false
	}
	return body(text, from+end+1, speaker)
}

func colon(text string, from int) (Line, bool) {
	end := strings.Index(text[from:], ": ")
	if end < 0 {
		return Line{}, false
	}
	speaker, ok := name(text[from : from+end])
	if !ok {
		return Line{}, false
	}
	return body(text, from+end+1, speaker)
}

func tagged(text string) (int, bool) {
	if !strings.HasPrefix(text, "[") {
		return 0, false
	}
	end := strings.IndexByte(text, ']')
	if end < 2 || utf8.RuneCountInString(text[1:end]) > maxTagRunes || !strings.HasPrefix(text[end+1:], " ") {
		return 0, false
	}
	for _, r := range text[1:end] {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune("-_.", r) {
			return 0, false
		}
	}
	return end + 2, true
}

func body(text string, after int, speaker string) (Line, bool) {
	if after >= len(text) || text[after] != ' ' {
		return Line{}, false
	}
	start := after + len(text[after:]) - len(strings.TrimLeft(text[after:], " "))
	if start >= len(text) {
		return Line{}, false
	}
	return Line{Speaker: speaker, Cut: start}, true
}

func name(raw string) (string, bool) {
	cleaned := strings.Map(func(r rune) rune {
		if invisible(r) {
			return -1
		}
		return r
	}, raw)
	cleaned = strings.TrimLeft(cleaned, "~&@%+")
	runes := utf8.RuneCountInString(cleaned)
	if runes == 0 || runes > maxNameRunes {
		return "", false
	}
	lettered := false
	for _, r := range cleaned {
		switch {
		case unicode.IsLetter(r):
			lettered = true
		case unicode.IsDigit(r), unicode.IsMark(r), strings.ContainsRune("_-.|^`{}[]\\'", r):
		default:
			return "", false
		}
	}
	return cleaned, lettered
}

func invisible(r rune) bool {
	switch r {
	case '\u200b', '\u200c', '\u200d', '\u2060', '\ufeff', '\u00ad':
		return true
	}
	return false
}
