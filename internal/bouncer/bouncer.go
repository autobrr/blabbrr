package bouncer

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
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

const audienceUnknown = "You can’t reply because soju didn’t save who could read this message. You can still write a new message."

var (
	ErrInvalid     = errors.New("bouncer: invalid request")
	ErrConflict    = errors.New("bouncer: another device saved first")
	ErrNotSendable = errors.New("bouncer: this buffer does not take messages")
	ErrOffline     = errors.New("bouncer: the network is not connected")
	ErrStopped     = errors.New("bouncer: stopped")
	ErrPartialSend = errors.New("bouncer: only part of the message was sent")
	ErrRefused     = errors.New("bouncer: the server refused the message")

	ErrAudienceUnknown = fmt.Errorf("%w: %s", ErrInvalid, audienceUnknown)
)

const (
	disconnectedDetail = "disconnected"
	operationQueue     = 1024
	subscriberQueue    = 4096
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
	ConfirmAutobrr history.AutobrrRevision
	Follow         bool
	Buffer         domain.BufferID
	Text           string
	ClientTag      string
	ReplyTo        domain.MessageID
	Quote          QuoteMode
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
	SojuJobs    []domain.SojuJob       `json:"sojuJobs"`
	SojuMoves   []domain.SojuMove      `json:"sojuMoves"`

	Order domain.ConversationsOrdered `json:"order"`
}

type Options struct {
	Autobrr         bool
	Timing          ircconn.Timing
	RefusedJoinWait time.Duration
	SojuPatience    time.Duration
	SojuHold        time.Duration
	Move            MoveTiming
	Icons           IconSource
	Previews        PreviewSource
	Websites        func(name, server string) string
	InviteEditor    func(domain.NetworkConfig) domain.NetworkConfig
}

type Bouncer struct {
	logging         history.Logging
	moves           []moveReview
	moving          atomic.Bool
	ingestStats     ingestion
	maintenanceWake chan struct{}
	retention       []pendingRetention
	previewSlot     chan struct{}
	cleanup         manualCleanup
	store           *history.Store
	reader          *history.Reader
	hub             *hub.Hub
	log             zerolog.Logger
	options         Options
	ops             chan operation
	submitting      guard.RWMutex
	draining        chan struct{}
	stopped         chan struct{}
	ready           chan struct{}
	sends           singleflight.Group
	follows         singleflight.Group
	rule            atomic.Pointer[mentions.Rule]
	prefs           atomic.Pointer[domain.Preferences]
	iconWake        chan struct{}
	sojuWake        chan struct{}
	intake          intake
	catchUps        sync.WaitGroup

	mu         guard.RWMutex
	networks   map[domain.NetworkID]*network
	sites      map[string]domain.SiteIcon
	relays     map[relayKey]relayVerdict
	presence   presence
	autoAway   domain.AutoAway
	awayTokens uint64
	// life is the context of Run, for away changes that no request asked for.
	life context.Context
}

type network struct {
	edit        uint64
	live        liveNetwork
	id          domain.NetworkID
	config      domain.NetworkConfig
	session     *ircconn.Session
	catchUp     *catchUp
	generation  uint64
	sendingOnce bool
	// held is closed when sending may go on. It is nil while nothing holds the sends back.
	held    chan struct{}
	sending int
	// returning is set while soju takes the network back. A value ends the wait before the next attempt.
	returning chan struct{}
	// directWaits is set while messages from the direct connection wait for the last ones from soju.
	directWaits bool
	position    int
	status      domain.NetworkStatus
	buffers     map[string]domain.BufferID
	// leaving holds the channels we sent a PART for that the network has not
	// answered yet, by folded name.
	leaving   map[string]departure
	site      string
	awaySlot  chan struct{}
	awayState awayState
	// applied is the away message the server has, as far as blabbrr knows.
	applied string
}

