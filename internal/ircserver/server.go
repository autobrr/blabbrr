// Package ircserver lets standard IRC clients such as irssi, WeeChat or
// HexChat reach a blabbrr user's chat over TLS. Each client signs in with
// the user's password or an IRC token, attaches to one network and then
// sees and sends what the web and desktop clients see and send.
//
// Modern clients such as Goguma, senpai and Halloy can also read stored
// history with draft/chathistory, share read markers with the web client
// through draft/read-marker, match answers with labeled-response and list
// the networks and bind to one with soju.im/bouncer-networks. Clients
// without draft/chathistory get a short backlog of each channel instead.
//
// With account-notify, away-notify and chghost a client hears what the
// network reports about the people in its channels, and with extended-join
// each JOIN names the account and real name.
package ircserver

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rs/zerolog"
	"golang.org/x/time/rate"

	"github.com/s0up4200/blabbrr/internal/auth"
	"github.com/s0up4200/blabbrr/internal/bouncer"
)

// serverName is the source of every line blabbrr itself sends.
const serverName = "blabbrr"

// Config turns the listener on. All three fields are set together, or none.
type Config struct {
	Listen string
	Cert   string
	Key    string
}

// Parts is what the listener needs from the rest of the server.
type Parts struct {
	Accounts *auth.Accounts
	// Chat returns the running chat of a signed-in user.
	Chat func(ctx context.Context, user string) (*bouncer.Bouncer, error)
	Log  zerolog.Logger
}

// limits bounds what one client and all clients together may cost.
type limits struct {
	// connections is the most clients connected at once.
	connections int
	// accepts and acceptBurst limit how fast new connections are taken.
	accepts     rate.Limit
	acceptBurst int
	// signIns and signInBurst limit password checks across all clients.
	signIns     rate.Limit
	signInBurst int
	// registration is how long a client has to sign in.
	registration time.Duration
	// idle is how long a quiet client waits for a PING, and then again for
	// any reply before it is dropped.
	idle time.Duration
	// queue is how many bytes may wait for a slow client before it is
	// dropped, so it never holds up the network or other clients.
	// attachedQueue takes over once the client signed in, with room for the
	// member lists of every channel or the answer to a LIST.
	queue         int
	attachedQueue int
	// write is how long one write to the client may take.
	write time.Duration
	// commands and commandBurst pace what a signed-in client sends.
	commands     rate.Limit
	commandBurst int
	// recheck is how often a connected client's sign-in is checked again
	// when nothing on this server signals a change, such as a revocation
	// made from the command line.
	recheck time.Duration
	// backlog is how many recent lines of each joined channel a client
	// that cannot ask for history gets when it attaches.
	backlog int
}

var defaultLimits = limits{
	connections:   256,
	accepts:       rate.Every(100 * time.Millisecond),
	acceptBurst:   32,
	signIns:       rate.Every(time.Second),
	signInBurst:   8,
	registration:  30 * time.Second,
	idle:          90 * time.Second,
	queue:         1 << 20,
	attachedQueue: 32 << 20,
	write:         30 * time.Second,
	commands:      rate.Every(50 * time.Millisecond),
	commandBurst:  64,
	recheck:       time.Minute,
	backlog:       50,
}

// Serve accepts IRC clients over TLS until ctx ends. It returns at once when
// the listener is off.
func (cfg Config) Serve(ctx context.Context, parts Parts) error {
	if cfg == (Config{}) {
		return nil
	}
	if cfg.Listen == "" || cfg.Cert == "" || cfg.Key == "" {
		return errors.New("set irc-listen, irc-cert and irc-key together")
	}
	if parts.Accounts == nil || parts.Chat == nil {
		return errors.New("ircserver: missing accounts or chat")
	}
	certificate, err := tls.LoadX509KeyPair(cfg.Cert, cfg.Key)
	if err != nil {
		return fmt.Errorf("load the IRC TLS certificate: %w", err)
	}
	var network net.ListenConfig
	tcp, err := network.Listen(ctx, "tcp", cfg.Listen)
	if err != nil {
		return fmt.Errorf("listen for IRC clients: %w", err)
	}
	listener := tls.NewListener(tcp, &tls.Config{Certificates: []tls.Certificate{certificate}, MinVersion: tls.VersionTLS12})
	parts.Log.Info().Str("address", listener.Addr().String()).Msg("IRC listener ready")
	return newServer(parts, defaultLimits).serve(ctx, listener)
}

type server struct {
	parts   Parts
	limits  limits
	signIns *rate.Limiter
	ids     atomic.Uint64
}

func newServer(parts Parts, limits limits) *server {
	return &server{parts: parts, limits: limits, signIns: rate.NewLimiter(limits.signIns, limits.signInBurst)}
}

func (s *server) serve(ctx context.Context, listener net.Listener) error {
	ctx, cancel := context.WithCancel(ctx)
	var clients sync.WaitGroup
	defer clients.Wait()
	defer cancel()
	stop := context.AfterFunc(ctx, func() { _ = listener.Close() })
	defer stop()
	defer listener.Close()
	slots := make(chan struct{}, s.limits.connections)
	accepts := rate.NewLimiter(s.limits.accepts, s.limits.acceptBurst)
	for {
		conn, err := listener.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			if ne, ok := errors.AsType[net.Error](err); ok && ne.Timeout() {
				continue
			}
			return fmt.Errorf("accept IRC connection: %w", err)
		}
		if !accepts.Allow() {
			_ = conn.Close()
			continue
		}
		select {
		case slots <- struct{}{}:
			clients.Go(func() {
				defer func() { <-slots }()
				s.handle(ctx, conn)
			})
		default:
			_ = conn.Close()
		}
	}
}

func (s *server) handle(ctx context.Context, conn net.Conn) {
	id := s.ids.Add(1)
	log := s.parts.Log.With().Str("component", "irc").Uint64("client", id).Str("remote", conn.RemoteAddr().String()).Logger()
	c := newClient(ctx, conn, s.limits, log)
	defer c.close()
	registered, ok := s.register(c)
	if !ok {
		return
	}
	c.out.allow(s.limits.attachedQueue)
	s.attach(c, registered)
}
