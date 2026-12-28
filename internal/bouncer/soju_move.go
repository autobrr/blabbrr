package bouncer

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"maps"
	"net"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/ircconn"
)

const (
	sojuMoveClient = "blabbrr-move"
	drainWait      = time.Minute
	loginPatience  = 30 * time.Second
	reviveWait     = 2 * time.Minute
	reviveCheck    = 500 * time.Millisecond
	returnRetry    = time.Minute
)

// MoveTiming sets how a move off soju waits. Zero values take the defaults.
type MoveTiming struct {
	// Retry is the wait before the first new attempt to connect, which grows after that.
	Retry time.Duration
	// Patience is how long a step tries while soju has the network paused.
	Patience time.Duration
	// Hold is how long a send request waits before the client has to ask again. It stays below the request limit of the API.
	Hold time.Duration
}

func (t MoveTiming) withDefaults() MoveTiming {
	return MoveTiming{Retry: cmp.Or(t.Retry, 5*time.Second), Patience: cmp.Or(t.Patience, 3*time.Minute), Hold: cmp.Or(t.Hold, 8*time.Second)}
}

type MoveRequest struct {
	Network         domain.NetworkID  `json:"network"`
	Address         string            `json:"address"`
	TLS             bool              `json:"tls"`
	Pins            []string          `json:"pins"`
	Nick            string            `json:"nick"`
	Username        string            `json:"username"`
	Realname        string            `json:"realname"`
	Account         string            `json:"account"`
	AccountPassword string            `json:"accountPassword"`
	ServerPassword  string            `json:"serverPassword"`
	InviteCommands  []string          `json:"inviteCommands"`
	InviteSecrets   map[string]string `json:"inviteSecrets"`
	Channels        []MoveChannel     `json:"channels"`
	OldMessages     bool              `json:"oldMessages"`
}

type MoveChannel struct {
	Name string `json:"name"`
	// Key can stay empty. The move then uses the key that soju knows.
	Key string `json:"key"`
	// Without agrees to move even if the server keeps us out of this channel.
	Without bool `json:"without"`
}

func (r MoveRequest) plan() (history.MovePlan, error) {
	plan := history.MovePlan{OldMessages: r.OldMessages}
	direct := DirectRequest{
		Address: r.Address, TLS: r.TLS, Pins: r.Pins, Nick: r.Nick, Username: r.Username, Realname: r.Realname, Account: r.Account,
		AccountPassword: r.AccountPassword, ServerPassword: r.ServerPassword, InviteCommands: r.InviteCommands, InviteSecrets: r.InviteSecrets,
		Channels: make([]DirectChannel, 0, len(r.Channels)), BackedUp: true, Paused: true,
	}
	for _, channel := range r.Channels {
		direct.Channels = append(direct.Channels, DirectChannel{Name: channel.Name, Key: channel.Key})
		if channel.Without {
			plan.Losing = append(plan.Losing, strings.TrimSpace(channel.Name))
		}
	}
	var err error
	plan.Config, err = direct.config()
	if len(plan.Config.Invites) > 0 {
		plan.Config.InviteRevision = rand.Text()
	}
	return plan, err
}

// StartMove saves a move of one network off soju and returns before it runs.
func (b *Bouncer) StartMove(ctx context.Context, request MoveRequest) (domain.SojuMove, error) {
	plan, err := request.plan()
	if err != nil {
		return domain.SojuMove{}, err
	}
	move, err := b.moveStep(ctx, func(ctx context.Context) (domain.SojuMove, error) {
		running, err := b.running(request.Network)
		if err != nil {
			return domain.SojuMove{}, err
		}
		move, err := moveOf(b.configOf(running), plan)
		if err != nil {
			return domain.SojuMove{}, err
		}
		if err := b.requireLiveSoju(running); err != nil {
			return domain.SojuMove{}, err
		}
		move.Network = request.Network
		moves, err := b.queueMoves(ctx, move)
		if err != nil {
			return domain.SojuMove{}, err
		}
		return moves[0], nil
	})
	if err != nil {
		return domain.SojuMove{}, err
	}
	b.wakeSoju()
	return move, nil
}

func moveOf(config domain.NetworkConfig, plan history.MovePlan) (history.SojuMoveRequest, error) {
	if _, _, soju := sojuBinding(config); !soju {
		return history.SojuMoveRequest{}, fmt.Errorf("%w: this network does not connect through soju", ErrInvalid)
	}
	if strings.EqualFold(config.Address, plan.Config.Address) {
		return history.SojuMoveRequest{}, fmt.Errorf("%w: enter the address of the IRC server instead of the soju address", ErrInvalid)
	}
	return history.SojuMoveRequest{Source: sourceOf(config), Plan: plan}, nil
}

func (b *Bouncer) queueMoves(ctx context.Context, requests ...history.SojuMoveRequest) ([]domain.SojuMove, error) {
	if b.moving.Load() {
		return nil, fmt.Errorf("%w: wait for the other network to finish switching", ErrInvalid)
	}
	queued, err := b.store.QueueSojuMoves(ctx, requests...)
	switch {
	case errors.Is(err, history.ErrMoveRunning):
		return nil, fmt.Errorf("%w: this network is already moving off soju", ErrInvalid)
	case errors.Is(err, history.ErrNothingReserved):
		return nil, errImportOffline
	case err != nil:
		return nil, err
	}
	moves := make([]domain.SojuMove, 0, len(queued))
	for _, entry := range queued {
		if entry.Added != nil {
			if err := b.startNetwork(ctx, *entry.Added, entry.Move.State); err != nil {
				return nil, err
			}
		}
		b.hub.Publish(domain.SojuMoveChanged{Move: entry.Move})
		if entry.History != nil {
			b.hub.Publish(domain.SojuJobChanged{Job: *entry.History})
		}
		moves = append(moves, entry.Move)
	}
	return moves, nil
}