func New(store *history.Store, events *hub.Hub, log zerolog.Logger, options Options) *Bouncer {
	return &Bouncer{
		maintenanceWake: make(chan struct{}, 1),
		previewSlot:     make(chan struct{}, 1),
		store:           store,
		reader:          store.Reader(),
		hub:             events,
		log:             log,
		options:         options,
		ops:             make(chan operation, operationQueue),
		draining:        make(chan struct{}),
		stopped:         make(chan struct{}),
		ready:           make(chan struct{}),
		iconWake:        make(chan struct{}, 1),
		sojuWake:        make(chan struct{}, 1),
		networks:        make(map[domain.NetworkID]*network),
		sites:           make(map[string]domain.SiteIcon),
		relays:          make(map[relayKey]relayVerdict),
	}
}

func (b *Bouncer) Run(ctx context.Context) error {
	defer b.catchUps.Wait()
	defer b.eachCatchUp((*catchUp).stop)
	defer close(b.stopped)
	defer b.stopSessions()
	defer b.cleanup.worker.Wait()
	b.mu.Lock()
	b.life = ctx
	b.mu.Unlock()
	if err := b.loadMentionWords(ctx); err != nil && ctx.Err() == nil {
		return err
	}
	if err := b.loadPreferences(ctx); err != nil && ctx.Err() == nil {
		return err
	}
	if err := b.loadAutoAway(ctx); err != nil && ctx.Err() == nil {
		return err
	}
	if err := b.loadSiteIcons(ctx); err != nil && ctx.Err() == nil {
		return err
	}
	if err := b.loadRelays(ctx); err != nil && ctx.Err() == nil {
		return err
	}
	logging, err := b.reader.Logging(ctx)
	if err != nil && ctx.Err() == nil {
		return err
	}
	b.logging = logging
	if err := b.startSavedNetworks(ctx); err != nil && ctx.Err() == nil {
		return err
	}
	close(b.ready)
	if source := b.options.Icons; source != nil {
		go b.fetchIcons(ctx, source)
		go b.findUpstreams(ctx)
	}
	var importing sync.WaitGroup
	defer importing.Wait()
	importing.Go(func() { b.runSoju(ctx) })
	return b.process(ctx)
}

