package ircconn

import (
	"cmp"
	"context"
	cryptorand "crypto/rand"
	"errors"
	"fmt"
	"io"
	"log"
	"math/rand/v2"
	"net"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ergochat/irc-go/ircevent"
	"github.com/ergochat/irc-go/ircmsg"
	"golang.org/x/time/rate"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/guard"
	"github.com/s0up4200/blabbrr/internal/roster"
)

var (
	ErrOffline = errors.New("ircconn: network is not connected")
	ErrEmpty   = errors.New("ircconn: nothing to send")
	ErrTooLong = errors.New("ircconn: message needs too many lines")
	ErrRank    = errors.New("ircconn: the server does not take messages to this rank")
)

const (
	maxLinesPerSay = 8
	ctcpDelimiter  = "\x01"
	actionPrefix   = ctcpDelimiter + "ACTION "
	actionOverhead = len(actionPrefix) + len(ctcpDelimiter)
)

type Channel struct {
	Name string
	Key  string
}

type Timing struct {
	Timeout        time.Duration
	KeepAlive      time.Duration
	ReconnectDelay time.Duration
	InitialBackoff time.Duration
	MaxBackoff     time.Duration
	// Settled is how long a connection lasts before the next reconnect is as
	// quick as the first.
	Settled      time.Duration
	AuthWait     time.Duration
	SendInterval time.Duration
	StopWait     time.Duration
	AnswerWait   time.Duration
	EchoWait     time.Duration
}

func (t Timing) withDefaults() Timing {
	return Timing{
		Timeout:        cmpDuration(t.Timeout, 60*time.Second),
		KeepAlive:      cmpDuration(t.KeepAlive, 2*time.Minute),
		ReconnectDelay: cmpDuration(t.ReconnectDelay, 10*time.Second),
		InitialBackoff: cmpDuration(t.InitialBackoff, 5*time.Second),
		MaxBackoff:     cmpDuration(t.MaxBackoff, 5*time.Minute),
		Settled:        cmpDuration(t.Settled, time.Minute),
		AuthWait:       cmpDuration(t.AuthWait, 10*time.Second),
		SendInterval:   cmpDuration(t.SendInterval, 700*time.Millisecond),
		StopWait:       cmpDuration(t.StopWait, 3*time.Second),
		AnswerWait:     cmpDuration(t.AnswerWait, 8*time.Second),
		EchoWait:       cmpDuration(t.EchoWait, 5*time.Second),
	}
}

func cmpDuration(value, fallback time.Duration) time.Duration {
	if value > 0 {
		return value
	}
	return fallback
}

type Config struct {
	Pins            []string
	OnConnect       ConnectCommands
	Username        string
	Realname        string
	RequireSASL     bool
	Address         string
	TLS             bool
	Nick            string
	Account         string
	AccountPassword string
	ServerPassword  string
	InviteCommands  []string
	OnceCommands    []domain.PreparedInvite
	Problems        []string
	BeginOnce       func() bool
	OnceSent        func([]string)
	Channels        []Channel
	Ignored         []string
	Away            string
	Timing          Timing
	Live            bool
	OnSupport       func(Support)
	OnMissedEcho    func()
	Receipts        bool
	// OnRegistered hears about every sign-in before the first line that follows
	// it, and whether the server hands out older messages.
	OnRegistered func(generation uint64, history bool)
	// OnHidden hears when the server received something that live chat hides.
	OnHidden func(target, text string, at time.Time)
}

type Support struct {
	CaseMapping string
	ChanTypes   string
}

var strictFold = strings.NewReplacer("[", "{", "]", "}", "\\", "|")

func (s Support) Fold(name string) string {
	switch s.CaseMapping {
	case "ascii":
		return strings.ToLower(name)
	case "strict-rfc1459":
		return strictFold.Replace(strings.ToLower(name))
	default:
		return domain.Fold(name)
	}
}

type Line struct {
	Received   time.Time `json:"-"`
	LiveText   string    `json:"-"`
	Joined     *Support  `json:"-"`
	Left       bool
	InviteOnly bool
	BadKey     bool
	// JoinRefused marks an error that can only answer a JOIN.
	JoinRefused bool
	// NotIn is the channel of an error that says we are not in it.
	NotIn       string
	Target      string
	Kind        domain.MessageKind
	Nick        string
	Text        string
	Style       []domain.Span
	Role        domain.Role
	Time        time.Time
	Self        bool
	Unconfirmed bool
	// Refused is set on a line of our own that the server probably did not take.
	Refused bool
	// Repeated is set on a line that soju hands out again after a sign-in.
	Repeated bool
	Quiet    bool
	MsgID    string
	ReplyTo  string
	// User is the user@host part of the sender's prefix.
	User string
	// Account is the sender's services account from the account tag, or
	// from an extended-join JOIN.
	Account string
	// OpenOnly drops the line unless its private chat is in use.
	OpenOnly bool
	// Realname is the real name an extended-join JOIN came with.
	Realname string
	// Command is the IRC command the line arrived as.
	Command string
	Settled func(saved bool) `json:"-"`
	Queued  func()           `json:"-"`
	// Aside is where a line went when it is kept somewhere else, as
	// "nick: text" in the server buffer or "@#chan: text" in the channel.
	Aside string

	AudienceUnknown bool
}

func (line Line) Settle(saved bool) {
	if line.Settled != nil {
		line.Settled(saved)
	}
}

type Status struct {
	Untrusted domain.UntrustedCertificateError
	Phase     domain.NetworkPhase
	// LoginRefused is what the server said when it turned down the account or the server password.
	LoginRefused string
	Connection   string
	Operator     bool
	Nick         string
	Detail       string
	Support      Support
}

type Sink interface {
	Status(Status)
	Line(Line)
	Members(channel string, change domain.NickChange)
	Topic(target string, topic domain.Topic)
	// Person reports an account, away or host change of someone in a joined
	// channel. The server sends each once, whatever the channels shared.
	Person(domain.PersonChange)
}

// maxClosingLength keeps the reason short enough for the sidebar.
const maxClosingLength = 200

