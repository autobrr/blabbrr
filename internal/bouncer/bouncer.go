package bouncer

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"github.com/rs/zerolog"
	"golang.org/x/sync/singleflight"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/guard"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/hub"
	"github.com/s0up4200/blabbrr/internal/ircconn"
	"github.com/s0up4200/blabbrr/internal/mentions"
	"github.com/s0up4200/blabbrr/internal/replies"
)

var (
	ErrInvalid      = errors.New("bouncer: invalid request")
	ErrNotSendable  = errors.New("bouncer: this buffer does not take messages")
	ErrOffline      = errors.New("bouncer: the network is not connected")
	ErrStopped      = errors.New("bouncer: stopped")
	ErrPartialSend  = errors.New("bouncer: only part of the message was sent")
	ErrUnknownSlash = errors.New("bouncer: unknown command")
	ErrRefused      = errors.New("bouncer: the server refused the message")
)

const (
	disconnectedDetail = "disconnected"
	operationQueue     = 1024
	subscriberQueue    = 512
	sendTimeout        = 20 * time.Second
	addressedReplyAge  = 6 * time.Hour
	maxClientTagLength = 64
	maxTextLength      = 4000
)

type QuoteMode string

const (
	QuoteAuto   QuoteMode = "auto"
	QuoteAlways QuoteMode = "always"
	QuoteNever  QuoteMode = "never"
)

type SendRequest struct {
	Buffer    domain.BufferID
	Text      string
	ClientTag string
	ReplyTo   domain.MessageID
	Quote     QuoteMode
}

type ReplyPlan struct {
	Prefix string `json:"prefix"`
	Quoted bool   `json:"quoted"`
}

type Snapshot struct {
	Networks    []domain.NetworkStatus `json:"networks"`
	Buffers     []domain.Buffer        `json:"buffers"`
	Bookmarks   []domain.MessageID     `json:"bookmarks"`
	Head        domain.MessageID       `json:"head"`
	Preferences domain.Preferences     `json:"preferences"`
}

type Options struct {
	Timing   ircconn.Timing
	Icons    IconSource
	Previews PreviewSource
	Websites func(name, server string) string
}

type Bouncer struct {
	store    *history.Store
	reader   *history.Reader
	hub      *hub.Hub
	log      zerolog.Logger
	options  Options
	ops      chan func(context.Context)
	stopped  chan struct{}
	ready    chan struct{}
	sends    singleflight.Group
	rule     atomic.Pointer[mentions.Rule]
	prefs    atomic.Pointer[domain.Preferences]
	iconWake chan struct{}

	mu       guard.RWMutex
	networks map[domain.NetworkID]*network
	sites    map[string]domain.SiteIcon
	relays   map[relayKey]relayVerdict
}

type network struct {
	id         domain.NetworkID
	config     domain.NetworkConfig
	session    *ircconn.Session
	generation uint64
	position   int
	status     domain.NetworkStatus
	buffers    map[string]domain.BufferID
	site       string
	away       string
}

func New(store *history.Store, events *hub.Hub, log zerolog.Logger, options Options) *Bouncer {
	return &Bouncer{
		store:    store,
		reader:   store.Reader(),
		hub:      events,
		log:      log,
		options:  options,
		ops:      make(chan func(context.Context), operationQueue),
		stopped:  make(chan struct{}),
		ready:    make(chan struct{}),
		iconWake: make(chan struct{}, 1),
		networks: make(map[domain.NetworkID]*network),
		sites:    make(map[string]domain.SiteIcon),
		relays:   make(map[relayKey]relayVerdict),
	}
}

