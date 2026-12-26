package bouncer

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/ircconn"
	"github.com/s0up4200/blabbrr/internal/publicweb"
)

func reachedDifferently(before, after domain.NetworkConfig) bool {
	return ((before.OnConnect.Enabled || after.OnConnect.Enabled) && before.OnConnect.Revision != after.OnConnect.Revision) || !slices.Equal(before.Pins, after.Pins) || before.Address != after.Address || before.TLS != after.TLS || before.Nick != after.Nick || before.Account != after.Account ||
		before.Username != after.Username || before.Realname != after.Realname ||
		before.Secrets.AccountPassword != after.Secrets.AccountPassword || before.Secrets.ServerPassword != after.Secrets.ServerPassword ||
		!slices.Equal(before.Invites, after.Invites) || !maps.Equal(before.Secrets.Commands, after.Secrets.Commands) ||
		!maps.Equal(before.Secrets.InviteSecrets, after.Secrets.InviteSecrets) ||
		before.Secrets.Readable(domain.SecretAccountPassword) != after.Secrets.Readable(domain.SecretAccountPassword) ||
		before.Secrets.Readable(domain.SecretServerPassword) != after.Secrets.Readable(domain.SecretServerPassword)
}

// changesOnlyItsLogin tells whether an edit changes nothing about the connection
// but the password and the trusted certificate, which the way back to soju can need.
func changesOnlyItsLogin(before, after domain.NetworkConfig) bool {
	after.Pins = before.Pins
	before.Secrets.Replace(domain.SecretAccountPassword, "")
	after.Secrets.Replace(domain.SecretAccountPassword, "")
	return !reachedDifferently(before, after)
}

// InviteSetting describes a saved invite command without its secrets. A
// command with no template is secret as a whole, and only its state is told.
type InviteSetting struct {
	ID       string             `json:"id"`
	Once     bool               `json:"once,omitzero"`
	Template string             `json:"template,omitempty"`
	State    domain.SecretState `json:"state"`
}

// InviteSecretSetting names a value that invite templates use, and the commands that use it.
type InviteSecretSetting struct {
	Name   string             `json:"name"`
	State  domain.SecretState `json:"state"`
	UsedBy []string           `json:"usedBy"`
}

type NetworkSettings struct {
	Pins                 []string           `json:"pins"`
	Untrusted            string             `json:"untrusted,omitempty"`
	OnConnect            ConnectSettings    `json:"onConnect"`
	ID                   domain.NetworkID   `json:"id"`
	Name                 string             `json:"name"`
	Address              string             `json:"address"`
	TLS                  bool               `json:"tls"`
	Nick                 string             `json:"nick"`
	Account              string             `json:"account"`
	HasAccountPassword   bool               `json:"hasAccountPassword"`
	HasServerPassword    bool               `json:"hasServerPassword"`
	AccountPasswordState domain.SecretState `json:"accountPasswordState"`
	ServerPasswordState  domain.SecretState `json:"serverPasswordState"`
	// InviteCommands stays empty. Earlier clients read saved commands from it.
	InviteCommands []string              `json:"inviteCommands"`
	InviteRevision string                `json:"inviteRevision,omitzero"`
	Invites        []InviteSetting       `json:"invites"`
	InviteSecrets  []InviteSecretSetting `json:"inviteSecrets"`
	Connected      bool                  `json:"connected"`
	Website        string                `json:"website"`
	GuessedWebsite string                `json:"guessedWebsite"`
}

// InviteEdit is one row of the invite commands after an edit. A row with an
// ID and no text keeps that saved command as it is. Text replaces it, or adds
// a command when the row has no ID.
type InviteEdit struct {
	ID   string  `json:"id"`
	Text *string `json:"text"`
}

type NetworkEdit struct {
	ConfirmAutobrr  history.AutobrrRevision
	Pins            []string
	PinBase         []string
	Trust           string
	OnConnect       *ConnectEdit
	Name            string
	Address         string
	TLS             bool
	Nick            string
	Account         string
	AccountPassword *string
	ServerPassword  *string
	// Invites replaces the invite commands. Nil keeps them, for a client that cannot show them.
	Invites        []InviteEdit
	InviteBase     []string
	InviteRevision string
	// InviteSecrets replaces the named values, and removes the ones set to nil or to nothing.
	InviteSecrets map[string]*string
	Website       string
}