func (b *Bouncer) sojuWorkEnded(ctx context.Context, network domain.NetworkID) error {
	move, err := b.reader.SojuMove(ctx, network)
	if err != nil && !errors.Is(err, history.ErrNotFound) {
		return err
	}
	if err == nil && move.State.Active() {
		return errMovingChange
	}
	return b.sojuJobEnded(ctx, network)
}

// movedConfig keeps what the person chose for a network and changes how it is reached.
func movedConfig(current, plan domain.NetworkConfig) domain.NetworkConfig {
	moved := current
	moved.Address, moved.TLS, moved.Pins, moved.Nick, moved.Username, moved.Realname, moved.Account = plan.Address, plan.TLS, plan.Pins, plan.Nick, plan.Username, plan.Realname, plan.Account
	moved.FromSoju, moved.Upstream = plan.FromSoju, ""
	moved.Secrets.AccountPassword, moved.Secrets.ServerPassword, moved.Secrets.ChannelKeys = plan.Secrets.AccountPassword, plan.Secrets.ServerPassword, maps.Clone(plan.Secrets.ChannelKeys)
	moved.Channels = make([]domain.ChannelConfig, 0, len(plan.Channels))
	for _, channel := range plan.Channels {
		if at := slices.IndexFunc(current.Channels, sameChannel(channel.Name)); at >= 0 {
			channel.Muted = current.Channels[at].Muted
		}
		moved.Channels = append(moved.Channels, channel)
	}
	replaced := func(field domain.SecretField) bool {
		return field == domain.SecretAccountPassword || field == domain.SecretServerPassword || strings.HasPrefix(string(field), string(domain.ChannelKeyField("")))
	}
	if len(plan.Invites) > 0 {
		moved.Invites, moved.LastInviteID, moved.InviteRevision = plan.Invites, plan.LastInviteID, plan.InviteRevision
		moved.Secrets.Commands, moved.Secrets.InviteSecrets = plan.Secrets.Commands, plan.Secrets.InviteSecrets
	}
	moved.Secrets.Unreadable = slices.DeleteFunc(slices.Clone(current.Secrets.Unreadable), replaced)
	return moved
}

type moveError struct {
	reason    string
	untrusted string
	rooms     []domain.MoveRoom
}

func (e *moveError) Error() string { return e.reason }

type sojuMove struct {
	bouncer *Bouncer
	network domain.NetworkID
	log     zerolog.Logger
	move    history.MoveRecord
	plan    history.MovePlan
	timing  MoveTiming
	// fetched counts the messages that this step has read, and moved is set by each of them.
	fetched int
	moved   bool
	told    time.Time
}

func (b *Bouncer) newSojuMove(move history.MoveRecord) *sojuMove {
	return &sojuMove{
		bouncer: b, network: move.Network, move: move, timing: b.options.Move.withDefaults(),
		log: b.log.With().Int64("network", int64(move.Network)).Logger(),
	}
}

// runSoju works through the moves and the fetches of old messages, one at a
// time. A network that goes back to soju does not hold up the others.
func (b *Bouncer) runSoju(ctx context.Context) {
	var returning sync.Map
	var coming sync.WaitGroup
	defer coming.Wait()
	for ctx.Err() == nil {
		moves, err := b.reader.SojuMoves(ctx)
		if err != nil {
			if ctx.Err() == nil {
				b.log.Error().Err(err).Msg("could not read which networks move off soju")
			}
			rest(ctx, sojuRetryLast)
			continue
		}
		for _, move := range moves {
			if move.State != domain.MoveReturning {
				continue
			}
			if _, already := returning.LoadOrStore(move.Network, true); already {
				continue
			}
			coming.Go(func() {
				b.newSojuMove(move).comeBack(ctx)
				returning.Delete(move.Network)
				b.wakeSoju()
			})
		}
		if b.workOnSoju(ctx, moves) {
			continue
		}
		select {
		case <-b.sojuWake:
		case <-ctx.Done():
		}
	}
}

func (b *Bouncer) workOnSoju(ctx context.Context, moves []history.MoveRecord) (worked bool) {
	jobs, err := b.reader.SojuJobs(ctx)
	if err != nil {
		if ctx.Err() == nil {
			b.log.Error().Err(err).Msg("could not read which networks still get old messages from soju")
		}
		return rest(ctx, sojuRetryLast)
	}
	next := slices.IndexFunc(moves, func(move history.MoveRecord) bool {
		return move.State.Active() && move.State != domain.MoveWaiting && move.State != domain.MoveReturning
	})
	if next < 0 {
		next = slices.IndexFunc(moves, func(move history.MoveRecord) bool { return move.State == domain.MoveWaiting })
	}
	if next < 0 {
		at := slices.IndexFunc(jobs, domain.SojuJob.Active)
		if at >= 0 {
			b.runSojuJob(ctx, jobs[at].Network)
		}
		return at >= 0
	}
	move := moves[next]
	if move.State == domain.MoveWaiting && slices.ContainsFunc(jobs, func(job domain.SojuJob) bool { return job.Network == move.Network && job.Active() }) {
		b.runSojuJob(ctx, move.Network)
		return true
	}
	b.newSojuMove(move).run(ctx)
	return true
}