func (b *Bouncer) Run(ctx context.Context) error {
	defer close(b.stopped)
	defer b.stopSessions()
	if err := b.loadMentionWords(ctx); err != nil && ctx.Err() == nil {
		return err
	}
	if err := b.loadPreferences(ctx); err != nil && ctx.Err() == nil {
		return err
	}
	if err := b.loadSiteIcons(ctx); err != nil && ctx.Err() == nil {
		return err
	}
	if err := b.loadRelays(ctx); err != nil && ctx.Err() == nil {
		return err
	}
	close(b.ready)
	if err := b.startSavedNetworks(ctx); err != nil && ctx.Err() == nil {
		return err
	}
	if source := b.options.Icons; source != nil {
		go b.fetchIcons(ctx, source)
		go b.findUpstreams(ctx)
	}
	for {
		select {
		case <-ctx.Done():
			return nil
		case operation := <-b.ops:
			operation(ctx)
		}
	}
}

func (b *Bouncer) startSavedNetworks(ctx context.Context) error {
	saved, err := b.store.Networks(ctx)
	if err != nil {
		return err
	}
	for _, entry := range saved {
		if err := b.startNetwork(ctx, entry); err != nil {
			return err
		}
	}
	return nil
}

func (b *Bouncer) AddNetwork(ctx context.Context, config domain.NetworkConfig) (domain.NetworkStatus, error) {
	if strings.TrimSpace(config.Name) == "" || strings.TrimSpace(config.Address) == "" || strings.TrimSpace(config.Nick) == "" {
		return domain.NetworkStatus{}, fmt.Errorf("%w: a network needs a name, an address and a nick", ErrInvalid)
	}
	return perform(ctx, b, func(ctx context.Context) (domain.NetworkStatus, error) {
		if b.runs(config.Name) {
			return domain.NetworkStatus{}, fmt.Errorf("%w: a network named %q already runs", ErrInvalid, config.Name)
		}
		saved, err := b.store.SaveNetwork(ctx, config)
		if err != nil {
			return domain.NetworkStatus{}, err
		}
		if err := b.startNetwork(ctx, saved); err != nil {
			return domain.NetworkStatus{}, err
		}
		b.mu.RLock()
		defer b.mu.RUnlock()
		return b.networks[saved.ID].status, nil
	})
}

func (b *Bouncer) runs(name string) bool {
	b.mu.RLock()
	defer b.mu.RUnlock()
	for _, running := range b.networks {
		if strings.EqualFold(running.config.Name, name) {
			return true
		}
	}
	return false
}

func (b *Bouncer) Watch(ctx context.Context) (Snapshot, *hub.Subscription, error) {
	subscription := b.hub.Subscribe(subscriberQueue)
	snapshot, err := b.Snapshot(ctx)
	if err != nil {
		subscription.Close()
		return Snapshot{}, nil, err
	}
	return snapshot, subscription, nil
}

func (b *Bouncer) Snapshot(ctx context.Context) (Snapshot, error) {
	if err := b.settled(ctx); err != nil {
		return Snapshot{}, err
	}
	head, err := b.reader.Head(ctx)
	if err != nil {
		return Snapshot{}, err
	}
	buffers, err := b.reader.Buffers(ctx)
	if err != nil {
		return Snapshot{}, err
	}
	bookmarks, err := b.reader.Bookmarks(ctx)
	if err != nil {
		return Snapshot{}, err
	}
	snapshot := Snapshot{Networks: []domain.NetworkStatus{}, Buffers: buffers, Bookmarks: bookmarks, Head: head, Preferences: b.preferences()}
	if snapshot.Buffers == nil {
		snapshot.Buffers = []domain.Buffer{}
	}
	b.mu.RLock()
	defer b.mu.RUnlock()
	for _, running := range b.orderedLocked() {
		snapshot.Networks = append(snapshot.Networks, running.status)
	}
	return snapshot, nil
}

func (b *Bouncer) Members(ctx context.Context, buffer domain.BufferID) ([]domain.Member, error) {
	loaded, err := b.reader.Buffer(ctx, buffer)
	if err != nil {
		return nil, err
	}
	b.mu.RLock()
	defer b.mu.RUnlock()
	running, known := b.networks[loaded.Network]
	if !known || loaded.Kind != domain.BufferChannel || running.session == nil {
		return []domain.Member{}, nil
	}
	return running.session.Members(loaded.Name), nil
}

