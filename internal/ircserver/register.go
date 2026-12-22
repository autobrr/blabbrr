package ircserver

import (
	"cmp"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/ergochat/irc-go/ircmsg"

	"github.com/s0up4200/blabbrr/internal/auth"
	"github.com/s0up4200/blabbrr/internal/bouncer"
	"github.com/s0up4200/blabbrr/internal/domain"
)

const (
	// maxSASLFailures ends registration after this many failed attempts.
	maxSASLFailures = 3
	// saslChunk is the size of a full AUTHENTICATE line, after which more
	// follows.
	saslChunk = 400
	// maxSASLPayload bounds the decoded PLAIN message.
	maxSASLPayload = 2048
	maxNickLength  = 64
)

var (
	errUnknownNetwork = errors.New("unknown network")
	errChooseNetwork  = errors.New("choose a network")
	errNoNetwork      = errors.New("no network")
)

// signedIn is a client that proved who it is.
type signedIn struct {
	// grant is checked again while the client stays connected.
	grant auth.IRCGrant
	chat  *bouncer.Bouncer
	// network is the network named after a slash in the login, if any.
	network string
	named   bool
}

// registration is a signed-in client and the network it chose.
type registration struct {
	signedIn
	// user is the user name from USER, which the welcome reports.
	user string
	// network is the network the client attaches to. Unbound clients, which
	// manage networks with soju.im/bouncer-networks, have none.
	network domain.NetworkStatus
	bound   bool
}

type registering struct {
	negotiating bool
	nick        string
	user        string
	pass        string
	// mechanism is the SASL mechanism under way, or "".
	mechanism string
	payload   strings.Builder
	failures  int
	signed    *signedIn
	// bind is the network ID from BOUNCER BIND, and bound whether the
	// client sent one, so an empty ID is refused like any other unknown ID.
	bind  string
	bound bool
}

// register runs the client through CAP, SASL, PASS, NICK and USER until it
// is signed in to a network.
func (s *server) register(c *client) (registration, bool) {
	deadline := time.Now().Add(s.limits.registration)
	timer := time.AfterFunc(s.limits.registration, func() {
		c.quit("Closing link: registration timed out")
		c.close()
	})
	defer timer.Stop()
	if c.conn.SetReadDeadline(deadline) != nil {
		return registration{}, false
	}
	var state registering
	for {
		message, err := c.read()
		if errors.Is(err, ircmsg.ErrorBodyTooLong) {
			c.reply("417", "Input line was too long")
			continue
		}
		if errors.Is(err, errLineTooLong) {
			c.quit("Closing link: line too long")
			return registration{}, false
		}
		if err != nil {
			// The read deadline can pass just before the timer fires.
			if ne, ok := errors.AsType[net.Error](err); ok && ne.Timeout() {
				c.quit("Closing link: registration timed out")
			}
			return registration{}, false
		}
		if done, ok := s.step(c, &state, message); !ok {
			return registration{}, false
		} else if !done {
			continue
		}
		if state.signed == nil {
			signed, err := s.signIn(c.ctx, state.user, state.pass)
			if err != nil {
				s.refuse(c, err, "464")
				return registration{}, false
			}
			state.signed = &signed
		}
		reg := registration{signedIn: *state.signed, user: state.user}
		if err := s.pick(c.ctx, &reg, state.bind, state.bound, c.has("soju.im/bouncer-networks")); err != nil {
			if errors.Is(err, errInvalidNetID) {
				c.direct().fail("BOUNCER", "INVALID_NETID", "BIND", cmp.Or(state.bind, "*"), "No network with that ID")
				c.quit("Closing link: unknown network ID")
				return registration{}, false
			}
			s.refuse(c, err, "464")
			return registration{}, false
		}
		if !timer.Stop() || c.conn.SetReadDeadline(time.Time{}) != nil {
			return registration{}, false
		}
		return reg, true
	}
}

var errInvalidNetID = errors.New("invalid network ID")

// pick chooses the network a signed-in client attaches to: the one BOUNCER
// BIND named, the one named in the login, none for a client that manages
// networks itself, or the only one there is.
func (s *server) pick(ctx context.Context, reg *registration, bind string, bound, managing bool) error {
	networks, err := reg.chat.Networks(ctx)
	if err != nil {
		return err
	}
	if bound {
		id, err := strconv.ParseInt(bind, 10, 64)
		for _, network := range networks {
			if err == nil && network.ID == domain.NetworkID(id) {
				reg.network, reg.bound = network, true
				return nil
			}
		}
		return errInvalidNetID
	}
	if managing && !reg.named {
		return nil
	}
	network, err := choose(networks, reg.signedIn.network, reg.named)
	if err != nil {
		return err
	}
	reg.network, reg.bound = network, true
	return nil
}

