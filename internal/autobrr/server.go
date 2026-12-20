package autobrr

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog"
	"golang.org/x/time/rate"

	"github.com/s0up4200/blabbrr/internal/bouncer"
)

const (
	maxConnections      = 32
	registrationTimeout = 15 * time.Second
	pingInterval        = 45 * time.Second
	grantInterval       = 2 * time.Second
	maxFrame            = 512
)

// Upstream opens the live feed that an autobrr password grants.
type Upstream interface {
	OpenFeed(ctx context.Context, password string) (*bouncer.Feed, error)
}

type Config struct {
	Listen string
	Cert   string
	Key    string
}

func (cfg Config) Serve(ctx context.Context, chat Upstream, log zerolog.Logger) error {
	if cfg == (Config{}) {
		return nil
	}
	if cfg.Listen == "" || cfg.Cert == "" || cfg.Key == "" {
		return errors.New("set autobrr-listen, autobrr-cert and autobrr-key together")
	}
	certificate, err := tls.LoadX509KeyPair(cfg.Cert, cfg.Key)
	if err != nil {
		return fmt.Errorf("load the autobrr TLS certificate: %w", err)
	}
	var network net.ListenConfig
	tcp, err := network.Listen(ctx, "tcp", cfg.Listen)
	if err != nil {
		return fmt.Errorf("listen for autobrr: %w", err)
	}
	listener := tls.NewListener(tcp, &tls.Config{Certificates: []tls.Certificate{certificate}, MinVersion: tls.VersionTLS12})
	log.Info().Str("address", listener.Addr().String()).Msg("autobrr listener ready")
	return serve(ctx, listener, chat, log)
}

func serve(ctx context.Context, listener net.Listener, chat Upstream, log zerolog.Logger) error {
	ctx, cancel := context.WithCancel(ctx)
	var clients sync.WaitGroup
	defer clients.Wait()
	defer cancel()
	stop := context.AfterFunc(ctx, func() { _ = listener.Close() })
	defer stop()
	defer listener.Close()
	slots := make(chan struct{}, maxConnections)
	attempts := rate.NewLimiter(rate.Every(time.Second), maxConnections)
	refusals := rate.NewLimiter(rate.Every(time.Minute), 1)
	for {
		conn, err := listener.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return fmt.Errorf("accept autobrr connection: %w", err)
		}
		if !attempts.Allow() {
			_ = conn.Close()
			continue
		}
		select {
		case slots <- struct{}{}:
			clients.Go(func() {
				defer func() { <-slots }()
				serveClient(ctx, conn, chat, log, refusals)
			})
		default:
			_ = conn.Close()
		}
	}
}

func serveClient(ctx context.Context, conn net.Conn, chat Upstream, log zerolog.Logger, refusals *rate.Limiter) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	c := client{conn: conn, reader: bufio.NewReaderSize(conn, maxFrame)}
	registration := time.AfterFunc(registrationTimeout, cancel)
	defer registration.Stop()
	if conn.SetDeadline(time.Now().Add(registrationTimeout)) != nil {
		return
	}
	pass, err := c.register()
	if err != nil {
		return
	}
	feed, err := awaitUpstream(ctx, func() (*bouncer.Feed, error) { return chat.OpenFeed(ctx, pass) })
	if err != nil {
		if errors.Is(err, bouncer.ErrAutobrrLogin) {
			if refusals.Allow() {
				log.Warn().Msg("autobrr connection refused, check the network password and grant")
			}
			_ = c.send(":blabbrr 464 * :Password incorrect")
		} else {
			_ = c.send("ERROR :Upstream unavailable")
		}
		return
	}
	defer feed.Close()
	if feed.Check(ctx) != nil || !registration.Stop() {
		return
	}
	mapping, types := feed.Support()
	if err := c.send(
		":blabbrr 001 "+c.nick+" :Welcome to blabbrr",
		":blabbrr 005 "+c.nick+" CASEMAPPING="+mapping+" CHANTYPES="+types+" :are supported by this server",
		":blabbrr 376 "+c.nick+" :End of MOTD",
	); err != nil {
		return
	}
	log.Info().Msg("autobrr connected")
	if err := c.follow(ctx, feed); err != nil && ctx.Err() == nil && !errors.Is(err, bouncer.ErrAutobrrLogin) {
		reason := feed.RecordInterruption()
		log.Warn().Str("reason", reason).Msg("autobrr disconnected, new announcements can be missed until it reconnects")
	}
}