func (b *Bouncer) Bookmark(ctx context.Context, id domain.MessageID, saved bool) error {
	_, err := perform(ctx, b, func(ctx context.Context) (struct{}, error) {
		if err := b.store.Bookmark(ctx, id, saved); err != nil {
			return struct{}{}, err
		}
		message, err := b.reader.Message(ctx, id)
		if err != nil {
			return struct{}{}, err
		}
		b.hub.Publish(domain.MessagesRevised{Buffer: message.Buffer, Messages: []domain.Message{message}})
		return struct{}{}, nil
	})
	return err
}

func (b *Bouncer) SetRead(ctx context.Context, buffer domain.BufferID, change domain.ReadChange) (domain.ReadState, error) {
	return perform(ctx, b, func(ctx context.Context) (domain.ReadState, error) {
		state, err := b.store.SetRead(ctx, buffer, change)
		if err != nil {
			return domain.ReadState{}, err
		}
		b.hub.Publish(domain.ReadChanged{State: state})
		return state, nil
	})
}

func (b *Bouncer) MuteBuffer(ctx context.Context, buffer domain.BufferID, muted bool, minutes int) (domain.Buffer, error) {
	if minutes < 0 || minutes > 24*60 || (!muted && minutes != 0) {
		return domain.Buffer{}, fmt.Errorf("%w: choose a mute duration up to 24 hours", ErrInvalid)
	}
	return perform(ctx, b, func(ctx context.Context) (domain.Buffer, error) {
		var until domain.UnixMilli
		if minutes > 0 {
			until = domain.UnixMilli(time.Now().Add(time.Duration(minutes) * time.Minute).UnixMilli())
		}
		changed, err := b.store.MuteBuffer(ctx, buffer, muted && minutes == 0, until)
		if err != nil {
			return domain.Buffer{}, err
		}
		b.hub.Publish(domain.BufferChanged{Buffer: changed})
		return changed, nil
	})
}

type NetworkMute struct {
	Network domain.NetworkStatus `json:"network"`
	Buffers []domain.Buffer      `json:"buffers"`
}

func (b *Bouncer) MuteNetwork(ctx context.Context, id domain.NetworkID, muted bool) (NetworkMute, error) {
	return perform(ctx, b, func(ctx context.Context) (NetworkMute, error) {
		running, err := b.running(id)
		if err != nil {
			return NetworkMute{}, err
		}
		buffers, err := b.store.MuteNetwork(ctx, id, muted)
		if err != nil {
			return NetworkMute{}, err
		}
		b.mu.Lock()
		running.status.Muted = muted
		running.status.Revision++
		status := running.status
		b.mu.Unlock()
		events := make([]domain.Event, 0, len(buffers)+1)
		events = append(events, domain.NetworkChanged{Status: status})
		for _, buffer := range buffers {
			events = append(events, domain.BufferChanged{Buffer: buffer})
		}
		b.hub.Publish(events...)
		return NetworkMute{Network: status, Buffers: buffers}, nil
	})
}

func (b *Bouncer) PlanReply(ctx context.Context, target domain.MessageID, mode QuoteMode) (ReplyPlan, error) {
	message, err := b.reader.Message(ctx, target)
	if err != nil {
		return ReplyPlan{}, err
	}
	return b.planReply(ctx, message, mode)
}

func (b *Bouncer) planReply(ctx context.Context, target domain.Message, mode QuoteMode) (ReplyPlan, error) {
	quoted := mode == QuoteAlways
	if mode == QuoteAuto || mode == "" {
		messages, err := b.reader.Distance(ctx, target, replies.FarMessages)
		if err != nil {
			return ReplyPlan{}, err
		}
		age := time.Since(time.UnixMilli(int64(target.Time)))
		quoted = replies.Distance{Messages: messages, Age: age}.Far()
	}
	prefix := replies.Prefix(replies.Target{Nick: target.Nick, Text: target.Text}, quoted)
	return ReplyPlan{Prefix: prefix, Quoted: quoted && strings.Contains(prefix, `"`)}, nil
}

