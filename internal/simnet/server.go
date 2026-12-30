package simnet

import (
	"bufio"
	"cmp"
	"context"
	"crypto/tls"
	"encoding/base64"
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/ergochat/irc-go/ircmsg"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/guard"
)

const (
	upstreamsCap    = "soju.im/bouncer-networks"
	serverName      = "sim.blabbrr.test"
	clientQueue     = 16384
	clientIdleLimit = 10 * time.Minute
	writeTimeout    = 10 * time.Second
	roleModes       = "qaohv"
	roleSymbols     = "~&@%+"
)

type ChannelOptions struct {
	Key         string
	Name        string
	Topic       string
	TopicBy     string
	InviteOnly  bool
	TopicLocked bool
	Access      map[string]string
}

type Options struct {
	TLS          *tls.Config
	CaseMapping  string
	Received     func(string)
	Registration func(string, []string)
	Accounts     map[string]string
	Operators    map[string]string
	IgnoreSAJoin bool
	InviteBot    string
	InviteKey    string
	Channels     []ChannelOptions
	Upstreams    []Upstream
	Motd         []string
	MotdOnAsk    bool
	MotdReplies  map[string][]string
	Lacks        []string
	Supports     []string
	Withdraws    []string
	SilentDel    bool
	Rewrite      func(text string) string
	NickLength   int
	ListLimit    int
	AwayLimit    int

	FallbackReplies map[string][]string
	// LabelAll labels the answer to every command, as servers with
	// labeled-response do. Without it only messages are labeled.
	LabelAll bool

	// MessageReplies replaces normal delivery when it returns a non-nil script.
	MessageReplies func(target, label string) []string

	Outdated bool

	// Receipts asks for a confirmation after each message, as soju does.
	Receipts bool
	// ReceiptsOf asks only the clients with this username. soju answers too
	// slowly for a busy network.
	ReceiptsOf string
}

type Upstream struct {
	Username string
	Realname string
	Channels []string
	Name     string
	Host     string
	Port     int
	TLS      bool
	Nick     string
	State    string
	Archive  *Archive
	Account  string
	// Modes holds the modes that soju remembers of a channel, such as "+k sesame".
	Modes map[string]string
	// RefusesPause and RefusesResume are the errors that BouncerServ answers with.
	RefusesPause, RefusesResume string
	// HidesChannels leaves a question about the channels without an answer.
	HidesChannels func() bool
	// ChattersOverChannels puts something else among the channels, as soju does
	// when it has news for the person at that moment.
	ChattersOverChannels func() bool
}

type Heard struct {
	From    string
	Command string
	Target  string
	Text    string
	Tags    map[string]string
	ID      string
	by      *client
}

type Server struct {
	listener net.Listener
	options  Options
	msgids   atomic.Uint64

	mu       guard.Mutex
	closed   bool
	clients  map[*client]struct{}
	channels map[string]*channel
	ghosts   map[string]string
	accounts map[string]string
	away     map[string]string
	// hosts holds the user@host a host change gave a nick.
	hosts map[string]string
	// paused holds the networks that BouncerServ disabled.
	paused map[string]bool
	// realnames holds the real names of people who are not connected.
	realnames map[string]string
	heard     func(Heard)
	holding   bool
	held      []func()
	// holdingNames keeps member lists in heldNames until ReleaseNames.
	holdingNames bool
	heldNames    []func()
	// holdingParts keeps the answers to PART in heldParts until ReleaseParts.
	holdingParts bool
	heldParts    []func()
	// holdingArchive keeps the answers to CHATHISTORY in heldArchive until ReleaseArchive.
	holdingArchive bool
	heldArchive    []func()
	receipts       receipts
	shift          time.Duration
	// holdingJoins keeps each JOIN in heldJoins until ReleaseJoins.
	holdingJoins bool
	heldJoins    []func()
}

type channel struct {
	name        string
	topic       string
	topicBy     string
	topicAt     time.Time
	inviteOnly  bool
	topicLocked bool
	otherFlags  string
	key         string
	limit       int
	members     map[string]string
	roles       map[string]string
	invited     map[string]bool
	access      map[string]string
	lists       map[byte][]string
}

type client struct {
	conn       net.Conn
	out        chan string
	nick       string
	user       bool
	username   string
	registered bool
	shadow     bool
	operator   bool
	negotiate  bool
	caps       map[string]bool
	account    string
	realname   string
	lists      int
	aways      int
	again      *time.Timer
	// capture collects what the server says to this client while it answers
	// a labeled command.
	capture *[]string
}

func Listen(ctx context.Context, address string, options Options) (*Server, error) {
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", address)
	if err != nil {
		return nil, fmt.Errorf("simnet listen: %w", err)
	}
	if options.TLS != nil {
		listener = tls.NewListener(listener, options.TLS)
	}
	server := &Server{
		listener:  listener,
		options:   options,
		clients:   make(map[*client]struct{}),
		channels:  make(map[string]*channel),
		ghosts:    make(map[string]string),
		accounts:  make(map[string]string),
		away:      make(map[string]string),
		hosts:     make(map[string]string),
		paused:    make(map[string]bool),
		realnames: make(map[string]string),
	}
	for _, opts := range options.Channels {
		ch := newChannel(opts.Name)
		ch.key = opts.Key
		ch.topic, ch.topicBy, ch.topicAt, ch.inviteOnly, ch.topicLocked = opts.Topic, opts.TopicBy, time.Now(), opts.InviteOnly, opts.TopicLocked
		for nick, modes := range opts.Access {
			ch.access[domain.Fold(nick)] = modes
		}
		server.channels[domain.Fold(opts.Name)] = ch
	}
	if options.InviteBot != "" {
		server.ghosts[domain.Fold(options.InviteBot)] = options.InviteBot
	}
	context.AfterFunc(ctx, server.Close)
	go server.accept()
	return server, nil
}

func (s *Server) Addr() string { return s.listener.Addr().String() }

func (s *Server) Close() {
	_ = s.listener.Close()
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	s.DropConnections()
}

func (s *Server) DropConnections() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for c := range s.clients {
		s.disconnectLocked(c)
	}
}

func (s *Server) OnHeard(handler func(Heard)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.heard = handler
}

func (s *Server) Join(nick, channelName string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ghosts[domain.Fold(nick)] = nick
	ch := s.channelLocked(channelName)
	if _, present := ch.members[domain.Fold(nick)]; present || ch.banned(nick, s.accountOfLocked(nick)) || ch.key != "" || ch.limit > 0 && len(ch.members) >= ch.limit {
		return
	}
	ch.members[domain.Fold(nick)] = nick
	s.joinedLocked(ch, nick)
}