const maxInvites = 32

func (b *Bouncer) inviteEditor(config domain.NetworkConfig) domain.NetworkConfig {
	if b.options.InviteEditor == nil {
		return config
	}
	return b.options.InviteEditor(config)
}

func (b *Bouncer) NetworkSettings(ctx context.Context, id domain.NetworkID) (NetworkSettings, error) {
	return perform(ctx, b, func(context.Context) (NetworkSettings, error) {
		running, err := b.running(id)
		if err != nil {
			return NetworkSettings{}, err
		}
		config := b.inviteEditor(b.configOf(running))
		settings := NetworkSettings{
			Pins:                 slices.Clone(config.Pins),
			Untrusted:            b.statusOf(running).Untrusted,
			OnConnect:            connectSettings(config),
			ID:                   id,
			Name:                 config.Name,
			Address:              config.Address,
			TLS:                  config.TLS,
			Nick:                 config.Nick,
			Account:              config.Account,
			AccountPasswordState: config.Secrets.State(domain.SecretAccountPassword),
			ServerPasswordState:  config.Secrets.State(domain.SecretServerPassword),
			InviteCommands:       []string{},
			InviteRevision:       config.InviteRevision,
			Invites:              []InviteSetting{},
			InviteSecrets:        []InviteSecretSetting{},
			Connected:            !config.Disabled,
			Website:              config.Website,
			GuessedWebsite:       b.guessSite(config),
		}
		settings.HasAccountPassword = settings.AccountPasswordState != domain.SecretNone
		settings.HasServerPassword = settings.ServerPasswordState != domain.SecretNone
		for _, invite := range config.Invites {
			setting := InviteSetting{ID: invite.ID, Once: invite.Once, Template: invite.Template, State: domain.SecretNone}
			if invite.Template == "" {
				setting.State = config.Secrets.State(domain.CommandField(invite.ID))
			}
			settings.Invites = append(settings.Invites, setting)
			for _, name := range domain.SecretReferences(invite.Template) {
				at := slices.IndexFunc(settings.InviteSecrets, func(secret InviteSecretSetting) bool { return secret.Name == name })
				if at < 0 {
					at = len(settings.InviteSecrets)
					settings.InviteSecrets = append(settings.InviteSecrets, InviteSecretSetting{Name: name, State: config.Secrets.State(domain.InviteSecretField(name))})
				}
				settings.InviteSecrets[at].UsedBy = append(settings.InviteSecrets[at].UsedBy, invite.ID)
			}
		}
		return settings, nil
	})
}

func checkInviteRecipient(before domain.NetworkConfig, edit NetworkEdit, text string) error {
	bot, _, _ := strings.Cut(text, " ")
	for _, name := range domain.SecretReferences(text) {
		if _, replaced := edit.InviteSecrets[name]; replaced || before.Secrets.State(domain.InviteSecretField(name)) == domain.SecretNone {
			continue
		}
		reference := domain.SecretReference(name)
		if !slices.ContainsFunc(before.Invites, func(row domain.InviteCommand) bool {
			return strings.HasPrefix(row.Template, bot+" ") && strings.Contains(row.Template, reference)
		}) {
			return fmt.Errorf("%w: enter the value of %s again to send it to a different bot", ErrInvalid, name)
		}
	}
	return nil
}