func (b *Bouncer) startNetwork(ctx context.Context, saved domain.Network) error {
	running := &network{
		id:       saved.ID,
		config:   saved.Config,
		position: saved.Position,
		buffers:  make(map[string]domain.BufferID),
		status:   domain.NetworkStatus{ID: saved.ID, Name: saved.Config.Name, Phase: domain.PhaseConnecting, Nick: saved.Config.Nick, Muted: saved.Muted},
	}
	var created []domain.Event
	ensure := func(name string, kind domain.BufferKind, muted bool) error {
		buffer, isNew, err := b.store.EnsureBuffer(ctx, saved.ID, name, kind, muted)
		if err != nil {
			return err
		}
		running.buffers[domain.Fold(name)] = buffer.ID
		if isNew {
			created = append(created, domain.BufferChanged{Buffer: buffer})
		}
		return nil
	}
	if err := ensure(domain.ServerBufferName, domain.BufferServer, false); err != nil {
		return err
	}
	for _, channel := range saved.Config.Channels {
		if err := ensure(channel.Name, domain.BufferChannel, channel.Muted); err != nil {
			return err
		}
	}
	channels := channelsOf(saved.Config)
	b.mu.Lock()
	b.dressLocked(running)
	b.networks[saved.ID] = running
	b.mu.Unlock()
	b.hub.Publish(created...)
	b.wakeIcons()
	if saved.Config.Disabled {
		b.settle(running, domain.PhaseStopped, disconnectedDetail)
		return nil
	}
	b.connect(ctx, running, channels)
	b.log.Info().Str("network", saved.Config.Name).Str("address", saved.Config.Address).Msg("network started")
	return nil
}

func (b *Bouncer) connect(ctx context.Context, running *network, channels []ircconn.Channel) {
	b.mu.Lock()
	running.generation++
	generation := running.generation
	config, away := running.config, running.away
	b.mu.Unlock()
	sink := networkSink{bouncer: b, ctx: ctx, id: running.id, generation: generation}
	session := ircconn.Start(ctx, ircconn.Config{
		Address:         config.Address,
		TLS:             config.TLS,
		Nick:            config.Nick,
		Account:         config.Account,
		AccountPassword: config.Secrets.AccountPassword,
		ServerPassword:  config.Secrets.ServerPassword,
		InviteCommands:  config.Secrets.InviteCommands,
		OnceCommands:    config.Secrets.OnceCommands,
		OnceSent:        sink.onceSent,
		Channels:        channels,
		Ignored:         config.Ignored,
		Away:            away,
		Timing:          b.options.Timing,
	}, sink)
	b.mu.Lock()
	running.session = session
	b.mu.Unlock()
	b.settle(running, domain.PhaseConnecting, "")
}

func (b *Bouncer) disconnect(running *network) {
	b.mu.Lock()
	session := running.session
	running.session = nil
	running.generation++
	b.mu.Unlock()
	if session != nil {
		go session.Stop()
	}
}

func (b *Bouncer) settle(running *network, phase domain.NetworkPhase, detail string) {
	b.mu.Lock()
	running.status.Phase = phase
	running.status.Detail = detail
	running.status.Nick = running.config.Nick
	running.status.Revision++
	status := running.status
	b.mu.Unlock()
	b.hub.Publish(domain.NetworkChanged{Status: status})
}

func channelsOf(config domain.NetworkConfig) []ircconn.Channel {
	channels := make([]ircconn.Channel, 0, len(config.Channels))
	for _, channel := range config.Channels {
		channels = append(channels, ircconn.Channel{Name: channel.Name, Key: config.Secrets.ChannelKeys[channel.Name]})
	}
	return channels
}

func (b *Bouncer) stopSessions() {
	b.mu.RLock()
	sessions := make([]*ircconn.Session, 0, len(b.networks))
	for _, running := range b.networks {
		if running.session != nil {
			sessions = append(sessions, running.session)
		}
	}
	b.mu.RUnlock()
	for _, session := range sessions {
		session.Stop()
	}
}