func (w *sojuMove) run(ctx context.Context) {
	var err error
	if w.plan, err = w.bouncer.store.SojuMovePlan(ctx, w.network); errors.Is(err, history.ErrMoveSealed) {
		err = &moveError{reason: "blabbrr cannot read the login for the IRC server with the current encryption key. Enter it again."}
	}
	for err == nil && ctx.Err() == nil {
		switch w.move.State {
		case domain.MoveWaiting:
			err = w.begin(ctx)
		case domain.MoveChecking:
			err = w.check(ctx)
		case domain.MovePausing:
			err = w.pause(ctx)
		case domain.MoveFetching:
			err = w.fetch(ctx)
		case domain.MoveConnecting:
			err = w.connect(ctx)
		case domain.MoveReturning, domain.MoveMoved, domain.MoveFailed:
			return
		}
	}
	if ctx.Err() != nil {
		return
	}
	if _, gone := w.bouncer.running(w.network); gone != nil {
		return
	}
	w.log.Warn().Err(err).Str("step", string(w.move.State)).Msg("the move off soju stopped")
	if err := w.giveUp(ctx, err); err != nil && ctx.Err() == nil {
		w.log.Error().Err(err).Msg("could not save why the move off soju stopped")
		rest(ctx, sojuRetryLast)
	}
}

func (w *sojuMove) save(ctx context.Context, plan *history.MovePlan, change func(*history.MoveRecord)) error {
	move, err := w.bouncer.store.ChangeSojuMove(ctx, w.network, plan, change)
	if err != nil {
		return err
	}
	if move.State != w.move.State {
		w.fetched = 0
	}
	w.move = move
	w.bouncer.hub.Publish(domain.SojuMoveChanged{Move: move.SojuMove})
	return nil
}

func (w *sojuMove) advance(ctx context.Context, state domain.SojuMoveState) error {
	return w.save(ctx, nil, func(move *history.MoveRecord) { move.State, move.Reason = state, "" })
}

func (w *sojuMove) giveUp(ctx context.Context, cause error) error {
	reason, untrusted, rooms := w.explain(cause), "", []domain.MoveRoom(nil)
	if known, ok := errors.AsType[*moveError](cause); ok {
		untrusted, rooms = known.untrusted, known.rooms
	}
	_, err := w.bouncer.moveStep(ctx, func(ctx context.Context) (struct{}, error) {
		held := w.move.State.Holds()
		err := w.save(ctx, nil, func(move *history.MoveRecord) {
			move.State = domain.MoveFailed
			if held {
				move.State = domain.MoveReturning
			}
			move.Reason, move.Untrusted, move.Channels, move.Paused = reason, untrusted, rooms, move.Paused || move.Owed
		})
		if err != nil {
			return struct{}{}, err
		}
		if running, err := w.bouncer.running(w.network); err == nil {
			if held {
				running.returning = make(chan struct{}, 1)
			}
		}
		return struct{}{}, nil
	})
	return err
}

func (w *sojuMove) explain(err error) string {
	known, ok := errors.AsType[*moveError](err)
	unread, isChat := errors.AsType[*ircconn.UnreadError](err)
	switch {
	case ok:
		return known.reason
	case errors.Is(err, errSojuOutdated):
		return upgradeSoju
	case errors.Is(err, errSojuLeft):
		return "This network no longer connects through soju."
	case errors.Is(err, errSojuChanged):
		return "This network connects to another soju network now. Check the move again."
	case errors.Is(err, errSojuDisabled):
		return "This network is disconnected. Connect it and try again."
	case errors.Is(err, ircconn.ErrLoginRefused):
		return "soju rejected the username or password for this network. Update them in the network settings and try again."
	case errors.Is(err, ErrOffline), errors.Is(err, ircconn.ErrOffline):
		return "This network is not connected to soju right now. Try again once it connects."
	case errors.Is(err, ircconn.ErrHistoryFailed) && isChat:
		return fmt.Sprintf("soju could not read the newest messages from %s, so blabbrr could not check that all of them are here. Check soju’s server logs and try again.", unread.Chat)
	case errors.Is(err, ircconn.ErrHistoryFailed):
		return "soju could not read its newest messages, so blabbrr could not check that all of them are here. Check soju’s server logs and try again."
	case errors.Is(err, errDetachedUnknown):
		return "soju did not say which channels are detached, so blabbrr could not check that their messages are here. Check the channel list in soju and try again."
	}
	return "blabbrr could not reach soju. Check that soju is running and try again."
}

// cannotGoOn tells whether a new attempt would only fail in the same way.
func cannotGoOn(err error) bool {
	_, final := errors.AsType[*moveError](err)
	return final || errors.Is(err, errSojuOutdated) || errors.Is(err, errSojuLeft) || errors.Is(err, errSojuDisabled) || errors.Is(err, errSojuChanged) || errors.Is(err, ircconn.ErrLoginRefused)
}