func (s *Server) SignIn(nick, account string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.accounts[domain.Fold(nick)] = account
}

func (s *Server) accountOfLocked(nick string) string {
	if c := s.clientLocked(nick); c != nil {
		return c.account
	}
	return s.accounts[domain.Fold(nick)]
}

// SetRealname gives a person who is not connected a real name. Without one
// the real name is the nick.
func (s *Server) SetRealname(nick, realname string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.realnames[domain.Fold(nick)] = realname
}

func (s *Server) realnameOfLocked(nick string) string {
	if c := s.clientLocked(nick); c != nil && c.realname != "" {
		return c.realname
	}
	return cmp.Or(s.realnames[domain.Fold(nick)], nick)
}

func (s *Server) joinedLocked(ch *channel, nick string) {
	account := cmp.Or(s.accountOfLocked(nick), "*")
	for c := range s.clients {
		if _, member := ch.members[domain.Fold(c.nick)]; !member || !c.registered {
			continue
		}
		if c.caps["extended-join"] {
			s.sendLocked(c, nick, "JOIN", ch.name, account, s.realnameOfLocked(nick))
		} else {
			s.sendLocked(c, nick, "JOIN", ch.name)
		}
	}
}

func (s *Server) signedInLocked(c *client) {
	notified := map[*client]bool{c: true}
	for _, ch := range s.channels {
		if _, present := ch.members[domain.Fold(c.nick)]; !present {
			continue
		}
		for other := range s.clients {
			if _, shares := ch.members[domain.Fold(other.nick)]; shares && other.registered && other.caps["account-notify"] && !notified[other] {
				notified[other] = true
				s.sendLocked(other, c.nick, "ACCOUNT", c.account)
			}
		}
	}
}

func (s *Server) whoLocked(c *client, params []string) {
	target, query := params[0], ""
	if len(params) > 1 {
		query = params[1]
	}
	fields, token, _ := strings.Cut(strings.TrimPrefix(query, "%"), ",")
	ch, known := s.channels[domain.Fold(target)]
	if !strings.HasPrefix(query, "%") {
		if known {
			for _, nick := range ch.members {
				s.numericLocked(c, "352", ch.name, nick, nick+".sim", serverName, nick, "H", "0 "+nick+" of Simnet")
			}
		}
		s.numericLocked(c, "315", target, "End of WHO list")
		return
	}
	if !known {
		s.numericLocked(c, "315", target, "End of WHO list")
		return
	}
	for _, nick := range ch.members {
		var reply []string
		for _, field := range "tcna" {
			if !strings.ContainsRune(fields, field) {
				continue
			}
			switch field {
			case 't':
				reply = append(reply, token)
			case 'c':
				reply = append(reply, ch.name)
			case 'n':
				reply = append(reply, nick)
			case 'a':
				reply = append(reply, cmp.Or(s.accountOfLocked(nick), "0"))
			}
		}
		s.numericLocked(c, "354", reply...)
	}
	s.numericLocked(c, "315", ch.name, "End of WHO list")
}

func (s *Server) Part(nick, channelName, reason string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ch := s.channelLocked(channelName)
	if _, present := ch.members[domain.Fold(nick)]; !present {
		return
	}
	s.broadcastLocked(ch, nil, nick, "PART", ch.name, reason)
	delete(ch.members, domain.Fold(nick))
	delete(ch.roles, domain.Fold(nick))
}

func (s *Server) Quit(nick, reason string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.quitLocked(nick, reason)
	delete(s.ghosts, domain.Fold(nick))
	delete(s.hosts, domain.Fold(nick))
	delete(s.realnames, domain.Fold(nick))
}

func (s *Server) Mode(by, channelName, change, nick string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ch := s.channelLocked(channelName)
	folded := domain.Fold(nick)
	if _, present := ch.members[folded]; !present || len(change) != 2 || strings.IndexByte(roleModes, change[1]) < 0 {
		return
	}
	ch.setRole(folded, change[1], change[0] == '+')
	s.broadcastLocked(ch, nil, by, "MODE", ch.name, change, ch.members[folded])
}

func (s *Server) Hold(nick string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ghosts[domain.Fold(nick)] = nick
}

func (s *Server) Say(nick, target, text string) {
	s.deliver(nick, "PRIVMSG", target, text, nil)
}

func (s *Server) SayTagged(nick, target, text string, tags map[string]string) {
	s.deliver(nick, "PRIVMSG", target, text, tags)
}

// Bare is a message without the host of its author, as the text logs of soju
// keep it. Replayed sends it as history, to live chat alone.
type Bare struct {
	Source, Command, Target, Text string
	At                            time.Time
	Replayed                      bool
}

func (s *Server) SayBare(said Bare) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tags := map[string]string{"time": said.At.UTC().Format("2006-01-02T15:04:05.000Z")}
	batch := "sim" + strconv.FormatUint(s.msgids.Add(1), 36)
	if said.Replayed {
		tags["batch"] = batch
	}
	message := ircmsg.MakeMessage(tags, said.Source, cmp.Or(said.Command, "PRIVMSG"), said.Target, said.Text)
	line, err := message.Line()
	if err != nil {
		return
	}
	for c := range s.clients {
		if said.Replayed && c.shadow {
			continue
		}
		if said.Replayed {
			s.taggedLocked(c, nil, "BATCH", "+"+batch, "chathistory", said.Target)
		}
		s.rawLocked(c, strings.TrimRight(line, "\r\n"))
		if said.Replayed {
			s.taggedLocked(c, nil, "BATCH", "-"+batch)
		}
	}
}

func (s *Server) Notice(nick, target, text string) {
	s.deliver(nick, "NOTICE", target, text, nil)
}

func (s *Server) Away(nick, message string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.away[domain.Fold(nick)] = message
}

// SetPassword changes the password of an account, for logins from now on.
func (s *Server) SetPassword(account, password string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.options.Accounts[account] = password
}

func (s *Server) HoldAnswers() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.holding = true
}

// HoldNames keeps back the member list a joining client gets until
// ReleaseNames, as a slow network does.
func (s *Server) HoldNames() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.holdingNames = true
}

// ReleaseNames sends the member lists held back since HoldNames, as they
// stand now.
func (s *Server) ReleaseNames() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.holdingNames = false
	for _, names := range s.heldNames {
		names()
	}
	s.heldNames = nil
}

