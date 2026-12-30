package bouncer

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/hub"
	"github.com/s0up4200/blabbrr/internal/ircconn"
)

// Networks returns the status of every network, in the person's order, once
// the saved networks have started.
func (b *Bouncer) Networks(ctx context.Context) ([]domain.NetworkStatus, error) {
	if err := b.settled(ctx); err != nil {
		return nil, err
	}
	b.mu.RLock()
	defer b.mu.RUnlock()
	ordered := b.orderedLocked()
	statuses := make([]domain.NetworkStatus, 0, len(ordered))
	for _, running := range ordered {
		statuses = append(statuses, running.status)
	}
	return statuses, nil
}

// JoinedChannel is one channel the network has joined, as a downstream IRC
// client sees it when it attaches.
type JoinedChannel struct {
	Name    string
	Buffer  domain.Buffer
	Members []domain.Member
	// Listed is set once the server has sent the full member list.
	Listed bool
}

// Downstream is one IRC client attached to one network. It starts with the
// state the client needs to catch up and then follows Events. The client
// counts as present on the network until Close.
type Downstream struct {
	Network domain.NetworkStatus
	// Away is the away message the person set themselves, or "".
	Away     string
	Self     domain.Member
	Channels []JoinedChannel
	// Buffers holds every buffer of the network, open or closed.
	Buffers []domain.Buffer
	Events  *hub.Subscription
	detach  func()
}

// Close stops the events and detaches the client.
func (d *Downstream) Close() {
	d.Events.Close()
	d.detach()
}

func exceptPeople(event domain.Event) bool {
	_, person := event.(domain.PersonChanged)
	return !person
}

// OpenDownstream attaches a downstream IRC client to one network. The events
// start from the same point as the state, so the client misses nothing.
func (b *Bouncer) OpenDownstream(ctx context.Context, id domain.NetworkID) (*Downstream, error) {
	if err := b.settled(ctx); err != nil {
		return nil, err
	}
	events := b.hub.SubscribeTo(subscriberQueue, func(event domain.Event) bool {
		person, changed := event.(domain.PersonChanged)
		return !changed || person.Network == id
	})
	downstream, err := b.downstreamState(ctx, id)
	if err != nil {
		events.Close()
		return nil, err
	}
	downstream.Events = events
	downstream.detach = b.Attach(id)
	return downstream, nil
}

// Follow hands an IRC client that manages networks but has not bound to
// one the events of every network. It does not count as present anywhere.
func (b *Bouncer) Follow(ctx context.Context) (*Downstream, error) {
	if err := b.settled(ctx); err != nil {
		return nil, err
	}
	return &Downstream{Events: b.hub.SubscribeTo(subscriberQueue, exceptPeople), detach: func() {}}, nil
}

// NetworkSummary is a network as an IRC client that manages networks sees
// it: its status and where it connects.
type NetworkSummary struct {
	Status   domain.NetworkStatus
	Host     string
	Port     int
	TLS      bool
	Username string
	Realname string
}

// NetworkSummaries returns every network, in the person's order.
func (b *Bouncer) NetworkSummaries(ctx context.Context) ([]NetworkSummary, error) {
	if err := b.settled(ctx); err != nil {
		return nil, err
	}
	b.mu.RLock()
	defer b.mu.RUnlock()
	ordered := b.orderedLocked()
	summaries := make([]NetworkSummary, 0, len(ordered))
	for _, running := range ordered {
		summaries = append(summaries, summarize(running.status, running.config))
	}
	return summaries, nil
}

// NetworkSummaryOf returns one network, or false when it is gone.
func (b *Bouncer) NetworkSummaryOf(id domain.NetworkID) (NetworkSummary, bool) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	running, known := b.networks[id]
	if !known {
		return NetworkSummary{}, false
	}
	return summarize(running.status, running.config), true
}

func summarize(status domain.NetworkStatus, config domain.NetworkConfig) NetworkSummary {
	summary := NetworkSummary{Status: status, Host: config.Address, TLS: config.TLS, Username: config.Username, Realname: config.Realname}
	if host, port, err := net.SplitHostPort(config.Address); err == nil {
		summary.Host = host
		summary.Port, _ = strconv.Atoi(port)
	}
	return summary
}

func (b *Bouncer) downstreamState(ctx context.Context, id domain.NetworkID) (*Downstream, error) {
	buffers, err := b.reader.Buffers(ctx)
	if err != nil {
		return nil, err
	}
	b.mu.RLock()
	running, known := b.networks[id]
	if !known {
		b.mu.RUnlock()
		return nil, fmt.Errorf("%w: no network %d", ErrInvalid, id)
	}
	downstream := &Downstream{Network: running.status, Away: running.awayState.manual}
	session := running.session
	b.mu.RUnlock()
	byName := make(map[string]domain.Buffer)
	for _, buffer := range buffers {
		if buffer.Network != id {
			continue
		}
		downstream.Buffers = append(downstream.Buffers, buffer)
		byName[domain.Fold(buffer.Name)] = buffer
	}
	if session == nil {
		return downstream, nil
	}
	downstream.Self = session.Self()
	for _, name := range session.Channels() {
		buffer, found := byName[domain.Fold(name)]
		if !found {
			continue
		}
		downstream.Channels = append(downstream.Channels, JoinedChannel{Name: name, Buffer: buffer, Members: session.Members(name), Listed: session.MembersListed(name)})
	}
	return downstream, nil
}

