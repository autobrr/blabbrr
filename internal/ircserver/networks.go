package ircserver

import (
	"context"
	"strconv"
	"strings"
	"sync"

	"github.com/ergochat/irc-go/ircmsg"
	"golang.org/x/time/rate"

	"github.com/s0up4200/blabbrr/internal/bouncer"
	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/guard"
)

// networkAttrNames are the soju.im/bouncer-networks attributes blabbrr
// reports, in the order it sends them.
var networkAttrNames = []string{"name", "state", "host", "port", "tls", "nickname", "username", "realname", "error"}

// networkAttrs describes a network with the attributes of
// soju.im/bouncer-networks. An attribute blabbrr has no value for yet is
// left out, since one without a value means it was removed.
func networkAttrs(network bouncer.NetworkSummary) map[string]string {
	status := network.Status
	attrs := map[string]string{"state": networkState(status.Phase), "tls": "0"}
	for name, value := range map[string]string{"name": status.Name, "host": network.Host, "nickname": status.Nick} {
		if value != "" {
			attrs[name] = value
		}
	}
	if network.Port > 0 {
		attrs["port"] = strconv.Itoa(network.Port)
	}
	if network.TLS {
		attrs["tls"] = "1"
	}
	if network.Username != "" {
		attrs["username"] = network.Username
	}
	if network.Realname != "" {
		attrs["realname"] = network.Realname
	}
	if status.Detail != "" && !status.Phase.CanSend() {
		attrs["error"] = status.Detail
	}
	return attrs
}

func networkState(phase domain.NetworkPhase) string {
	switch phase {
	case domain.PhaseReady, domain.PhaseJoining:
		return "connected"
	case domain.PhaseConnecting, domain.PhaseAuthenticating:
		return "connecting"
	case domain.PhaseWaiting, domain.PhaseStopped:
		return "disconnected"
	}
	return "disconnected"
}

// formatAttrs writes attributes the way message tags are written. An
// attribute that was dropped goes out without a value.
func formatAttrs(attrs map[string]string) string {
	var fields []string
	for _, name := range networkAttrNames {
		value, present := attrs[name]
		switch {
		case !present:
		case value == "":
			fields = append(fields, name)
		default:
			fields = append(fields, name+"="+escapeTagValue(value))
		}
	}
	return strings.Join(fields, ";")
}

var tagEscaper = strings.NewReplacer("\\", "\\\\", ";", "\\:", " ", "\\s", "\r", "\\r", "\n", "\\n")

func escapeTagValue(value string) string { return tagEscaper.Replace(value) }

func networkLine(id domain.NetworkID, attrs string) ircmsg.Message {
	return ircmsg.MakeMessage(nil, serverName, "BOUNCER", "NETWORK", strconv.FormatInt(int64(id), 10), attrs)
}

// controlISupport is what a connection bound to no network supports. It
// has no channels, so CHANTYPES is empty and the channel tokens are gone.
var controlISupport = []string{"CASEMAPPING=rfc1459", "CHANTYPES="}

// manageNetworks answers BOUNCER after registration. blabbrr lists the
// networks here, and the person adds and edits them in blabbrr itself.
func manageNetworks(ctx context.Context, chat *bouncer.Bouncer, watch *networkWatch, params []string, out *response) {
	if len(params) == 0 {
		out.fail("BOUNCER", "NEED_ATTRIBUTE", "*", "Missing subcommand")
		return
	}
	sub := strings.ToUpper(params[0])
	switch sub {
	case "LISTNETWORKS":
		// The list goes out under the watch's lock, so a change the watch
		// reports comes after it, never before.
		watch.mu.Lock()
		defer watch.mu.Unlock()
		summaries, err := chat.NetworkSummaries(ctx)
		if err != nil {
			out.fail("BOUNCER", "INTERNAL_ERROR", sub, "Could not list the networks")
			return
		}
		lines := make([]ircmsg.Message, len(summaries))
		for i, summary := range summaries {
			attrs := networkAttrs(summary)
			lines[i] = networkLine(summary.Status.ID, formatAttrs(attrs))
			watch.sent[summary.Status.ID] = attrs
		}
		out.batch("soju.im/bouncer-networks", nil, lines)
		out.flush()
	case "BIND":
		out.fail("BOUNCER", "REGISTRATION_IS_COMPLETED", sub, "Bind to a network before CAP END")
	case "ADDNETWORK", "CHANGENETWORK", "DELNETWORK":
		out.fail("BOUNCER", "UNKNOWN_COMMAND", sub, "Add and edit networks in blabbrr")
	default:
		out.fail("BOUNCER", "UNKNOWN_COMMAND", params[0], "Unknown subcommand")
	}
}

// networkWatch tells a client with soju.im/bouncer-networks-notify how the
// networks change. It sends only the attributes that changed since it last
// told the client.
type networkWatch struct {
	c    *client
	chat *bouncer.Bouncer
	// mu orders what the watch sends with the answer to LISTNETWORKS.
	mu   guard.Mutex
	sent map[domain.NetworkID]map[string]string
}

func newNetworkWatch(c *client, chat *bouncer.Bouncer) *networkWatch {
	return &networkWatch{c: c, chat: chat, sent: make(map[domain.NetworkID]map[string]string)}
}