// step handles one line before sign-in. It reports whether registration is
// complete and whether the client stays connected.
func (s *server) step(c *client, state *registering, message ircmsg.Message) (done, ok bool) {
	params := message.Params
	switch message.Command {
	case "CAP":
		if len(params) > 0 && strings.EqualFold(params[0], "END") && state.mechanism != "" {
			// Registration goes on without the sign-in that was under way.
			state.mechanism = ""
			state.payload.Reset()
			c.reply("906", "SASL authentication aborted")
		}
		state.negotiating = c.handleCap(c.direct(), params, state.negotiating)
	case "BOUNCER":
		if len(params) < 2 || !strings.EqualFold(params[0], "BIND") {
			c.direct().fail("BOUNCER", "REGISTRATION_IS_NOT_COMPLETED", firstOr(params, "*"), "Sign in before managing networks")
			break
		}
		state.bind, state.bound = params[1], true
	case "AUTHENTICATE":
		if !s.authenticate(c, state, params) {
			return false, false
		}
	case "PASS":
		if len(params) == 0 || params[0] == "" {
			c.reply("461", "PASS", "Not enough parameters")
			break
		}
		state.pass = params[0]
	case "NICK":
		if len(params) == 0 || !validNick(params[0]) {
			c.reply("432", firstOr(params, "*"), "Erroneous nickname")
			break
		}
		state.nick = params[0]
		c.setNick(state.nick)
	case "USER":
		if len(params) < 4 || params[0] == "" {
			c.reply("461", "USER", "Not enough parameters")
			break
		}
		state.user = params[0]
	case "PING":
		c.send(ircmsg.MakeMessage(nil, serverName, "PONG", serverName, firstOr(params, "")))
	case "PONG":
	case "QUIT":
		c.quit("Closing link")
		return false, false
	default:
		c.reply("451", "You have not registered")
	}
	return state.nick != "" && state.user != "" && !state.negotiating && state.mechanism == "", true
}

// authenticate handles one AUTHENTICATE line. It reports whether the client
// stays connected.
func (s *server) authenticate(c *client, state *registering, params []string) bool {
	if len(params) == 0 {
		c.reply("461", "AUTHENTICATE", "Not enough parameters")
		return true
	}
	param := params[0]
	switch {
	case !c.has("sasl"):
		c.reply("904", "SASL authentication failed")
		return true
	case state.signed != nil:
		c.reply("907", "You have already authenticated using SASL")
		return true
	case param == "*":
		state.mechanism = ""
		state.payload.Reset()
		c.reply("906", "SASL authentication aborted")
		return true
	case state.mechanism == "":
		if !strings.EqualFold(param, "PLAIN") {
			c.reply("908", "PLAIN", "are available SASL mechanisms")
			c.reply("904", "SASL authentication failed")
			return true
		}
		state.mechanism = "PLAIN"
		c.send(ircmsg.MakeMessage(nil, "", "AUTHENTICATE", "+"))
		return true
	case len(param) > saslChunk || state.payload.Len()+len(param) > maxSASLPayload*4/3+4:
		state.mechanism = ""
		state.payload.Reset()
		c.reply("905", "SASL message too long")
		return s.saslFailed(c, state)
	}
	if param != "+" {
		state.payload.WriteString(param)
	}
	if len(param) == saslChunk {
		return true
	}
	encoded := state.payload.String()
	state.mechanism = ""
	state.payload.Reset()
	login, secret, err := plain(encoded)
	if err != nil {
		c.reply("904", "SASL authentication failed: "+err.Error())
		return s.saslFailed(c, state)
	}
	signed, err := s.signIn(c.ctx, login, secret)
	if err != nil {
		s.refuse(c, err, "904")
		return errors.Is(err, auth.ErrBusy) || s.saslFailed(c, state)
	}
	state.signed = &signed
	nick := c.currentNick()
	c.reply("900", nick+"!"+cmp.Or(state.user, nick)+"@"+serverName, signed.grant.Username, "You are now logged in as "+signed.grant.Username)
	c.reply("903", "SASL authentication successful")
	return true
}

