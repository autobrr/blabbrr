package bouncer

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/mentions"
)

const (
	previewScan   = 2000
	previewShown  = 5
	previewBefore = 40
	previewAfter  = 90
	ellipsis      = "…"
	knownRanks    = "~&!@%+"
)

type MentionPreview struct {
	Scanned int
	Count   int
	Hits    []MentionHit
}

type MentionHit struct {
	Message domain.Message
	Before  string
	Match   string
	After   string
}

func (b *Bouncer) MentionWords(ctx context.Context) ([]string, error) {
	if err := b.settled(ctx); err != nil {
		return nil, err
	}
	return b.mentionRule().Words(), nil
}

func (b *Bouncer) SetMentionWords(ctx context.Context, words []string) ([]string, error) {
	rule, err := mentions.NewRule(words)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	return perform(ctx, b, func(runCtx context.Context) ([]string, error) {
		if err := b.store.SaveMentionWords(runCtx, rule.Words()); err != nil {
			return nil, err
		}
		b.rule.Store(&rule)
		return rule.Words(), nil
	})
}

func (b *Bouncer) ExcludeMentions(ctx context.Context, buffer domain.BufferID, excluded bool) (domain.Buffer, error) {
	return perform(ctx, b, func(ctx context.Context) (domain.Buffer, error) {
		room, changed, err := b.store.ExcludeMentions(ctx, buffer, excluded)
		if err != nil {
			return domain.Buffer{}, err
		}
		if room.Kind == domain.BufferChannel {
			return domain.Buffer{}, fmt.Errorf("%w: only private chats and network notices can be left out of Mentions", ErrInvalid)
		}
		if changed {
			return b.publishRoom(ctx, room), nil
		}
		rooms := []domain.Buffer{room}
		b.place(ctx, rooms)
		return rooms[0], nil
	})
}

func (b *Bouncer) PreviewMentions(ctx context.Context, words []string) (MentionPreview, error) {
	rule, err := mentions.NewRule(words)
	if err != nil {
		return MentionPreview{}, fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	recent, err := b.reader.Unflagged(ctx, previewScan)
	if err != nil {
		return MentionPreview{}, err
	}
	preview := MentionPreview{Scanned: len(recent), Hits: []MentionHit{}}
	for _, message := range recent {
		match, found := rule.Find(message.Text, "")
		if !found {
			continue
		}
		label, err := b.rankLabel(ctx, message)
		if err != nil {
			return MentionPreview{}, err
		}
		if label > 0 {
			if match, found = rule.Find(message.Text[label:], ""); !found {
				continue
			}
			match.Start += label
			match.End += label
		}
		preview.Count++
		if len(preview.Hits) < previewShown {
			preview.Hits = append(preview.Hits, MentionHit{
				Message: message,
				Before:  lastRunes(message.Text[:match.Start], previewBefore),
				Match:   message.Text[match.Start:match.End],
				After:   firstRunes(message.Text[match.End:], previewAfter),
			})
		}
	}
	return preview, nil
}

func (b *Bouncer) rankLabel(ctx context.Context, message domain.Message) (int, error) {
	target, channel := rankTarget(message.Text, knownRanks)
	if target == "" {
		return 0, nil
	}
	buffer, err := b.reader.BufferMeta(ctx, message.Buffer)
	if err != nil {
		return 0, err
	}
	if domain.Fold(channel) != domain.Fold(buffer.Name) {
		return 0, nil
	}
	return len(target) + len(": "), nil
}

func rankTarget(text, ranks string) (target, channel string) {
	target, _, labelled := strings.Cut(text, ": ")
	at := strings.IndexByte(target, '#')
	if !labelled || at < 1 || strings.Trim(target[:at], ranks) != "" {
		return "", ""
	}
	return target, target[at:]
}

func (b *Bouncer) loadMentionWords(ctx context.Context) error {
	words, err := b.store.MentionWords(ctx)
	if err != nil {
		return err
	}
	rule, err := mentions.NewRule(words)
	if err != nil {
		b.log.Warn().Err(err).Msg("the saved mention words do not make a rule, so only your nick pings you")
		rule = mentions.Rule{}
	}
	b.rule.Store(&rule)
	return nil
}

func (b *Bouncer) mentionRule() mentions.Rule {
	if rule := b.rule.Load(); rule != nil {
		return *rule
	}
	return mentions.Rule{}
}

func (b *Bouncer) pings(text, nick string) bool {
	_, found := b.mentionRule().Find(text, nick)
	return found
}

func lastRunes(text string, limit int) string {
	if utf8.RuneCountInString(text) <= limit {
		return text
	}
	cut := len(text)
	for range limit {
		_, size := utf8.DecodeLastRuneInString(text[:cut])
		cut -= size
	}
	return ellipsis + text[cut:]
}

func firstRunes(text string, limit int) string {
	if utf8.RuneCountInString(text) <= limit {
		return text
	}
	cut := 0
	for range limit {
		_, size := utf8.DecodeRuneInString(text[cut:])
		cut += size
	}
	return text[:cut] + ellipsis
}
