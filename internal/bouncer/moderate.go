package bouncer

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/ircconn"
	"github.com/s0up4200/blabbrr/internal/moderation"
)

type Moderated struct {
	Confirmed bool   `json:"confirmed"`
	Note      string `json:"note,omitempty"`
}

type Powers struct {
	May       []moderation.Kind          `json:"may"`
	ByAccount map[moderation.Kind]string `json:"byAccount,omitempty"`
}

type ChannelSettings struct {
	Settings moderation.Settings `json:"settings"`
	May      []moderation.Kind   `json:"may"`
}

func (b *Bouncer) ChannelSettings(ctx context.Context, buffer domain.BufferID) (ChannelSettings, error) {
	loaded, err := b.reader.BufferMeta(ctx, buffer)
	if err != nil {
		return ChannelSettings{}, err
	}
	if loaded.Kind != domain.BufferChannel {
		return ChannelSettings{}, fmt.Errorf("%w: only a channel has settings", ErrInvalid)
	}
	session, err := b.sessionOf(loaded.Network)
	if err != nil {
		return ChannelSettings{}, err
	}
	settings, err := session.Settings(ctx, loaded.Name)
	if err = b.offline(err); err != nil {
		return ChannelSettings{}, err
	}
	powers, err := b.Powers(ctx, buffer)
	if err != nil {
		return ChannelSettings{}, err
	}
	return ChannelSettings{Settings: settings, May: powers.May}, nil
}

func (b *Bouncer) Moderate(ctx context.Context, buffer domain.BufferID, action moderation.Action) (Moderated, error) {
	loaded, err := b.reader.BufferMeta(ctx, buffer)
	if err != nil {
		return Moderated{}, err
	}
	if loaded.Kind != domain.BufferChannel {
		return Moderated{}, fmt.Errorf("%w: kicks, bans and modes work in a channel", ErrInvalid)
	}
	return b.moderate(ctx, loaded.Network, loaded.Name, action)
}

func (b *Bouncer) Powers(ctx context.Context, buffer domain.BufferID) (Powers, error) {
	loaded, err := b.reader.BufferMeta(ctx, buffer)
	if err != nil {
		return Powers{}, err
	}
	none := Powers{May: []moderation.Kind{}}
	session, err := b.sessionOf(loaded.Network)
	if err != nil || loaded.Kind != domain.BufferChannel {
		return none, nil
	}
	may := session.Powers(loaded.Name)
	if may == nil {
		return none, nil
	}
	return Powers{May: may, ByAccount: session.AccountMasks()}, nil
}

func (b *Bouncer) moderate(ctx context.Context, network domain.NetworkID, channel string, action moderation.Action) (Moderated, error) {
	session, err := b.sessionOf(network)
	if err != nil {
		return Moderated{}, err
	}
	if action.Kind == moderation.Topic && strings.TrimSpace(action.Text) != "" {
		switch seen, err := session.TopicSealed(channel); {
		case errors.Is(err, ircconn.ErrTopicUnknown):
			return Moderated{}, fmt.Errorf("%w: blabbrr has not read the topic of %s yet and cannot tell whether a new one has to be encrypted. Try again in a moment, or encrypt it with /topic+", ErrRefused, channel)
		case err != nil:
			return Moderated{}, b.offline(err)
		case seen.Sealed, action.Sealed != nil && *action.Sealed && seen.Key != (domain.CipherKey{}):
			return b.sealTopic(ctx, network, channel, action.Text, &seen)
		case action.Sealed == nil && seen.Known:
			return Moderated{}, fmt.Errorf("%w: this version of the app cannot say whether a topic edited in the channel settings has to stay encrypted, and %s has a Blowfish key. Update the app, or set the topic with /topic", ErrRefused, channel)
		default:
			return b.enact(ctx, session, network, channel, action, &seen)
		}
	}
	return b.enact(ctx, session, network, channel, action, nil)
}

func (b *Bouncer) enact(ctx context.Context, session *ircconn.Session, network domain.NetworkID, channel string, action moderation.Action, seen *ircconn.TopicState) (Moderated, error) {
	moderate := func() error { return session.Moderate(ctx, channel, action) }
	if seen != nil {
		moderate = func() error { return session.ModerateAfter(ctx, channel, action, *seen) }
	}
	err := b.offline(moderate())
	if errors.Is(err, moderation.ErrNoAnswer) {
		return Moderated{Note: moderation.Sentence(err)}, nil
	}
	if err != nil {
		return Moderated{}, err
	}
	if action.Kind == moderation.Key {
		if err := b.rememberKey(ctx, network, channel, moderation.KeyAfter(action)); err != nil {
			return Moderated{Confirmed: true, Note: "The key is set, but blabbrr could not save it, so it may not get back in after a restart."}, nil
		}
	}
	return Moderated{Confirmed: true}, nil
}

func (b *Bouncer) rememberKey(ctx context.Context, network domain.NetworkID, channel, key string) error {
	_, err := perform(ctx, b, func(ctx context.Context) (struct{}, error) {
		running, err := b.running(network)
		if err != nil {
			return struct{}{}, err
		}
		config := b.configOf(running)
		at := slices.IndexFunc(config.Channels, sameChannel(channel))
		if at < 0 {
			return struct{}{}, nil
		}
		name := config.Channels[at].Name
		field := domain.ChannelKeyField(name)
		if config.Secrets.Readable(field) && config.Secrets.ChannelKeys[name] == key {
			return struct{}{}, nil
		}
		config.Secrets.Replace(field, key)
		return struct{}{}, b.save(ctx, running, config)
	})
	return err
}
