package bouncer

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/fish"
	"github.com/s0up4200/blabbrr/internal/ircconn"
	"github.com/s0up4200/blabbrr/internal/moderation"
)

func (b *Bouncer) keyOf(id domain.NetworkID, target string) *domain.CipherKey {
	b.mu.RLock()
	defer b.mu.RUnlock()
	running, known := b.networks[id]
	if !known {
		return nil
	}
	key, keyed := running.keys[domain.Fold(target)]
	if !keyed {
		return nil
	}
	return &key
}

func (b *Bouncer) applyKey(ctx context.Context, running *network, target string, key *domain.CipherKey) (waiting bool) {
	folded := domain.Fold(target)
	b.mu.Lock()
	if key == nil {
		delete(running.keys, folded)
	} else {
		running.keys[folded] = *key
	}
	session := running.session
	b.mu.Unlock()
	switch {
	case session == nil:
	case key == nil:
		return session.ClearKey(target)
	case session.SetKey(target, *key) == nil:
		if topic, reread := session.OpenTopic(target); reread {
			if err := b.setTopic(ctx, running, target, topic); err != nil {
				b.log.Error().Err(err).Str("target", target).Msg("could not keep a topic read with a new Blowfish key")
			}
		}
	}
	return false
}

func (b *Bouncer) openRoom(ctx context.Context, running *network, target string) (domain.BufferID, bool) {
	if id, open := running.buffers[domain.Fold(target)]; open {
		return id, true
	}
	id, open, err := b.reader.OpenBuffer(ctx, running.id, target)
	if err != nil {
		b.log.Error().Err(err).Str("target", target).Msg("could not look up a conversation for its Blowfish key")
	}
	return id, open
}

func (b *Bouncer) showKey(ctx context.Context, running *network, target string) {
	id, open := b.openRoom(ctx, running, target)
	if !open {
		return
	}
	if buffer, err := b.reader.Buffer(ctx, id); err == nil {
		b.hub.Publish(domain.BufferChanged{Buffer: buffer})
	}
}

func (b *Bouncer) keyChanged(ctx context.Context, running *network, from domain.Buffer, target, here, elsewhere string) (string, error) {
	if _, open := b.openRoom(ctx, running, target); !open {
		return elsewhere, nil
	}
	line := ircconn.Line{Target: target, Kind: domain.KindError, Text: here, Time: time.Now()}
	_, err := b.ingest(ctx, running.id, line, "", 0)
	b.showKey(ctx, running, target)
	if err != nil {
		b.log.Error().Err(err).Str("target", target).Msg("could not store the line about a changed Blowfish key")
		return elsewhere, nil
	}
	if from.Kind != domain.BufferServer && domain.Fold(from.Name) == domain.Fold(target) {
		return "", nil
	}
	return elsewhere, nil
}

func (b *Bouncer) setKey(ctx context.Context, from domain.Buffer, target string, key domain.CipherKey) (string, error) {
	if strings.Contains(target, ",") {
		return "", fmt.Errorf("%w: a Blowfish key is for one channel or nickname, and %s names several. Write /setkey and one of them", ErrInvalid, target)
	}
	if _, err := fish.New(key.Secret, key.Mode == domain.CipherCBC); err != nil {
		return "", fmt.Errorf("%w: a Blowfish key in ECB mode is at most %d bytes long", ErrInvalid, fish.MaxKey)
	}
	return perform(ctx, b, func(ctx context.Context) (string, error) {
		running, err := b.running(from.Network)
		if err != nil {
			return "", err
		}
		if _, open := b.openRoom(ctx, running, target); !open && !domain.IsChannelName(target) && strings.Contains(key.Secret, " ") {
			return "", fmt.Errorf("%w: no private chat with %s is open. Put the channel or nickname before a key that has spaces", ErrInvalid, target)
		}
		if err := b.store.SaveCipherKey(ctx, running.id, target, key); err != nil {
			return "", err
		}
		b.applyKey(ctx, running, target, &key)
		mode, cut := strings.ToUpper(string(key.Mode)), ""
		if len(key.Secret) > fish.MaxKey {
			cut = fmt.Sprintf(" Only the first %d bytes of the key are used.", fish.MaxKey)
		}
		return b.keyChanged(ctx, running, from, target,
			"Blowfish key saved ("+mode+"). What you send here is encrypted now."+cut,
			"Blowfish key saved for "+target+" ("+mode+")."+cut)
	})
}