func (b *Bouncer) startSavedNetworks(ctx context.Context) error {
	saved, err := b.store.Networks(ctx)
	if err != nil {
		return err
	}
	moves, err := b.reader.SojuMoves(ctx)
	if err != nil {
		return err
	}
	held := make(map[domain.NetworkID]domain.SojuMoveState, len(moves))
	for _, move := range moves {
		held[move.Network] = move.State
	}
	for _, entry := range saved {
		if err := b.startNetwork(ctx, entry, held[entry.ID]); err != nil {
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
		pins, err := domain.CertificatePins(config.Pins, config.TLS)
		if err != nil {
			return domain.NetworkStatus{}, fmt.Errorf("%w: %w", ErrInvalid, err)
		}
		config.Pins = pins
		if b.runs(config.Name) {
			return domain.NetworkStatus{}, fmt.Errorf("%w: a network named %q already runs", ErrInvalid, config.Name)
		}
		saved, err := b.store.SaveNetwork(ctx, config)
		if err != nil {
			return domain.NetworkStatus{}, err
		}
		if err := b.startNetwork(ctx, saved, ""); err != nil {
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

// Watch subscribes to events without counting as an attached client.
// Client-facing streams should call Attach separately so background
// watchers do not keep automatic away from activating.
func (b *Bouncer) Watch(ctx context.Context) (Snapshot, *hub.Subscription, error) {
	subscription := b.hub.SubscribeTo(subscriberQueue, exceptPeople)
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
	jobs, err := b.reader.SojuJobs(ctx)
	if err != nil {
		return Snapshot{}, err
	}
	moves, err := b.reader.SojuMoves(ctx)
	if err != nil {
		return Snapshot{}, err
	}
	saved, err := b.reader.Arrangement(ctx)
	if err != nil {
		return Snapshot{}, err
	}
	saved.Place(buffers)
	snapshot := Snapshot{Networks: []domain.NetworkStatus{}, Buffers: buffers, Bookmarks: bookmarks, Head: head, Preferences: b.preferences(), SojuJobs: jobs, SojuMoves: make([]domain.SojuMove, 0, len(moves)), Order: saved.Order}
	for _, move := range moves {
		snapshot.SojuMoves = append(snapshot.SojuMoves, move.SojuMove)
	}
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

func (b *Bouncer) InlineNicks(ctx context.Context, buffer domain.BufferID, messages []domain.Message) []string {
	if len(messages) == 0 {
		return nil
	}
	room, err := b.reader.BufferMeta(ctx, buffer)
	if err != nil || room.Kind != domain.BufferChannel || room.Closed {
		return nil
	}
	session, err := b.sessionOf(room.Network)
	if err != nil {
		return nil
	}
	return session.InlineNicks(room.Name, messages)
}

func (b *Bouncer) Members(ctx context.Context, buffer domain.BufferID) ([]domain.Member, error) {
	members, _, err := b.Roster(ctx, buffer)
	return members, err
}

// Roster returns the members of a channel and whether they are the full list
// the server sent after the join, rather than only who joined since.
func (b *Bouncer) Roster(ctx context.Context, buffer domain.BufferID) ([]domain.Member, bool, error) {
	loaded, err := b.reader.BufferMeta(ctx, buffer)
	if err != nil {
		return nil, false, err
	}
	b.mu.RLock()
	defer b.mu.RUnlock()
	running, known := b.networks[loaded.Network]
	if !known || loaded.Kind != domain.BufferChannel || running.session == nil {
		return []domain.Member{}, false, nil
	}
	return running.session.Members(loaded.Name), running.session.MembersListed(loaded.Name), nil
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
		return b.publishRoom(ctx, changed), nil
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
		b.place(ctx, buffers)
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
	if message.AudienceUnknown {
		return ReplyPlan{}, ErrAudienceUnknown
	}
	buffer, err := b.reader.BufferMeta(ctx, message.Buffer)
	if err != nil {
		return ReplyPlan{}, err
	}
	said, _ := answered(message, buffer.Name, b.ranks(buffer.Network))
	return b.planReply(ctx, message, said, mode)
}

func (b *Bouncer) ranks(network domain.NetworkID) string {
	b.mu.RLock()
	var session *ircconn.Session
	if running := b.networks[network]; running != nil {
		session = running.session
	}
	b.mu.RUnlock()
	if session == nil {
		return ""
	}
	return session.Ranks()
}

func answered(message domain.Message, channel, ranks string) (said replies.Target, recipient string) {
	said = replies.Target{Nick: message.Nick, Text: message.Text}
	ranked, name := rankTarget(message.Text, knownRanks+ranks)
	if ranked == "" || domain.Fold(name) != domain.Fold(channel) {
		return said, channel
	}
	said.Text = strings.TrimPrefix(said.Text, ranked+": ")
	return said, ranked
}

func (b *Bouncer) planReply(ctx context.Context, target domain.Message, said replies.Target, mode QuoteMode) (ReplyPlan, error) {
	quoted := mode == QuoteAlways
	if mode == QuoteAuto || mode == "" {
		messages, err := b.reader.Distance(ctx, target, replies.FarMessages)
		if err != nil {
			return ReplyPlan{}, err
		}
		age := time.Since(time.UnixMilli(int64(target.Time)))
		quoted = replies.Distance{Messages: messages, Age: age}.Far()
	}
	prefix := replies.Prefix(said, quoted)
	return ReplyPlan{Prefix: prefix, Quoted: quoted && strings.Contains(prefix, `"`)}, nil
}

func newNetwork(saved domain.Network) *network {
	return &network{
		id:       saved.ID,
		config:   saved.Config,
		position: saved.Position,
		buffers:  make(map[string]domain.BufferID),
		awaySlot: make(chan struct{}, 1),
		status:   domain.NetworkStatus{ID: saved.ID, Name: saved.Config.Name, Phase: domain.PhaseConnecting, Nick: saved.Config.Nick, Muted: saved.Muted},
	}
}

func (b *Bouncer) startNetwork(ctx context.Context, saved domain.Network, moving domain.SojuMoveState) error {
	running := newNetwork(saved)
	if moving.Holds() {
		running.held = make(chan struct{})
	}
	if moving == domain.MoveReturning {
		running.returning = make(chan struct{}, 1)
	}
	var created []domain.Buffer
	ensure := func(name string, kind domain.BufferKind, muted bool) error {
		buffer, isNew, err := b.store.EnsureBuffer(ctx, saved.ID, name, kind, muted)
		if err != nil {
			return err
		}
		running.buffers[domain.Fold(name)] = buffer.ID
		if isNew {
			created = append(created, buffer)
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
	b.awayEventLocked(running, awayEvent{kind: awayClients, clients: b.presence.on(saved.ID)})
	b.mu.Unlock()
	b.publishRooms(ctx, created...)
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
	config, away := running.config, b.upstreamAwayLocked(running)
	running.applied = away
	b.mu.Unlock()
	for _, field := range []domain.SecretField{domain.SecretAccountPassword, domain.SecretServerPassword} {
		if !config.Secrets.Readable(field) {
			b.settle(running, domain.PhaseStopped, "blabbrr cannot read "+field.Describe()+" with the current encryption key. Restore the key file, or enter the password again in Edit network.")
			return
		}
	}
	_, _, soju := sojuBinding(config)
	if soju {
		ctx = context.WithoutCancel(ctx)
	}
	sink := networkSink{bouncer: b, ctx: ctx, id: running.id, generation: generation, catchUp: b.catchUpWith(ctx, running, config)}
	connection := b.connection(config, channels, away, func(support ircconn.Support) {
		sink.enqueue(func(_ context.Context, r *network) { r.live.support(support) })
	})
	connection.Receipts = soju
	if running.catchUp != nil {
		connection.OnRegistered, connection.OnHidden = sink.registered, sink.hidden
	}
	connection.BeginOnce, connection.OnceSent = sink.beginOnce, sink.onceSent
	session := ircconn.Start(ctx, connection, sink)
	b.mu.Lock()
	running.session = session
	b.mu.Unlock()
	b.settle(running, domain.PhaseConnecting, "")
}

func (b *Bouncer) connection(config domain.NetworkConfig, channels []ircconn.Channel, away string, onSupport func(ircconn.Support)) ircconn.Config {
	invites, problems := config.InviteLines(false)
	once, onceProblems := config.InviteBatch(true)
	problems = append(problems, onceProblems...)
	for _, channel := range config.Channels {
		if field := domain.ChannelKeyField(channel.Name); !config.Secrets.Readable(field) {
			problems = append(problems, "blabbrr cannot read "+field.Describe()+" with the current encryption key. Join the channel with its key again to save it.")
		}
	}
	connection := ircconn.Config{
		OnMissedEcho: func() {
			b.log.Warn().Str("network", config.Name).Msg("send timed out after a matching message from this nick went unclaimed")
		},
		Username: config.Username, Realname: config.Realname, RequireSASL: config.FromSoju != "" && config.Account != "" && config.Secrets.AccountPassword != "",
		Address:         config.Address,
		TLS:             config.TLS,
		Pins:            config.Pins,
		Nick:            config.Nick,
		Account:         config.Account,
		AccountPassword: config.Secrets.AccountPassword,
		ServerPassword:  config.Secrets.ServerPassword,
		InviteCommands:  invites,
		OnceCommands:    once,
		Problems:        problems,
		Channels:        channels,
		Ignored:         config.Ignored,
		Away:            away,
		Timing:          b.options.Timing,
	}
	if _, _, soju := sojuBinding(config); b.options.Autobrr && !soju && config.Upstream == "" {
		connection.Live = true
		connection.OnSupport = onSupport
	}
	if config.OnConnect.Enabled {
		commands, err := ircconn.PrepareOnConnect(config)
		if err != nil {
			connection.Problems = append(connection.Problems, err.Error())
		} else {
			connection.OnConnect = commands
		}
	}
	return connection
}

func (b *Bouncer) disconnect(running *network) {
	running.catchUp.stop()
	running.catchUp = nil
	running.live.reset()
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
	running.status.Connection, running.status.Operator = "", false
	running.status.Phase = phase
	running.status.Detail = detail
	running.status.Untrusted = ""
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
		running.live.reset()
		if running.session != nil {
			sessions = append(sessions, running.session)
		}
	}
	b.mu.RUnlock()
	var stopping sync.WaitGroup
	for _, session := range sessions {
		stopping.Go(session.Stop)
	}
	stopping.Wait()
}

func (b *Bouncer) hearSojuOut(ctx context.Context) <-chan struct{} {
	sessions := make(map[domain.NetworkID]*ircconn.Session)
	held := make(map[domain.NetworkID]<-chan struct{})
	b.mu.RLock()
	for id, running := range b.networks {
		if _, _, soju := sojuBinding(running.config); soju && running.session != nil {
			sessions[id] = running.session
			held[id] = running.catchUp.held()
		}
	}
	b.mu.RUnlock()
	if len(sessions) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, sojuGoodbye)
	var hearing sync.WaitGroup
	for id, session := range sessions {
		hearing.Go(func() {
			awaitHeld(ctx, held[id])
			_ = b.queue(ctx, operation{finish: true, run: func(context.Context) {
				if running, err := b.running(id); err == nil {
					running.catchUp.close()
				}
			}})
			if err := session.HearOut(ctx); err != nil && !errors.Is(err, ircconn.ErrOffline) {
				b.log.Warn().Err(err).Int64("network", int64(id)).Msg("stopped before soju had handed over everything")
			}
		})
	}
	heard := make(chan struct{})
	go func() {
		defer close(heard)
		defer cancel()
		hearing.Wait()
	}()
	return heard
}

func (b *Bouncer) enqueue(ctx context.Context, run func(context.Context)) error {
	return b.queue(ctx, operation{run: run})
}

func (b *Bouncer) queue(ctx context.Context, operation operation) error {
	b.submitting.RLock()
	defer b.submitting.RUnlock()
	select {
	case <-b.draining:
		return ErrStopped
	case <-b.stopped:
		return ErrStopped
	default:
	}
	select {
	case <-b.draining:
		return ErrStopped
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
	return submit(ctx, b, operation{}, work)
}

func finish[T any](ctx context.Context, b *Bouncer, work func(context.Context) (T, error)) (T, error) {
	return submit(ctx, b, operation{finish: true}, work)
}

func submit[T any](ctx context.Context, b *Bouncer, op operation, work func(context.Context) (T, error)) (T, error) {
	return enlist(ctx, b, op, work)()
}

// enlist gives work its place in the queue. The function it returns waits for the outcome.
func enlist[T any](ctx context.Context, b *Bouncer, op operation, work func(context.Context) (T, error)) (wait func() (T, error)) {
	done := make(chan outcome[T], 1)
	answer := func(value T, err error) {
		select {
		case done <- outcome[T]{value: value, err: err}:
		default:
		}
	}
	op.run = func(ctx context.Context) { answer(work(ctx)) }
	op.refuse = func() {
		var zero T
		answer(zero, ErrStopped)
	}
	err := b.queue(ctx, op)
	if err == nil && op.line != nil && op.line.Queued != nil {
		op.line.Queued()
	}
	return func() (T, error) {
		var zero T
		if err != nil {
			return zero, err
		}
		select {
		case result := <-done:
			return result.value, result.err
		case <-ctx.Done():
			return zero, ctx.Err()
		case <-b.stopped:
			return zero, ErrStopped
		}
	}
}

type networkSink struct {
	bouncer    *Bouncer
	ctx        context.Context
	id         domain.NetworkID
	generation uint64
	catchUp    *catchUp
}

func (b *Bouncer) currentNetwork(id domain.NetworkID, generation uint64) *network {
	b.mu.RLock()
	defer b.mu.RUnlock()
	running := b.networks[id]
	if running == nil || running.generation != generation {
		return nil
	}
	return running
}

func (s networkSink) enqueue(update func(context.Context, *network)) {
	err := s.bouncer.queue(s.ctx, operation{network: s.id, generation: s.generation, update: update})
	if err != nil {
		s.bouncer.log.Debug().Err(err).Msg("dropped a network event after shutdown")
	}
}

func (s networkSink) Status(status ircconn.Status) {
	s.enqueue(func(_ context.Context, running *network) { s.bouncer.applyStatus(running, status) })
}

func (s networkSink) Members(channel string, change domain.NickChange) {
	err := s.bouncer.queue(s.ctx, operation{network: s.id, generation: s.generation, members: &membership{channel: channel, change: change}})
	if err != nil {
		s.bouncer.log.Debug().Err(err).Msg("dropped a member change after shutdown")
	}
}

// Person publishes the change in order with the lines around it, such as
// the JOIN that came before.
func (s networkSink) Person(change domain.PersonChange) {
	s.enqueue(func(context.Context, *network) {
		s.bouncer.hub.Publish(domain.PersonChanged{Network: s.id, Change: change})
	})
}

func (s networkSink) registered(generation uint64, history bool) {
	s.enqueue(func(ctx context.Context, _ *network) { s.catchUp.registered(ctx, generation, history) })
}

func (s networkSink) hidden(target, text string, at time.Time) {
	s.enqueue(func(context.Context, *network) {
		s.catchUp.hides(target, history.HiddenMessage{At: domain.UnixMilli(at.UnixMilli()), Length: len(text)})
	})
}

func (s networkSink) Line(line ircconn.Line) {
	s.catchUp.follow(&line)
	err := s.bouncer.queue(s.ctx, operation{network: s.id, generation: s.generation, line: &line})
	if err != nil {
		s.bouncer.log.Debug().Err(err).Msg("dropped an incoming line after shutdown")
	}
}

// Order the start and completion with network edits on the bouncer queue.
// The IRC session does the actual writes without holding the queue or a lock.
func (s networkSink) beginOnce() bool {
	allowed, err := perform(s.ctx, s.bouncer, func(context.Context) (bool, error) {
		running := s.bouncer.currentNetwork(s.id, s.generation)
		if running == nil || running.sendingOnce {
			return false, nil
		}
		running.sendingOnce = true
		return true, nil
	})
	return err == nil && allowed
}

func (s networkSink) onceSent(ids []string) {
	s.enqueue(func(ctx context.Context, running *network) {
		running.sendingOnce = false
		if len(ids) != 0 {
			s.bouncer.forgetOnce(ctx, running, ids)
		}
	})
}

func (b *Bouncer) forgetOnce(ctx context.Context, running *network, ids []string) {
	sentIDs := make(map[string]bool, len(ids))
	for _, id := range ids {
		sentIDs[id] = true
	}
	config := b.configOf(running)
	sent := func(invite domain.InviteCommand) bool { return invite.Once && sentIDs[invite.ID] }
	if !slices.ContainsFunc(config.Invites, sent) {
		return
	}
	config.Invites = slices.DeleteFunc(slices.Clone(config.Invites), sent)
	config.PruneInvites()
	if err := b.save(ctx, running, config); err != nil {
		b.log.Error().Err(err).Int64("network", int64(running.id)).Msg("could not forget the one-time commands; they go out again on the next sign-in")
	}
}

func (b *Bouncer) applyStatus(running *network, status ircconn.Status) {
	if status.Phase != domain.PhaseReady && status.Phase != domain.PhaseJoining {
		running.live.reset()
		clear(running.leaving)
	}
	b.mu.Lock()
	running.status.Connection, running.status.Operator = status.Connection, status.Operator
	running.status.Phase = status.Phase
	running.status.Detail = status.Detail
	running.status.Untrusted = string(status.Untrusted)
	if status.Nick != "" {
		running.status.Nick = status.Nick
	}
	running.status.Revision++
	published := running.status
	stale := status.Phase == domain.PhaseReady && b.upstreamAwayLocked(running) != running.applied
	b.mu.Unlock()
	b.hub.Publish(domain.NetworkChanged{Status: published})
	if stale {
		b.syncAway(running)
	}
}

func (b *Bouncer) bufferFor(ctx context.Context, running *network, target string, beforeCreate func()) (domain.BufferID, string, domain.BufferKind, error) {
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
	if beforeCreate != nil {
		beforeCreate()
	}
	buffer, changed, err := b.store.EnsureBuffer(ctx, running.id, name, kind, false)
	if err != nil {
		return 0, "", "", err
	}
	if kind == domain.BufferChannel && buffer.Closed {
		buffer, err = b.store.ShowImported(ctx, buffer.ID)
		if err != nil {
			return 0, "", "", err
		}
		changed = changed || !buffer.Closed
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
		b.publishRooms(ctx, buffer)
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