// HoldJoins keeps back the answer to each JOIN until ReleaseJoins, as a
// network that slows down many joins does.
func (s *Server) HoldJoins() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.holdingJoins = true
}

// ReleaseJoins answers the JOINs held back since HoldJoins.
func (s *Server) ReleaseJoins() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.holdingJoins = false
	for _, join := range s.heldJoins {
		join()
	}
	s.heldJoins = nil
}

// HoldParts keeps back the answer to each PART until ReleaseParts, as a
// slow network does.
func (s *Server) HoldParts() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.holdingParts = true
}

// ReleaseParts answers the PARTs held back since HoldParts.
func (s *Server) ReleaseParts() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.holdingParts = false
	for _, part := range s.heldParts {
		part()
	}
	s.heldParts = nil
}

func (s *Server) ReleaseAnswers() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.holding = false
	for _, answer := range s.held {
		answer()
	}
	s.held = nil
}

func (s *Server) deliver(nick, command, target, text string, tags map[string]string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.nobodyHearsLocked() {
		return
	}
	stamp := s.stampLocked(tags)
	stamp.account = s.accountOfLocked(nick)
	if s.archiveLocked(stamp, nick, command, target, text) {
		return
	}
	if name := channelOf(target); domain.IsChannelName(name) {
		if ch := s.channelLocked(name); !ch.silenced(nick, s.accountOfLocked(nick)) {
			s.relayLocked(ch, nil, stamp, nick, command, target, text)
		}
		return
	}
	if recipient := s.clientLocked(target); recipient != nil {
		s.rawLocked(recipient, stamp.line(recipient, nick, command, target, text))
	}
}

// channelOf cuts the rank off a target such as @#chan. Everyone in the
// channel then hears the message, as if they all held that rank.
func channelOf(target string) string { return strings.TrimLeft(target, roleSymbols) }

func (s *Server) Members(channelName string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	names := make([]string, 0, len(s.channelLocked(channelName).members))
	for _, name := range s.channelLocked(channelName).members {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

func (s *Server) accept() {
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			return
		}
		c := &client{conn: conn, out: make(chan string, clientQueue), caps: make(map[string]bool)}
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			_ = conn.Close()
			return
		}
		s.clients[c] = struct{}{}
		s.mu.Unlock()
		go s.write(c)
		go s.read(c)
	}
}

func (s *Server) write(c *client) {
	for line := range c.out {
		_ = c.conn.SetWriteDeadline(time.Now().Add(writeTimeout))
		if _, err := c.conn.Write([]byte(line + "\r\n")); err != nil {
			_ = c.conn.Close()
			return
		}
	}
}

func (s *Server) read(c *client) {
	defer s.disconnect(c)
	scanner := bufio.NewScanner(c.conn)
	for {
		_ = c.conn.SetReadDeadline(time.Now().Add(clientIdleLimit))
		if !scanner.Scan() {
			return
		}
		if received := s.options.Received; received != nil {
			received(scanner.Text())
		}
		message, err := ircmsg.ParseLine(scanner.Text())
		if err != nil {
			continue
		}
		if heard, notify := s.handle(c, message); notify != nil {
			notify(heard)
		}
		if message.Command == "QUIT" {
			return
		}
	}
}

func (s *Server) disconnect(c *client) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.disconnectLocked(c)
}

func (s *Server) disconnectLocked(c *client) {
	if _, present := s.clients[c]; !present {
		return
	}
	delete(s.clients, c)
	if c.registered && !c.shadow {
		delete(s.away, domain.Fold(c.nick))
		s.quitLocked(c.nick, "Connection closed")
		// The next connection to take the nick starts with its own host.
		delete(s.hosts, domain.Fold(c.nick))
	}
	close(c.out)
	_ = c.conn.Close()
}