func (b *Bouncer) enqueue(ctx context.Context, operation func(context.Context)) error {
	select {
	case b.ops <- operation:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-b.stopped:
		return ErrStopped
	}
}

type outcome[T any] struct {
	value T
	err   error
}

func (b *Bouncer) settled(ctx context.Context) error {
	select {
	case <-b.ready:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-b.stopped:
		return ErrStopped
	}
}

func perform[T any](ctx context.Context, b *Bouncer, work func(context.Context) (T, error)) (T, error) {
	done := make(chan outcome[T], 1)
	err := b.enqueue(ctx, func(runCtx context.Context) {
		value, err := work(runCtx)
		select {
		case done <- outcome[T]{value: value, err: err}:
		default:
		}
	})
	if err != nil {
		var zero T
		return zero, err
	}
	select {
	case result := <-done:
		return result.value, result.err
	case <-ctx.Done():
		var zero T
		return zero, ctx.Err()
	case <-b.stopped:
		var zero T
		return zero, ErrStopped
	}
}

type networkSink struct {
	bouncer    *Bouncer
	ctx        context.Context
	id         domain.NetworkID
	generation uint64
}

func (s networkSink) Status(status ircconn.Status) {
	err := s.bouncer.enqueue(s.ctx, func(context.Context) { s.bouncer.applyStatus(s.id, s.generation, status) })
	if err != nil {
		s.bouncer.log.Debug().Err(err).Msg("dropped a network status after shutdown")
	}
}

func (s networkSink) Members(channel string) {
	err := s.bouncer.enqueue(s.ctx, func(context.Context) { s.bouncer.membersChanged(s.id, channel) })
	if err != nil {
		s.bouncer.log.Debug().Err(err).Msg("dropped a member change after shutdown")
	}
}

func (b *Bouncer) membersChanged(id domain.NetworkID, channel string) {
	b.mu.RLock()
	running, known := b.networks[id]
	b.mu.RUnlock()
	if !known {
		return
	}
	if buffer, cached := running.buffers[domain.Fold(channel)]; cached {
		b.hub.Publish(domain.MembersChanged{Buffer: buffer})
	}
}

func (s networkSink) Line(line ircconn.Line) {
	err := s.bouncer.enqueue(s.ctx, func(ctx context.Context) {
		if !s.bouncer.knows(s.id) {
			return
		}
		if _, err := s.bouncer.ingest(ctx, s.id, line, "", 0); err != nil {
			s.bouncer.log.Error().Err(err).Str("target", line.Target).Msg("could not store an incoming line")
		}
	})
	if err != nil {
		s.bouncer.log.Debug().Err(err).Msg("dropped an incoming line after shutdown")
	}
}

func (s networkSink) onceSent() {
	err := s.bouncer.enqueue(s.ctx, func(ctx context.Context) { s.bouncer.forgetOnce(ctx, s.id) })
	if err != nil {
		s.bouncer.log.Debug().Err(err).Msg("kept the one-time commands after shutdown")
	}
}

func (b *Bouncer) forgetOnce(ctx context.Context, id domain.NetworkID) {
	running, err := b.running(id)
	if err != nil {
		return
	}
	config := b.configOf(running)
	if len(config.Secrets.OnceCommands) == 0 {
		return
	}
	config.Secrets.OnceCommands = nil
	if err := b.save(ctx, running, config); err != nil {
		b.log.Error().Err(err).Int64("network", int64(id)).Msg("could not forget the one-time commands; they go out again on the next sign-in")
	}
}

func (b *Bouncer) knows(id domain.NetworkID) bool {
	b.mu.RLock()
	defer b.mu.RUnlock()
	_, known := b.networks[id]
	return known
}

func (b *Bouncer) applyStatus(id domain.NetworkID, generation uint64, status ircconn.Status) {
	b.mu.Lock()
	running, known := b.networks[id]
	if !known || running.generation != generation {
		b.mu.Unlock()
		return
	}
	running.status.Phase = status.Phase
	running.status.Detail = status.Detail
	if status.Nick != "" {
		running.status.Nick = status.Nick
	}
	running.status.Revision++
	published := running.status
	b.mu.Unlock()
	b.hub.Publish(domain.NetworkChanged{Status: published})
}

