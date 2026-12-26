package bouncer

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/ircconn"
)

type DirectRequest struct {
	Pins            []string         `json:"pins"`
	Token           string           `json:"token"`
	Target          domain.NetworkID `json:"target"`
	Address         string           `json:"address"`
	TLS             bool             `json:"tls"`
	Nick            string           `json:"nick"`
	Username        string           `json:"username"`
	Realname        string           `json:"realname"`
	Account         string           `json:"account"`
	AccountPassword string           `json:"accountPassword"`
	ServerPassword  string           `json:"serverPassword"`
	InviteCommands  []string         `json:"inviteCommands"`
	// InviteSecrets holds the values that the invite commands name as ${secret:name}.
	InviteSecrets map[string]string `json:"inviteSecrets"`
	Channels      []DirectChannel   `json:"channels"`
	BackedUp      bool              `json:"backedUp"`
	Paused        bool              `json:"paused"`
}

type DirectChannel struct {
	Name string `json:"name"`
	Key  string `json:"key"`
}

func (d DirectRequest) config() (domain.NetworkConfig, error) {
	var zero domain.NetworkConfig
	if !d.BackedUp || !d.Paused {
		return zero, fmt.Errorf("%w: back up blabbrr and pause this upstream in soju before switching", ErrInvalid)
	}
	c := domain.NetworkConfig{Address: strings.TrimSpace(d.Address), TLS: d.TLS, Nick: strings.TrimSpace(d.Nick), Username: strings.TrimSpace(d.Username), Realname: strings.TrimSpace(d.Realname), Account: strings.TrimSpace(d.Account)}
	pins, err := domain.CertificatePins(d.Pins, d.TLS)
	if err != nil {
		return zero, fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	c.Pins = pins
	host, port, err := net.SplitHostPort(c.Address)
	number, portErr := strconv.ParseUint(port, 10, 16)
	if err != nil || portErr != nil || host == "" || number == 0 || strings.ContainsAny(host, " \n\r\t\x00/@") {
		return zero, fmt.Errorf("%w: enter the IRC server and port", ErrInvalid)
	}
	if c.Nick == "" || len(c.Nick) > 128 || strings.ContainsAny(c.Nick, " ,:*?!@\r\n\x00\t") || len(c.Username) > 128 || strings.ContainsAny(c.Username, " :!@\r\n\x00\t") || len(c.Realname) > 256 || strings.ContainsAny(c.Realname, "\r\n\x00") {
		return zero, fmt.Errorf("%w: check the nick, IRC username and real name", ErrInvalid)
	}
	if (c.Account == "") != (d.AccountPassword == "") || strings.ContainsAny(c.Account, " /\r\n\x00\t") || strings.ContainsAny(d.AccountPassword, "\r\n\x00") || strings.ContainsAny(d.ServerPassword, "\r\n\x00") {
		return zero, fmt.Errorf("%w: enter both the SASL account and its password, or leave both blank", ErrInvalid)
	}
	c.Secrets.AccountPassword = d.AccountPassword
	c.Secrets.ServerPassword = d.ServerPassword
	if len(d.InviteCommands) > 32 || len(d.Channels) > 1024 {
		return zero, fmt.Errorf("%w: choose up to 1024 channels and 32 invites", ErrInvalid)
	}
	for name, value := range d.InviteSecrets {
		if !domain.ValidSecretName(name) || strings.ContainsAny(value, "\r\n\x00") {
			return zero, fmt.Errorf("%w: check the values of the invite commands", ErrInvalid)
		}
		c.Secrets.Put(domain.InviteSecretField(name), strings.TrimSpace(value))
	}
	for _, value := range d.InviteCommands {
		invite := strings.TrimSpace(value)
		if invite == "" {
			continue
		}
		if domain.CheckInvite(invite) != nil || len(invite) > 490 {
			return zero, fmt.Errorf("%w: an invite needs a bot nick followed by a message", ErrInvalid)
		}
		if added := c.AddInvite(invite, false); !c.Sendable(added) {
			return zero, fmt.Errorf("%w: fill in every invite value and keep the command within one IRC line", ErrInvalid)
		}
	}
	c.PruneInvites()
	seen := make(map[string]bool, len(d.Channels))
	for _, ch := range d.Channels {
		name := strings.TrimSpace(ch.Name)
		folded := domain.Fold(name)
		if !domain.IsChannelName(name) || len(name) < 2 || len(name)+len(ch.Key) > 490 || strings.ContainsAny(name, " ,:\t\r\n\x00\x07") || strings.ContainsAny(ch.Key, " ,\r\n\x00\t") || seen[folded] {
			return zero, fmt.Errorf("%w: check for missing names, duplicate channels or invalid channel keys", ErrInvalid)
		}
		seen[folded] = true
		c.Channels = append(c.Channels, domain.ChannelConfig{Name: name})
		c.Secrets.Put(domain.ChannelKeyField(name), ch.Key)
	}
	return c, nil
}

func (b *Bouncer) moveStep[T any](ctx context.Context, work func(context.Context) (T, error)) (T, error) {
	var zero T
	var result outcome[T]
	started, done := make(chan struct{}), make(chan struct{})
	err := b.enqueue(ctx, func(run context.Context) {
		select {
		case started <- struct{}{}:
		case <-ctx.Done():
			return
		}
		result.value, result.err = work(run)
		close(done)
	})
	if err != nil {
		return zero, err
	}
	select {
	case <-started:
		<-done
		return result.value, result.err
	case <-ctx.Done():
		return zero, ctx.Err()
	case <-b.stopped:
		return zero, ErrStopped
	}
}

func (b *Bouncer) MoveSoju(ctx context.Context, d DirectRequest) (_ domain.NetworkStatus, err error) {
	var zero domain.NetworkStatus
	config, err := d.config()
	if err != nil {
		return zero, err
	}
	if !b.moving.CompareAndSwap(false, true) {
		return zero, fmt.Errorf("%w: wait for the other network to finish switching", ErrInvalid)
	}
	defer b.moving.Store(false)
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	saveCtx, cancelSave := context.WithCancelCause(ctx)
	defer cancelSave(nil)
	trial := newDirectTrial(config, cmp.Or(b.options.RefusedJoinWait, 30*time.Second), cancelSave)
	defer trial.stop()
	var previous *network
	var away string
	session, err := b.moveStep(ctx, func(run context.Context) (*ircconn.Session, error) {
		review, old, err := b.reviewedMove(d)
		if err != nil {
			return nil, err
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := b.sojuWorkEnded(run, d.Target); err != nil {
			return nil, err
		}
		if strings.EqualFold(review.address, config.Address) {
			return nil, fmt.Errorf("%w: enter the upstream address instead of the soju address", ErrInvalid)
		}
		config.FromSoju, config.Name = review.origin, review.destination
		if old != nil {
			previous = old
			b.mu.RLock()
			config.Name, config.Website, config.Ignored, config.AutoAway = old.config.Name, old.config.Website, old.config.Ignored, old.config.AutoAway
			away = b.upstreamAwayLocked(old)
			b.mu.RUnlock()
		}
		connection := b.connection(config, channelsOf(config), away, trial.support)
		return ircconn.Start(run, connection, trial), nil
	})
	if err != nil {
		return zero, err
	}
	defer func() {
		if err != nil {
			session.Abort()
		}
	}()
	if err := b.awaitTrial(ctx, trial); err != nil {
		return zero, err
	}
	if previous != nil {
		release, err := b.matchAway(ctx, previous, session, away)
		if err != nil {
			return zero, err
		}
		defer release()
	}
	return b.moveStep(ctx, func(run context.Context) (domain.NetworkStatus, error) {
		trial.mu.Lock()
		defer trial.mu.Unlock()
		if trial.failed != nil {
			return zero, trial.failed
		}
		if err := ctx.Err(); err != nil {
			return zero, err
		}
		_, old, err := b.reviewedMove(d)
		if err != nil {
			return zero, err
		}
		if old != nil && old.sendingOnce {
			return zero, errSendingOnce
		}
		if err := b.sojuWorkEnded(run, d.Target); err != nil {
			return zero, err
		}
		saved, rooms, err := b.store.SaveDirect(saveCtx, d.Target, config)
		if err != nil {
			return zero, cmp.Or(context.Cause(saveCtx), err)
		}
		running := old
		if running == nil {
			running = newNetwork(saved)
		}
		b.goDirectLocked(run, running, config, session, trial, rooms)
		return b.statusOf(running), nil
	})
}

func (b *Bouncer) awaitTrial(ctx context.Context, trial *directTrial) error {
	select {
	case <-trial.done:
		trial.mu.Lock()
		defer trial.mu.Unlock()
		return trial.failed
	case <-b.draining:
		return ErrStopped
	case <-ctx.Done():
		trial.mu.Lock()
		defer trial.mu.Unlock()
		return trial.timedOutLocked()
	}
}

// matchAway gives a direct connection the latest away status and keeps it that way until release is called.
func (b *Bouncer) matchAway(ctx context.Context, running *network, session *ircconn.Session, away string) (release func(), err error) {
	select {
	case running.awaySlot <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-b.draining:
		return nil, ErrStopped
	}
	release = func() { <-running.awaySlot }
	b.mu.RLock()
	latest := b.upstreamAwayLocked(running)
	b.mu.RUnlock()
	if latest != away {
		if err := session.Away(ctx, latest); err != nil && !errors.Is(err, ircconn.ErrUnanswered) {
			release()
			return nil, fmt.Errorf("%w: could not apply the latest away status to the direct connection", ErrInvalid)
		}
	}
	return release, nil
}

// goDirectLocked puts a network on the direct connection that a trial opened. The caller holds the lock of the trial.
func (b *Bouncer) goDirectLocked(ctx context.Context, running *network, config domain.NetworkConfig, session *ircconn.Session, trial *directTrial, rooms []domain.Buffer) {
	b.disconnect(running)
	b.leaveSoju(ctx, running.id)
	b.mu.Lock()
	running.session = session
	running.config = config
	running.edit++
	running.generation++
	b.dressLocked(running)
	b.networks[running.id] = running
	b.mu.Unlock()
	b.applyStatus(running, trial.ready)
	for name, id := range running.buffers {
		if domain.IsChannelName(name) {
			b.hub.Publish(domain.MembersChanged{Buffer: id})
		}
	}
	for _, room := range rooms {
		running.buffers[domain.Fold(room.Name)] = room.ID
		b.hub.Publish(domain.BufferChanged{Buffer: room})
	}
	b.wakeIcons()
	trial.live = &networkSink{bouncer: b, ctx: ctx, id: running.id, generation: running.generation}
	go trial.release()
}