func (s *Server) handle(c *client, message ircmsg.Message) (Heard, func(Heard)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, present := s.clients[c]; !present {
		return Heard{}, nil
	}
	params := message.Params
	if label := s.labelOf(c, message); label != "" {
		captured := []string{}
		c.capture = &captured
		defer func() {
			c.capture = nil
			s.labelLocked(c, label, captured)
		}()
	}
	if hook := s.options.Registration; hook != nil {
		switch message.Command {
		case "USER", "PASS", "AUTHENTICATE", "JOIN", "PRIVMSG":
			hook(message.Command, params)
		}
	}
	switch message.Command {
	case "CAP":
		s.capLocked(c, params)
	case "AUTHENTICATE":
		s.authenticateLocked(c, params)
	case "NICK":
		if len(params) > 0 {
			s.nickLocked(c, params[0])
		}
	case "USER":
		c.user = true
		if len(params) >= 4 {
			c.username, c.realname = params[0], params[3]
		}
		s.registerLocked(c)
	case "METADATA":
		s.metadataLocked(c)
	case "PING":
		s.sendLocked(c, "", "PONG", serverName, lastParam(params))
	case "JOIN":
		if c.registered && len(params) > 0 {
			var keys []string
			if len(params) > 1 {
				keys = strings.Split(params[1], ",")
			}
			for index, name := range strings.Split(params[0], ",") {
				key := ""
				if index < len(keys) {
					key = keys[index]
				}
				if s.holdingJoins {
					s.heldJoins = append(s.heldJoins, func() {
						if _, connected := s.clients[c]; connected {
							s.joinLocked(c, name, key)
						}
					})
				} else {
					s.joinLocked(c, name, key)
				}
			}
		}
	case "PART":
		if c.registered && len(params) > 0 {
			name := params[0]
			if s.holdingParts {
				s.heldParts = append(s.heldParts, func() { s.partLocked(c, name) })
			} else {
				s.partLocked(c, name)
			}
		}
	case "PRIVMSG", "NOTICE":
		if c.registered && len(params) > 1 {
			if len(s.options.Upstreams) > 0 && message.Command == "PRIVMSG" && params[0] == "BouncerServ" {
				s.serviceLocked(c, params[1])
				return Heard{}, nil
			}
			return s.privmsgLocked(c, message)
		}
	case "WHOIS":
		if c.registered && len(params) > 0 {
			s.whoisLocked(c, lastParam(params))
		}
	case "LIST":
		if c.registered {
			s.channelsLocked(c, lastParam(params))
		}
	case "AWAY":
		if c.registered {
			s.awayLocked(c, lastParam(params))
		}
	case "WHO":
		if len(params) > 0 {
			s.whoLocked(c, params)
		}
	case "MOTD":
		if !c.registered {
			break
		}
		if replies, ok := s.options.MotdReplies[lastParam(params)]; ok {
			for _, line := range replies {
				s.rawLocked(c, line)
			}
		} else {
			s.motdLocked(c)
		}
	case "VERSION":
		if answers, scripted := s.options.FallbackReplies[message.Command]; scripted {
			for _, line := range answers {
				s.rawLocked(c, line)
			}
			break
		}
		s.numericLocked(c, "351", "Simnet-1.0", serverName, "Local IRC simulator")
	case "ISON":
		if len(params) == 0 {
			s.numericLocked(c, "461", "ISON", "Not enough parameters")
			break
		}
		var online []string
		for _, name := range params {
			if s.onlineLocked(name) {
				online = append(online, name)
			}
		}
		s.numericLocked(c, "303", strings.Join(online, " "))
	case "REHASH":
		s.numericLocked(c, "481", "Permission denied")
	case "SAJOIN":
		if s.options.IgnoreSAJoin {
			break
		}
		if !c.operator {
			s.numericLocked(c, "481", "Permission denied")
			break
		}
		if len(params) == 1 || len(params) == 2 && domain.Fold(params[0]) == domain.Fold(c.nick) {
			s.joinLocked(c, lastParam(params), "")
		} else {
			s.numericLocked(c, "461", "SAJOIN", "Invalid parameters")
		}
	case "OPER":
		code, text := "464", "Password incorrect"
		if c.registered && len(params) == 2 && params[1] != "" && s.options.Operators[params[0]] == params[1] {
			c.operator = true
			code, text = "381", "You are now an IRC operator"
		}
		s.answerLocked(c, "", ircmsg.MakeMessage(nil, serverName, code, c.nick, text))
	case "TOPIC":
		if c.registered && len(params) > 0 {
			s.topicLocked(c, params)
		}
	case "MODE":
		if c.registered && len(params) > 0 && !s.cachedModesLocked(c, params) {
			s.modeLocked(c, params)
		}
	case "KICK":
		if c.registered {
			s.kickLocked(c, params)
		}
	case "INVITE":
		if c.registered {
			s.inviteLocked(c, params)
		}
	case "BOUNCER":
		s.bouncerLocked(c, params)
	case "CHATHISTORY":
		s.chatHistoryLocked(c, params)
	case "PONG":
		s.receipts.answer(lastParam(params))
	case "QUIT", "BATCH":
	case "TAGMSG":
		if c.registered && !c.caps["message-tags"] {
			s.numericLocked(c, "421", message.Command, "Unknown command")
		}
	default:
		answers, scripted := s.options.FallbackReplies[message.Command]
		for _, line := range answers {
			s.rawLocked(c, line)
		}
		if c.registered && !scripted {
			s.numericLocked(c, "421", message.Command, "Unknown command")
		}
	}
	return Heard{}, nil
}

func (s *Server) capLocked(c *client, params []string) {
	if len(params) == 0 {
		return
	}
	switch params[0] {
	case "LS":
		c.negotiate = true
		s.sendLocked(c, "", "CAP", "*", "LS", strings.Join(s.offeredLocked(), " "))
	case "REQ":
		if c.registered && s.holding {
			s.held = append(s.held, func() {
				if _, connected := s.clients[c]; connected {
					s.capLocked(c, params)
				}
			})
			return
		}
		c.negotiate = !c.registered
		requested := strings.Fields(lastParam(params))
		if !slices.ContainsFunc(requested, func(name string) bool { return !s.offersLocked(name) }) {
			for _, name := range requested {
				c.caps[name] = true
			}
			s.sendLocked(c, "", "CAP", "*", "ACK", lastParam(params))
			return
		}
		s.sendLocked(c, "", "CAP", "*", "NAK", lastParam(params))
	case "END":
		c.negotiate = false
		s.registerLocked(c)
	}
}

func (s *Server) Offer(names ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.options.Lacks = slices.DeleteFunc(slices.Clone(s.options.Lacks), func(name string) bool { return slices.Contains(names, name) })
	for c := range s.clients {
		if c.registered && c.caps["cap-notify"] {
			s.sendLocked(c, "", "CAP", c.nick, "NEW", strings.Join(names, " "))
		}
	}
}

func (s *Server) Support(tokens ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.options.Supports = tokens
}

func (s *Server) Withdraw(names ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.options.Lacks = slices.Concat(s.options.Lacks, names)
}

func (s *Server) offeredLocked() []string {
	offered := []string{
		"sasl", "server-time", "message-tags", "multi-prefix", "userhost-in-names", "extended-join", "account-notify",
		"batch", "echo-message", "labeled-response", "cap-notify", "account-tag", "away-notify", "invite-notify", "setname",
		"chghost",
	}
	if len(s.options.Upstreams) > 0 {
		offered = append(offered, upstreamsCap)
	}
	if slices.ContainsFunc(s.options.Upstreams, func(u Upstream) bool { return u.Archive != nil }) {
		offered = append(offered, historyCap)
	}
	if live := s.liveArchiveLocked(); live != nil && len(live.Blocked) > 0 {
		offered = append(offered, metadataCap)
	}
	return slices.DeleteFunc(offered, func(name string) bool { return slices.Contains(s.options.Lacks, name) })
}

func (s *Server) offersLocked(name string) bool {
	return slices.Contains(s.offeredLocked(), name)
}

func (s *Server) authenticateLocked(c *client, params []string) {
	if len(params) == 0 {
		return
	}
	if params[0] == "PLAIN" {
		s.rawLocked(c, "AUTHENTICATE +")
		return
	}
	decoded, err := base64.StdEncoding.DecodeString(params[0])
	fields := strings.Split(string(decoded), "\x00")
	if err != nil || len(fields) != 3 || !s.validLogin(fields[1], fields[2]) {
		s.numericLocked(c, "904", "SASL authentication failed")
		return
	}
	c.account = fields[1]
	c.shadow = s.liveArchiveLocked() != nil && !s.livesLocked(c)
	s.numericLocked(c, "900", cmpNick(c.nick)+"!sim@sim", c.account, "You are now logged in as "+c.account)
	s.numericLocked(c, "903", "SASL authentication successful")
}

func (s *Server) validLogin(account, password string) bool {
	if len(s.options.Upstreams) > 0 {
		account, _, _ = strings.Cut(account, "/")
		account, _, _ = strings.Cut(account, "@")
	}
	expected, known := s.options.Accounts[account]
	return known && expected == password
}

