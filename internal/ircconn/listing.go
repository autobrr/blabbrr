package ircconn

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/ergochat/irc-go/ircevent"
	"github.com/ergochat/irc-go/ircmsg"

	"github.com/s0up4200/blabbrr/internal/domain"
)

const (
	networksCap   = "soju.im/bouncer-networks"
	networksBatch = "soju.im/bouncer-networks"
	listingWait   = 15 * time.Second
)

var (
	ErrLoginRefused = errors.New("ircconn: the bouncer refused the username or password")
	ErrNotABouncer  = errors.New("ircconn: the server does not share a list of networks")
	ErrNoAnswer     = errors.New("ircconn: the server did not answer")
	ErrNotTLS       = errors.New("ircconn: the port does not speak TLS")
	ErrSojuOutdated = errors.New("ircconn: soju is older than 0.6.0")
)

type BouncerLogin struct {
	Pins           []string
	ChannelNetwork string
	Address        string
	TLS            bool
	Username       string
	Password       string
	AllowOutdated  bool
}

type BouncerNetwork struct {
	Username string
	Realname string
	Channels *BouncerChannels
	ID       string
	Name     string
	Host     string
	Port     int
	TLS      bool
	Nick     string
	State    string
	Error    string
}

func ListBouncerNetworks(parent context.Context, login BouncerLogin) ([]BouncerNetwork, error) {
	ctx, cancel := context.WithTimeoutCause(parent, listingWait, ErrNoAnswer)
	defer cancel()

	conn := &ircevent.Connection{
		Server:       login.Address,
		Nick:         nickFrom(login.Username),
		User:         login.Username,
		RealName:     "blabbrr",
		RequestCaps:  []string{networksCap, "batch", "message-tags"},
		UseSASL:      true,
		SASLLogin:    login.Username,
		SASLPassword: login.Password,
		Timeout:      listingWait,
		QuitMessage:  "blabbrr",
		Version:      "blabbrr",
		Log:          log.New(io.Discard, "", 0),
		DialContext: func(_ context.Context, network, address string) (net.Conn, error) {
			return dial(ctx, listingWait, network, address, login.TLS, login.Pins)
		},
	}
	var refused atomic.Bool
	conn.AddCallback(ircevent.ERR_SASLFAIL, func(ircmsg.Message) { refused.Store(true) })
	listed := make(chan []BouncerNetwork, 1)
	failed := make(chan string, 1)
	conn.AddBatchCallback(func(batch *ircevent.Batch) bool {
		if len(batch.Params) < 2 || batch.Params[1] != networksBatch {
			return false
		}
		select {
		case listed <- networksIn(batch):
		default:
		}
		return true
	})
	conn.AddCallback("FAIL", func(message ircmsg.Message) {
		if len(message.Params) > 0 && strings.EqualFold(message.Params[0], "BOUNCER") {
			select {
			case failed <- message.Params[len(message.Params)-1]:
			default:
			}
		}
	})
	connected := make(chan error, 1)
	go func() {
		err := conn.Connect()
		select {
		case connected <- err:
		default:
		}
	}()
	defer conn.Quit()
	select {
	case err := <-connected:
		if err != nil {
			return nil, connectError(err, refused.Load())
		}
	case <-ctx.Done():
		return nil, context.Cause(ctx)
	}
	if _, acked := conn.AcknowledgedCaps()[networksCap]; !acked {
		return nil, ErrNotABouncer
	}
	if !login.AllowOutdated && outdatedSoju(conn.ISupport()) {
		return nil, ErrSojuOutdated
	}
	if err := conn.Send("BOUNCER", "LISTNETWORKS"); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrNoAnswer, err)
	}
	select {
	case networks := <-listed:
		for i, network := range networks {
			if login.ChannelNetwork != "" && network.ID == login.ChannelNetwork {
				networks[i].Channels = discoverChannels(ctx, conn, network.Name)
				if parent.Err() != nil {
					return nil, context.Cause(parent)
				}
				break
			}
		}
		return networks, nil
	case reason := <-failed:
		return nil, fmt.Errorf("%w: %s", ErrNotABouncer, reason)
	case <-ctx.Done():
		return nil, context.Cause(ctx)
	}
}

func connectError(err error, refused bool) error {
	if _, ok := errors.AsType[domain.UntrustedCertificateError](err); ok {
		return err
	}
	if refused {
		return ErrLoginRefused
	}
	if _, wrongProtocol := errors.AsType[tls.RecordHeaderError](err); wrongProtocol {
		return ErrNotTLS
	}
	if _, dialFailed := errors.AsType[*net.OpError](err); dialFailed {
		return err
	}
	if errors.Is(err, ircevent.SASLFailed) {
		return ErrNotABouncer
	}
	return fmt.Errorf("%w: %w", ErrNoAnswer, err)
}

func networksIn(batch *ircevent.Batch) []BouncerNetwork {
	networks := make([]BouncerNetwork, 0, len(batch.Items))
	for _, item := range batch.Items {
		params := item.Params
		if item.Command != "BOUNCER" || len(params) < 3 || !strings.EqualFold(params[0], "NETWORK") || params[2] == "*" {
			continue
		}
		attributes := attributesOf(params[2])
		port, _ := strconv.Atoi(attributes["port"])
		networks = append(networks, BouncerNetwork{
			ID:       params[1],
			Name:     attributes["name"],
			Host:     attributes["host"],
			Port:     port,
			TLS:      attributes["tls"] == "1",
			Nick:     attributes["nickname"],
			Username: attributes["username"], Realname: attributes["realname"],
			State: attributes["state"],
			Error: attributes["error"],
		})
	}
	slices.SortFunc(networks, func(a, b BouncerNetwork) int {
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return networks
}

func attributesOf(encoded string) map[string]string {
	attributes := make(map[string]string)
	for pair := range strings.SplitSeq(encoded, ";") {
		key, value, _ := strings.Cut(pair, "=")
		if key != "" {
			attributes[key] = ircmsg.UnescapeTagValue(value)
		}
	}
	return attributes
}

func nickFrom(username string) string {
	nick, _, _ := strings.Cut(username, "/")
	nick, _, _ = strings.Cut(nick, "@")
	if nick == "" {
		return "blabbrr"
	}
	return nick
}