func (b *Bouncer) applyInvites(saved *domain.NetworkConfig, edit NetworkEdit) error {
	if edit.Invites == nil && edit.InviteBase == nil && len(edit.InviteSecrets) == 0 {
		return nil
	}
	config := b.inviteEditor(*saved)
	if edit.InviteRevision != config.InviteRevision ||
		(edit.InviteBase != nil && !slices.EqualFunc(edit.InviteBase, config.Invites, func(id string, invite domain.InviteCommand) bool { return id == invite.ID })) {
		return fmt.Errorf("%w: invite commands changed. Open Edit network again", ErrInvalid)
	}
	before := config
	for name, value := range edit.InviteSecrets {
		if !domain.ValidSecretName(name) || (value != nil && strings.ContainsAny(*value, "\r\n\x00")) {
			return fmt.Errorf("%w: name an invite value with lowercase letters, digits and underscores, and keep it on one line", ErrInvalid)
		}
		replacement := ""
		if value != nil {
			replacement = strings.TrimSpace(*value)
		}
		config.Secrets.Replace(domain.InviteSecretField(name), replacement)
	}
	if edit.Invites != nil {
		if len(edit.Invites) > max(maxInvites, len(config.Invites)) {
			return fmt.Errorf("%w: a network takes up to %d invite commands", ErrInvalid, maxInvites)
		}
		remaining := make(map[string]domain.InviteCommand, len(config.Invites))
		for _, invite := range config.Invites {
			remaining[invite.ID] = invite
		}
		config.Invites = nil
		config.Secrets.Commands = maps.Clone(config.Secrets.Commands)
		for _, row := range edit.Invites {
			prior, found := remaining[row.ID]
			if row.ID != "" && !found || row.ID == "" && row.Text == nil {
				return fmt.Errorf("%w: an invite command changed since you opened the settings. Open them again", ErrInvalid)
			}
			delete(remaining, row.ID)
			if row.Text == nil {
				config.Invites = append(config.Invites, prior)
				continue
			}
			text := strings.TrimSpace(*row.Text)
			if text == "" {
				continue
			}
			if err := domain.CheckInvite(text); err != nil {
				return fmt.Errorf("%w: %w", ErrInvalid, err)
			}
			if prior.Template == text {
				config.Invites = append(config.Invites, prior)
			} else {
				if err := checkInviteRecipient(before, edit, text); err != nil {
					return err
				}
				config.AddInvite(text, prior.Once)
			}
		}
	}
	config.PruneInvites()
	valuesChanged := !maps.Equal(before.Secrets.InviteSecrets, config.Secrets.InviteSecrets) || !slices.Equal(before.Secrets.Unreadable, config.Secrets.Unreadable)
	if !valuesChanged && slices.Equal(before.Invites, config.Invites) {
		return nil
	}
	if valuesChanged || before.InviteRevision != saved.InviteRevision {
		config.InviteRevision = rand.Text()
	}
	*saved = config
	return nil
}

var errSendingOnce = fmt.Errorf("%w: one-time invites are being sent. Try again in a moment", ErrInvalid)

func (b *Bouncer) editableNetwork(id domain.NetworkID) (*network, error) {
	running, err := b.returningNetwork(id)
	if err == nil && b.holds(running) {
		return nil, errMovingChange
	}
	return running, err
}

// returningNetwork is editableNetwork for what can also change on the way back to soju.
func (b *Bouncer) returningNetwork(id domain.NetworkID) (*network, error) {
	running, err := b.running(id)
	switch {
	case err != nil:
		return nil, err
	case running.sendingOnce:
		return nil, errSendingOnce
	case b.holds(running) && running.returning == nil:
		return nil, errMovingChange
	}
	return running, nil
}