func (s *Server) nickLocked(c *client, nick string) {
	if limit := s.options.NickLength; limit > 0 && len(nick) > limit {
		nick = nick[:limit]
	}
	if c.registered && c.nick == nick {
		return
	}
	if s.nickTakenLocked(nick, c) {
		s.sendLocked(c, "", "433", cmpNick(c.nick), nick, "Nickname is already in use")
		return
	}
	if !c.registered {
		c.nick = nick
		s.registerLocked(c)
		return
	}
	previous := c.nick
	if message, away := s.away[domain.Fold(previous)]; away {
		delete(s.away, domain.Fold(previous))
		s.away[domain.Fold(nick)] = message
	}
	var seated []*channel
	for _, ch := range s.channels {
		if _, present := ch.members[domain.Fold(previous)]; present {
			roles := ch.roles[domain.Fold(previous)]
			delete(ch.members, domain.Fold(previous))
			delete(ch.roles, domain.Fold(previous))
			ch.members[domain.Fold(nick)] = nick
			if roles != "" {
				ch.roles[domain.Fold(nick)] = roles
			}
			seated = append(seated, ch)
		}
	}
	c.nick = nick
	for other := range s.clients {
		if other.registered {
			s.sendLocked(other, previous, "NICK", nick)
		}
	}
	// The NICK line came from the old prefix. A changed host then follows
	// the new nick.
	if changed, found := s.hosts[domain.Fold(previous)]; found {
		delete(s.hosts, domain.Fold(previous))
		s.hosts[domain.Fold(nick)] = changed
	}
	for _, ch := range seated {
		s.grantAccessLocked(ch, nick)
	}
}

func (s *Server) onlineLocked(nick string) bool {
	_, ghost := s.ghosts[domain.Fold(nick)]
	c := s.clientLocked(nick)
	return ghost || c != nil && c.registered
}

func (s *Server) nickTakenLocked(nick string, asking *client) bool {
	if _, ghost := s.ghosts[domain.Fold(nick)]; ghost {
		return true
	}
	other := s.clientLocked(nick)
	return other != nil && other != asking && s.liveArchiveLocked() == nil
}

func (s *Server) bouncerLocked(c *client, params []string) {
	if len(s.options.Upstreams) == 0 {
		s.numericLocked(c, "421", "BOUNCER", "Unknown command")
		return
	}
	if len(params) == 0 || !strings.EqualFold(params[0], "LISTNETWORKS") {
		return
	}
	if !c.caps[upstreamsCap] {
		s.sendLocked(c, "", "FAIL", "BOUNCER", "INVALID_CAP", "LISTNETWORKS", "the soju.im/bouncer-networks capability is not enabled")
		return
	}
	batch := "sim" + strconv.FormatUint(s.msgids.Add(1), 36)
	s.taggedLocked(c, nil, "BATCH", "+"+batch, upstreamsCap)
	for index, upstream := range s.options.Upstreams {
		s.taggedLocked(c, map[string]string{"batch": batch}, "BOUNCER", "NETWORK", strconv.Itoa(index+1), upstream.attributes())
	}
	s.taggedLocked(c, nil, "BATCH", "-"+batch)
}

func (u Upstream) attributes() string {
	pairs := []string{
		"name=" + ircmsg.EscapeTagValue(u.Name),
		"host=" + ircmsg.EscapeTagValue(u.Host),
		"port=" + strconv.Itoa(u.Port),
		"tls=" + map[bool]string{true: "1", false: "0"}[u.TLS],
		"nickname=" + ircmsg.EscapeTagValue(u.Nick),
		"username=" + ircmsg.EscapeTagValue(u.Username),
		"realname=" + ircmsg.EscapeTagValue(u.Realname),
		"state=" + ircmsg.EscapeTagValue(u.State),
	}
	return strings.Join(pairs, ";")
}

func (s *Server) taggedLocked(c *client, tags map[string]string, command string, params ...string) {
	message := ircmsg.MakeMessage(tags, serverName, command, params...)
	line, err := message.Line()
	if err == nil {
		s.rawLocked(c, strings.TrimRight(line, "\r\n"))
	}
}

func (s *Server) registerLocked(c *client) {
	if c.registered || c.negotiate || c.nick == "" || !c.user {
		return
	}
	c.registered = true
	s.numericLocked(c, "001", "Welcome to Simnet "+c.nick)
	if len(s.options.Upstreams) > 0 || s.options.Receipts {
		s.sendLocked(c, "", "004", c.nick, serverName, "soju", "aiwroO", "OovaimnqpsrtklbeI")
	}
	for _, name := range s.options.Withdraws {
		delete(c.caps, name)
	}
	if len(s.options.Withdraws) > 0 && c.caps["cap-notify"] && !s.options.SilentDel {
		s.sendLocked(c, "", "CAP", c.nick, "DEL", strings.Join(s.options.Withdraws, " "))
	}
	s.sendLocked(c, "", "005", c.nick, "CASEMAPPING="+cmp.Or(s.options.CaseMapping, "rfc1459"), "CHANTYPES=#", "NETWORK=Simnet", "PREFIX=("+roleModes+")"+roleSymbols, "CHANMODES="+listModes+",k,l,"+flagModes, "EXTBAN=~,aq", "TOPICLEN=300", "STATUSMSG="+roleSymbols, "WHOX", "are supported by this server")
	if tokens := s.historySupportLocked(); len(tokens) > 0 {
		s.sendLocked(c, "", "005", append(append([]string{c.nick}, tokens...), "are supported by this server")...)
	}
	if tokens := s.options.Supports; len(tokens) > 0 {
		s.sendLocked(c, "", "005", append(append([]string{c.nick}, tokens...), "are supported by this server")...)
	}
	if s.options.MotdOnAsk {
		s.numericLocked(c, "422", "Use /motd to read the message of the day")
		return
	}
	s.sendLocked(c, "", "005", c.nick, "MONITOR=100", "are supported by this server")
	s.motdLocked(c)
}

func (s *Server) motdLocked(c *client) {
	if len(s.options.Motd) == 0 {
		s.numericLocked(c, "422", "MOTD File is missing")
		return
	}
	s.numericLocked(c, "375", "- "+serverName+" Message of the Day -")
	for _, line := range s.options.Motd {
		s.numericLocked(c, "372", "- "+line)
	}
	s.numericLocked(c, "376", "End of /MOTD command.")
}