// insist tries again until it works, a new attempt cannot help or the patience is over.
func (w *sojuMove) insist(ctx context.Context, patience, wait, longest time.Duration, try func() error) error {
	for since := time.Now(); ; wait = min(2*wait, longest) {
		w.moved = false
		err := try()
		if w.moved {
			since = time.Now()
		}
		if err == nil || cannotGoOn(err) || ctx.Err() != nil || time.Since(since) > patience {
			return err
		}
		if _, gone := w.bouncer.running(w.network); gone != nil {
			return gone
		}
		w.log.Debug().Err(err).Str("step", string(w.move.State)).Msg("could not go on with the move off soju yet")
		if !rest(ctx, wait) {
			return context.Cause(ctx)
		}
	}
}

// Clients recognize this sentence to tell whether the old messages arrived since.
const lackedHistory = "The network did not move because its old messages did not all arrive. "

func (w *sojuMove) begin(ctx context.Context) error {
	job, err := w.bouncer.reader.SojuJob(ctx, w.network)
	if err != nil && !errors.Is(err, history.ErrNotFound) {
		return err
	}
	if w.plan.OldMessages && job.OnlyOffline {
		return &moveError{reason: "The network did not move because blabbrr cannot add its old messages while it runs. You can still move it without them."}
	}
	if w.plan.OldMessages && job.State == domain.SojuFailed {
		return &moveError{reason: lackedHistory + job.Reason}
	}
	return w.advance(ctx, domain.MoveChecking)
}

func (w *sojuMove) unchanged() (*network, error) {
	running, err := w.bouncer.running(w.network)
	if err != nil {
		return nil, err
	}
	config := w.bouncer.configOf(running)
	switch _, _, soju := sojuBinding(config); {
	case !soju:
		return nil, errSojuLeft
	case sourceOf(config) != w.move.Source:
		return nil, errSojuChanged
	case config.Disabled:
		return nil, errSojuDisabled
	}
	return running, nil
}

func (w *sojuMove) control(ctx context.Context) (*ircconn.SojuControl, error) {
	running, err := w.unchanged()
	if err != nil {
		return nil, err
	}
	return ircconn.OpenSojuControl(ctx, w.bouncer.sojuLogin(running, sojuMoveClient))
}

func (w *sojuMove) direct() (domain.NetworkConfig, error) {
	running, err := w.unchanged()
	if err != nil {
		return domain.NetworkConfig{}, err
	}
	return movedConfig(w.bouncer.configOf(running), w.plan.Config), nil
}

func channelNames(channels []domain.ChannelConfig) []string {
	names := make([]string, 0, len(channels))
	for _, channel := range channels {
		names = append(names, channel.Name)
	}
	return names
}

// followChannels adds what the person joined and leaves out what they left
// since the move was asked for. It runs in the queue, so neither can happen meanwhile.
func (w *sojuMove) followChannels(ctx context.Context, config domain.NetworkConfig) (changed bool, err error) {
	saved, err := w.bouncer.store.SojuMovePlan(ctx, w.network)
	if err != nil {
		return false, err
	}
	w.plan.Since = saved.Since
	plan, since := &w.plan.Config, saved.Since
	for i, change := range since {
		same := func(later history.ChannelChange) bool { return domain.Fold(later.Name) == domain.Fold(change.Name) }
		if slices.ContainsFunc(since[i+1:], same) {
			continue
		}
		at := slices.IndexFunc(plan.Channels, sameChannel(change.Name))
		if change.Left {
			if at >= 0 {
				plan.Channels, changed = slices.Delete(slices.Clone(plan.Channels), at, at+1), true
				plan.Secrets.ForgetChannelKey(change.Name)
			}
			continue
		}
		name := change.Name
		if at < 0 {
			plan.Channels, changed = append(slices.Clone(plan.Channels), domain.ChannelConfig{Name: name}), true
		} else {
			name = plan.Channels[at].Name
		}
		if key := config.Secrets.ChannelKeys[change.Name]; key != "" && key != plan.Secrets.ChannelKeys[name] {
			plan.Secrets.ChannelKeys, changed = maps.Clone(plan.Secrets.ChannelKeys), true
			plan.Secrets.Put(domain.ChannelKeyField(name), key)
		}
	}
	return changed, nil
}

// check finds out whether the move can work, before anything changes. It
// starts over when a channel was joined or left meanwhile.
func (w *sojuMove) check(ctx context.Context) error {
	var link ircconn.SojuLink
	if err := w.insist(ctx, w.bouncer.sojuPatience(), sojuRetryFirst, sojuRetryLast, func() (err error) {
		link, err = w.inspect(ctx)
		return err
	}); err != nil {
		return err
	}
	if err := w.insist(ctx, loginPatience, time.Second, sojuRetryLast, func() error { return w.tryLogin(ctx) }); err != nil {
		if _, known := errors.AsType[*moveError](err); known || errors.Is(err, errSojuLeft) || errors.Is(err, errSojuChanged) || errors.Is(err, errSojuDisabled) {
			return err
		}
		return &moveError{reason: fmt.Sprintf("blabbrr could not connect to %s: %s.", w.plan.Config.Address, plainCause(err))}
	}
	if err := w.collect(ctx, w.bouncer.sojuPatience()); err != nil {
		return err
	}
	if err := w.fillGaps(ctx, w.bouncer.sojuPatience()); err != nil {
		return err
	}
	if err := w.fetchDetached(ctx, w.bouncer.sojuPatience()); err != nil {
		return err
	}
	if err := w.gotAll(ctx); err != nil {
		return err
	}
	_, err := w.bouncer.moveStep(ctx, func(ctx context.Context) (struct{}, error) {
		running, err := w.unchanged()
		if err != nil {
			return struct{}{}, err
		}
		if changed, err := w.followChannels(ctx, w.bouncer.configOf(running)); err != nil || changed {
			return struct{}{}, err
		}
		err = w.save(ctx, &w.plan, func(move *history.MoveRecord) {
			move.State, move.Reason = domain.MovePausing, ""
			move.Paused, move.Owed = link.Paused, move.Owed || !link.Paused
		})
		if err == nil {
			w.bouncer.holdSends(running)
		}
		return struct{}{}, err
	})
	return err
}