func (b *Bouncer) EditNetwork(ctx context.Context, id domain.NetworkID, edit NetworkEdit) (domain.NetworkStatus, error) {
	edit.Address, edit.Nick, edit.Account = strings.TrimSpace(edit.Address), strings.TrimSpace(edit.Nick), strings.TrimSpace(edit.Account)
	if edit.Address == "" || edit.Nick == "" || strings.ContainsAny(edit.Nick, " ,*?!@") {
		return domain.NetworkStatus{}, fmt.Errorf("%w: a network needs a server and a nick without spaces", ErrInvalid)
	}
	edit.Name = strings.TrimSpace(edit.Name)
	if edit.Website = strings.TrimSpace(edit.Website); edit.Website != "" {
		site, ok := publicweb.Site(edit.Website)
		if !ok {
			return domain.NetworkStatus{}, fmt.Errorf("%w: the website needs a public address, such as example.org", ErrInvalid)
		}
		edit.Website = site
	}
	for _, password := range []*string{edit.AccountPassword, edit.ServerPassword} {
		if password != nil && strings.ContainsAny(*password, "\r\n\x00") {
			return domain.NetworkStatus{}, fmt.Errorf("%w: a password stays on one line", ErrInvalid)
		}
	}
	return perform(ctx, b, func(ctx context.Context) (domain.NetworkStatus, error) {
		running, err := b.returningNetwork(id)
		if err != nil {
			return domain.NetworkStatus{}, err
		}
		before := b.configOf(running)
		config := before
		if err := b.applyInvites(&config, edit); err != nil {
			return domain.NetworkStatus{}, err
		}
		beforeConnect := config
		if edit.Pins != nil {
			if !slices.Equal(edit.PinBase, before.Pins) {
				return domain.NetworkStatus{}, fmt.Errorf("%w: trusted certificates changed. Open Edit network again", ErrInvalid)
			}
			config.Pins = edit.Pins
		}
		if edit.Trust != "" {
			if !before.TLS || edit.Address != before.Address || edit.Trust != b.statusOf(running).Untrusted {
				return domain.NetworkStatus{}, fmt.Errorf("%w: the server or certificate changed. Open Edit network again", ErrInvalid)
			}
			config.Pins = append(slices.Clone(config.Pins), edit.Trust)
		}
		config.Pins, err = domain.CertificatePins(config.Pins, edit.TLS)
		if err != nil {
			return domain.NetworkStatus{}, fmt.Errorf("%w: %w", ErrInvalid, err)
		}
		if edit.Name != "" && edit.Name != config.Name {
			if _, ok := domain.CleanNetworkName(edit.Name); !ok {
				return domain.NetworkStatus{}, fmt.Errorf("%w: keep the network's name on one line, within 64 characters", ErrInvalid)
			}
			if !strings.EqualFold(edit.Name, config.Name) && b.runs(edit.Name) {
				return domain.NetworkStatus{}, fmt.Errorf("%w: another network is named %q", ErrInvalid, edit.Name)
			}
			config.Name = edit.Name
		}
		config.Address, config.TLS, config.Nick, config.Account, config.Website = edit.Address, edit.TLS, edit.Nick, edit.Account, edit.Website
		if before.Address != config.Address || before.Account != config.Account {
			config.Upstream = ""
		}
		if edit.AccountPassword != nil {
			config.Secrets.Replace(domain.SecretAccountPassword, *edit.AccountPassword)
		}
		if edit.ServerPassword != nil {
			config.Secrets.Replace(domain.SecretServerPassword, *edit.ServerPassword)
		}
		if err := applyConnect(&config, beforeConnect, edit.OnConnect); err != nil {
			return domain.NetworkStatus{}, fmt.Errorf("%w: %w", ErrInvalid, err)
		}
		if running.returning != nil && !changesOnlyItsLogin(before, config) {
			return domain.NetworkStatus{}, errReturningChange
		}
		if err := b.saveNetwork(ctx, running, config, edit.ConfirmAutobrr); err != nil {
			return domain.NetworkStatus{}, err
		}
		running.returnNow()
		if !config.Disabled && reachedDifferently(before, config) {
			b.disconnect(running)
			b.connect(ctx, running, channelsOf(config))
		}
		return b.statusOf(running), nil
	})
}

func (b *Bouncer) SetConnected(ctx context.Context, id domain.NetworkID, connected bool) (domain.NetworkStatus, error) {
	return perform(ctx, b, func(ctx context.Context) (domain.NetworkStatus, error) {
		running, err := b.editableNetwork(id)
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
		running, err := b.returningNetwork(id)
		if err != nil {
			return struct{}{}, err
		}
		running.catchUp.giveUp()
		b.intake.flush()
		if err := b.store.DeleteNetwork(ctx, id); err != nil {
			return struct{}{}, err
		}
		b.disconnect(running)
		b.mu.Lock()
		delete(b.networks, id)
		b.mu.Unlock()
		b.releaseSends(running)
		running.returnNow()
		b.hub.Publish(domain.NetworkRemoved{ID: id})
		return struct{}{}, nil
	})
	return err
}