func (b *Bouncer) dropKey(ctx context.Context, from domain.Buffer, target string) (string, error) {
	return perform(ctx, b, func(ctx context.Context) (string, error) {
		running, err := b.running(from.Network)
		if err != nil {
			return "", err
		}
		if b.keyOf(running.id, target) == nil {
			waiting := b.applyKey(ctx, running, target, nil)
			b.showKey(ctx, running, target)
			if waiting {
				return "Gave up the key exchange with " + target + ". No Blowfish key is saved.", nil
			}
			return "No Blowfish key is saved for " + target + ".", nil
		}
		if err := b.store.DropCipherKey(ctx, running.id, target); err != nil {
			return "", err
		}
		b.applyKey(ctx, running, target, nil)
		return b.keyChanged(ctx, running, from, target,
			"Blowfish key removed. What you send here is no longer encrypted.",
			"Blowfish key removed for "+target+".")
	})
}

func (b *Bouncer) keepKey(ctx context.Context, running *network, line *ircconn.Line) bool {
	b.mu.RLock()
	session := running.session
	b.mu.RUnlock()
	if session == nil || !session.Holds(line.Target, *line.Key) {
		return false
	}
	if err := b.store.SaveCipherKey(ctx, running.id, line.Target, *line.Key); err != nil {
		b.log.Error().Err(err).Int64("network", int64(running.id)).Msg("could not save an exchanged Blowfish key; it is gone after the next restart")
		line.Text += " blabbrr could not save this key, so the next restart loses it."
	}
	b.mu.Lock()
	running.keys[domain.Fold(line.Target)] = *line.Key
	b.mu.Unlock()
	b.showKey(ctx, running, line.Target)
	return true
}

func (b *Bouncer) exchangeKey(ctx context.Context, from domain.Buffer, nick string) (string, error) {
	session, err := b.sessionOf(from.Network)
	if err != nil {
		return "", err
	}
	err = session.ExchangeKey(ctx, nick)
	if errors.Is(err, ircconn.ErrNoExchange) {
		return "", fmt.Errorf("%w: write /keyx and the nickname of someone else", ErrInvalid)
	}
	if err = b.offline(err); err != nil || from.Kind == domain.BufferQuery && domain.Fold(from.Name) == domain.Fold(nick) {
		return "", err
	}
	return "Asked " + nick + " for a Blowfish key exchange. The answer shows in the private chat.", nil
}

func (b *Bouncer) sealTopic(ctx context.Context, id domain.NetworkID, channel, text string, decided *ircconn.TopicState) (Moderated, error) {
	text = strings.TrimSpace(text)
	if b.keyOf(id, channel) == nil {
		return Moderated{}, fmt.Errorf("%w: save a Blowfish key for %s first", ErrInvalid, channel)
	}
	session, err := b.sessionOf(id)
	if err != nil {
		return Moderated{}, err
	}
	seen, err := session.TopicSealed(channel)
	if err != nil && !errors.Is(err, ircconn.ErrTopicUnknown) {
		return Moderated{}, b.offline(err)
	}
	if decided != nil {
		seen = *decided
	}
	seen.Encrypts = true
	key := seen.Key
	switch {
	case key.Unreadable:
		return Moderated{}, fmt.Errorf("%w: blabbrr cannot read the Blowfish key saved for %s with the current encryption key. Save the key again, or remove it with /delkey %s", ErrRefused, channel, channel)
	case key.Secret == "":
		return Moderated{}, b.offline(ircconn.ErrTopicChanged)
	case !fish.Sealable(text):
		return Moderated{}, fmt.Errorf("%w: an encrypted topic is one line without control characters", ErrInvalid)
	}
	cipher, err := fish.New(key.Secret, key.Mode == domain.CipherCBC)
	if err != nil {
		return Moderated{}, err
	}
	if limit := session.TopicLen(); limit > 0 && len(text) > cipher.Fits(limit) {
		return Moderated{}, fmt.Errorf("%w: an encrypted topic can be at most %d bytes long here", ErrInvalid, cipher.Fits(limit))
	}
	sealed, err := cipher.Seal(text)
	if err != nil {
		return Moderated{}, err
	}
	return b.enact(ctx, session, id, channel, moderation.Action{Kind: moderation.Topic, Text: sealed}, &seen)
}