type Session struct {
	ctx            context.Context
	stopConnect    context.CancelFunc
	connectReplies []connectReply
	config         Config
	timing         Timing
	sink           Sink
	conn           *ircevent.Connection
	limiter        *rate.Limiter
	answered       atomic.Bool
	cancel         context.CancelFunc
	done           chan struct{}
	pace           pace
	// unlabeled holds the one unlabeled raw request whose answer is under
	// way. Its replies carry no label, so a second one would share them.
	unlabeled chan struct{}

	mu            guard.Mutex
	nickProblem   error
	transport     net.Conn
	who           whoQueue
	channels      []Channel
	refused       []string
	lostNick      lostNick
	retrying      []string
	lastMessaged  map[string]time.Time
	registered    bool
	loginRefused  string
	joining       bool
	roster        *roster.Roster
	authenticated bool
	onceSent      bool
	onceNext      int
	authTimer     *time.Timer
	generation    uint64
	leaving       map[string]bool
	connection    string
	operator      bool
	operReply     chan error
	topics        topics
	waiters       []*waiter
	readers       []*reader
	wroteTo       map[string]*correspondent
	caps          map[string]bool
	soju          bool
	awaited       []*awaited
	unsaved       unsaved
	receipts      receipts
	inquiries     []*inquiry
	asked         []rawRequest
	relays        []*relay
	isupport      isupport
	otherServers  map[string]bool
	modes         channelModes
	ignored       []string
	away          string
	listed        time.Time
	renaming      bool
	awaying       bool
	// lost is why this connection ends, once the server or blabbrr knows.
	lost string
}

func Start(ctx context.Context, config Config, sink Sink) *Session {
	ctx, cancel := context.WithCancel(ctx)
	timing := config.Timing.withDefaults()
	session := &Session{
		ctx:       ctx,
		config:    config,
		timing:    timing,
		sink:      sink,
		limiter:   rate.NewLimiter(rate.Every(timing.SendInterval), 4),
		unlabeled: make(chan struct{}, 1),
		cancel:    cancel,
		done:      make(chan struct{}),
		channels:  slices.Clone(config.Channels),
		roster:    roster.New(),
		wroteTo:   make(map[string]*correspondent),
		away:      config.Away,
		receipts:  newReceipts(),
	}
	session.SetIgnored(config.Ignored)
	session.conn = session.newConnection(ctx)
	go session.run(ctx)
	if config.Receipts {
		go session.confirmSaved()
	}
	return session
}

func (s *Session) Stop() {
	s.cancel()
	s.waitForStop()
}

func (s *Session) Abort() {
	s.cancel()
	s.mu.Lock()
	transport := s.transport
	s.mu.Unlock()
	if transport != nil {
		_ = transport.Close()
	}
	s.waitForStop()
}

func (s *Session) waitForStop() {
	timer := time.NewTimer(s.timing.StopWait)
	defer timer.Stop()
	select {
	case <-s.done:
	case <-timer.C:
	}
}

type SayOptions struct {
	Action     bool
	Notice     bool
	Ranked     bool
	ReplyMsgID string
	// Sent puts a line in its place among the lines that arrive, without
	// waiting. The function it returns waits until the line is saved. When
	// the server answers after the send stopped waiting, answered gets its
	// copy of the line or one that is refused.
	Sent func(Line) (saved func() (answered func(Line), err error))
}

func (s *Session) online() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.registered
}

func (s *Session) Say(ctx context.Context, target, text string, options SayOptions) ([]Line, error) {
	if !s.online() {
		return nil, ErrOffline
	}
	if options.Ranked && !s.ranked(target) {
		return nil, ErrRank
	}
	defer s.writeTo(target)()
	action := options.Action
	limit := s.conn.MaxMessageLength(target)
	if action {
		limit -= actionOverhead
	}
	pieces := Split(text, limit)
	if len(pieces) == 0 {
		return nil, ErrEmpty
	}
	if len(pieces) > maxLinesPerSay {
		return nil, ErrTooLong
	}
	kind, command := domain.KindMessage, "PRIVMSG"
	switch {
	case options.Notice:
		kind, command = domain.KindNotice, "NOTICE"
	case action:
		kind = domain.KindAction
	}
	lines := make([]Line, 0, len(pieces))
	patience := s.timing.EchoWait
	for _, piece := range pieces {
		if err := s.limiter.Wait(ctx); err != nil {
			return lines, fmt.Errorf("wait for send slot: %w", err)
		}
		line, answered, err := s.sayPiece(ctx, target, piece, kind, command, options, patience)
		if err != nil {
			return lines, err
		}
		if !answered {
			patience = 0
		}
		lines = append(lines, line)
	}
	return lines, nil
}

func (s *Session) sayPiece(ctx context.Context, target, piece string, kind domain.MessageKind, command string, options SayOptions, patience time.Duration) (Line, bool, error) {
	own, sent := s.sending()
	kept := true
	defer func() { sent(kept) }()
	if !options.Notice {
		s.noteRecipient(target)
	}
	payload := piece
	if options.Action {
		payload = actionPrefix + piece + ctcpDelimiter
	}
	// A lost connection forgets the nick, its role and the ranks of the server.
	typed := Line{Target: target, Kind: kind, Nick: s.conn.CurrentNick(), Self: true}
	typed.Text, typed.Style = Styled(piece)
	typed = s.toRank(typed, target)
	typed.Role = s.roster.Role(typed.Target, typed.Nick)
	echoed := func(echo ircmsg.Message) (Line, bool) {
		confirmed, readable := s.spoken(echo)
		confirmed.Self, confirmed.Kind = true, kind
		return confirmed, readable
	}
	var line Line
	var saved func() (func(Line), error)
	place := func(placed Line) {
		placed.Queued = own.enter
		if line = placed; options.Sent != nil {
			saved = options.Sent(line)
		}
	}
	entry := &awaited{command: command, target: target, payload: payload, own: own}
	entry.heard = func(echo ircmsg.Message) {
		if confirmed, readable := echoed(echo); readable {
			place(confirmed)
		}
	}
	got, err := s.transmit(ctx, entry, options.ReplyMsgID, patience)
	if err != nil {
		return Line{}, false, fmt.Errorf("%w: %w", ErrOffline, err)
	}
	if got.refused {
		return Line{}, false, RefusedError{Target: target, Reason: got.reason}
	}
	if line.Time.IsZero() {
		typed.Time, typed.Unconfirmed, typed.Refused = time.Now(), !got.turnedDown, got.turnedDown
		place(typed)
	}
	if saved != nil {
		answered, err := saved()
		if err != nil {
			kept = false
			return Line{}, false, err
		}
		if line.Unconfirmed && answered != nil {
			s.answerLater(entry, func(late receipt) {
				if late.echo == nil {
					answered(Line{Refused: true})
				} else if line, readable := echoed(*late.echo); readable {
					answered(line)
				}
			})
		}
	}
	if got.complaint != nil {
		s.sink.Line(*got.complaint)
	}
	return line, got.answered, nil
}

func (s *Session) InlineNicks(channel string, messages []domain.Message) []string {
	return s.roster.InlineNicks(channel, messages)
}