func (b *Bouncer) checkChannelName(ctx context.Context, id domain.NetworkID, name string, session *ircconn.Session) error {
	if session == nil || !strings.ContainsAny(name, `[]{}\|^~`) {
		return nil
	}
	stored, err := b.reader.BufferName(ctx, id, name)
	if err != nil {
		return err
	}
	if stored != "" && session.FoldChannel(stored) != session.FoldChannel(name) {
		return fmt.Errorf("%w: %w", ErrRefused, ircconn.ErrChannelConflict)
	}
	return nil
}

// joinChannels joins each channel in a comma-separated list with the key at the
// same place in keys, and returns the room of the first one.
func (b *Bouncer) joinChannels(ctx context.Context, id domain.NetworkID, list, keys string, follow bool) (domain.BufferID, error) {
	names := strings.Split(list, ",")
	if len(names) == 1 {
		return b.joinChannel(ctx, id, names[0], keys, follow)
	}
	if follow {
		return 0, fmt.Errorf("%w: choose one channel", ErrInvalid)
	}
	var first domain.BufferID
	for _, name := range names {
		var key string
		key, keys, _ = strings.Cut(keys, ",")
		if name == "" {
			continue
		}
		room, err := b.joinChannel(ctx, id, name, strings.TrimSpace(key), false)
		if err != nil {
			return first, err
		}
		first = cmp.Or(first, room)
	}
	return first, nil
}

func (b *Bouncer) joinChannel(ctx context.Context, id domain.NetworkID, name, key string, follow bool) (domain.BufferID, error) {
	var confirmed *ircconn.Session
	var generation uint64
	now, offline := b.sessionOf(id)
	inside := offline == nil && now.Joined(name)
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
			if err := b.checkChannelName(ctx, id, name, session); err != nil {
				return nil, err
			}
			return session.Follow(ctx, name)
		})
		if err != nil {
			if errors.Is(err, ircconn.ErrChannelConflict) {
				return 0, fmt.Errorf("%w: %w", ErrRefused, ircconn.ErrChannelConflict)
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
		if b.holds(running) {
			return 0, ErrMoving
		}
		if confirmed != nil && (running.session != confirmed || confirmed.Generation() != generation) {
			return 0, ErrOffline
		}
		if err := b.checkChannelName(ctx, id, name, running.session); err != nil {
			return 0, err
		}
		config := b.configOf(running)
		index := slices.IndexFunc(config.Channels, sameChannel(name))
		if index >= 0 {
			stored := config.Channels[index].Name
			if s := running.session; s != nil && s.FoldChannel(stored) != s.FoldChannel(name) {
				return 0, fmt.Errorf("%w: %w", ErrRefused, ircconn.ErrChannelConflict)
			}
			name = stored
			if room, ok := running.buffers[domain.Fold(name)]; confirmed != nil && ok {
				if !inside {
					err = b.store.JoinedBeforeMove(ctx, id, name)
				}
				return room, err
			}
		} else {
			config.Channels = append(slices.Clone(config.Channels), domain.ChannelConfig{Name: name})
		}
		if key != "" {
			config.Secrets.Replace(domain.ChannelKeyField(name), key)
		}
		if err := b.save(ctx, running, config); err != nil {
			return 0, err
		}
		buffer, _, err := b.store.EnsureBuffer(ctx, id, name, domain.BufferChannel, false)
		if err != nil {
			return 0, err
		}
		running.buffers[domain.Fold(name)] = buffer.ID
		// Leaving hides the conversation at once and reaches the server later.
		if !inside || buffer.Closed {
			if err := b.store.JoinedBeforeMove(ctx, id, name); err != nil {
				return 0, err
			}
		}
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
		if left, waiting := running.leaving[domain.Fold(name)]; waiting {
			left.rejoined = true
			running.leaving[domain.Fold(name)] = left
		}
		return buffer.ID, nil
	})
}

func (b *Bouncer) partChannels(ctx context.Context, id domain.NetworkID, names []string, reason string, confirmed history.AutobrrRevision) error {
	_, err := perform(ctx, b, func(ctx context.Context) (struct{}, error) {
		running, err := b.running(id)
		if err != nil {
			return struct{}{}, err
		}
		return struct{}{}, b.part(ctx, running, names, reason, confirmed)
	})
	return err
}