func plainCause(err error) string {
	if dial, failed := errors.AsType[*net.OpError](err); failed {
		return dial.Err.Error()
	}
	return strings.TrimPrefix(strings.TrimPrefix(err.Error(), "ircconn: "), "bouncer: ")
}

// inspect asks soju about the network and fills in the channel keys that it knows.
func (w *sojuMove) inspect(ctx context.Context) (ircconn.SojuLink, error) {
	running, err := w.unchanged()
	if err != nil {
		return ircconn.SojuLink{}, err
	}
	if _, _, err := w.live(); err != nil {
		return ircconn.SojuLink{}, err
	}
	if w.plan.Config.FromSoju == "" {
		if err := w.identify(ctx, running); err != nil {
			return ircconn.SojuLink{}, err
		}
	}
	control, err := w.control(ctx)
	if err != nil {
		return ircconn.SojuLink{}, err
	}
	defer control.Close()
	link, err := control.Link(ctx)
	if err != nil {
		return ircconn.SojuLink{}, err
	}
	// Someone can have turned the network on again in soju since the last move.
	if link.Paused != w.move.Paused || w.move.Owed && !link.Paused {
		if err := w.save(ctx, nil, func(move *history.MoveRecord) { move.Paused, move.Owed = link.Paused, move.Owed && link.Paused }); err != nil {
			return ircconn.SojuLink{}, err
		}
	}
	if control.Outdated() {
		return ircconn.SojuLink{}, errSojuOutdated
	}
	if _, err := perform(ctx, w.bouncer, func(ctx context.Context) (bool, error) { return w.followChannels(ctx, w.bouncer.configOf(running)) }); err != nil {
		return ircconn.SojuLink{}, err
	}
	modes, err := control.Modes(ctx, channelNames(w.plan.Config.Channels))
	if err != nil {
		return ircconn.SojuLink{}, err
	}
	return link, w.prepareChannels(modes)
}

func (w *sojuMove) identify(ctx context.Context, running *network) error {
	config := w.bouncer.configOf(running)
	username, name, _ := sojuBinding(config)
	login := SojuLogin{pins: strings.Join(config.Pins, " "), Address: config.Address, TLS: config.TLS, Username: username, Password: config.Secrets.AccountPassword}
	listed, err := listSoju(ctx, login, "")
	if err != nil {
		return err
	}
	at := slices.IndexFunc(listed, func(n ircconn.BouncerNetwork) bool { return strings.EqualFold(n.Name, name) })
	if at < 0 {
		return &moveError{reason: fmt.Sprintf("soju has no network named %s anymore.", name)}
	}
	w.plan.Config.FromSoju = sojuOrigin(login, listed[at].ID)
	return nil
}

// prepareChannels stops the move while everything still works, if the server
// would keep us out of a channel that the person did not agree to lose.
func (w *sojuMove) prepareChannels(modes []ircconn.ChannelModes) error {
	var needed []domain.MoveRoom
	plan := &w.plan.Config
	invited := len(plan.Invites) > 0
	if running, err := w.bouncer.running(w.network); err == nil {
		invited = invited || len(w.bouncer.configOf(running).Invites) > 0
	}
	for _, channel := range plan.Channels {
		at := slices.IndexFunc(modes, func(mode ircconn.ChannelModes) bool { return domain.Fold(mode.Name) == domain.Fold(channel.Name) })
		if at < 0 {
			continue
		}
		mode, losing := modes[at], slices.ContainsFunc(w.plan.Losing, func(name string) bool { return domain.Fold(name) == domain.Fold(channel.Name) })
		field := domain.ChannelKeyField(channel.Name)
		if mode.Key != "" && plan.Secrets.ChannelKeys[channel.Name] == "" {
			plan.Secrets.ChannelKeys = maps.Clone(plan.Secrets.ChannelKeys)
			plan.Secrets.Put(field, mode.Key)
		}
		switch {
		case losing:
		case mode.InviteOnly && !invited:
			needed = append(needed, domain.MoveRoom{Name: channel.Name, Needs: domain.NeedsInvite, Reason: "This channel lets in only people with an invite."})
		case mode.Keyed && plan.Secrets.ChannelKeys[channel.Name] == "":
			needed = append(needed, domain.MoveRoom{Name: channel.Name, Needs: domain.NeedsKey, Reason: "This channel has a key that soju does not share."})
		}
	}
	if len(needed) > 0 {
		return &moveError{reason: "Some channels would keep you out. Add an invite command or a key, or agree to move without them.", rooms: needed}
	}
	return nil
}