func (s *Session) Members(channel string) []domain.Member {
	return s.roster.Members(channel)
}

func (s *Session) Self() domain.Member {
	return s.roster.Self()
}

// Joined reports whether the network still has us in a channel. It turns
// false once the network confirms our PART.
func (s *Session) Joined(channel string) bool {
	return s.roster.Seat(channel, "", "").Joined
}

// MembersListed reports whether the server has sent the full member list of
// a joined channel since the join.
func (s *Session) MembersListed(channel string) bool {
	return s.roster.Listed(channel)
}

func (s *Session) track(message ircmsg.Message) []string {
	_, source, _ := strings.Cut(message.Source, "!")
	user, host, _ := strings.Cut(source, "@")
	return s.roster.Apply(roster.Event{Command: message.Command, Nick: message.Nick(), User: user, Host: host, Me: s.conn.CurrentNick(), Params: message.Params})
}

func (s *Session) membersChanged(channels []string, change domain.NickChange) {
	for _, channel := range channels {
		if member, present := s.roster.Member(channel, change.Added); present {
			change.Member = &member
		}
		s.sink.Members(channel, change)
	}
}

func (s *Session) support() Support {
	advertised := s.conn.ISupport()
	return Support{CaseMapping: advertised["CASEMAPPING"], ChanTypes: advertised["CHANTYPES"]}
}

func (s *Session) onRoster(message ircmsg.Message) {
	if message.Command == ircevent.RPL_ISUPPORT && s.config.OnSupport != nil {
		s.config.OnSupport(s.support())
	}
	s.membersChanged(s.track(message), domain.NickChange{})
}

// usernameFor is the username that goes with a nick. Some servers, among them
// Libera.Chat, refuse one that starts with an underscore or a backtick, which
// a nick may.
func usernameFor(nick string) string {
	return cmp.Or(strings.TrimLeft(nick, "_`-"), "blabbrr")
}

func (s *Session) newConnection(ctx context.Context) *ircevent.Connection {
	answerPings := sync.OnceFunc(s.answerPings)
	conn := &ircevent.Connection{
		Server:        s.config.Address,
		Nick:          s.config.Nick,
		User:          cmp.Or(s.config.Username, usernameFor(s.config.Nick)),
		RealName:      cmp.Or(s.config.Realname, s.config.Nick),
		Password:      s.config.ServerPassword,
		RequestCaps:   []string{"cap-notify", "server-time", tagsCap, "multi-prefix", "userhost-in-names", "chghost", "extended-join", "account-notify", "account-tag", "away-notify", "setname", "invite-notify", batchCap, echoCap, labelCap},
		Timeout:       s.timing.Timeout,
		KeepAlive:     s.timing.KeepAlive,
		ReconnectFreq: s.timing.ReconnectDelay,
		QuitMessage:   "blabbrr",
		Version:       "blabbrr",
		Log:           log.New(io.Discard, "", 0),
		DialContext: func(_ context.Context, network, address string) (net.Conn, error) {
			answerPings()
			s.mu.Lock()
			s.lost = ""
			s.mu.Unlock()
			transport, err := dial(ctx, s.timing.Timeout, network, address, s.config.TLS, s.config.Pins)
			if pin, ok := errors.AsType[domain.UntrustedCertificateError](err); ok {
				s.sink.Status(Status{Phase: domain.PhaseWaiting, Detail: pin.Error(), Untrusted: pin})
			}
			if err != nil {
				if _, pin := errors.AsType[domain.UntrustedCertificateError](err); !pin && ctx.Err() == nil && s.reconnecting() {
					s.report(domain.PhaseWaiting, err.Error())
				}
				return nil, err
			}
			s.mu.Lock()
			defer s.mu.Unlock()
			if err := ctx.Err(); err != nil {
				_ = transport.Close()
				return nil, err
			}
			s.caps = make(map[string]bool)
			s.soju = false
			s.transport = transport
			s.loginRefused = ""
			s.replaceTakenNicks()
			return gateCapabilities(reportHeldNicksAsTaken(transport), s.conn.RequestCaps), nil
		},
	}
	if s.config.Account != "" && s.config.AccountPassword != "" {
		conn.UseSASL = true
		conn.SASLOptional = !s.config.RequireSASL
		conn.SASLLogin = s.config.Account
		conn.SASLPassword = s.config.AccountPassword
	}
	conn.DialContext = s.pace.dial(ctx, s.timing, conn.DialContext)
	conn.AddCallback("CAP", s.onCapabilities)
	conn.AddCallback(ircevent.RPL_MYINFO, s.onSoftware)
	conn.AddBatchCallback(s.claimLabel)
	conn.AddRawCallback(s.onLabelFrame)
	conn.AddRawCallback(s.noteAnswer)
	conn.AddDisconnectCallback(func(ircmsg.Message) { s.onDisconnected() })
	for _, numeric := range []string{ircevent.ERR_SASLFAIL, ircevent.ERR_PASSWDMISMATCH} {
		conn.AddCallback(numeric, s.onLoginRefused)
	}
	conn.AddCallback(ircevent.ERR_YOUREBANNEDCREEP, s.onServerCloses)
	conn.AddCallback("ERROR", s.onServerCloses)
	conn.AddCallback(ircevent.RPL_SASLSUCCESS, func(ircmsg.Message) { s.markAuthenticated() })
	conn.AddCallback(ircevent.RPL_LOGGEDIN, func(ircmsg.Message) { s.markAuthenticated() })
	conn.AddCallback("PRIVMSG", s.onPrivmsg)
	conn.AddCallback("NOTICE", s.onNotice)
	conn.AddCallback("JOIN", s.onJoin)
	conn.AddCallback("PART", s.onPart)
	conn.AddCallback("QUIT", s.onQuit)
	conn.AddCallback("KICK", s.onKick)
	conn.AddCallback("NICK", s.onNick)
	conn.AddCallback("TOPIC", s.onTopic)
	conn.AddCallback("INVITE", s.onInvite)
	conn.AddCallback("MODE", s.onMode)
	conn.AddCallback(ircevent.RPL_NAMREPLY, s.onRoster)
	conn.AddCallback(ircevent.RPL_ENDOFNAMES, s.onRoster)
	conn.AddCallback(ircevent.RPL_VERSION, s.onVersion)
	conn.AddCallback(ircevent.RPL_ISUPPORT, s.onSupport)
	conn.AddCallback(ircevent.RPL_ISUPPORT, s.onRoster)
	conn.AddCallback(ircevent.RPL_CHANNELMODEIS, s.onChannelModes)
	conn.AddCallback("CHGHOST", s.onPerson)
	conn.AddCallback("CHGHOST", s.onHostChanged)
	conn.AddCallback("396", s.onHostChanged)
	conn.AddCallback(ircevent.ERR_ERRONEUSNICKNAME, s.onNickRefused)
	conn.AddCallback("ACCOUNT", s.onPerson)
	conn.AddCallback("AWAY", s.onPerson)
	conn.AddCallback(ircevent.RPL_AWAY, s.onAwayReply)
	conn.AddCallback("SETNAME", s.onRoster)
	conn.AddCallback(ircevent.RPL_WHOSPCRPL, s.onRoster)
	conn.AddCallback(ircevent.RPL_ENDOFWHO, s.onEndOfWho)
	conn.AddRawCallback(s.onAnswer)
	conn.AddCallback(ircevent.RPL_ENDOFNAMES, s.onNamesEnd)
	conn.AddCallback(ircevent.RPL_TOPIC, s.onTopicReply)
	conn.AddCallback(ircevent.RPL_TOPICTIME, s.onTopicTime)
	conn.AddCallback(ircevent.RPL_NOTOPIC, s.onNoTopic)
	conn.AddCallback(ircevent.RPL_MOTDSTART, s.onMotdStart)
	conn.AddCallback(ircevent.RPL_MOTD, s.onMotdLine)
	conn.AddCallback(ircevent.RPL_ENDOFMOTD, s.onMotdEnd)
	conn.AddCallback(ircevent.ERR_NOMOTD, s.onNoMotd)
	for _, numeric := range messageRefusals {
		conn.AddCallback(numeric, s.onMessageRefused)
	}
	conn.AddConnectCallback(s.onRegistered)
	for _, numeric := range append([]string{ircevent.ERR_NOSUCHNICK, ircevent.ERR_NOSUCHCHANNEL, ircevent.ERR_CANNOTSENDTOCHAN}, joinRefusals...) {
		conn.AddCallback(numeric, s.onTargetError)
	}
	return conn
}

