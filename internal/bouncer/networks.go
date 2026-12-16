package bouncer

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/ircconn"
	"github.com/s0up4200/blabbrr/internal/publicweb"
)

func reachedDifferently(before, after domain.NetworkConfig) bool {
	return before.Address != after.Address || before.TLS != after.TLS || before.Nick != after.Nick || before.Account != after.Account ||
		before.Username != after.Username || before.Realname != after.Realname ||
		before.Secrets.AccountPassword != after.Secrets.AccountPassword || before.Secrets.ServerPassword != after.Secrets.ServerPassword ||
		!slices.Equal(before.Secrets.InviteCommands, after.Secrets.InviteCommands)
}

type NetworkSettings struct {
	ID                 domain.NetworkID `json:"id"`
	Name               string           `json:"name"`
	Address            string           `json:"address"`
	TLS                bool             `json:"tls"`
	Nick               string           `json:"nick"`
	Account            string           `json:"account"`
	HasAccountPassword bool             `json:"hasAccountPassword"`
	HasServerPassword  bool             `json:"hasServerPassword"`
	InviteCommands     []string         `json:"inviteCommands"`
	Connected          bool             `json:"connected"`
	Website            string           `json:"website"`
	GuessedWebsite     string           `json:"guessedWebsite"`
}

type NetworkEdit struct {
	Address         string
	TLS             bool
	Nick            string
	Account         string
	AccountPassword *string
	ServerPassword  *string
	InviteCommands  []string
	Website         string
}

func (b *Bouncer) NetworkSettings(ctx context.Context, id domain.NetworkID) (NetworkSettings, error) {
	return perform(ctx, b, func(context.Context) (NetworkSettings, error) {
		running, err := b.running(id)
		if err != nil {
			return NetworkSettings{}, err
		}
		config := b.configOf(running)
		return NetworkSettings{
			ID:                 id,
			Name:               config.Name,
			Address:            config.Address,
			TLS:                config.TLS,
			Nick:               config.Nick,
			Account:            config.Account,
			HasAccountPassword: config.Secrets.AccountPassword != "",
			HasServerPassword:  config.Secrets.ServerPassword != "",
			InviteCommands:     append([]string{}, config.Secrets.InviteCommands...),
			Connected:          !config.Disabled,
			Website:            config.Website,
			GuessedWebsite:     b.guessSite(config),
		}, nil
	})
}

func (b *Bouncer) EditNetwork(ctx context.Context, id domain.NetworkID, edit NetworkEdit) (domain.NetworkStatus, error) {
	edit.Address, edit.Nick, edit.Account = strings.TrimSpace(edit.Address), strings.TrimSpace(edit.Nick), strings.TrimSpace(edit.Account)
	if edit.Address == "" || edit.Nick == "" || strings.ContainsAny(edit.Nick, " ,*?!@") {
		return domain.NetworkStatus{}, fmt.Errorf("%w: a network needs a server and a nick without spaces", ErrInvalid)
	}
	if edit.Website = strings.TrimSpace(edit.Website); edit.Website != "" {
		site, ok := publicweb.Site(edit.Website)
		if !ok {
			return domain.NetworkStatus{}, fmt.Errorf("%w: the website needs a public address, such as hdbits.org", ErrInvalid)
		}
		edit.Website = site
	}
	invites := make([]string, 0, len(edit.InviteCommands))
	for _, command := range edit.InviteCommands {
		if command = strings.TrimSpace(command); command != "" {
			if strings.ContainsAny(command, "\r\n") || !strings.Contains(command, " ") {
				return domain.NetworkStatus{}, fmt.Errorf("%w: an invite command is the bot's nick, a space and the message", ErrInvalid)
			}
			invites = append(invites, command)
		}
	}
	return perform(ctx, b, func(ctx context.Context) (domain.NetworkStatus, error) {
		running, err := b.running(id)
		if err != nil {
			return domain.NetworkStatus{}, err
		}
		config := b.configOf(running)
		before := config
		config.Address, config.TLS, config.Nick, config.Account, config.Website = edit.Address, edit.TLS, edit.Nick, edit.Account, edit.Website
		if before.Address != config.Address || before.Account != config.Account {
			config.Upstream = ""
		}
		if edit.AccountPassword != nil {
			config.Secrets.AccountPassword = *edit.AccountPassword
		}
		if edit.ServerPassword != nil {
			config.Secrets.ServerPassword = *edit.ServerPassword
		}
		config.Secrets.InviteCommands = invites
		if err := b.save(ctx, running, config); err != nil {
			return domain.NetworkStatus{}, err
		}
		if !config.Disabled && reachedDifferently(before, config) {
			b.disconnect(running)
			b.connect(ctx, running, channelsOf(config))
		}
		return b.statusOf(running), nil
	})
}