func (b *Bouncer) part(ctx context.Context, running *network, names []string, reason string, confirmed history.AutobrrRevision) error {
	id := running.id
	if b.holds(running) {
		return ErrMoving
	}
	config := b.configOf(running)
	config.Channels = slices.Clone(config.Channels)
	leaving := make([]string, 0, len(names))
	leaves := func(name string) bool {
		folded := domain.Fold(name)
		return slices.ContainsFunc(leaving, func(other string) bool { return domain.Fold(other) == folded })
	}
	for _, name := range names {
		if leaves(name) {
			continue
		}
		if err := b.checkChannelName(ctx, id, name, running.session); err != nil {
			return err
		}
		if at := slices.IndexFunc(config.Channels, sameChannel(name)); at >= 0 {
			stored := config.Channels[at].Name
			if s := running.session; s != nil && s.FoldChannel(stored) != s.FoldChannel(name) {
				return fmt.Errorf("%w: %w", ErrRefused, ircconn.ErrChannelConflict)
			}
			name = stored
		}
		config.Channels = slices.DeleteFunc(config.Channels, sameChannel(name))
		config.Secrets.ForgetChannelKey(name)
		leaving = append(leaving, name)
	}
	var savedTogether []string
	for _, channel := range config.Channels {
		if !strings.Contains(channel.Name, ",") {
			continue
		}
		list, _, _ := cutChannels(channel.Name)
		if !slices.ContainsFunc(strings.Split(list, ","), func(name string) bool { return !leaves(name) }) {
			savedTogether = append(savedTogether, channel.Name)
		}
	}
	for _, name := range savedTogether {
		config.Channels = slices.DeleteFunc(config.Channels, sameChannel(name))
		config.Secrets.ForgetChannelKey(name)
	}
	closed, err := b.store.LeaveChannels(ctx, domain.Network{ID: id, Config: config}, slices.Concat(leaving, savedTogether), confirmed)
	if err != nil {
		return err
	}
	b.applySavedNetwork(running, config)
	for _, name := range leaving {
		running.live.leave(name)
	}
	if session, err := b.sessionOf(id); err == nil {
		for _, name := range savedTogether {
			session.Forget(name)
		}
		for _, name := range leaving {
			if !session.Part(name, reason) {
				continue
			}
			if running.leaving == nil {
				running.leaving = make(map[string]departure)
			}
			left := running.leaving[domain.Fold(name)]
			left.parts++
			running.leaving[domain.Fold(name)] = left
		}
	}
	for _, buffer := range closed {
		b.hub.Publish(domain.BufferChanged{Buffer: buffer})
	}
	return nil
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
	return b.saveNetwork(ctx, running, config, "")
}

func (b *Bouncer) saveNetwork(ctx context.Context, running *network, config domain.NetworkConfig, confirmed history.AutobrrRevision) error {
	if err := b.store.UpdateNetwork(ctx, domain.Network{ID: running.id, Config: config}, confirmed); err != nil {
		return err
	}
	b.applySavedNetwork(running, config)
	return nil
}

func (b *Bouncer) applySavedNetwork(running *network, config domain.NetworkConfig) {
	b.mu.Lock()
	before := running.config
	running.edit++
	running.config = config
	// IRC clients that follow the networks show where each one connects,
	// so a change there is news even while the network is off.
	moved := b.dressLocked(running) || before.Address != config.Address || before.TLS != config.TLS ||
		before.Username != config.Username || before.Realname != config.Realname
	if running.status.Name != config.Name {
		running.status.Name = config.Name
		moved = true
	}
	if moved {
		running.status.Revision++
	}
	status := running.status
	b.mu.Unlock()
	if moved {
		b.hub.Publish(domain.NetworkChanged{Status: status})
		b.wakeIcons()
	}
}

func sameChannel(name string) func(domain.ChannelConfig) bool {
	folded := domain.Fold(name)
	return func(channel domain.ChannelConfig) bool { return domain.Fold(channel.Name) == folded }
}