func (b *Bouncer) ServerSupport(id domain.NetworkID) ircconn.ServerSupport {
	b.mu.RLock()
	running, known := b.networks[id]
	var session *ircconn.Session
	if known {
		session = running.session
	}
	b.mu.RUnlock()
	if session == nil {
		return ircconn.ServerSupport{}
	}
	return session.ServerSupport()
}

// maxReplyMsgIDLength bounds the msgid a downstream reply names.
const maxReplyMsgIDLength = 256

// Speech is one PRIVMSG or NOTICE a downstream IRC client sent.
type Speech struct {
	Target string
	Text   string
	Notice bool
	Action bool
	// ClientTag marks the stored lines, so the client that sent them can
	// tell its own echo apart.
	ClientTag string
	// ReplyTo is the msgid of the message this one answers, from the
	// client's +draft/reply tag, or "".
	ReplyTo   string
	ReplyLine domain.MessageID
}

// Say sends what a downstream IRC client typed to the network as it is, with
// no slash commands, and stores and publishes each line it becomes.
func (b *Bouncer) Say(ctx context.Context, id domain.NetworkID, speech Speech) ([]domain.Message, error) {
	switch {
	case strings.TrimSpace(speech.Target) == "" || strings.ContainsAny(speech.Target, " ,\r\n\x00"):
		return nil, fmt.Errorf("%w: a message needs one target", ErrInvalid)
	case speech.Text == "" || len(speech.Text) > maxTextLength || strings.ContainsAny(speech.Text, "\r\n\x00"):
		return nil, fmt.Errorf("%w: the text is empty or too long", ErrInvalid)
	case len(speech.ClientTag) > maxClientTagLength:
		return nil, fmt.Errorf("%w: the client tag is too long", ErrInvalid)
	case len(speech.ReplyTo) > maxReplyMsgIDLength || strings.ContainsAny(speech.ReplyTo, " ;\r\n\x00"):
		return nil, fmt.Errorf("%w: the reply target is not a message id", ErrInvalid)
	}
	if err := b.mayAnswer(ctx, id, speech); err != nil {
		return nil, err
	}
	kept := func(text string) string { return text }
	if !domain.IsChannelName(speech.Target) {
		kept = withoutSecrets
	}
	options := ircconn.SayOptions{Notice: speech.Notice, Action: speech.Action && !speech.Notice, ReplyMsgID: speech.ReplyTo}
	return afterMove(ctx, b, id, gateWaitIRC, func() ([]domain.Message, error) {
		ctx, cancel := context.WithTimeout(ctx, sendTimeout)
		defer cancel()
		return b.say(ctx, id, speech.Target, speech.Text, options, speech.ClientTag, 0, kept)
	})
}

func (b *Bouncer) mayAnswer(ctx context.Context, network domain.NetworkID, speech Speech) error {
	if speech.ReplyLine == 0 {
		return nil
	}
	message, err := b.reader.Message(ctx, speech.ReplyLine)
	if errors.Is(err, history.ErrNotFound) {
		return nil
	}
	if err != nil || !message.AudienceUnknown {
		return err
	}
	buffer, err := b.reader.BufferMeta(ctx, message.Buffer)
	if err != nil || buffer.Network != network {
		return err
	}
	return ErrAudienceUnknown
}

// Join joins a channel for a downstream IRC client and keeps it joined.
func (b *Bouncer) Join(ctx context.Context, id domain.NetworkID, channel, key string) error {
	if !domain.IsChannelName(channel) || strings.ContainsAny(channel, " ,\r\n\x00") || strings.ContainsAny(key, " \r\n\x00") {
		return fmt.Errorf("%w: choose one channel", ErrInvalid)
	}
	_, err := afterMove(ctx, b, id, gateWaitIRC, func() (domain.BufferID, error) { return b.joinChannel(ctx, id, channel, key, false) })
	return err
}

// Part leaves a channel for a downstream IRC client and stops rejoining it.
func (b *Bouncer) Part(ctx context.Context, id domain.NetworkID, channel, reason string) error {
	if !domain.IsChannelName(channel) || strings.ContainsAny(channel, " ,\r\n\x00") || strings.ContainsAny(reason, "\r\n\x00") {
		return fmt.Errorf("%w: choose one channel", ErrInvalid)
	}
	_, err := afterMove(ctx, b, id, gateWaitIRC, func() (struct{}, error) { return struct{}{}, b.partChannels(ctx, id, []string{channel}, reason, "") })
	return err
}

// Rename changes the nick on a network and keeps it for the next connection.
// It returns a note when the network chose a different nick or did not
// answer.
func (b *Bouncer) Rename(ctx context.Context, id domain.NetworkID, nick string) (string, error) {
	if nick == "" || len(nick) > maxNickLength || strings.ContainsAny(nick, " ,:!@*?#&\r\n\x00") {
		return "", fmt.Errorf("%w: that is not a nick", ErrInvalid)
	}
	return afterMove(ctx, b, id, gateWaitIRC, func() (string, error) { return b.rename(ctx, id, nick) })
}
