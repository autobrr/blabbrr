package replies

import (
	"strings"
	"time"
	"unicode/utf8"
)

const (
	quoteRunes       = 48
	FarMessages      = 6
	farAge           = 10 * time.Minute
	maxNickBytes     = 32
	quoteOpen        = `re "`
	quoteClose       = `" - `
	quoteEllipsis    = "..."
	nickPunctuation  = "-_[]{}\\|^`"
	addressSeparator = ":,"
)

type Reference struct {
	Nick        string
	QuotePrefix string
}

type Target struct {
	Nick string
	Text string
}

type Distance struct {
	Messages int
	Age      time.Duration
}

func (d Distance) Far() bool {
	return d.Messages >= FarMessages || d.Age >= farAge
}

func Detect(text string) (Reference, bool) {
	nick, rest, ok := addressee(text)
	if !ok {
		return Reference{}, false
	}
	reference := Reference{Nick: nick}
	quoted, found := strings.CutPrefix(rest, quoteOpen)
	if !found {
		return reference, true
	}
	quote, _, closed := strings.Cut(quoted, quoteClose)
	if !closed {
		return reference, true
	}
	reference.QuotePrefix = strings.TrimSuffix(quote, quoteEllipsis)
	return reference, true
}

func Body(text string) string {
	_, rest, ok := addressee(text)
	if !ok {
		return text
	}
	quoted, found := strings.CutPrefix(rest, quoteOpen)
	if !found {
		return text
	}
	_, body, closed := strings.Cut(quoted, quoteClose)
	if !closed {
		return text
	}
	return body
}

func Prefix(target Target, quote bool) string {
	if !validNick(target.Nick) {
		return ""
	}
	snippet := ""
	if quote {
		snippet = quoteSnippet(target.Text)
	}
	if snippet == "" {
		return target.Nick + ": "
	}
	ellipsis := ""
	if len(snippet) < len(target.Text) {
		ellipsis = quoteEllipsis
	}
	return target.Nick + ": " + quoteOpen + snippet + ellipsis + quoteClose
}

func Compose(target Target, quote bool, text string) string {
	if reference, ok := Detect(text); ok && strings.EqualFold(reference.Nick, target.Nick) {
		return text
	}
	return Prefix(target, quote) + text
}

func addressee(text string) (nick, rest string, ok bool) {
	candidate := strings.TrimPrefix(text, "@")
	mentioned := len(candidate) != len(text)
	end := 0
	for end < len(candidate) && end <= maxNickBytes && nickByte(candidate[end]) {
		end++
	}
	if end == 0 || end > maxNickBytes || end == len(candidate) {
		return "", "", false
	}
	nick, rest = candidate[:end], candidate[end:]
	if strings.ContainsRune(addressSeparator, rune(rest[0])) {
		rest = rest[1:]
	} else if !mentioned {
		return "", "", false
	}
	trimmed := strings.TrimLeft(rest, " ")
	if len(trimmed) == len(rest) || trimmed == "" {
		return "", "", false
	}
	return nick, trimmed, true
}

func quoteSnippet(text string) string {
	snippet, _, _ := strings.Cut(text, `"`)
	if utf8.RuneCountInString(snippet) > quoteRunes {
		cut := 0
		count := 0
		for index := range snippet {
			if count == quoteRunes {
				cut = index
				break
			}
			count++
		}
		snippet = snippet[:cut]
		if space := strings.LastIndexByte(snippet, ' '); space > len(snippet)/2 {
			snippet = snippet[:space]
		}
	}
	return strings.TrimRight(snippet, " ")
}

func validNick(nick string) bool {
	if nick == "" || len(nick) > maxNickBytes {
		return false
	}
	for index := range len(nick) {
		if !nickByte(nick[index]) {
			return false
		}
	}
	return true
}

func nickByte(char byte) bool {
	switch {
	case char >= 'a' && char <= 'z', char >= 'A' && char <= 'Z', char >= '0' && char <= '9':
		return true
	default:
		return strings.IndexByte(nickPunctuation, char) >= 0
	}
}
