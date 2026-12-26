package ircconn

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/ergochat/irc-go/ircevent"
	"github.com/ergochat/irc-go/ircmsg"
)

const (
	serviceNick      = "BouncerServ"
	serviceWait      = 15 * time.Second
	awayBeforeSignIn = "AWAY :*\r\n"
)

// ServiceRefusedError is what BouncerServ answered instead of doing what it was asked.
type ServiceRefusedError string

func (e ServiceRefusedError) Error() string { return string(e) }

// SojuControl talks to BouncerServ on a connection of its own, bound to one
// network, so that the live connection is left alone.
type SojuControl struct {
	conn    *ircevent.Connection
	network string
	lost    <-chan struct{}
}

type SojuLink struct {
	Paused    bool
	Connected bool
	// Problem is what soju says about a network that it cannot connect.
	Problem string
}

type ChannelModes struct {
	Name       string
	InviteOnly bool
	Keyed      bool
	// Key is empty if the server keeps it from members.
	Key string
}

func OpenSojuControl(ctx context.Context, login HistoryLogin) (*SojuControl, error) {
	conn := bouncerConnection(ctx, login)
	lost := make(chan struct{})
	var gone atomic.Bool
	conn.AddDisconnectCallback(func(ircmsg.Message) {
		if gone.CompareAndSwap(false, true) {
			close(lost)
		}
	})
	if err := signIn(ctx, conn); err != nil {
		return nil, err
	}
	return &SojuControl{conn: conn, network: login.Network, lost: lost}, nil
}

func (c *SojuControl) Close() { c.conn.Quit() }

func (c *SojuControl) KeepsHistory() bool {
	_, acknowledged := c.conn.AcknowledgedCaps()[historyCap]
	return acknowledged
}

func bouncerConnection(ctx context.Context, login HistoryLogin) *ircevent.Connection {
	return &ircevent.Connection{
		Server:            login.Address,
		Nick:              cmp.Or(login.Nick, nickFrom(login.Account)),
		User:              login.Account,
		RealName:          "blabbrr",
		RequestCaps:       []string{batchCap, "server-time", tagsCap, historyCap, metadataCap, "soju.im/no-implicit-names"},
		UseSASL:           true,
		SASLLogin:         login.Account,
		SASLPassword:      login.Password,
		Timeout:           listingWait,
		KeepAlive:         time.Minute,
		ReconnectFreq:     time.Hour,
		QuitMessage:       "blabbrr",
		Version:           "blabbrr",
		MaxTotalBatchSize: historyBatchBytes,
		Log:               log.New(io.Discard, "", 0),
		DialContext: func(_ context.Context, network, address string) (net.Conn, error) {
			conn, err := dial(ctx, listingWait, network, address, login.TLS, login.Pins)
			if err != nil {
				return nil, err
			}
			if _, err := io.WriteString(conn, awayBeforeSignIn); err != nil {
				return nil, errors.Join(err, conn.Close())
			}
			return conn, nil
		},
	}
}

func signIn(ctx context.Context, conn *ircevent.Connection) error {
	var refused atomic.Bool
	conn.AddCallback(ircevent.ERR_SASLFAIL, func(ircmsg.Message) { refused.Store(true) })
	connected := make(chan error, 1)
	go func() {
		err := conn.Connect()
		select {
		case connected <- err:
		default:
		}
	}()
	select {
	case err := <-connected:
		if err != nil {
			return connectError(err, refused.Load())
		}
		return nil
	case <-ctx.Done():
		go func() {
			if <-connected == nil {
				conn.Quit()
			}
		}()
		return context.Cause(ctx)
	}
}

// askUntilPong sends the requests and hands every answer to take until the
// server answered the ping behind them.
func askUntilPong(ctx context.Context, conn *ircevent.Connection, lost <-chan struct{}, commands []string, take func(ircmsg.Message), requests ...[]string) error {
	token := rand.Text()
	answers := make(chan ircmsg.Message, 64)
	pass := func(message ircmsg.Message) {
		select {
		case answers <- message:
		case <-ctx.Done():
		}
	}
	for _, command := range append([]string{"PONG"}, commands...) {
		defer conn.RemoveCallback(conn.AddCallback(command, pass))
	}
	for _, request := range append(slices.Clone(requests), []string{"PING", token}) {
		if err := conn.Send(request[0], request[1:]...); err != nil {
			return fmt.Errorf("%w: %w", ErrHistoryLost, err)
		}
	}
	for {
		select {
		case message := <-answers:
			if message.Command != "PONG" {
				take(message)
			} else if len(message.Params) > 0 && message.Params[len(message.Params)-1] == token {
				return nil
			}
		case <-lost:
			return ErrHistoryLost
		case <-ctx.Done():
			return context.Cause(ctx)
		}
	}
}

