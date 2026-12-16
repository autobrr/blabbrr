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

func (b *Bouncer) applyKey(ctx context.Context, running *network, target string, key *domain.CipherKey) {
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
		session.ClearKey(target)
	case session.SetKey(target, *key) == nil:
		if topic, reread := session.OpenTopic(target); reread {
			if err := b.setTopic(ctx, running, target, topic); err != nil {
				b.log.Error().Err(err).Str("target", target).Msg("could not keep a topic read with a new Blowfish key")
			}
		}
	}
}

func (b *Bouncer) showKey(ctx context.Context, running *network, target string) {
	id, open := running.buffers[domain.Fold(target)]
	if !open {
		return
	}
	if buffer, err := b.reader.Buffer(ctx, id); err == nil {
		b.hub.Publish(domain.BufferChanged{Buffer: buffer})
	}
}

func (b *Bouncer) keyChanged(ctx context.Context, running *network, from domain.Buffer, target, here, elsewhere string) (string, error) {
	if _, open := running.buffers[domain.Fold(target)]; !open {
		return elsewhere, nil
	}
	line := ircconn.Line{Target: target, Kind: domain.KindError, Text: here, Time: time.Now()}
	if _, err := b.ingest(ctx, running.id, line, "", 0); err != nil {
		return "", err
	}
	b.showKey(ctx, running, target)
	if from.Kind != domain.BufferServer && domain.Fold(from.Name) == domain.Fold(target) {
		return "", nil
	}
	return elsewhere, nil
}

func (b *Bouncer) setKey(ctx context.Context, from domain.Buffer, target string, key domain.CipherKey) (string, error) {
	if _, err := fish.New(key.Secret, key.Mode == domain.CipherCBC); err != nil {
		return "", fmt.Errorf("%w: a Blowfish key in ECB mode is at most %d bytes long", ErrInvalid, fish.MaxKey)
	}
	return perform(ctx, b, func(ctx context.Context) (string, error) {
		running, err := b.running(from.Network)
		if err != nil {
			return "", err
		}
		if _, open := running.buffers[domain.Fold(target)]; !open && !domain.IsChannelName(target) && strings.Contains(key.Secret, " ") {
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

func (b *Bouncer) keepKey(ctx context.Context, running *network, nick string, key domain.CipherKey) {
	if err := b.store.SaveCipherKey(ctx, running.id, nick, key); err != nil {
		b.log.Error().Err(err).Int64("network", int64(running.id)).Msg("could not save an exchanged Blowfish key; it is gone after the next restart")
	}
	b.mu.Lock()
	running.keys[domain.Fold(nick)] = key
	b.mu.Unlock()
	b.showKey(ctx, running, nick)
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

func (b *Bouncer) sealTopic(ctx context.Context, id domain.NetworkID, channel, text string) (Moderated, error) {
	text = strings.TrimSpace(text)
	key := b.keyOf(id, channel)
	if key == nil {
		return Moderated{}, fmt.Errorf("%w: save a Blowfish key for %s first", ErrInvalid, channel)
	}
	if !fish.Sealable(text) {
		return Moderated{}, fmt.Errorf("%w: an encrypted topic is one line without control characters", ErrInvalid)
	}
	cipher, err := fish.New(key.Secret, key.Mode == domain.CipherCBC)
	if err != nil {
		return Moderated{}, err
	}
	session, err := b.sessionOf(id)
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
	return b.enact(ctx, session, id, channel, moderation.Action{Kind: moderation.Topic, Text: sealed})
}