func (b *Bouncer) ingest(ctx context.Context, id domain.NetworkID, line ircconn.Line, clientTag string, replyTo domain.MessageID) (domain.Message, error) {
	b.mu.RLock()
	running, known := b.networks[id]
	b.mu.RUnlock()
	if !known {
		return domain.Message{}, fmt.Errorf("%w: unknown network %d", ErrInvalid, id)
	}
	bufferID, name, kind, err := b.bufferFor(ctx, running, line.Target)
	if err != nil {
		return domain.Message{}, err
	}
	b.mu.RLock()
	ownNick := running.status.Nick
	b.mu.RUnlock()
	relayed := b.relayed(ctx, bufferID, name, line)
	said := line
	said.Text = line.Text[relayed.Cut:]
	reply := replyTarget(said, kind, replyTo)
	if reply.Lead > 0 {
		reply.Lead += relayed.Cut
	}
	draft := history.Draft{
		Buffer:    bufferID,
		Time:      domain.UnixMilli(line.Time.UnixMilli()),
		Kind:      line.Kind,
		Nick:      line.Nick,
		Text:      line.Text,
		Style:     line.Style,
		Role:      line.Role,
		Self:      line.Self,
		MsgID:     line.MsgID,
		ClientTag: clientTag,
		Highlight: !line.Self && !line.Quiet && line.Kind.Conversational() && (kind == domain.BufferQuery || b.pings(said.Text, ownNick)) && !sameNick(relayed.Speaker, ownNick),
		Reply:     reply,
		Speaker:   relayed.Speaker,
		Cut:       relayed.Cut,
	}
	stored, err := b.store.Append(ctx, draft)
	if err != nil {
		return domain.Message{}, err
	}
	b.hub.Publish(domain.MessageAppended{Message: stored[0]})
	return stored[0], nil
}

func (b *Bouncer) bufferFor(ctx context.Context, running *network, target string) (domain.BufferID, string, domain.BufferKind, error) {
	name, kind := domain.ServerBufferName, domain.BufferServer
	switch {
	case domain.IsChannelName(target):
		name, kind = target, domain.BufferChannel
	case target != "":
		name, kind = target, domain.BufferQuery
	}
	if bufferID, cached := running.buffers[domain.Fold(name)]; cached {
		return bufferID, name, kind, nil
	}
	buffer, changed, err := b.store.EnsureBuffer(ctx, running.id, name, kind, false)
	if err != nil {
		return 0, "", "", err
	}
	if kind == domain.BufferQuery && buffer.Closed {
		buffer, err = b.store.SetBufferClosed(ctx, buffer.ID, false)
		if err != nil {
			return 0, "", "", err
		}
		changed = true
	}
	running.buffers[domain.Fold(name)] = buffer.ID
	if changed {
		b.hub.Publish(domain.BufferChanged{Buffer: buffer})
	}
	return buffer.ID, name, kind, nil
}

func sameNick(speaker, own string) bool {
	return speaker != "" && domain.Fold(speaker) == domain.Fold(own)
}

func replyTarget(line ircconn.Line, kind domain.BufferKind, explicit domain.MessageID) history.ReplyTarget {
	lead := len(line.Text) - len(replies.Body(line.Text))
	switch {
	case explicit != 0:
		return history.ReplyTarget{ID: explicit, Lead: lead}
	case line.ReplyTo != "":
		return history.ReplyTarget{MsgID: line.ReplyTo, Lead: lead}
	case kind != domain.BufferChannel || !line.Kind.Conversational():
		return history.ReplyTarget{}
	}
	reference, ok := replies.Detect(line.Text)
	if !ok {
		return history.ReplyTarget{}
	}
	return history.ReplyTarget{Nick: reference.Nick, QuotePrefix: reference.QuotePrefix, Within: addressedReplyAge, Lead: lead}
}