func (s *server) saslFailed(c *client, state *registering) bool {
	state.failures++
	if state.failures >= maxSASLFailures {
		c.quit("Closing link: too many failed sign-in attempts")
		return false
	}
	return true
}

// plain reads a SASL PLAIN message: an identity to act as, the login and the
// secret, separated by NUL. The login names the user and, after a slash,
// the network.
func plain(encoded string) (login, secret string, err error) {
	decoded, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(decoded) > maxSASLPayload {
		return "", "", errors.New("malformed message")
	}
	parts := strings.Split(string(decoded), "\x00")
	if len(parts) != 3 || parts[2] == "" {
		return "", "", errors.New("malformed message")
	}
	identity, login, secret := parts[0], parts[1], parts[2]
	if login == "" {
		login = identity
	}
	if identity != "" && identity != login {
		return "", "", errors.New("you can only sign in as yourself")
	}
	return login, secret, nil
}

// refuse explains a failed sign-in with numeric, and ends registration for
// any numeric other than a SASL failure.
func (s *server) refuse(c *client, err error, numeric string) {
	var reason string
	switch {
	case errors.Is(err, auth.ErrThrottled):
		reason = "Too many failed sign-in attempts, try again in a minute"
	case errors.Is(err, auth.ErrBusy):
		reason = "Server busy, try again in a few seconds"
	case errors.Is(err, errUnknownNetwork), errors.Is(err, errChooseNetwork), errors.Is(err, errNoNetwork):
		reason = err.Error()
	case errors.Is(err, auth.ErrRefused):
		reason = "Password incorrect"
	case errors.Is(err, errNoLogin):
		reason = "Password required: send PASS or sign in with SASL PLAIN"
	default:
		s.parts.Log.Warn().Err(err).Msg("an IRC client could not sign in")
		reason = "blabbrr could not sign you in, try again later"
	}
	if numeric == "904" {
		c.reply("904", "SASL authentication failed: "+reason)
		return
	}
	if errors.Is(err, auth.ErrRefused) || errors.Is(err, errNoLogin) {
		c.reply("464", reason)
	}
	c.quit("Closing link: " + reason)
}

var errNoLogin = errors.New("no login")

// signIn checks a login of the form user or user/network and the secret.
func (s *server) signIn(ctx context.Context, login, secret string) (signedIn, error) {
	if login == "" || secret == "" {
		return signedIn{}, errNoLogin
	}
	username, networkName, named := strings.Cut(login, "/")
	if err := s.signIns.Wait(ctx); err != nil {
		return signedIn{}, err
	}
	grant, err := s.parts.Accounts.SignInIRC(ctx, username, secret)
	if err != nil {
		return signedIn{}, err
	}
	chat, err := s.parts.Chat(ctx, grant.UserID)
	if err != nil {
		return signedIn{}, err
	}
	return signedIn{grant: grant, chat: chat, network: networkName, named: named}, nil
}

func choose(networks []domain.NetworkStatus, name string, named bool) (domain.NetworkStatus, error) {
	if named {
		for _, network := range networks {
			if strings.EqualFold(network.Name, name) {
				return network, nil
			}
		}
		return domain.NetworkStatus{}, fmt.Errorf("%w %q, sign in as user/network with one of: %s", errUnknownNetwork, name, names(networks))
	}
	switch len(networks) {
	case 0:
		return domain.NetworkStatus{}, fmt.Errorf("%w yet: add one in blabbrr first", errNoNetwork)
	case 1:
		return networks[0], nil
	}
	return domain.NetworkStatus{}, fmt.Errorf("%w: sign in as user/network with one of: %s", errChooseNetwork, names(networks))
}

func names(networks []domain.NetworkStatus) string {
	listed := make([]string, len(networks))
	for i, network := range networks {
		listed[i] = network.Name
	}
	if len(listed) == 0 {
		return "(none yet)"
	}
	return strings.Join(listed, ", ")
}

func validNick(nick string) bool {
	if nick == "" || len(nick) > maxNickLength || strings.ContainsAny(nick, " ,:!@*?#&\x00\r\n") {
		return false
	}
	for _, r := range nick {
		if r < '!' || r > '~' {
			return false
		}
	}
	return true
}

func firstOr(params []string, fallback string) string {
	if len(params) == 0 {
		return fallback
	}
	return params[0]
}