func (b *Bouncer) SetConnected(ctx context.Context, id domain.NetworkID, connected bool) (domain.NetworkStatus, error) {
	return perform(ctx, b, func(ctx context.Context) (domain.NetworkStatus, error) {
		running, err := b.running(id)
		if err != nil {
			return domain.NetworkStatus{}, err
		}
		config := b.configOf(running)
		if config.Disabled == !connected {
			return b.statusOf(running), nil
		}
		config.Disabled = !connected
		if err := b.save(ctx, running, config); err != nil {
			return domain.NetworkStatus{}, err
		}
		if connected {
			b.connect(ctx, running, channelsOf(config))
		} else {
			b.disconnect(running)
			b.settle(running, domain.PhaseStopped, disconnectedDetail)
		}
		return b.statusOf(running), nil
	})
}

func (b *Bouncer) RemoveNetwork(ctx context.Context, id domain.NetworkID) error {
	_, err := perform(ctx, b, func(ctx context.Context) (struct{}, error) {
		running, err := b.running(id)
		if err != nil {
			return struct{}{}, err
		}
		if err := b.store.DeleteNetwork(ctx, id); err != nil {
			return struct{}{}, err
		}
		b.disconnect(running)
		b.mu.Lock()
		delete(b.networks, id)
		b.mu.Unlock()
		b.hub.Publish(domain.NetworkRemoved{ID: id})
		return struct{}{}, nil
	})
	return err
}

func (b *Bouncer) joinChannel(ctx context.Context, id domain.NetworkID, name, key string, follow bool) (domain.BufferID, error) {
	var confirmed *ircconn.Session
	var generation uint64
	if follow {
		if key != "" || len(name) < 2 || !strings.HasPrefix(name, "#") || strings.ContainsAny(name, ",:") {
			return 0, fmt.Errorf("%w: choose one channel", ErrInvalid)
		}
		session, err := b.sessionOf(id)
		if err != nil {
			return 0, err
		}
		target := session.FoldChannel(name)
		joined, err, _ := b.follows.Do(fmt.Sprintf("%p/%s", session, target), func() (any, error) {
			if strings.ContainsAny(name, `[]{}\|^~`) {
				stored, err := b.reader.BufferName(ctx, id, name)
				if err != nil {
					return nil, err
				}
				if stored != "" && session.FoldChannel(stored) != target {
					return nil, ircconn.ErrChannelConflict
				}
			}
			return session.Follow(ctx, name)
		})
		if err != nil {
			if errors.Is(err, ircconn.ErrChannelConflict) {
				return 0, fmt.Errorf("%w: %w", ErrRefused, err)
			}
			if errors.Is(err, ircconn.ErrUnanswered) {
				return 0, fmt.Errorf("%w: %s", ErrRefused, unanswered)
			}
			return 0, b.offline(err)
		}
		confirmed = session
		generation = joined.(uint64)
	}

	return perform(ctx, b, func(ctx context.Context) (domain.BufferID, error) {
		running, err := b.running(id)
		if err != nil {
			return 0, err
		}
		if confirmed != nil && (running.session != confirmed || confirmed.Generation() != generation) {
			return 0, ErrOffline
		}
		config := b.configOf(running)
		index := slices.IndexFunc(config.Channels, sameChannel(name))
		if confirmed != nil && index >= 0 {
			stored := config.Channels[index].Name
			if confirmed.FoldChannel(stored) != confirmed.FoldChannel(name) {
				return 0, fmt.Errorf("%w: %w", ErrRefused, ircconn.ErrChannelConflict)
			}
			name = stored
			if room, ok := running.buffers[domain.Fold(name)]; ok {
				return room, nil
			}
		}
		if index < 0 {
			config.Channels = append(slices.Clone(config.Channels), domain.ChannelConfig{Name: name})
		}
		config.Secrets.ChannelKeys = maps.Clone(config.Secrets.ChannelKeys)
		if config.Secrets.ChannelKeys == nil {
			config.Secrets.ChannelKeys = map[string]string{}
		}
		if key != "" {
			config.Secrets.ChannelKeys[name] = key
		}
		if err := b.save(ctx, running, config); err != nil {
			return 0, err
		}
		buffer, _, err := b.store.EnsureBuffer(ctx, id, name, domain.BufferChannel, false)
		if err != nil {
			return 0, err
		}
		running.buffers[domain.Fold(name)] = buffer.ID
		if buffer.Closed {
			if buffer, err = b.store.SetBufferClosed(ctx, buffer.ID, false); err != nil {
				return 0, err
			}
		}
		b.hub.Publish(domain.BufferChanged{Buffer: buffer})
		channel := ircconn.Channel{Name: name, Key: config.Secrets.ChannelKeys[name]}
		if confirmed != nil {
			if !confirmed.Remember(channel, generation) {
				return 0, ErrOffline
			}
		} else if session, err := b.sessionOf(id); err == nil {
			session.Join(channel)
		}
		return buffer.ID, nil
	})
}

