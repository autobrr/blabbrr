package roster

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/s0up4200/blabbrr/internal/domain"
)

func (r *Roster) InlineNicks(channel string, messages []domain.Message) []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	found := r.channels[domain.Fold(channel)]
	if found == nil {
		return nil
	}
	seen := make(map[string]bool)
	var nicks []string
	for _, message := range messages {
		if !message.Kind.Conversational() {
			continue
		}
		for word := range strings.FieldsFuncSeq(message.Text, nickBoundary) {
			if len(word) < 2 {
				continue
			}
			match := found.members[domain.Fold(word)]
			if match == nil {
				inner := strings.TrimRight(strings.TrimLeft(word, "[{`"), "]}`")
				if inner == word || len(inner) < 2 {
					continue
				}
				match = found.members[domain.Fold(inner)]
			}
			if match == nil || seen[match.nick] {
				continue
			}
			first, size := utf8.DecodeRuneInString(match.nick)
			if size == len(match.nick) && utf16.RuneLen(first) < 2 {
				continue
			}
			nicks = append(nicks, match.nick)
			seen[match.nick] = true
		}
	}
	slices.Sort(nicks)
	return nicks
}

func nickBoundary(ch rune) bool {
	return !unicode.IsLetter(ch) && !unicode.IsNumber(ch) && !strings.ContainsRune("_-[]{}\\|^`", ch)
}