func (w *sojuMove) tryLogin(ctx context.Context) error {
	config, err := w.direct()
	if err != nil {
		return err
	}
	err = ircconn.TryLogin(ctx, w.bouncer.connection(config, nil, "", nil))
	pin, untrusted := errors.AsType[domain.UntrustedCertificateError](err)
	switch {
	case untrusted:
		return untrustedServer(pin)
	case errors.Is(err, ircconn.ErrTurnedAway):
		w.log.Debug().Err(err).Msg("the IRC server allows no second connection, so the login could not be checked before the move")
		return nil
	case errors.Is(err, ircconn.ErrLoginRefused):
		return &moveError{reason: "The IRC server refused the account name or password."}
	case errors.Is(err, ircconn.ErrServerPassword):
		return &moveError{reason: "The IRC server refused the server password."}
	case errors.Is(err, ircconn.ErrNoSASL):
		return &moveError{reason: "The IRC server did not accept a login with SASL. Leave the account and its password empty."}
	}
	return err
}

func untrustedServer(pin domain.UntrustedCertificateError) error {
	return &moveError{reason: "blabbrr does not trust the certificate of the IRC server.", untrusted: string(pin)}
}

func (w *sojuMove) live() (*ircconn.Session, uint64, error) {
	return (&sojuImport{bouncer: w.bouncer, network: w.network}).live()
}

func (w *sojuMove) pause(ctx context.Context) error {
	if err := w.insist(ctx, w.timing.Patience, sojuRetryFirst, sojuRetryLast, func() error { return w.tryPause(ctx) }); err != nil {
		return err
	}
	return w.save(ctx, nil, func(move *history.MoveRecord) { move.State, move.Reason, move.Paused = domain.MoveFetching, "", true })
}

// tryPause asks soju again what it did after an answer got lost, so a second attempt never repeats a pause.
func (w *sojuMove) tryPause(ctx context.Context) error {
	running, err := w.unchanged()
	if err != nil {
		return err
	}
	if err := w.bouncer.awaitSpeakers(ctx, running); err != nil {
		return err
	}
	if err := w.collect(ctx, w.timing.Patience); err != nil {
		return err
	}
	control, err := w.control(ctx)
	if err != nil {
		return err
	}
	defer control.Close()
	link, err := control.Link(ctx)
	if err != nil || link.Paused {
		return err
	}
	if control.Outdated() {
		return errSojuOutdated
	}
	if !w.move.Owed {
		if err := w.save(ctx, nil, func(move *history.MoveRecord) { move.Owed = true }); err != nil {
			return err
		}
	}
	if link.Connected {
		draining, cancel := context.WithTimeoutCause(ctx, drainWait, ircconn.ErrNoAnswer)
		defer cancel()
		if err := control.Drained(draining); err != nil {
			return err
		}
	}
	err = control.Pause(ctx)
	if refused, ok := errors.AsType[ircconn.ServiceRefusedError](err); ok {
		return &moveError{reason: fmt.Sprintf("soju did not pause the network: %s. Send network update %s -enabled false to BouncerServ from another IRC client, then try again.", trimStop(string(refused)), w.sojuName())}
	}
	return err
}

func trimStop(text string) string { return strings.TrimRight(strings.TrimSpace(text), ".") }

func (w *sojuMove) sojuName() string {
	running, err := w.bouncer.running(w.network)
	if err != nil {
		return ""
	}
	_, name, _ := sojuBinding(w.bouncer.configOf(running))
	if strings.ContainsAny(name, " \"\\'") {
		name = `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(name) + `"`
	}
	return name
}

func (w *sojuMove) fetch(ctx context.Context) error {
	if err := w.collect(ctx, w.timing.Patience); err != nil {
		return err
	}
	if err := w.doubt(ctx); err != nil {
		return err
	}
	return w.advance(ctx, domain.MoveConnecting)
}

// fetchLast brings what soju stored after it said that the network is off.
// Once blabbrr has the nick on the IRC server, the connection of soju is gone.
func (w *sojuMove) fetchLast(ctx context.Context) error {
	err := w.lookAgain(ctx, w.timing.Patience)
	if err == nil {
		err = w.fetchDetached(ctx, w.timing.Patience)
	}
	if err == nil {
		err = w.gotAll(ctx)
	}
	if err == nil || ctx.Err() != nil {
		return err
	}
	return &moveError{reason: w.explain(err)}
}

func (w *sojuMove) connect(ctx context.Context) error {
	err := w.insist(ctx, w.timing.Patience, w.timing.Retry, 6*w.timing.Retry, func() error {
		err := w.tryDirect(ctx)
		if _, final := errors.AsType[*moveError](err); err == nil || final || ctx.Err() != nil {
			return err
		}
		if hiccup := w.hiccup(err); hiccup != w.move.Reason {
			return errors.Join(err, w.save(ctx, nil, func(move *history.MoveRecord) { move.Reason = hiccup }))
		}
		return err
	})
	if _, final := errors.AsType[*moveError](err); err == nil || final || ctx.Err() != nil {
		return err
	}
	return &moveError{reason: w.hiccup(err)}
}

