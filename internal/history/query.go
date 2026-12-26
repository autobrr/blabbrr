package history

import (
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/s0up4200/blabbrr/internal/domain"
)

type Query struct {
	Terms         []string         `json:"terms"`
	Words         []string         `json:"words,omitempty"`
	Excluded      []string         `json:"excluded,omitempty"`
	ExcludedWords []string         `json:"-"`
	From          []string         `json:"from,omitempty"`
	In            []string         `json:"in,omitempty"`
	After         domain.UnixMilli `json:"after,omitzero"`
	Before        domain.UnixMilli `json:"before,omitzero"`
	Bookmarked    bool             `json:"bookmarked,omitzero"`
	HasLink       bool             `json:"hasLink,omitzero"`
	Mentions      bool             `json:"mentions,omitzero"`
}

func (q Query) Selective() bool {
	return len(q.Terms) > 0 || len(q.Words) > 0 || len(q.From) > 0 || q.After != 0 || q.Before != 0 || q.HasLink || q.Mentions || q.Bookmarked
}

func ParseQuery(input string, now time.Time) Query {
	query := Query{Terms: []string{}}
	for _, token := range tokenize(input) {
		if token.excluded {
			query.ExcludedWords = append(query.ExcludedWords, token.text)
			continue
		}
		if token.quoted {
			query.Words = append(query.Words, token.text)
			continue
		}
		if rest, ok := strings.CutPrefix(token.text, "-"); ok && rest != "" {
			query.Excluded = append(query.Excluded, rest)
			continue
		}
		if !query.applyOperator(token.text, now) {
			query.Terms = append(query.Terms, token.text)
		}
	}
	return query
}

func (q *Query) applyOperator(token string, now time.Time) bool {
	name, value, found := strings.Cut(token, ":")
	if !found || value == "" {
		return false
	}
	switch strings.ToLower(name) {
	case "from":
		q.From = append(q.From, domain.Fold(value))
	case "in":
		q.In = append(q.In, domain.Fold(value))
	case "has":
		if !strings.EqualFold(value, "link") {
			return false
		}
		q.HasLink = true
	case "is", "mentions":
		if strings.EqualFold(name, "is") && strings.EqualFold(value, "bookmark") {
			q.Bookmarked = true
			return true
		}
		if !strings.EqualFold(value, "mention") && !strings.EqualFold(value, "me") {
			return false
		}
		q.Mentions = true
	case "after":
		moment, ok := parseMoment(value, now, false)
		if !ok {
			return false
		}
		q.After = moment
	case "before":
		moment, ok := parseMoment(value, now, true)
		if !ok {
			return false
		}
		q.Before = moment
	default:
		return false
	}
	return true
}

func parseMoment(value string, now time.Time, endOfDay bool) (domain.UnixMilli, bool) {
	if date, err := time.Parse(time.DateOnly, value); err == nil {
		if endOfDay {
			date = date.AddDate(0, 0, 1)
		}
		return domain.UnixMilli(firstInstantOf(date, now.Location()).UnixMilli()), true
	}
	if len(value) < 2 {
		return 0, false
	}
	amount, err := strconv.Atoi(value[:len(value)-1])
	if err != nil || amount <= 0 {
		return 0, false
	}
	var unit time.Duration
	switch value[len(value)-1] {
	case 'm':
		unit = time.Minute
	case 'h':
		unit = time.Hour
	case 'd':
		unit = 24 * time.Hour
	case 'w':
		unit = 7 * 24 * time.Hour
	default:
		return 0, false
	}
	return domain.UnixMilli(now.Add(-time.Duration(amount) * unit).UnixMilli()), true
}

func firstInstantOf(date time.Time, zone *time.Location) time.Time {
	start := time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, zone)
	if start.Day() != date.Day() {
		_, start = start.ZoneBounds()
	}
	return start
}

type queryToken struct {
	text     string
	quoted   bool
	excluded bool
}

func tokenize(input string) []queryToken {
	var (
		tokens   []queryToken
		current  strings.Builder
		quoted   bool
		excluded bool
	)
	flush := func(wasQuoted bool) {
		if current.Len() > 0 {
			tokens = append(tokens, queryToken{text: current.String(), quoted: wasQuoted, excluded: excluded})
			current.Reset()
		}
		excluded = false
	}
	for _, char := range input {
		switch {
		case char == '"':
			minus := !quoted && current.String() == "-"
			if minus {
				current.Reset()
			}
			flush(quoted)
			quoted, excluded = !quoted, minus
		case unicode.IsSpace(char) && !quoted:
			flush(false)
		case char == utf8.RuneError || unicode.IsControl(char):
		default:
			current.WriteRune(char)
		}
	}
	flush(quoted)
	return tokens
}

func (q Query) reported() Query {
	q.Excluded = slices.Concat(q.Excluded, q.ExcludedWords)
	return q
}

func (q Query) needles() []string {
	return slices.Concat(q.Terms, q.Words)
}

func hasWords(text, words string) bool {
	text, words = strings.ToLower(text), strings.ToLower(words)
	if words == "" {
		return false
	}
	first, _ := utf8.DecodeRuneInString(words)
	last, _ := utf8.DecodeLastRuneInString(words)
	for from := 0; from < len(text); {
		at := strings.Index(text[from:], words)
		if at < 0 {
			return false
		}
		start, end := from+at, from+at+len(words)
		before, _ := utf8.DecodeLastRuneInString(text[:start])
		after, _ := utf8.DecodeRuneInString(text[end:])
		startsClear := !wordRune(first) || !wordRune(before)
		endsClear := !wordRune(last) || !wordRune(after)
		if startsClear && endsClear {
			return true
		}
		_, size := utf8.DecodeRuneInString(text[start:])
		from = start + size
	}
	return false
}

func wordRune(char rune) bool {
	return char == '_' || unicode.IsLetter(char) || unicode.IsDigit(char)
}