func (s *Server) SetTopic(nick, channelName, topic string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.setTopicLocked(s.channelLocked(channelName), nick, topic)
}

func (s *Server) setTopicLocked(ch *channel, nick, topic string) {
	ch.topic, ch.topicBy, ch.topicAt = topic, nick, time.Now()
	s.broadcastLocked(ch, nil, nick, "TOPIC", ch.name, topic)
}

func (s *Server) topicLocked(c *client, params []string) {
	ch := s.channelLocked(params[0])
	if _, present := ch.members[domain.Fold(c.nick)]; !present {
		s.numericLocked(c, "442", ch.name, "You're not on that channel")
		return
	}
	if len(params) > 1 {
		if ch.topicLocked && ch.standing(c.nick) < standings['h'] {
			s.numericLocked(c, "482", ch.name, "You're not channel operator")
			return
		}
		s.setTopicLocked(ch, c.nick, params[1])
		return
	}
	s.topicReplyLocked(c, ch)
}

func (s *Server) topicReplyLocked(c *client, ch *channel) {
	if ch.topic == "" {
		s.numericLocked(c, "331", ch.name, "No topic is set")
		return
	}
	s.numericLocked(c, "332", ch.name, ch.topic)
	if ch.topicBy != "" {
		s.numericLocked(c, "333", ch.name, ch.topicBy, strconv.FormatInt(ch.topicAt.Unix(), 10))
	}
}

func (s *Server) joinLocked(c *client, name, key string) {
	ch := s.channelLocked(name)
	folded := domain.Fold(c.nick)
	if _, present := ch.members[folded]; present {
		return
	}
	if ch.inviteOnly && !ch.invited[folded] {
		s.numericLocked(c, "473", ch.name, "Cannot join channel (+i)")
		return
	}
	if ch.banned(c.nick, c.account) {
		s.numericLocked(c, "474", ch.name, "Cannot join channel (+b)")
		return
	}
	if ch.key != "" && key != ch.key {
		s.numericLocked(c, "475", ch.name, "Cannot join channel (+k)")
		return
	}
	if ch.limit > 0 && len(ch.members) >= ch.limit {
		s.numericLocked(c, "471", ch.name, "Cannot join channel (+l)")
		return
	}
	ch.members[folded] = c.nick
	s.joinedLocked(ch, c.nick)
	s.grantAccessLocked(ch, c.nick)
	if ch.topic != "" {
		s.topicReplyLocked(c, ch)
	}
	if s.holdingNames {
		s.heldNames = append(s.heldNames, func() {
			if _, connected := s.clients[c]; connected {
				s.namesLocked(c, ch)
			}
		})
		return
	}
	s.namesLocked(c, ch)
}

func (s *Server) namesLocked(c *client, ch *channel) {
	names := make([]string, 0, len(ch.members))
	for folded, member := range ch.members {
		prefix := ch.roles[folded]
		if !c.caps["multi-prefix"] && prefix != "" {
			prefix = prefix[:1]
		}
		if c.caps["userhost-in-names"] {
			member = s.sourceLocked(member)
		}
		names = append(names, prefix+member)
	}
	slices.SortFunc(names, func(a, b string) int {
		return strings.Compare(strings.TrimLeft(a, roleSymbols), strings.TrimLeft(b, roleSymbols))
	})
	for chunk := range slices.Chunk(names, 20) {
		s.numericLocked(c, "353", "=", ch.name, strings.Join(chunk, " "))
	}
	s.numericLocked(c, "366", ch.name, "End of /NAMES list")
}

func (s *Server) partLocked(c *client, name string) {
	ch := s.channelLocked(name)
	if _, present := ch.members[domain.Fold(c.nick)]; present {
		s.broadcastLocked(ch, nil, c.nick, "PART", ch.name)
		delete(ch.members, domain.Fold(c.nick))
		delete(ch.roles, domain.Fold(c.nick))
	} else {
		s.numericLocked(c, "442", ch.name, "You are not in that channel.")
	}
}

func (s *Server) privmsgLocked(c *client, message ircmsg.Message) (Heard, func(Heard)) {
	label := ""
	if present, value := message.GetTag("label"); present && c.caps["labeled-response"] && c.caps["batch"] {
		label = value
	}
	if reply := s.options.MessageReplies; reply != nil {
		if lines := reply(message.Params[0], label); lines != nil {
			for _, line := range lines {
				s.rawLocked(c, line)
			}
			return Heard{}, nil
		}
	}
	var (
		answers  []ircmsg.Message
		services []func()
		heard    Heard
		notify   func(Heard)
	)
	for target := range strings.SplitSeq(message.Params[0], ",") {
		stamp := s.stampLocked(message.ClientOnlyTags())
		stamp.account = c.account
		got, service, delivered := s.sayLocked(c, message.Command, target, message.Params[1], stamp)
		answers = append(answers, got...)
		switch {
		case service != nil:
			services = append(services, service)
		case delivered:
			heard, notify = Heard{From: c.nick, Command: message.Command, Target: target, Text: message.Params[1], Tags: stamp.client, ID: stamp.msgid, by: c}, s.heard
		}
	}
	s.answerLocked(c, label, answers...)
	for _, service := range services {
		service()
	}
	return heard, notify
}

func (s *Server) sayLocked(c *client, command, target, text string, stamp stamp) ([]ircmsg.Message, func(), bool) {
	if s.options.Rewrite != nil {
		text = s.options.Rewrite(text)
	}
	refusal := func(code, reason string) ([]ircmsg.Message, func(), bool) {
		return []ircmsg.Message{ircmsg.MakeMessage(nil, serverName, code, cmpNick(c.nick), target, reason)}, nil, false
	}
	var answers []ircmsg.Message
	if c.caps["echo-message"] {
		answers = append(answers, stamp.message(c, c.nick, command, target, text))
	}
	switch {
	case domain.IsChannelName(channelOf(target)):
		ch := s.channelLocked(channelOf(target))
		if _, present := ch.members[domain.Fold(c.nick)]; !present || ch.silenced(c.nick, c.account) {
			return refusal("404", "Cannot send to channel")
		}
		s.archiveLocked(stamp, c.nick, command, target, text)
		s.relayLocked(ch, c, stamp, c.nick, command, target, text)
	case strings.EqualFold(target, "NickServ"):
		return answers, func() { s.nickServLocked(c, text) }, true
	case s.options.InviteBot != "" && strings.EqualFold(target, s.options.InviteBot):
		s.archiveLocked(stamp, c.nick, command, target, text)
		return answers, func() { s.inviteBotLocked(c, text) }, true
	default:
		recipient := s.clientLocked(target)
		if _, ghost := s.ghosts[domain.Fold(target)]; recipient == nil && !ghost {
			return refusal("401", "No such nick/channel")
		}
		s.archiveLocked(stamp, c.nick, command, target, text)
		if recipient != nil {
			s.rawLocked(recipient, stamp.line(recipient, c.nick, command, target, text))
		}
		if message, away := s.away[domain.Fold(target)]; away {
			answers = append(answers, ircmsg.MakeMessage(nil, serverName, "301", cmpNick(c.nick), target, message))
		}
	}
	return answers, nil, true
}