func (w *sojuMove) hiccup(err error) string {
	switch {
	case errors.Is(err, errNickHeld):
		return fmt.Sprintf("Someone still uses the nick %s on the IRC server.", w.plan.Config.Nick)
	case errors.Is(err, errSojuLeft), errors.Is(err, errSojuChanged), errors.Is(err, errSojuDisabled):
		return w.explain(err)
	case errors.Is(err, errUnsaved):
		return "blabbrr could not save messages from the IRC server. Check the log of blabbrr."
	}
	return fmt.Sprintf("The IRC server %s did not let blabbrr in: %s.", w.plan.Config.Address, trimStop(plainCause(err)))
}

func (w *sojuMove) tryDirect(ctx context.Context) (err error) {
	b := w.bouncer
	config, err := w.direct()
	if err != nil {
		return err
	}
	running, err := b.running(w.network)
	if err != nil {
		return err
	}
	saveCtx, cancelSave := context.WithCancelCause(ctx)
	defer cancelSave(nil)
	trial := newLenientTrial(config, cmp.Or(b.options.RefusedJoinWait, 30*time.Second), cancelSave, func(line ircconn.Line) { w.receive(ctx, line) })
	defer trial.stop()
	b.mu.RLock()
	away := b.upstreamAwayLocked(running)
	b.mu.RUnlock()
	connection := b.connection(config, channelsOf(config), away, trial.support)
	connection.OnceCommands = nil
	if err := w.holdDirect(ctx); err != nil {
		return err
	}
	session := ircconn.Start(ctx, connection, trial)
	defer func() {
		if err != nil {
			session.Abort()
		}
	}()
	waiting, cancel := context.WithTimeout(ctx, w.timing.Patience)
	defer cancel()
	if err := b.awaitTrial(waiting, trial); err != nil {
		return trialError(err)
	}
	if err := w.fetchLast(ctx); err != nil {
		return err
	}
	if err := w.showDirect(ctx); err != nil {
		return fmt.Errorf("%w: %w", errUnsaved, err)
	}
	matching, cancel := context.WithTimeout(ctx, w.timing.Patience)
	defer cancel()
	release, err := b.matchAway(matching, running, session, away)
	if err != nil {
		return err
	}
	defer release()
	_, err = b.moveStep(ctx, func(run context.Context) (struct{}, error) { return struct{}{}, w.finish(run, saveCtx, session, trial) })
	return trialError(err)
}

func trialError(err error) error {
	if pin, untrusted := errors.AsType[domain.UntrustedCertificateError](err); untrusted {
		return untrustedServer(pin)
	}
	if refused, ok := errors.AsType[refusedLoginError](err); ok {
		return &moveError{reason: fmt.Sprintf("The IRC server refused the login: %s.", trimStop(string(refused)))}
	}
	return err
}

func (w *sojuMove) finish(ctx, saveCtx context.Context, session *ircconn.Session, trial *directTrial) error {
	b := w.bouncer
	trial.mu.Lock()
	defer trial.mu.Unlock()
	if trial.failed != nil {
		return trial.failed
	}
	running, err := w.unchanged()
	if err != nil {
		return err
	}
	if running.sendingOnce {
		return errSendingOnce
	}
	config := movedConfig(b.configOf(running), w.plan.Config)
	saved := b.place(ctx, nil)
	done, err := b.store.FinishSojuMove(saveCtx, w.network, config, trial.leftOutLocked())
	if err != nil {
		return cmp.Or(context.Cause(saveCtx), err)
	}
	w.move.SojuMove = done.Move
	for _, room := range done.Emptied {
		maps.DeleteFunc(running.buffers, func(_ string, id domain.BufferID) bool { return id == room })
	}
	b.publishRemoval(w.network, saved, done.Emptied...)
	b.goDirectLocked(ctx, running, config, session, trial, done.Rooms)
	b.releaseSends(running)
	b.hub.Publish(domain.SojuMoveChanged{Move: done.Move})
	if done.History != nil {
		b.hub.Publish(domain.SojuJobChanged{Job: *done.History})
	}
	w.log.Info().Int("left out", len(done.Move.Channels)).Msg("the network moved off soju")
	return nil
}

const notBackYet = " The network is still paused in soju, and blabbrr keeps trying to turn it on again: "

// comeBack turns the network on again in soju and lets the waiting messages
// go. It does not give up while soju cannot be reached, because nothing else
// would tell the person that soju stays paused.
func (w *sojuMove) comeBack(ctx context.Context) {
	cause, _, _ := strings.Cut(w.move.Reason, notBackYet)
	for wait := sojuRetryFirst; ; wait = min(2*wait, returnRetry) {
		unshown := w.settleDirect(ctx)
		paused, note, err := w.revive(ctx)
		if err = cmp.Or(err, unshown); err == nil {
			if err = w.endReturn(ctx, strings.TrimSpace(cause+" "+note), paused); err == nil {
				return
			}
		}
		if _, gone := w.bouncer.running(w.network); gone != nil || ctx.Err() != nil {
			return
		}
		w.log.Warn().Err(err).Msg("could not turn the network on again in soju yet")
		if reason := cause + notBackYet + w.explain(err); w.move.Paused && reason != w.move.Reason && w.move.State == domain.MoveReturning {
			if err := w.save(ctx, nil, func(move *history.MoveRecord) { move.Reason = reason }); err != nil && ctx.Err() == nil {
				w.log.Error().Err(err).Msg("could not save why the network is not back in soju yet")
			}
		}
		if !w.restUntilEdit(ctx, wait) {
			return
		}
	}
}