func askService(ctx context.Context, conn *ircevent.Connection, lost <-chan struct{}, command string) ([]string, error) {
	var lines []string
	err := askUntilPong(ctx, conn, lost, []string{"PRIVMSG"}, func(m ircmsg.Message) {
		if len(m.Params) == 2 && strings.EqualFold(m.Nick(), serviceNick) && strings.EqualFold(m.Params[0], conn.CurrentNick()) {
			lines = append(lines, m.Params[1])
		}
	}, []string{"PRIVMSG", serviceNick, command})
	return lines, err
}

func (c *SojuControl) ask(ctx context.Context, command string) ([]string, error) {
	ctx, cancel := context.WithTimeoutCause(ctx, serviceWait, ErrNoAnswer)
	defer cancel()
	return askService(ctx, c.conn, c.lost, command)
}

var networkState = regexp.MustCompile(` \[(connected as \S+|connected|disabled|disconnected), current\](?:: (.*))?$`)

// Link reads what soju does with the network right now.
func (c *SojuControl) Link(ctx context.Context) (SojuLink, error) {
	lines, err := c.ask(ctx, "network status")
	if err != nil {
		return SojuLink{}, err
	}
	for _, line := range lines {
		if found := networkState.FindStringSubmatch(line); found != nil {
			return SojuLink{Paused: found[1] == "disabled", Connected: strings.HasPrefix(found[1], "connected"), Problem: found[2]}, nil
		}
	}
	if len(lines) > 0 {
		return SojuLink{}, ServiceRefusedError(withoutError(lines[0]))
	}
	return SojuLink{}, ErrNoAnswer
}

func (c *SojuControl) Pause(ctx context.Context) error  { return c.enable(ctx, "false") }
func (c *SojuControl) Resume(ctx context.Context) error { return c.enable(ctx, "true") }

func (c *SojuControl) enable(ctx context.Context, enabled string) error {
	lines, err := c.ask(ctx, "network update -enabled "+enabled)
	if err != nil {
		return err
	}
	for _, line := range lines {
		if strings.HasPrefix(line, "updated network ") {
			return nil
		}
		if reason, refused := strings.CutPrefix(line, "error: "); refused {
			return ServiceRefusedError(reason)
		}
	}
	if len(lines) > 0 {
		return ServiceRefusedError(withoutError(lines[0]))
	}
	return ErrNoAnswer
}

func withoutError(line string) string { return strings.TrimPrefix(line, "error: ") }

// Channels lists the channels that soju saved for the network.
func (c *SojuControl) Channels(ctx context.Context) *BouncerChannels {
	rooms := &BouncerChannels{}
	for range discoveryAttempts {
		if rooms = discoverChannels(ctx, c.conn, c.network); rooms.Complete || ctx.Err() != nil {
			break
		}
	}
	return rooms
}

// Modes reads the modes that soju remembers of joined channels. A channel
// that soju has not heard about yet is missing from the answer.
func (c *SojuControl) Modes(ctx context.Context, channels []string) ([]ChannelModes, error) {
	if len(channels) == 0 {
		return nil, nil
	}
	ctx, cancel := context.WithTimeoutCause(ctx, serviceWait, ErrNoAnswer)
	defer cancel()
	requests := make([][]string, 0, len(channels))
	for _, channel := range channels {
		requests = append(requests, []string{"MODE", channel})
	}
	var modes []ChannelModes
	err := askUntilPong(ctx, c.conn, c.lost, []string{ircevent.RPL_CHANNELMODEIS}, func(m ircmsg.Message) {
		if len(m.Params) >= 3 {
			modes = append(modes, readModes(c.conn.ISupport()["CHANMODES"], m.Params[1], m.Params[2], m.Params[3:]))
		}
	}, requests...)
	return modes, err
}

func readModes(supported, channel, letters string, arguments []string) ChannelModes {
	modes := ChannelModes{Name: channel}
	kinds := strings.Split(cmp.Or(supported, "b,k,l,imnpst"), ",")
	for _, letter := range strings.TrimLeft(letters, "+") {
		takes := letter == 'k' || letter == 'l'
		for _, kind := range kinds[:min(3, len(kinds))] {
			takes = takes || strings.ContainsRune(kind, letter)
		}
		argument := ""
		if takes && len(arguments) > 0 {
			argument, arguments = arguments[0], arguments[1:]
		}
		switch letter {
		case 'i':
			modes.InviteOnly = true
		case 'k':
			modes.Keyed = true
			if strings.Trim(argument, "*") != "" {
				modes.Key = argument
			}
		}
	}
	return modes
}