func (s *Server) answerLocked(c *client, label string, answers ...ircmsg.Message) {
	if s.holding {
		s.held = append(s.held, func() { s.answerNowLocked(c, label, answers) })
		return
	}
	s.answerNowLocked(c, label, answers)
}

func (s *Server) answerNowLocked(c *client, label string, answers []ircmsg.Message) {
	if _, connected := s.clients[c]; !connected {
		return
	}
	switch {
	case label == "":
		for _, answer := range answers {
			s.messageLocked(c, answer)
		}
	case len(answers) == 0:
		s.taggedLocked(c, map[string]string{"label": label}, "ACK")
	case len(answers) == 1:
		answers[0].SetTag("label", label)
		s.messageLocked(c, answers[0])
	default:
		batch := "sim" + strconv.FormatUint(s.msgids.Add(1), 36)
		s.taggedLocked(c, map[string]string{"label": label}, "BATCH", "+"+batch, "labeled-response")
		for _, answer := range answers {
			answer.SetTag("batch", batch)
			s.messageLocked(c, answer)
		}
		s.taggedLocked(c, nil, "BATCH", "-"+batch)
	}
}

func (s *Server) messageLocked(c *client, message ircmsg.Message) {
	if line, err := message.Line(); err == nil {
		s.rawLocked(c, strings.TrimRight(line, "\r\n"))
	}
}

type stamp struct {
	msgid   string
	at      string
	account string
	client  map[string]string
	hosts   map[string]string
}

func (s *Server) stampLocked(client map[string]string) stamp {
	now := time.Now().Add(s.shift)
	if live := s.liveArchiveLocked(); live != nil {
		now = live.kept(now)
	}
	return stamp{
		msgid:  "sim" + strconv.FormatUint(s.msgids.Add(1), 36),
		at:     now.UTC().Format("2006-01-02T15:04:05.000Z"),
		client: client,
		hosts:  s.hosts,
	}
}

func (m stamp) message(c *client, source, command string, params ...string) ircmsg.Message {
	tags := make(map[string]string)
	if c.caps["server-time"] {
		tags["time"] = m.at
	}
	message := ircmsg.MakeMessage(tags, sourceWith(m.hosts, source), command, params...)
	if c.caps["message-tags"] {
		message.SetTag("msgid", m.msgid)
		for name, value := range m.client {
			message.SetTag(name, value)
		}
	}
	if c.caps["account-tag"] && m.account != "" {
		message.SetTag("account", m.account)
	}
	return message
}

func (m stamp) line(c *client, source, command string, params ...string) string {
	message := m.message(c, source, command, params...)
	line, err := message.Line()
	if err != nil {
		return ""
	}
	return strings.TrimRight(line, "\r\n")
}

func (s *Server) relayLocked(ch *channel, except *client, stamp stamp, source, command string, params ...string) {
	for c := range s.clients {
		if c == except || !c.registered || c.shadow {
			continue
		}
		if _, member := ch.members[domain.Fold(c.nick)]; member {
			s.rawLocked(c, stamp.line(c, source, command, params...))
		}
	}
}

func (s *Server) nickServLocked(c *client, text string) {
	fields := strings.Fields(text)
	if len(fields) < 2 || !strings.EqualFold(fields[0], "IDENTIFY") {
		s.sendLocked(c, "NickServ", "NOTICE", c.nick, "Unknown command.")
		return
	}
	account, password := c.nick, fields[1]
	if len(fields) > 2 {
		account, password = fields[1], fields[2]
	}
	if !s.validLogin(account, password) {
		s.sendLocked(c, "NickServ", "NOTICE", c.nick, "Invalid password for "+account+".")
		return
	}
	c.account = account
	s.signedInLocked(c)
	s.sendLocked(c, "NickServ", "NOTICE", c.nick, "You are now identified for "+account+".")
	s.sendLocked(c, "", "MODE", c.nick, "+r")
}

func (s *Server) inviteBotLocked(c *client, text string) {
	fields := strings.Fields(text)
	bot := s.options.InviteBot
	if len(fields) != 4 || !strings.EqualFold(fields[0], "enter") || fields[3] != s.options.InviteKey {
		s.sendLocked(c, bot, "NOTICE", c.nick, "Invalid IRC key or command. Use: enter #channel username irckey")
		return
	}
	ch := s.channelLocked(fields[1])
	ch.invited[domain.Fold(c.nick)] = true
	s.sendLocked(c, bot, "INVITE", c.nick, ch.name)
}

func (s *Server) quitLocked(nick, reason string) {
	folded := domain.Fold(nick)
	notified := make(map[*client]bool)
	for _, ch := range s.channels {
		if _, present := ch.members[folded]; !present {
			continue
		}
		delete(ch.members, folded)
		delete(ch.roles, folded)
		for other := range s.clients {
			if _, shares := ch.members[domain.Fold(other.nick)]; shares && other.registered && !notified[other] {
				notified[other] = true
				s.sendLocked(other, nick, "QUIT", reason)
			}
		}
	}
	for other := range s.clients {
		if other.registered && !notified[other] && domain.Fold(other.nick) != folded {
			s.sendLocked(other, nick, "QUIT", reason)
		}
	}
}

func (s *Server) channelLocked(name string) *channel {
	folded := domain.Fold(name)
	if ch, known := s.channels[folded]; known {
		return ch
	}
	ch := newChannel(name)
	s.channels[folded] = ch
	return ch
}

func newChannel(name string) *channel {
	return &channel{
		name: name, members: make(map[string]string), roles: make(map[string]string), invited: make(map[string]bool),
		access: make(map[string]string), lists: make(map[byte][]string),
	}
}

func (s *Server) nickOf(c *client) (nick string, connected bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, connected = s.clients[c]
	return c.nick, connected
}