// start notes the networks as they are when the client finishes
// registering, and tells a client with soju.im/bouncer-networks-notify of
// each, as the capability asks. It runs right after the MOTD and before the
// watch follows any change, which then builds on the same list.
func (w *networkWatch) start(ctx context.Context) {
	w.mu.Lock()
	defer w.mu.Unlock()
	summaries, err := w.chat.NetworkSummaries(ctx)
	if err != nil {
		w.c.log.Debug().Err(err).Msg("could not list the networks for an IRC client")
		return
	}
	lines := make([]ircmsg.Message, len(summaries))
	for i, summary := range summaries {
		attrs := networkAttrs(summary)
		w.sent[summary.Status.ID] = attrs
		lines[i] = networkLine(summary.Status.ID, formatAttrs(attrs))
	}
	if w.c.has("soju.im/bouncer-networks-notify") {
		w.c.direct().batch("soju.im/bouncer-networks", nil, lines)
	}
}

func (w *networkWatch) event(event domain.Event) {
	if !w.c.has("soju.im/bouncer-networks-notify") {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	switch changed := event.(type) {
	case domain.NetworkChanged:
		summary, known := w.chat.NetworkSummaryOf(changed.Status.ID)
		if !known {
			return
		}
		attrs := networkAttrs(summary)
		before, seen := w.sent[changed.Status.ID]
		w.sent[changed.Status.ID] = attrs
		diff := attrs
		if seen {
			diff = changedAttrs(before, attrs)
		}
		if len(diff) > 0 {
			w.c.send(networkLine(changed.Status.ID, formatAttrs(diff)))
		}
	case domain.NetworkRemoved:
		if _, seen := w.sent[changed.ID]; seen {
			delete(w.sent, changed.ID)
			w.c.send(networkLine(changed.ID, "*"))
		}
	}
}

// changedAttrs returns the attributes that differ, with a dropped one as
// empty.
func changedAttrs(before, after map[string]string) map[string]string {
	diff := make(map[string]string)
	for name, value := range after {
		if was, present := before[name]; !present || was != value {
			diff[name] = value
		}
	}
	for name := range before {
		if _, present := after[name]; !present {
			diff[name] = ""
		}
	}
	return diff
}

// control serves a client that signed in to manage networks with
// soju.im/bouncer-networks without binding to one. It lists the networks
// and follows their changes. It counts as present on no network.
func (s *server) control(c *client, reg registration) {
	down, err := reg.chat.Follow(c.ctx)
	if err != nil {
		s.parts.Log.Warn().Err(err).Msg("an IRC client could not follow the networks")
		c.quit("Closing link: blabbrr could not list the networks, try again later")
		return
	}
	defer down.Close()
	c.log.Info().Str("user", reg.grant.Username).Msg("IRC client manages networks")
	c.reply("001", "Welcome to blabbrr, "+reg.grant.Username+". Bind to a network to chat")
	c.reply("002", "Your host is "+serverName)
	c.reply("003", "This server keeps your chat while you are away")
	c.reply("004", serverName, serverName, "iorw", "beIklmnopqstv")
	sendISupport(c, controlISupport)
	c.reply("375", "- "+serverName+" message of the day -")
	c.reply("372", "- This connection lists your networks. Bind to one with BOUNCER BIND.")
	c.reply("376", "End of /MOTD command")
	watch := newNetworkWatch(c, reg.chat)
	watch.start(c.ctx)
	var running sync.WaitGroup
	defer running.Wait()
	defer c.close()
	running.Go(c.keepAlive)
	running.Go(func() { stayAuthorized(c, s.parts.Accounts, reg.grant) })
	running.Go(func() {
		for {
			select {
			case <-c.ctx.Done():
				return
			case <-down.Events.Lagged():
				c.quit("Closing link: the client fell behind, reconnect to catch up")
				c.close()
				return
			case event := <-down.Events.Events():
				watch.event(event)
			}
		}
	})
	commands := rate.NewLimiter(s.limits.commands, s.limits.commandBurst)
	c.serve(commands, func(message ircmsg.Message) bool {
		out := c.respond(message)
		defer out.flush()
		params := message.Params
		switch message.Command {
		case "PING":
			out.send(ircmsg.MakeMessage(nil, serverName, "PONG", serverName, firstOr(params, "")))
		case "PONG":
		case "QUIT":
			c.quit("Closing link")
			return false
		case "CAP":
			c.handleCap(out, params, false)
		case "PASS", "USER", "AUTHENTICATE":
			out.reply("462", "You may not reregister")
		case "BOUNCER":
			manageNetworks(c.ctx, reg.chat, watch, params, out)
		case "CHATHISTORY":
			if len(params) > 0 && strings.EqualFold(params[0], "TARGETS") {
				// No network, so no conversation had a line.
				out.batch("draft/chathistory-targets", nil, nil)
				break
			}
			out.fail("CHATHISTORY", "INVALID_TARGET", firstOr(params, "*"), "*", "Bind to a network to read its history")
		case "MARKREAD":
			out.fail("MARKREAD", "INVALID_PARAMS", firstOr(params, "*"), "Bind to a network to read its conversations")
		default:
			out.reply("421", message.Command, "Bind to a network with BOUNCER BIND to use this command")
		}
		return true
	})
	c.log.Info().Msg("IRC client detached")
}