func (s *Session) run(ctx context.Context) {
	defer close(s.done)
	backoff := s.timing.InitialBackoff
	var refused bool
	for {
		if !refused {
			s.report(domain.PhaseConnecting, "")
		}
		stop := context.AfterFunc(ctx, s.conn.Quit)
		err := s.connect()
		stop()
		err = explainMismatch(err, s.config.TLS, s.answered.Load())
		if err == nil {
			break
		}
		if _, refused = errors.AsType[domain.UntrustedCertificateError](err); !refused {
			s.report(domain.PhaseWaiting, s.whyLost(err.Error()))
		}
		timer := time.NewTimer(backoff + rand.N(backoff/2+1)) //nolint:gosec // G404: reconnect jitter is not a secret
		select {
		case <-ctx.Done():
			timer.Stop()
			s.report(domain.PhaseStopped, "")
			return
		case <-timer.C:
		}
		backoff = min(backoff*2, s.timing.MaxBackoff)
		s.pace = pace{}
	}
	<-ctx.Done()
	s.conn.Quit()
	s.conn.Wait()
	s.report(domain.PhaseStopped, "")
}

func (s *Session) report(phase domain.NetworkPhase, detail string) {
	status := Status{Phase: phase, Nick: s.conn.CurrentNick(), Detail: detail}
	if phase == domain.PhaseWaiting {
		s.mu.Lock()
		status.LoginRefused = s.loginRefused
		s.mu.Unlock()
	}
	if phase == domain.PhaseReady {
		s.mu.Lock()
		if !s.registered {
			s.mu.Unlock()
			return
		}
		s.joining = false
		status.Connection, status.Operator = s.connection, s.operator
		s.mu.Unlock()
	}
	if phase == domain.PhaseReady || phase == domain.PhaseJoining {
		status.Support = s.support()
	}
	s.sink.Status(status)
}

func (s *Session) onLoginRefused(message ircmsg.Message) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loginRefused = "The server refused the login."
	if len(message.Params) > 1 {
		s.loginRefused = message.Params[len(message.Params)-1]
	}
}

func (s *Session) onCapabilities(message ircmsg.Message) {
	if len(message.Params) < 3 {
		return
	}
	var request []string
	s.mu.Lock()
	for token := range strings.FieldsSeq(message.Params[len(message.Params)-1]) {
		name, _, _ := strings.Cut(token, "=")
		name, disable := strings.CutPrefix(name, "-")
		if !slices.Contains(s.conn.RequestCaps, name) {
			continue
		}
		switch message.Params[1] {
		case "DEL":
			delete(s.caps, name)
		case "NEW":
			if name != "sasl" && !s.caps[name] {
				request = append(request, name)
			}
		case "ACK":
			s.caps[name] = !disable
		}
	}
	s.mu.Unlock()
	for _, name := range request {
		_ = s.conn.Send("CAP", "REQ", name)
	}
}

func (s *Session) onRegistered(message ircmsg.Message) {
	s.mu.Lock()
	if s.registered {
		s.mu.Unlock()
		return
	}
	s.registered = true
	s.connection = cryptorand.Text()
	s.topics.server = domain.Fold(message.Source)
	s.generation++
	generation := s.generation
	needsIdentify := s.config.AccountPassword != "" && !s.authenticated
	if needsIdentify && s.config.RequireSASL {
		s.lost = "the server did not confirm SASL sign-in"
		s.mu.Unlock()
		s.conn.Reconnect()
		return
	}
	if needsIdentify {
		s.authTimer = time.AfterFunc(s.timing.AuthWait, func() { s.finishAuthentication(generation) })
	}
	away := s.away
	s.mu.Unlock()
	if s.config.OnRegistered != nil {
		s.config.OnRegistered(generation, s.conn.ISupport()["CHATHISTORY"] != "")
	}
	s.membersChanged(s.roster.Reset(), domain.NickChange{})
	if away != "" {
		_ = s.conn.Send("AWAY", away)
	}

	if !needsIdentify {
		s.joinChannels(true)
		return
	}
	s.report(domain.PhaseAuthenticating, "")
	command := "IDENTIFY " + s.config.AccountPassword
	if s.config.Account != "" && !strings.EqualFold(s.config.Account, s.conn.CurrentNick()) {
		command = "IDENTIFY " + s.config.Account + " " + s.config.AccountPassword
	}
	_ = s.whisper("NickServ", command)
}

