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

// moderateEach changes the rank of each nick in a list separated by spaces. A
// nick that is refused does not keep the others from their turn, and the answer
// names everyone who may not have got the change.
func (b *Bouncer) moderateEach(ctx context.Context, network domain.NetworkID, channel string, action moderation.Action) (Moderated, error) {
	session, done, err := b.speaker(network)
	if err != nil {
		return Moderated{}, err
	}
	defer done()
	nicks := strings.Fields(action.Nick)
	if !slices.Contains([]moderation.Kind{moderation.Op, moderation.Deop, moderation.Voice, moderation.Devoice}, action.Kind) || len(nicks) < 2 {
		return b.moderateOn(ctx, session, network, channel, action)
	}
	all := Moderated{Confirmed: true}
	refused := false
	var told []string
	for _, nick := range nicks {
		action.Nick = nick
		one, err := b.moderateOn(ctx, session, network, channel, action)
		if err != nil && !errors.Is(err, moderation.ErrRefused) {
			return Moderated{}, err
		}
		if err != nil {
			refused = true
			one.Note = moderation.Sentence(err)
		}
		all.Confirmed = all.Confirmed && one.Confirmed
		if one.Note != "" && !slices.Contains(told, one.Note) {
			told = append(told, one.Note)
		}
	}
	all.Note = strings.Join(told, " ")
	if refused {
		return Moderated{}, fmt.Errorf("%w: %s", moderation.ErrRefused, all.Note)
	}
	return all, nil
}

func (b *Bouncer) moderate(ctx context.Context, network domain.NetworkID, channel string, action moderation.Action) (Moderated, error) {
	session, done, err := b.speaker(network)
	if err != nil {
		return Moderated{}, err
	}
	defer done()
	return b.moderateOn(ctx, session, network, channel, action)
}

func (b *Bouncer) moderateOn(ctx context.Context, session *ircconn.Session, network domain.NetworkID, channel string, action moderation.Action) (Moderated, error) {
	err := b.offline(session.Moderate(ctx, channel, action))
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