func (s *Server) clientLocked(nick string) *client {
	for c := range s.clients {
		if c.registered && !c.shadow && domain.Fold(c.nick) == domain.Fold(nick) {
			return c
		}
	}
	return nil
}

func (s *Server) broadcastLocked(ch *channel, except *client, source, command string, params ...string) {
	for c := range s.clients {
		if c == except || !c.registered || c.shadow {
			continue
		}
		if _, member := ch.members[domain.Fold(c.nick)]; member {
			s.sendLocked(c, source, command, params...)
		}
	}
}

func (s *Server) numericLocked(c *client, code string, params ...string) {
	s.sendLocked(c, "", code, append([]string{cmpNick(c.nick)}, params...)...)
}

func (s *Server) sendLocked(c *client, source, command string, params ...string) {
	prefix := serverName
	if source != "" {
		prefix = s.sourceLocked(source)
	}
	var tags map[string]string
	if command == "PRIVMSG" || command == "NOTICE" {
		tags = make(map[string]string)
		if c.caps["server-time"] {
			tags["time"] = time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
		}
		if c.caps["message-tags"] {
			tags["msgid"] = "sim" + strconv.FormatUint(s.msgids.Add(1), 36)
		}
	}
	message := ircmsg.MakeMessage(tags, prefix, command, params...)
	line, err := message.Line()
	if err != nil {
		return
	}
	s.rawLocked(c, strings.TrimRight(line, "\r\n"))
}

func (s *Server) rawLocked(c *client, line string) {
	if c.capture != nil {
		*c.capture = append(*c.capture, line)
		return
	}
	lines := []string{line}
	if s.options.Receipts || s.options.ReceiptsOf != "" && s.options.ReceiptsOf == c.username {
		if token, asks := s.receipts.ask(line); asks {
			lines = append(lines, "PING "+token)
		}
	}
	for _, line := range lines {
		select {
		case c.out <- line:
		default:
			_ = c.conn.Close()
		}
	}
}

func lastParam(params []string) string {
	if len(params) == 0 {
		return ""
	}
	return params[len(params)-1]
}

func cmpNick(nick string) string {
	if nick == "" {
		return "*"
	}
	return nick
}

// labelOf returns the label of a command that the server answers as a whole.
// Messages and operator sign-in label their own answers.
func (s *Server) labelOf(c *client, message ircmsg.Message) string {
	switch message.Command {
	case "PRIVMSG", "NOTICE", "OPER", "CAP", "QUIT", "BATCH":
		return ""
	}
	present, label := message.GetTag("label")
	if !present || !s.options.LabelAll || !c.registered || !c.caps["labeled-response"] || !c.caps["batch"] {
		return ""
	}
	return label
}

func (s *Server) labelLocked(c *client, label string, lines []string) {
	answers := make([]ircmsg.Message, 0, len(lines))
	for _, line := range lines {
		if answer, err := ircmsg.ParseLine(line); err == nil {
			answers = append(answers, answer)
		}
	}
	s.answerNowLocked(c, label, answers)
}

// AwayNotify marks a person away, or back with "", and tells the clients that
// share a channel with them and asked for away-notify.
func (s *Server) AwayNotify(nick, message string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if message == "" {
		delete(s.away, domain.Fold(nick))
	} else {
		s.away[domain.Fold(nick)] = message
	}
	s.awayNotifyLocked(nick, message)
}

func (s *Server) awayNotifyLocked(nick, message string) {
	var params []string
	if message != "" {
		params = []string{message}
	}
	for c := range s.clients {
		if !c.registered || !c.caps["away-notify"] || domain.Fold(c.nick) == domain.Fold(nick) || !s.shareChannelLocked(c.nick, nick) {
			continue
		}
		s.sendLocked(c, nick, "AWAY", params...)
	}
}

func (s *Server) shareChannelLocked(a, b string) bool {
	for _, ch := range s.channels {
		_, first := ch.members[domain.Fold(a)]
		_, second := ch.members[domain.Fold(b)]
		if first && second {
			return true
		}
	}
	return false
}

// AccountNotify signs a person in to an account, or out with "", and tells
// the clients that share a channel with them and asked for account-notify.
func (s *Server) AccountNotify(nick, account string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if c := s.clientLocked(nick); c != nil {
		c.account = account
	} else {
		s.accounts[domain.Fold(nick)] = account
	}
	for c := range s.clients {
		if c.registered && c.caps["account-notify"] && s.shareChannelLocked(c.nick, nick) {
			s.sendLocked(c, nick, "ACCOUNT", cmp.Or(account, "*"))
		}
	}
}

// ChangeHost gives a person a new user name and host, and tells the clients
// that share a channel with them and asked for chghost. The line comes from
// the user name and host they had before.
func (s *Server) ChangeHost(nick, user, host string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for c := range s.clients {
		if c.registered && c.caps["chghost"] && s.shareChannelLocked(c.nick, nick) {
			s.sendLocked(c, nick, "CHGHOST", user, host)
		}
	}
	s.hosts[domain.Fold(nick)] = user + "@" + host
}

// sourceLocked returns the prefix of a nick, with the user name and host a
// host change gave it.
func (s *Server) sourceLocked(nick string) string {
	return sourceWith(s.hosts, nick)
}

func sourceWith(hosts map[string]string, nick string) string {
	if changed, found := hosts[domain.Fold(nick)]; found {
		return nick + "!" + changed
	}
	return sourceOf(nick)
}

// AwayOf returns the away message the server has for a nick.
func (s *Server) AwayOf(nick string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.away[domain.Fold(nick)]
}

// Invite invites nick to a channel on behalf of by, as a channel operator
// would, and tells the members that asked for invite-notify.
func (s *Server) Invite(by, nick, channelName string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ch := s.channelLocked(channelName)
	ch.invited[domain.Fold(nick)] = true
	if recipient := s.clientLocked(nick); recipient != nil {
		s.sendLocked(recipient, by, "INVITE", recipient.nick, ch.name)
	}
	s.inviteNotifyLocked(ch, by, nick)
}

func (s *Server) inviteNotifyLocked(ch *channel, by, nick string) {
	for c := range s.clients {
		if _, member := ch.members[domain.Fold(c.nick)]; !member || !c.registered || !c.caps["invite-notify"] {
			continue
		}
		if folded := domain.Fold(c.nick); folded == domain.Fold(by) || folded == domain.Fold(nick) {
			continue
		}
		s.sendLocked(c, by, "INVITE", nick, ch.name)
	}
}