func awaitUpstream(ctx context.Context, open func() (*bouncer.Feed, error)) (*bouncer.Feed, error) {
	for attempt := 0; ; attempt++ {
		feed, err := open()
		if !errors.Is(err, bouncer.ErrOffline) || attempt == 9 {
			return feed, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(min(time.Second*2, (125*time.Millisecond)<<attempt)):
		}
	}
}

type client struct {
	conn   net.Conn
	reader *bufio.Reader
	nick   string
}

type command struct {
	name string
	arg  string
}

var errFrame = errors.New("invalid IRC frame")

func (c *client) read() (command, error) {
	wire, err := c.reader.ReadSlice('\n')
	if err != nil {
		return command{}, err
	}
	line := strings.TrimSuffix(string(wire[:len(wire)-1]), "\r")
	if line == "" || strings.ContainsAny(line, "\r\n\x00") || len(wire) > maxFrame {
		return command{}, errFrame
	}
	name, arg, _ := strings.Cut(line, " ")
	if name == "" || strings.ContainsAny(name, ":@") {
		return command{}, errFrame
	}
	return command{strings.ToUpper(name), strings.TrimPrefix(strings.TrimLeft(arg, " "), ":")}, nil
}

func (c *client) send(lines ...string) error {
	return c.write(time.Now().Add(bouncer.MaxAnnounceDelay), lines)
}

func (c *client) write(deadline time.Time, lines []string) error {
	var batch strings.Builder
	for _, line := range lines {
		if len(line)+2 > maxFrame || strings.ContainsAny(line, "\r\n\x00") {
			return errFrame
		}
		batch.WriteString(line)
		batch.WriteString("\r\n")
	}
	if err := c.conn.SetWriteDeadline(deadline); err != nil {
		return err
	}
	_, err := c.conn.Write([]byte(batch.String()))
	return err
}

func validNick(nick string) bool {
	if len(nick) == 0 || len(nick) > 64 || strings.ContainsAny(nick, ":!,@*#&") {
		return false
	}
	for _, r := range nick {
		if r < '!' || r > '~' {
			return false
		}
	}
	return true
}

func (c *client) register() (string, error) {
	var password string
	var user, caps bool
	for range 12 {
		cmd, err := c.read()
		if err != nil {
			return "", err
		}
		switch cmd.name {
		case "CAP":
			const nak = ":blabbrr CAP * NAK :"
			sub, args, _ := strings.Cut(cmd.arg, " ")
			switch sub {
			case "LS":
				caps = true
				err = c.send(":blabbrr CAP * LS :")
			case "REQ":
				requested := strings.TrimPrefix(strings.TrimLeft(args, " "), ":")
				if len(nak)+len(requested)+2 > maxFrame {
					requested = ""
				}
				err = c.send(nak + requested)
			case "END":
				caps = false
			default:
				err = c.send(nak)
			}
		case "PASS":
			if password != "" || cmd.arg == "" {
				return "", errFrame
			}
			password = cmd.arg
		case "NICK":
			if !validNick(cmd.arg) {
				return "", errFrame
			}
			c.nick = cmd.arg
		case "USER":
			if len(strings.Fields(cmd.arg)) < 4 {
				return "", errFrame
			}
			user = true
		case "PING":
			err = c.send("PONG :" + cmd.arg)
		default:
			return "", errFrame
		}
		if err != nil {
			return "", err
		}
		if c.nick != "" && user && !caps {
			return password, nil
		}
	}
	return "", errFrame
}