func (s *Session) onDisconnected() {
	s.wantNickAgain()
	s.mu.Lock()
	s.registered, s.joining = false, false
	if s.stopConnect != nil {
		s.stopConnect()
		s.stopConnect = nil
	}
	s.connectReplies = nil
	s.refused, s.retrying = nil, nil
	s.dropWhoLocked()
	s.who.waiting = nil
	s.connection, s.operator = "", false
	s.finishOperLocked(ErrOffline)
	s.caps = nil
	if s.topics.fallback != nil {
		close(s.topics.fallback)
	}
	s.topics = topics{}
	s.generation++
	s.authenticated = false
	s.leaving = nil
	if s.authTimer != nil {
		s.authTimer.Stop()
		s.authTimer = nil
	}
	s.receipts.lost()
	s.dropWaitersLocked()
	s.dropRelaysLocked()
	s.isupport = isupport{}
	s.otherServers = nil
	s.modes = nil
	s.asked = nil
	unanswered := s.dropAwaitedLocked()
	s.mu.Unlock()
	for _, entry := range unanswered {
		s.answer(entry, receipt{})
	}
	s.membersChanged(s.roster.Reset(), domain.NickChange{})
	s.report(domain.PhaseWaiting, s.whyLost("connection lost, reconnecting"))
}

// onServerCloses keeps the reason a server gives before it closes the
// connection. A ban comes with a 465 and then an ERROR that can say less, so
// the first one counts.
func (s *Session) onServerCloses(message ircmsg.Message) {
	if len(message.Params) == 0 || s.ctx.Err() != nil {
		return
	}
	reason, style := Styled(strings.TrimSpace(message.Params[len(message.Params)-1]))
	reason, _ = shortened(reason, style, maxClosingLength)
	s.mu.Lock()
	if reason == "" || s.lost != "" {
		s.mu.Unlock()
		return
	}
	s.lost = "The server said: " + reason
	registered := s.registered
	s.mu.Unlock()
	if registered {
		s.sink.Line(Line{Kind: domain.KindError, Text: "The server closed the connection: " + reason, Time: time.Now()})
		return
	}
	if s.reconnecting() {
		s.report(domain.PhaseWaiting, s.whyLost(""))
	}
}

func (s *Session) whyLost(otherwise string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return cmp.Or(s.lost, otherwise)
}

// reconnecting reports whether the session has been connected before. The
// first connection reports its own failures.
func (s *Session) reconnecting() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.generation > 0
}

func (s *Session) markAuthenticated() {
	s.wantNickAgain()
	s.mu.Lock()
	pending := s.authTimer != nil
	if pending {
		s.authTimer.Stop()
		s.authTimer = nil
	}
	s.authenticated = true
	late := !pending && s.registered && !s.onceSent && len(s.config.OnceCommands) > 0
	s.onceSent = s.onceSent || late
	s.mu.Unlock()
	switch {
	case pending:
		s.joinChannels(true)
	case late:
		s.sendOnce(s.whisper)
	}
}

func (s *Session) finishAuthentication(generation uint64) {
	s.mu.Lock()
	current := s.generation == generation && s.authTimer != nil
	if current {
		s.authTimer = nil
	}
	s.mu.Unlock()
	if current {
		detail := "NickServ did not confirm the login in time. Joining anyway."
		if len(s.config.OnConnect) > 0 {
			detail += " Skipped On connect for this connection."
		}
		s.sink.Line(Line{Kind: domain.KindError, Text: detail, Time: time.Now()})
		s.joinChannels(false)
	}
}

func (s *Session) finishJoining() {
	s.mu.Lock()
	joining := s.joining
	s.mu.Unlock()
	if joining {
		s.report(domain.PhaseReady, "")
	}
}

func (s *Session) joinChannels(confirmed bool) {
	s.mu.Lock()
	s.joining = true
	s.mu.Unlock()
	s.report(domain.PhaseJoining, "")
	for _, problem := range s.config.Problems {
		s.sink.Line(Line{Kind: domain.KindError, Text: problem, Time: time.Now()})
	}
	for _, command := range s.config.InviteCommands {
		bot, message, found := strings.Cut(strings.TrimSpace(command), " ")
		if found && bot != "" {
			_ = s.whisper(bot, message)
		}
	}
	s.mu.Lock()
	once := s.authenticated && !s.onceSent && len(s.config.OnceCommands) > 0
	s.onceSent = s.onceSent || once
	channels := slices.Clone(s.channels)
	s.mu.Unlock()
	if once {
		s.sendOnce(s.whisper)
	}
	var direct, deferred []Channel
	run := confirmed && len(s.config.OnConnect) > 0
	for _, channel := range channels {
		if run && s.joinsOnConnect(channel.Name) {
			deferred = append(deferred, channel)
			continue
		}
		direct = append(direct, channel)
	}
	s.joinAll(direct)
	if len(channels) == len(deferred) {
		s.report(domain.PhaseReady, "")
	}
	if run {
		s.mu.Lock()
		ctx, cancel := context.WithCancel(s.ctx)
		s.stopConnect = cancel
		connection := s.connection
		s.mu.Unlock()
		go s.runConnect(ctx, connection, deferred)
	}
}

// Both authentication paths claim the batch under s.mu before calling this.
// On reconnect, retry only the suffix that never left this connection.
func (s *Session) sendOnce(write func(string, string) error) {
	if s.config.BeginOnce != nil && !s.config.BeginOnce() {
		return
	}
	var sent []string
	for _, invite := range s.config.OnceCommands[s.onceNext:] {
		bot, message, found := strings.Cut(invite.Command, " ")
		if !found || bot == "" || write(bot, message) != nil {
			break
		}
		sent = append(sent, invite.ID)
	}
	if s.config.OnceSent != nil {
		s.config.OnceSent(sent)
	}
	s.mu.Lock()
	s.onceNext += len(sent)
	s.onceSent = s.onceNext == len(s.config.OnceCommands)
	s.mu.Unlock()
}

func (s *Session) Remember(channel Channel, generation uint64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if generation != 0 && (!s.registered || s.generation != generation) {
		return false
	}
	if index := slices.IndexFunc(s.channels, named(channel.Name)); index >= 0 {
		s.channels[index] = channel
	} else {
		s.channels = append(s.channels, channel)
	}
	return s.registered
}

// Join keeps a channel for later connections and joins it now, unless the
// network already has us in it. An IRC client that joins its own list of
// channels each time it attaches would otherwise flood the network.
func (s *Session) Join(channel Channel) {
	s.stopRetrying(channel.Name)
	if !s.Remember(channel, 0) {
		return
	}
	s.mu.Lock()
	leaving := s.leaving[domain.Fold(channel.Name)]
	s.mu.Unlock()
	if leaving || !s.Joined(channel.Name) {
		_ = s.join(channel)
	}
}