// SASL reads how soju signs in to the IRC server: "password" with an account,
// "certificate" or "none". It is empty if soju did not say.
func (c *SojuControl) SASL(ctx context.Context) (kind, account string, err error) {
	lines, err := c.ask(ctx, "sasl status")
	if err != nil {
		return "", "", err
	}
	for _, line := range lines {
		switch {
		case strings.HasPrefix(line, "SASL PLAIN enabled"):
			_, quoted, _ := strings.Cut(line, "username ")
			account, err := strconv.Unquote(quoted)
			if err != nil {
				account = strings.Trim(quoted, `"`)
			}
			return "password", account, nil
		case strings.HasPrefix(line, "SASL EXTERNAL"):
			return "certificate", "", nil
		case strings.HasPrefix(line, "SASL is disabled"):
			return "none", "", nil
		}
	}
	return "", "", nil
}

// Drained waits until the IRC server has received everything that soju was
// given for it. soju limits how fast it passes messages on, and it drops the
// ones still waiting when a network is paused.
func (c *SojuControl) Drained(ctx context.Context) error {
	self := c.conn.CurrentNick()
	answered := make(chan struct{})
	var once atomic.Bool
	about := func(at int, name string) func(ircmsg.Message) {
		return func(m ircmsg.Message) {
			if len(m.Params) > at && strings.EqualFold(m.Params[at], name) && once.CompareAndSwap(false, true) {
				close(answered)
			}
		}
	}
	for _, code := range []string{ircevent.RPL_ENDOFWHOIS, ircevent.ERR_NOSUCHNICK} {
		defer c.conn.RemoveCallback(c.conn.AddCallback(code, about(1, self)))
	}
	defer c.conn.RemoveCallback(c.conn.AddCallback(ircevent.ERR_UNKNOWNERROR, about(1, "WHOIS")))
	if err := c.conn.Send("WHOIS", self); err != nil {
		return fmt.Errorf("%w: %w", ErrHistoryLost, err)
	}
	select {
	case <-answered:
		return nil
	case <-c.lost:
		return ErrHistoryLost
	case <-ctx.Done():
		return context.Cause(ctx)
	}
}

var (
	// ErrTurnedAway reports a server that ended the connection before the
	// login was checked, for example because it allows no more connections.
	ErrTurnedAway     = errors.New("ircconn: the server turned the connection away")
	ErrNoSASL         = errors.New("ircconn: the server takes no SASL password")
	ErrServerPassword = errors.New("ircconn: the server refused its password")
)

// TryLogin signs in to a server under another nick and leaves again.
func TryLogin(ctx context.Context, config Config) error {
	timeout := config.Timing.withDefaults().Timeout
	conn := &ircevent.Connection{
		Server:        config.Address,
		Nick:          trialNick(config.Nick),
		User:          cmp.Or(config.Username, usernameFor(config.Nick)),
		RealName:      cmp.Or(config.Realname, config.Nick),
		Password:      config.ServerPassword,
		Timeout:       timeout,
		KeepAlive:     max(time.Minute, timeout),
		ReconnectFreq: time.Hour,
		QuitMessage:   "blabbrr",
		Version:       "blabbrr",
		Log:           log.New(io.Discard, "", 0),
		DialContext: func(_ context.Context, network, address string) (net.Conn, error) {
			return dial(ctx, timeout, network, address, config.TLS, config.Pins)
		},
	}
	if config.Account != "" && config.AccountPassword != "" {
		conn.UseSASL, conn.SASLLogin, conn.SASLPassword = true, config.Account, config.AccountPassword
	}
	var farewell atomic.Pointer[string]
	said := func(m ircmsg.Message) {
		if len(m.Params) > 0 {
			farewell.CompareAndSwap(nil, &m.Params[len(m.Params)-1])
		}
	}
	var password, answered atomic.Bool
	conn.AddRawCallback(func(_ string, _ ircmsg.Message, err error) {
		if err == nil {
			answered.Store(true)
		}
	})
	conn.AddCallback("ERROR", said)
	conn.AddCallback(ircevent.ERR_YOUREBANNEDCREEP, said)
	conn.AddCallback(ircevent.ERR_PASSWDMISMATCH, func(ircmsg.Message) { password.Store(true) })
	err := signIn(ctx, conn)
	conn.Quit()
	switch {
	case err == nil:
		return nil
	case errors.Is(err, ErrLoginRefused):
		return err
	case password.Load():
		return ErrServerPassword
	case farewell.Load() != nil:
		return fmt.Errorf("%w: %s", ErrTurnedAway, *farewell.Load())
	case errors.Is(err, ErrNotABouncer):
		return ErrNoSASL
	case errors.Is(err, ErrNotTLS):
		return errPlainPort
	}
	return explainMismatch(err, config.TLS, answered.Load())
}

func trialNick(nick string) string {
	return nick[:min(len(nick), 4)] + strings.ToLower(rand.Text()[:4])
}