func (w *sojuMove) restUntilEdit(ctx context.Context, wait time.Duration) bool {
	running, err := w.bouncer.running(w.network)
	if err != nil {
		return false
	}
	select {
	case <-running.returning:
	case <-time.After(wait):
	case <-ctx.Done():
	}
	return ctx.Err() == nil
}

func (w *sojuMove) revive(ctx context.Context) (paused bool, note string, err error) {
	if !w.move.Owed {
		missed, err := w.fetchMissed(ctx)
		return w.move.Paused, missed, err
	}
	running, err := w.bouncer.running(w.network)
	if err != nil {
		return false, "", err
	}
	config := w.bouncer.configOf(running)
	if _, _, soju := sojuBinding(config); !soju || sourceOf(config) != w.move.Source {
		return w.move.Paused, "Its connection to soju changed meanwhile. Check in soju whether the network is on.", nil
	}
	control, err := ircconn.OpenSojuControl(ctx, w.bouncer.sojuLogin(running, sojuMoveClient))
	if err != nil {
		return false, "", err
	}
	defer control.Close()
	link, err := control.Link(ctx)
	if err != nil {
		return false, "", err
	}
	if link.Paused {
		err := control.Resume(ctx)
		if refused, ok := errors.AsType[ircconn.ServiceRefusedError](err); ok {
			missed, err := w.fetchMissed(ctx)
			return true, strings.TrimSpace(fmt.Sprintf(resumeRefused+"%s. Send network update %s"+resumeAdvice+" %s", trimStop(string(refused)), w.sojuName(), missed)), err
		}
		if err != nil {
			return false, "", err
		}
	}
	if w.move.Paused {
		if err := w.save(ctx, nil, func(move *history.MoveRecord) { move.Paused = false }); err != nil {
			return false, "", err
		}
	}
	for since := time.Now(); !link.Connected && time.Since(since) < reviveWait; {
		if link, err = control.Link(ctx); err != nil {
			return false, "", err
		}
		if !link.Connected && !rest(ctx, reviveCheck) {
			return false, "", context.Cause(ctx)
		}
	}
	if !link.Connected {
		note = "soju has turned the network on again but is not connected to the IRC server yet."
	}
	missed, err := w.fetchMissed(ctx)
	return false, strings.TrimSpace(note + " " + missed), err
}

const (
	resumeRefused = "soju did not turn the network on again: "
	resumeAdvice  = " -enabled true to BouncerServ."
)

// backInSoju notes that soju has the network on again after a move that left it
// paused. A complete member list shows that, because soju sends none before it
// is connected to the network. Our own join can also come from a paused one,
// when somebody attaches a channel.
func (b *Bouncer) backInSoju(ctx context.Context, running *network) {
	config := b.configOf(running)
	if _, _, soju := sojuBinding(config); !soju {
		return
	}
	move, err := b.reader.SojuMove(ctx, running.id)
	stale := func(move *history.MoveRecord) bool {
		return move.State == domain.MoveFailed && move.Paused && move.Source == sourceOf(config)
	}
	if err == nil && stale(&move) {
		err = b.newSojuMove(move).save(ctx, nil, func(move *history.MoveRecord) {
			if stale(move) {
				move.Reason, move.Paused, move.Owed = withoutRefusedResume(move.Reason), false, false
			}
		})
	}
	if err != nil && !errors.Is(err, history.ErrNotFound) {
		b.log.Error().Err(err).Int64("network", int64(running.id)).Msg("could not note that soju has the network on again")
	}
}

func withoutRefusedResume(reason string) string {
	cause, refusal, _ := strings.Cut(reason, resumeRefused)
	_, missed, _ := strings.Cut(refusal, resumeAdvice)
	return strings.TrimSpace(strings.TrimSpace(cause) + missed)
}

// fetchMissed brings what soju stored and did not send live since the pause.
func (w *sojuMove) fetchMissed(ctx context.Context) (note string, err error) {
	if err = w.lookAgain(ctx, reviveWait); err == nil {
		err = w.gotAll(ctx)
	}
	switch {
	case err == nil:
		return "", nil
	case ctx.Err() != nil, errors.Is(err, errSojuLeft), errors.Is(err, errSojuChanged):
		return "", err
	}
	w.log.Warn().Err(err).Msg("could not check for messages that arrived in soju on the way back")
	return "Messages from the last few minutes may be missing here. They are still in soju.", nil
}

func (w *sojuMove) endReturn(ctx context.Context, reason string, paused bool) error {
	_, err := w.bouncer.moveStep(ctx, func(ctx context.Context) (struct{}, error) {
		running, err := w.bouncer.running(w.network)
		if err != nil {
			return struct{}{}, err
		}
		if err := w.save(ctx, nil, func(move *history.MoveRecord) {
			move.State, move.Reason, move.Paused, move.Owed = domain.MoveFailed, reason, paused, move.Owed && paused
		}); err != nil {
			return struct{}{}, err
		}
		running.returning = nil
		w.bouncer.releaseSends(running)
		return struct{}{}, nil
	})
	return err
}