// Part leaves a channel and reports whether the server was asked to.
func (s *Session) Part(name, reason string) bool {
	s.mu.Lock()
	configured := s.forgetLocked(name)
	registered := s.registered
	s.mu.Unlock()
	if !registered || (!configured && !s.roster.Seat(name, "", "").Joined) {
		return false
	}
	s.setLeaving(name, true)
	if reason == "" {
		return s.conn.Part(name) == nil
	}
	return s.conn.Send("PART", name, reason) == nil
}

func (s *Session) Forget(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.forgetLocked(name)
}

func (s *Session) forgetLocked(name string) bool {
	before := len(s.channels)
	s.channels = slices.DeleteFunc(s.channels, named(name))
	s.connectReplies = slices.DeleteFunc(s.connectReplies, func(r connectReply) bool {
		return r.command == "SAJOIN" && domain.Fold(r.target) == domain.Fold(name)
	})
	s.refused = slices.DeleteFunc(s.refused, func(refused string) bool { return refused == domain.Fold(name) })
	s.retrying = slices.DeleteFunc(s.retrying, func(retrying string) bool { return retrying == domain.Fold(name) })
	return len(s.channels) < before
}

func (s *Session) Quote(ctx context.Context, line string) error {
	if strings.TrimSpace(line) == "" || strings.ContainsAny(line, "\r\n\x00") {
		return ErrEmpty
	}
	s.mu.Lock()
	registered, generation := s.registered, s.generation
	fallback, until := s.topics.fallback, s.topics.fallbackUntil
	s.mu.Unlock()
	if !registered {
		return ErrOffline
	}
	message, err := ircmsg.ParseLineStrict(line, true, s.conn.MaxLineLen)
	if errors.Is(err, ircmsg.ErrorBodyTooLong) || errors.Is(err, ircmsg.ErrorTagsTooLong) {
		return ErrTooLong
	}
	if err != nil {
		return ErrEmpty
	}
	if message.Command == "OPER" || IsOperatorLine(line) {
		return ErrOperatorPrompt
	}
	if message.Command == "MOTD" && fallback != nil && time.Now().Before(until) {
		select {
		case <-fallback:
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(s.timing.AnswerWait):
			return RefusedError{Target: "MOTD", Reason: "Still waiting for the server greeting. Try again in a moment."}
		}
	}
	if err := s.limiter.Wait(ctx); err != nil {
		return fmt.Errorf("wait for send slot: %w", err)
	}
	if message.Command == "JOIN" && len(message.Params) > 0 {
		for channel := range strings.SplitSeq(message.Params[0], ",") {
			s.stopRetrying(channel)
		}
	}
	if message.Command == "PART" && len(message.Params) > 0 {
		for channel := range strings.SplitSeq(message.Params[0], ",") {
			s.setLeaving(channel, true)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.registered || generation != s.generation {
		return ErrOffline
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := s.conn.SendRaw(line); err != nil {
		return fmt.Errorf("%w: %w", ErrOffline, err)
	}
	s.expectRawLocked(message)
	return nil
}

func named(name string) func(Channel) bool {
	folded := domain.Fold(name)
	return func(channel Channel) bool { return domain.Fold(channel.Name) == folded }
}

func (s *Session) join(channel Channel) error {
	if channel.Key != "" {
		return s.conn.Send("JOIN", channel.Name, channel.Key)
	}
	return s.conn.Join(channel.Name)
}

// setLeaving notes a PART on its way, so a JOIN right after it still goes out.
func (s *Session) setLeaving(name string, leaving bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !leaving {
		delete(s.leaving, domain.Fold(name))
		return
	}
	if s.leaving == nil {
		s.leaving = make(map[string]bool)
	}
	s.leaving[domain.Fold(name)] = true
}

func (s *Session) configured(channel string) (Channel, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	index := slices.IndexFunc(s.channels, named(channel))
	if index < 0 {
		return Channel{}, false
	}
	return s.channels[index], true
}

func (s *Session) isSelf(nick string) bool {
	mapping := s.support()
	return mapping.Fold(nick) == mapping.Fold(s.conn.CurrentNick())
}

func (s *Session) onSoftware(message ircmsg.Message) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.soju = len(message.Params) > 2 && message.Params[2] == "soju"
}

func (s *Session) sojuLostAudience(message ircmsg.Message, line Line) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.soju && message.HasTag("batch") && line.WithoutTarget(line.Target, line.Time)
}

func (s *Session) onPrivmsg(message ircmsg.Message) {
	received := time.Now()
	if s.alreadyHeard(message) || s.claim(message) || s.ignores(message.Source) {
		return
	}
	if line, readable := s.spoken(message); readable {
		if s.config.Live && !line.Self && line.Aside == "" && line.Kind == domain.KindMessage && domain.IsChannelName(line.Target) && !message.HasTag("batch") && !strings.Contains(message.Params[1], ctcpDelimiter) {
			line.LiveText = message.Params[1]
			line.Received = received
		}
		line.AudienceUnknown = s.sojuLostAudience(message, line)
		s.told(message, line)
	}
}

func (s *Session) spoken(message ircmsg.Message) (Line, bool) {
	if len(message.Params) < 2 {
		return Line{}, false
	}
	line := s.lineFrom(message, domain.KindMessage, message.Params[1])
	if !line.speech() {
		return Line{}, false
	}
	line.Target = message.Params[0]
	if !domain.IsChannelName(line.Target) && !line.Self {
		line.Target = line.Nick
	}
	line = s.toRank(line, message.Params[0])
	line.Role = s.roster.Role(line.Target, line.Nick)
	return line, true
}

// toRank puts a line sent to part of a channel, such as @#chan for its ops,
// in that channel. The text then starts with the target it was sent to.
func (s *Session) toRank(line Line, target string) Line {
	if !s.ranked(target) {
		return line
	}
	line.Target = target[strings.IndexByte(target, '#'):]
	line.label(target)
	return line
}

func (s *Session) Ranks() string {
	return cmp.Or(s.conn.ISupport()["STATUSMSG"], "@")
}

func (s *Session) ranked(target string) bool {
	at := strings.IndexByte(target, '#')
	return at > 0 && strings.Trim(target[:at], s.Ranks()) == ""
}

func (s *Session) onNotice(message ircmsg.Message) {
	if len(message.Params) < 2 || s.alreadyHeard(message) || s.claim(message) || s.ignores(message.Source) {
		return
	}
	line := s.lineFrom(message, domain.KindNotice, message.Params[1])
	line.Text, line.Style = Styled(line.Text)
	if domain.IsChannelName(message.Params[0]) {
		line.Target = message.Params[0]
	}
	line = s.toRank(line, message.Params[0])
	if line.Target != "" {
		line.Role = s.roster.Role(line.Target, line.Nick)
	}
	if strings.EqualFold(line.Nick, "NickServ") && identifiedNotice(line.Text) {
		s.markAuthenticated()
	}
	line.AudienceUnknown = s.sojuLostAudience(message, line)
	s.told(message, line)
}

func identifiedNotice(text string) bool {
	lowered := strings.ToLower(text)
	return strings.Contains(lowered, "you are now identified") ||
		strings.Contains(lowered, "you are now logged in") ||
		strings.Contains(lowered, "password accepted") ||
		strings.Contains(lowered, "you are now recognized")
}

func (s *Session) onJoin(message ircmsg.Message) {
	s.connectAnswer(message)
	if len(message.Params) < 1 {
		return
	}
	line := s.lineFrom(message, domain.KindJoin, "")
	line.Target = message.Params[0]
	if len(message.Params) >= 3 {
		// With extended-join the account and the real name follow the
		// channel, and the account counts even without the account tag.
		line.Account, line.Realname = "", message.Params[2]
		if account := message.Params[1]; account != "*" {
			line.Account = account
		}
	}
	changed := s.track(message)
	if line.Self {
		folded := domain.Fold(line.Target)
		s.mu.Lock()
		s.refused = slices.DeleteFunc(s.refused, func(name string) bool { return name == folded })
		s.retrying = slices.DeleteFunc(s.retrying, func(name string) bool { return name == folded })
		s.mu.Unlock()
		if s.config.Live {
			support := s.support()
			line.Joined = &support
		}
		s.awaitTopic(line.Target)
		s.report(domain.PhaseReady, "")
		if _, whox := s.conn.ISupport()["WHOX"]; whox {
			s.askWho(line.Target)
		}
	}
	s.sink.Line(line)
	s.membersChanged(changed, domain.NickChange{Added: line.Nick})
}

func (s *Session) onPart(message ircmsg.Message) {
	if len(message.Params) < 1 {
		return
	}
	reason := ""
	if len(message.Params) > 1 {
		reason = Plain(message.Params[1])
	}
	line := s.lineFrom(message, domain.KindPart, reason)
	line.Left = s.config.Live && line.Self
	line.Target = message.Params[0]
	if line.Self {
		s.forgetModes(line.Target)
	}
	changed := s.track(message)
	if line.Self {
		s.setLeaving(line.Target, false)
	}
	s.sink.Line(line)
	s.membersChanged(changed, domain.NickChange{Removed: line.Nick})
}

func (s *Session) onKick(message ircmsg.Message) {
	if len(message.Params) < 2 {
		return
	}
	victim := message.Params[1]
	text := victim
	if len(message.Params) > 2 {
		text += " " + Plain(message.Params[2])
	}
	line := s.lineFrom(message, domain.KindKick, text)
	line.Left = s.isSelf(victim)
	line.Target = message.Params[0]
	if line.Left {
		s.forgetModes(line.Target)
	}
	changed := s.track(message)
	s.sink.Line(line)
	s.membersChanged(changed, domain.NickChange{Removed: victim})
}

func (s *Session) onQuit(message ircmsg.Message) {
	reason := ""
	if len(message.Params) > 0 {
		reason = Plain(message.Params[0])
	}
	line := s.lineFrom(message, domain.KindQuit, reason)
	changed := s.track(message)
	for _, channel := range changed {
		line.Target = channel
		s.sink.Line(line)
	}
	s.membersChanged(changed, domain.NickChange{Removed: line.Nick})
	s.regainNickFrom(line.Nick)
}

func (s *Session) onNick(message ircmsg.Message) {
	if len(message.Params) < 1 {
		return
	}
	line := s.lineFrom(message, domain.KindNick, message.Params[0])
	renamedSelf := s.isSelf(line.Nick) || s.isSelf(line.Text)
	changed := s.track(message)
	for _, channel := range changed {
		line.Target = channel
		s.sink.Line(line)
	}
	s.membersChanged(changed, domain.NickChange{Removed: line.Nick, Added: line.Text})
	if renamedSelf {
		s.onRenamed(line.Nick, line.Text)
		s.report(domain.PhaseReady, "")
		return
	}
	line.OpenOnly = true
	line.Target = line.Nick
	s.sink.Line(line)
	if domain.Fold(line.Text) != domain.Fold(line.Nick) {
		line.Target = line.Text
		s.sink.Line(line)
	}
	s.regainNickFrom(line.Nick)
}

// onPerson passes on an account, away or host change of someone in a joined
// channel, and keeps the member lists up to date with it.
func (s *Session) onPerson(message ircmsg.Message) {
	nick, params := message.Nick(), message.Params
	if nick == "" {
		return
	}
	change := domain.PersonChange{Kind: domain.PersonChangeKind(message.Command), Nick: nick, Time: domain.UnixMilli(sentAt(message).UnixMilli()), Self: s.isSelf(nick)}
	_, change.User, _ = strings.Cut(message.Source, "!")
	switch change.Kind {
	case domain.PersonAccount:
		if len(params) < 1 {
			return
		}
		if params[0] != "*" {
			change.Account = params[0]
		}
	case domain.PersonAway:
		if len(params) > 0 {
			change.Away = params[0]
		}
	case domain.PersonHost:
		if len(params) < 2 {
			return
		}
		change.Ident, change.Host = params[0], params[1]
	}
	change.Channels = s.roster.Shared(nick)
	changed := s.track(message)
	s.sink.Person(change)
	s.membersChanged(changed, domain.NickChange{})
}

func (s *Session) regainNickFrom(released string) {
	preferred := s.conn.PreferredNick()
	if domain.Fold(released) == domain.Fold(preferred) && !s.isSelf(preferred) {
		_ = s.conn.Send("NICK", preferred)
	}
}

func (s *Session) onTopic(message ircmsg.Message) {
	if len(message.Params) < 2 {
		return
	}
	line := s.lineFrom(message, domain.KindTopic, message.Params[1])
	line.Text, line.Style = Styled(line.Text)
	line.Target = message.Params[0]
	s.sink.Line(line)
	s.setTopic(line.Target, domain.Topic{Text: line.Text, Style: line.Style, By: line.Nick, At: domain.UnixMilli(line.Time.UnixMilli())})
}

func (s *Session) onInvite(message ircmsg.Message) {
	// With invite-notify the server also tells channel operators about
	// invites for other people.
	if len(message.Params) < 2 || !s.isSelf(message.Params[0]) {
		return
	}
	name := message.Params[1]
	if channel, ok := s.configured(name); ok {
		_ = s.join(channel)
		return
	}
	if !domain.IsChannelName(name) || s.ignores(message.Source) || s.Joined(name) {
		return
	}
	line := s.lineFrom(message, domain.KindNotice, "You are invited to "+name+".")
	line.Quiet = s.asksForInvites(line.Nick)
	s.sink.Line(line)
}

// asksForInvites reports whether the person has blabbrr ask this bot for
// invites on every connection.
func (s *Session) asksForInvites(bot string) bool {
	return slices.ContainsFunc(s.config.InviteCommands, func(command string) bool {
		name, _, _ := strings.Cut(strings.TrimSpace(command), " ")
		return domain.Fold(name) == domain.Fold(bot)
	})
}

func (s *Session) onMode(message ircmsg.Message) {
	s.membersChanged(s.track(message), domain.NickChange{})
	if len(message.Params) < 2 {
		return
	}
	if target := message.Params[0]; domain.IsChannelName(target) {
		s.changeModes(target, message.Params[1], message.Params[2:])
		line := s.lineFrom(message, domain.KindMode, strings.Join(message.Params[1:], " "))
		line.Target = target
		s.sink.Line(line)
		return
	}
	if !s.isSelf(message.Params[0]) {
		return
	}
	if strings.HasPrefix(message.Params[1], "+") && strings.ContainsRune(message.Params[1], 'r') {
		s.markAuthenticated()
	}
}

var joinRefusals = []string{
	ircevent.ERR_TOOMANYCHANNELS, ircevent.ERR_CHANNELISFULL, ircevent.ERR_INVITEONLYCHAN, ircevent.ERR_BANNEDFROMCHAN,
	ircevent.ERR_BADCHANNELKEY, ircevent.ERR_BADCHANMASK, ircevent.ERR_NEEDREGGEDNICK, ircevent.ERR_UNAVAILRESOURCE,
	// A forward, a name the server does not allow, too many joins, a reserved
	// name, a channel for TLS and a channel for operators. Servers differ in
	// the names of these.
	linkedChannel, "479", "480", "485", "489", "520",
}

// linkedChannel says that the server joins another channel instead.
const linkedChannel = "470"

func (s *Session) onTargetError(message ircmsg.Message) {
	if len(message.Params) < 3 {
		return
	}
	// A nick may be unavailable too, and Rename reads that answer.
	if message.Command == ircevent.ERR_UNAVAILRESOURCE && !domain.IsChannelName(message.Params[1]) {
		return
	}
	retried := s.noteJoinRefusal(message)
	if s.relayWants(message) || s.claimLabel(&ircevent.Batch{Message: message}) || s.connectAnswer(message) {
		return
	}
	refused, unsure := s.refusedAt(message.Command, message.Params[1])
	text := message.Params[len(message.Params)-1]
	if message.Command == linkedChannel && len(message.Params) > 3 {
		text += " (" + message.Params[2] + ")"
	}
	line := errorLine(message.Params[1], text)
	line.InviteOnly = message.Command == ircevent.ERR_INVITEONLYCHAN
	line.BadKey = message.Command == ircevent.ERR_BADCHANNELKEY
	line.JoinRefused = slices.Contains(joinRefusals, message.Command)
	if !retried {
		unsure = s.complain(message.Params[1], line, refused, unsure)
	} else if refused != nil {
		s.answer(refused, receipt{turnedDown: true})
	}
	for _, entry := range unsure {
		s.answer(entry, receipt{})
	}
}

func (s *Session) noteJoinRefusal(message ircmsg.Message) (retried bool) {
	channel := message.Params[1]
	if message.HasTag("label") || !slices.Contains(joinRefusals, message.Command) {
		return false
	}
	if _, configured := s.configured(channel); !configured || s.roster.Seat(channel, "", "").Joined {
		return false
	}
	folded := domain.Fold(channel)
	s.mu.Lock()
	defer s.mu.Unlock()
	if !slices.Contains(s.refused, folded) {
		s.refused = append(s.refused, folded)
	}
	retried = slices.Contains(s.retrying, folded)
	s.retrying = slices.DeleteFunc(s.retrying, func(name string) bool { return name == folded })
	return retried
}

func (s *Session) onHostChanged(message ircmsg.Message) {
	if message.Command == "CHGHOST" && !s.isSelf(message.Nick()) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	refused := s.refused
	s.refused = nil
	for _, name := range refused {
		index := slices.IndexFunc(s.channels, named(name))
		if index < 0 || s.roster.Seat(name, "", "").Joined {
			continue
		}
		if !slices.Contains(s.retrying, name) {
			s.retrying = append(s.retrying, name)
		}
		_ = s.join(s.channels[index])
	}
}

func (s *Session) stopRetrying(name string) {
	folded := domain.Fold(name)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.retrying = slices.DeleteFunc(s.retrying, func(name string) bool { return name == folded })
}

func (s *Session) lineFrom(message ircmsg.Message, kind domain.MessageKind, text string) Line {
	nick := message.Nick()
	line := Line{Kind: kind, Nick: nick, Text: text, Time: sentAt(message), Self: nick != "" && s.isSelf(nick)}
	line.readIDs(message)
	line.readOrigin(message)
	return line
}

// sentAt is when the server says a message was sent, or now when it gave no
// time.
func sentAt(message ircmsg.Message) time.Time {
	if present, value := message.GetTag("time"); present {
		if parsed, err := time.Parse(time.RFC3339Nano, value); err == nil {
			return parsed
		}
	}
	return time.Now()
}

func (line *Line) readOrigin(message ircmsg.Message) {
	line.Command = message.Command
	if _, user, person := strings.Cut(message.Source, "!"); person {
		line.User = user
	}
	if present, account := message.GetTag("account"); present && account != "*" {
		line.Account = account
	}
}

func (line *Line) readIDs(message ircmsg.Message) {
	if present, value := message.GetTag("msgid"); present {
		line.MsgID = value
	}
	for _, tag := range []string{replyTag, draftReply} {
		if present, value := message.GetTag(tag); present && value != "" {
			line.ReplyTo = value
			break
		}
	}
}
func (line *Line) speech() bool {
	if body, isCTCP := strings.CutPrefix(line.Text, ctcpDelimiter); isCTCP {
		action, isAction := strings.CutPrefix(strings.TrimSuffix(body, ctcpDelimiter), "ACTION ")
		if !isAction {
			return false
		}
		line.Kind, line.Text = domain.KindAction, action
	}
	line.Text, line.Style = Styled(line.Text)
	return true
}
