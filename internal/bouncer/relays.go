package bouncer

import (
	"context"
	"fmt"
	"strings"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/ircconn"
	"github.com/s0up4200/blabbrr/internal/relays"
)

const judgedLines = 30

type relayKey struct {
	buffer domain.BufferID
	nick   string
}

type relayVerdict struct {
	shape  relays.Shape
	chosen bool
}

func (b *Bouncer) loadRelays(ctx context.Context) error {
	saved, err := b.store.Relays(ctx)
	if err != nil {
		return err
	}
	for _, relay := range saved {
		shape, known := relays.Known(relay.Shape)
		if relay.Shape != "" && !known {
			continue
		}
		b.relays[relayKey{buffer: relay.Buffer, nick: relay.Nick}] = relayVerdict{shape: shape, chosen: relay.Chosen}
	}
	return nil
}

func (b *Bouncer) relayed(ctx context.Context, buffer domain.BufferID, name string, line ircconn.Line, flush func()) relays.Line {
	if line.Self || line.Kind != domain.KindMessage || !domain.IsChannelName(name) {
		return relays.Line{}
	}
	key := relayKey{buffer: buffer, nick: domain.Fold(line.Nick)}
	verdict, judged := b.relays[key]
	if !judged {
		verdict = b.judge(ctx, key, name, line, flush)
	}
	read, ok := verdict.shape.Read(line.Text)
	if !ok {
		return relays.Line{}
	}
	return read
}

func (b *Bouncer) judge(ctx context.Context, key relayKey, name string, line ircconn.Line, flush func()) relayVerdict {
	if strings.Contains(domain.Fold(name), "announce") {
		return relayVerdict{}
	}
	if _, plausible := relays.Likeliest([]string{line.Text}); !plausible {
		return relayVerdict{}
	}
	if flush != nil {
		flush()
	}
	recent, err := b.store.Recent(ctx, key.buffer, line.Nick, judgedLines-1)
	if err != nil {
		b.log.Error().Err(err).Str("nick", line.Nick).Msg("could not read the recent lines that tell whether a nick relays others")
		return relayVerdict{}
	}
	shape, ok := relays.Judge(append(recent, line.Text))
	if !ok {
		return relayVerdict{}
	}
	verdict := relayVerdict{shape: shape}
	if err := b.saveRelay(ctx, key, line.Nick, verdict); err != nil {
		b.log.Error().Err(err).Str("nick", line.Nick).Msg("could not remember a relay; its lines show under its own name")
		return relayVerdict{}
	}
	b.log.Info().Str("nick", line.Nick).Str("channel", name).Str("shape", string(shape)).Msg("found a relay; its lines now show under the names it relays")
	return verdict
}

func (b *Bouncer) saveRelay(ctx context.Context, key relayKey, nick string, verdict relayVerdict) error {
	relay := history.Relay{Buffer: key.buffer, Nick: nick, Shape: string(verdict.shape), Chosen: verdict.chosen}
	var unwrap history.Unwrap
	if verdict.shape != relays.None {
		unwrap = func(text string) (string, int, bool) {
			read, ok := verdict.shape.Read(text)
			return read.Speaker, read.Cut, ok
		}
	}
	revised, err := b.store.SaveRelay(ctx, relay, unwrap)
	if err != nil {
		return err
	}
	b.relays[key] = verdict
	if len(revised) > 0 {
		b.hub.Publish(domain.MessagesRevised{Buffer: key.buffer, Messages: revised})
	}
	return nil
}

func (b *Bouncer) SetRelay(ctx context.Context, buffer domain.BufferID, nick string, relay bool) error {
	if strings.TrimSpace(nick) == "" {
		return fmt.Errorf("%w: name the nick that relays", ErrInvalid)
	}
	_, err := perform(ctx, b, func(ctx context.Context) (struct{}, error) {
		loaded, err := b.reader.BufferMeta(ctx, buffer)
		if err != nil {
			return struct{}{}, err
		}
		if loaded.Kind != domain.BufferChannel {
			return struct{}{}, fmt.Errorf("%w: only a channel has relays", ErrInvalid)
		}
		key := relayKey{buffer: buffer, nick: domain.Fold(nick)}
		verdict := relayVerdict{chosen: true}
		if relay {
			verdict.shape = b.relays[key].shape
		}
		if relay && verdict.shape == relays.None {
			recent, err := b.store.Recent(ctx, buffer, nick, judgedLines)
			if err != nil {
				return struct{}{}, err
			}
			shape, ok := relays.Judge(recent)
			if !ok {
				shape, ok = relays.Likeliest(recent)
			}
			if !ok {
				return struct{}{}, fmt.Errorf("%w: the recent lines of %s do not start with a name, so blabbrr cannot tell who speaks", ErrInvalid, nick)
			}
			verdict.shape = shape
		}
		return struct{}{}, b.saveRelay(ctx, key, nick, verdict)
	})
	return err
}