func (b *Bouncer) partChannel(ctx context.Context, id domain.NetworkID, name, reason string) error {
	_, err := perform(ctx, b, func(ctx context.Context) (struct{}, error) {
		running, err := b.running(id)
		if err != nil {
			return struct{}{}, err
		}
		config := b.configOf(running)
		config.Channels = slices.DeleteFunc(slices.Clone(config.Channels), sameChannel(name))
		config.Secrets.ChannelKeys = maps.Clone(config.Secrets.ChannelKeys)
		delete(config.Secrets.ChannelKeys, name)
		if err := b.save(ctx, running, config); err != nil {
			return struct{}{}, err
		}
		running.live.leave(name)
		if session, err := b.sessionOf(id); err == nil {
			session.Part(name, reason)
		}
		bufferID, known := running.buffers[domain.Fold(name)]
		if !known {
			return struct{}{}, nil
		}
		buffer, err := b.store.SetBufferClosed(ctx, bufferID, true)
		if err != nil {
			return struct{}{}, err
		}
		b.hub.Publish(domain.BufferChanged{Buffer: buffer})
		return struct{}{}, nil
	})
	return err
}

func (b *Bouncer) running(id domain.NetworkID) (*network, error) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	running, known := b.networks[id]
	if !known {
		return nil, fmt.Errorf("%w: no network %d", ErrInvalid, id)
	}
	return running, nil
}

func (b *Bouncer) configOf(running *network) domain.NetworkConfig {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return running.config
}

func (b *Bouncer) statusOf(running *network) domain.NetworkStatus {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return running.status
}

func (b *Bouncer) save(ctx context.Context, running *network, config domain.NetworkConfig) error {
	if err := b.store.UpdateNetwork(ctx, domain.Network{ID: running.id, Config: config}); err != nil {
		return err
	}
	b.mu.Lock()
	running.edit++
	running.config = config
	moved := b.dressLocked(running)
	if moved {
		running.status.Revision++
	}
	status := running.status
	b.mu.Unlock()
	if moved {
		b.hub.Publish(domain.NetworkChanged{Status: status})
		b.wakeIcons()
	}
	return nil
}

func sameChannel(name string) func(domain.ChannelConfig) bool {
	folded := domain.Fold(name)
	return func(channel domain.ChannelConfig) bool { return domain.Fold(channel.Name) == folded }
}
