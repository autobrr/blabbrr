package ircserver

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ergochat/irc-go/ircmsg"
	"golang.org/x/time/rate"

	"github.com/s0up4200/blabbrr/internal/auth"
	"github.com/s0up4200/blabbrr/internal/bouncer"
	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/ircconn"
)

const (
	// namesWait is how long a JOIN waits for the member list before NAMES
	// goes out with what is known.
	namesWait = 2 * time.Second
	// isupportPerLine is how many tokens one RPL_ISUPPORT line carries.
	isupportPerLine = 12
	// namesWidth bounds the names in one RPL_NAMREPLY line.
	namesWidth = 400
	// sharedMemory is how many QUIT and NICK lines a client remembers, so
	// that one the network reports in several shared channels goes out once
	// even when others arrive in between.
	sharedMemory = 16
)

var defaultISupport = []string{"CASEMAPPING=rfc1459", "CHANTYPES=#&", "PREFIX=(ov)@+", "CHANMODES=beI,k,l,imnpst"}

// attached is a signed-in client following one network.
type attached struct {
	c        *client
	chat     *bouncer.Bouncer
	accounts *auth.Accounts
	grant    auth.IRCGrant
	network  domain.NetworkStatus
	down     *bouncer.Downstream
	// tagPrefix starts the client tag of every line this client sends, so
	// its own echoes can be told apart.
	tagPrefix string
	sent      atomic.Uint64
	commands  *rate.Limiter

	// The rest belongs to the goroutine that follows events.
	buffers map[domain.BufferID]domain.Buffer
	// joined holds the name of each channel the client is in, by folded
	// name.
	joined map[string]string
	// pending holds the channels whose member list the client is waiting
	// for, since when.
	pending map[domain.BufferID]time.Time
	// partial holds the channels whose member list went out before the
	// network finished sending it. The full list follows when it arrives.
	partial map[domain.BufferID]bool
	// selfUser is the user@host part of the client's own prefix.
	selfUser string
	phase    domain.NetworkPhase
	// shared holds the QUIT and NICK lines sent last. The network reports
	// one in each shared channel, and the client needs it once.
	shared     [sharedMemory]string
	nextShared int
}

func (s *server) attach(c *client, reg registration) {
	down, err := reg.chat.OpenDownstream(c.ctx, reg.network.ID)
	if err != nil {
		s.parts.Log.Warn().Err(err).Msg("an IRC client could not attach to its network")
		c.quit("Closing link: blabbrr could not open the network, try again later")
		return
	}
	defer down.Close()
	a := &attached{
		c:         c,
		chat:      reg.chat,
		accounts:  s.parts.Accounts,
		grant:     reg.grant,
		network:   down.Network,
		down:      down,
		tagPrefix: "irc-" + strings.ToLower(rand.Text()) + "-",
		commands:  rate.NewLimiter(s.limits.commands, s.limits.commandBurst),
		buffers:   make(map[domain.BufferID]domain.Buffer),
		joined:    make(map[string]string),
		pending:   make(map[domain.BufferID]time.Time),
		partial:   make(map[domain.BufferID]bool),
		phase:     down.Network.Phase,
	}
	c.log.Info().Str("user", reg.grant.Username).Str("network", down.Network.Name).Msg("IRC client attached")
	a.welcome(reg)
	a.replay()
	var running sync.WaitGroup
	defer running.Wait()
	defer c.close()
	running.Go(a.keepAlive)
	running.Go(a.stayAuthorized)
	running.Go(a.follow)
	a.serve()
	c.log.Info().Msg("IRC client detached")
}

func (a *attached) welcome(reg registration) {
	c := a.c
	nick := cmp.Or(a.network.Nick, c.currentNick())
	c.setNick(nick)
	c.reply("001", "Welcome to blabbrr, "+reg.grant.Username+". You are on "+a.network.Name+" as "+nick)
	c.reply("002", "Your host is "+serverName+", which keeps you on "+a.network.Name)
	c.reply("003", "This server keeps your chat while you are away")
	c.reply("004", serverName, serverName, "iorw", "beIklmnopqstv")
	tokens := a.down.ISupport
	if len(tokens) == 0 {
		tokens = defaultISupport
	}
	for start := 0; start < len(tokens); start += isupportPerLine {
		chunk := tokens[start:min(start+isupportPerLine, len(tokens))]
		c.reply("005", append(append([]string{}, chunk...), "are supported by this server")...)
	}
	c.reply("375", "- "+serverName+" message of the day -")
	c.reply("372", "- You are attached to "+a.network.Name+" through blabbrr.")
	if !a.network.Phase.CanSend() {
		c.reply("372", "- "+a.network.Name+" is "+string(a.network.Phase)+" right now. blabbrr keeps trying.")
	}
	c.reply("376", "End of /MOTD command")
}

// replay brings the client up to date with the channels the network is in.
func (a *attached) replay() {
	for _, buffer := range a.down.Buffers {
		a.buffers[buffer.ID] = buffer
	}
	me := a.c.currentNick()
	for _, joined := range a.down.Channels {
		for _, member := range joined.Members {
			if domain.Fold(member.Nick) == domain.Fold(me) && member.Host != "" {
				a.selfUser = cmp.Or(member.User, "~"+me) + "@" + member.Host
			}
		}
	}
	for _, joined := range a.down.Channels {
		a.joined[domain.Fold(joined.Name)] = joined.Name
		a.sendJoin(nil, a.selfSource(me), joined.Name)
		if !joined.Listed {
			// The network is still sending the member list.
			a.pending[joined.Buffer.ID] = time.Now()
			continue
		}
		a.sendTopic(joined.Name, joined.Buffer.Topic)
		a.sendNames(joined.Name, joined.Members)
	}
	if a.down.Away != "" {
		a.c.reply("306", "You have been marked as being away")
	}
}

func (a *attached) selfSource(nick string) string {
	if a.selfUser == "" {
		return nick
	}
	return nick + "!" + a.selfUser
}

func (a *attached) sendJoin(tags map[string]string, source, channel string) {
	a.c.send(ircmsg.MakeMessage(tags, source, "JOIN", channel))
}

func (a *attached) sendTopic(channel string, topic domain.Topic) {
	if topic.Text == "" {
		return
	}
	a.c.reply("332", channel, ircconn.Formatted(topic.Text, topic.Style))
	if topic.By != "" {
		a.c.reply("333", channel, topic.By, strconv.FormatInt(int64(topic.At)/1000, 10))
	}
}

func (a *attached) sendNames(channel string, members []domain.Member) {
	multi, userhost := a.c.has("multi-prefix"), a.c.has("userhost-in-names")
	var line []string
	width := 0
	flush := func() {
		if len(line) > 0 {
			a.c.reply("353", "=", channel, strings.Join(line, " "))
			line, width = nil, 0
		}
	}
	for _, member := range members {
		name := member.Prefix
		if !multi && len(name) > 1 {
			name = name[:1]
		}
		name += member.Nick
		if userhost && member.Host != "" {
			name += "!" + cmp.Or(member.User, "*") + "@" + member.Host
		}
		if width+len(name)+1 > namesWidth {
			flush()
		}
		line = append(line, name)
		width += len(name) + 1
	}
	flush()
	a.c.reply("366", channel, "End of /NAMES list")
}

func (a *attached) keepAlive() {
	idle := a.c.limits.idle
	tick := time.NewTicker(idle / 2)
	defer tick.Stop()
	for {
		select {
		case <-a.c.ctx.Done():
			return
		case <-tick.C:
			quiet := a.c.idleFor()
			switch {
			case quiet >= 2*idle:
				a.c.quit("Closing link: ping timeout")
				a.c.close()
				return
			case quiet >= idle:
				a.c.send(ircmsg.MakeMessage(nil, "", "PING", serverName))
			}
		}
	}
}

// stayAuthorized checks the credential the client signed in with whenever
// access may have changed, and at least every recheck interval, and drops
// the client once it stops working.
func (a *attached) stayAuthorized() {
	tick := time.NewTicker(a.c.limits.recheck)
	defer tick.Stop()
	changed := a.accounts.IRCAccessChanged()
	for {
		select {
		case <-a.c.ctx.Done():
			return
		case <-changed:
		case <-tick.C:
		}
		// Take the next signal before checking, so a change during the check
		// is not missed.
		changed = a.accounts.IRCAccessChanged()
		err := a.accounts.CheckIRC(a.c.ctx, a.grant)
		switch {
		case errors.Is(err, auth.ErrRefused):
			a.c.log.Info().Msg("an IRC client's sign-in stopped working")
			a.c.quit("Closing link: your IRC token or password no longer works, sign in again")
			a.c.close()
			return
		case err != nil && a.c.ctx.Err() == nil:
			a.c.log.Warn().Err(err).Msg("could not check an IRC client's sign-in")
		}
	}
}

// follow turns the chat's events into IRC lines until the client leaves.
func (a *attached) follow() {
	tick := time.NewTicker(namesWait / 4)
	defer tick.Stop()
	for {
		select {
		case <-a.c.ctx.Done():
			return
		case <-a.down.Events.Lagged():
			a.c.quit("Closing link: the client fell behind, reconnect to catch up")
			a.c.close()
			return
		case event := <-a.down.Events.Events():
			if !a.event(event) {
				a.c.close()
				return
			}
		case now := <-tick.C:
			for id, since := range a.pending {
				if now.Sub(since) >= namesWait {
					a.flushNames(id)
				}
			}
		}
	}
}

// event sends what one event means to the client. It reports whether the
// client stays attached.
func (a *attached) event(event domain.Event) bool {
	switch changed := event.(type) {
	case domain.BufferChanged:
		if changed.Buffer.Network == a.network.ID {
			a.buffers[changed.Buffer.ID] = changed.Buffer
		}
	case domain.NetworkChanged:
		if changed.Status.ID == a.network.ID {
			a.networkChanged(changed.Status)
		}
	case domain.NetworkRemoved:
		if changed.ID == a.network.ID {
			a.c.quit("Closing link: the network was removed from blabbrr")
			return false
		}
	case domain.MembersChanged:
		a.membersChanged(changed.Buffer)
	case domain.MessageAppended:
		if buffer, known := a.buffers[changed.Message.Buffer]; known {
			a.message(changed.Message, buffer)
		}
	case domain.ActivityUnlogged:
		if buffer, known := a.buffers[changed.Message.Buffer]; known {
			a.message(changed.Message, buffer)
		}
	}
	return true
}

// membersChanged sends the member list of a channel once the network has
// sent all of it, to a client that is waiting for it or got only part.
func (a *attached) membersChanged(id domain.BufferID) {
	_, waiting := a.pending[id]
	if !waiting && !a.partial[id] {
		return
	}
	buffer, known := a.buffers[id]
	if !known || a.joined[domain.Fold(buffer.Name)] == "" {
		delete(a.pending, id)
		delete(a.partial, id)
		return
	}
	members, listed, err := a.chat.Roster(a.c.ctx, id)
	if err != nil || !listed {
		return
	}
	delete(a.pending, id)
	delete(a.partial, id)
	if waiting {
		a.sendTopic(buffer.Name, buffer.Topic)
	}
	a.sendNames(buffer.Name, members)
}

func (a *attached) networkChanged(status domain.NetworkStatus) {
	me := a.c.currentNick()
	if status.Nick != "" && status.Nick != me {
		a.c.send(ircmsg.MakeMessage(nil, a.selfSource(me), "NICK", status.Nick))
		a.c.setNick(status.Nick)
	}
	was := a.phase
	a.phase = status.Phase
	if was.CanSend() && !status.Phase.CanSend() {
		a.leaveAll()
	}
	switch {
	case was == status.Phase:
	case status.Phase == domain.PhaseReady:
		a.c.notice(a.network.Name + " is connected")
	case was == domain.PhaseReady && !status.Phase.CanSend():
		a.c.notice(a.network.Name + " is disconnected. blabbrr reconnects and joins your channels again")
	}
}

// leaveAll parts the client from every channel when the network connection
// ends. The member lists it holds go stale, and a channel may not take the
// network back. Each channel the network rejoins comes back with a fresh
// JOIN, topic and member list.
func (a *attached) leaveAll() {
	source := a.selfSource(a.c.currentNick())
	for _, name := range slices.Sorted(maps.Values(a.joined)) {
		a.c.send(ircmsg.MakeMessage(nil, source, "PART", name, "Disconnected from "+a.network.Name))
	}
	clear(a.joined)
	clear(a.pending)
	clear(a.partial)
}

// flushNames sends the member list of a channel that the network has not
// finished sending in time, and sends it again once it is complete.
func (a *attached) flushNames(id domain.BufferID) {
	delete(a.pending, id)
	buffer, known := a.buffers[id]
	if !known || a.joined[domain.Fold(buffer.Name)] == "" {
		return
	}
	members, listed, err := a.chat.Roster(a.c.ctx, id)
	if err != nil {
		return
	}
	if !listed {
		a.partial[id] = true
	}
	a.sendTopic(buffer.Name, buffer.Topic)
	a.sendNames(buffer.Name, members)
}

// message sends one stored line the way the network sent it.
func (a *attached) message(m domain.Message, buffer domain.Buffer) {
	me := a.c.currentNick()
	if to := m.Origin.Aside; to != "" {
		prefix := to + ": "
		m.Text = strings.TrimPrefix(m.Text, prefix)
		if len(m.Style) > 0 && m.Style[0].Text == prefix {
			m.Style = m.Style[1:]
		}
	}
	nick, text := m.Nick, ircconn.Formatted(m.Text, m.Style)
	if m.Via != "" {
		nick, text = m.Via, m.Origin.Lead+text
	}
	source := m.Origin.Prefix(nick)
	if m.Self && m.Origin.User == "" {
		// The nick the line was sent with, which an older line keeps after
		// a nick change.
		source = a.selfSource(cmp.Or(nick, me))
	}
	source = cmp.Or(source, serverName)
	tags := lineTags(m)
	channel := buffer.Name
	send := func(command string, params ...string) {
		a.c.send(ircmsg.MakeMessage(tags, source, command, params...))
	}
	switch m.Kind {
	case domain.KindMessage, domain.KindAction, domain.KindNotice:
		a.conversation(m, buffer, tags, source, text)
	case domain.KindError:
		target := me
		if buffer.Kind == domain.BufferChannel {
			target = channel
		}
		a.c.send(ircmsg.MakeMessage(tags, serverName, "NOTICE", target, text))
	case domain.KindJoin:
		if m.Self {
			if a.joined[domain.Fold(channel)] != "" {
				return
			}
			a.joined[domain.Fold(channel)] = channel
			a.pending[buffer.ID] = time.Now()
			a.sendJoin(tags, source, channel)
			return
		}
		a.sendJoin(tags, source, channel)
	case domain.KindPart:
		if m.Self {
			if a.joined[domain.Fold(channel)] == "" {
				return
			}
			a.forget(channel, buffer.ID)
		}
		send("PART", channel, m.Text)
	case domain.KindKick:
		victim, reason, _ := strings.Cut(m.Text, " ")
		if domain.Fold(victim) == domain.Fold(me) {
			a.forget(channel, buffer.ID)
		}
		send("KICK", channel, victim, reason)
	case domain.KindQuit:
		if a.once(m) {
			send("QUIT", m.Text)
		}
	case domain.KindNick:
		// The client hears of its own nick change from the network status.
		if !m.Self && domain.Fold(m.Nick) != domain.Fold(me) && a.once(m) {
			send("NICK", m.Text)
		}
	case domain.KindTopic:
		send("TOPIC", channel, text)
	case domain.KindMode:
		send("MODE", append([]string{channel}, strings.Fields(m.Text)...)...)
	}
}

func (a *attached) forget(channel string, id domain.BufferID) {
	delete(a.joined, domain.Fold(channel))
	delete(a.pending, id)
	delete(a.partial, id)
}

// once reports whether a QUIT or NICK line is new, rather than the same line
// seen in another shared channel.
func (a *attached) once(m domain.Message) bool {
	key := string(m.Kind) + "\x00" + m.Nick + "\x00" + m.Text + "\x00" + strconv.FormatInt(int64(m.Time), 10)
	if slices.Contains(a.shared[:], key) {
		return false
	}
	a.shared[a.nextShared] = key
	a.nextShared = (a.nextShared + 1) % len(a.shared)
	return true
}

func (a *attached) conversation(m domain.Message, buffer domain.Buffer, tags map[string]string, source, text string) {
	if m.Self && strings.HasPrefix(m.ClientTag, a.tagPrefix) && !a.c.has("echo-message") {
		return
	}
	me := a.c.currentNick()
	target := me
	switch {
	case m.Origin.Aside != "":
		target = m.Origin.Aside
	case buffer.Kind == domain.BufferChannel:
		target = buffer.Name
	case buffer.Kind == domain.BufferQuery && m.Self:
		target = buffer.Name
	}
	command := "PRIVMSG"
	switch m.Kind {
	case domain.KindAction:
		text = "\x01ACTION " + text + "\x01"
	case domain.KindNotice:
		command = "NOTICE"
	case domain.KindMessage, domain.KindJoin, domain.KindPart, domain.KindQuit, domain.KindKick, domain.KindNick, domain.KindTopic, domain.KindMode, domain.KindError:
	}
	a.c.send(ircmsg.MakeMessage(tags, source, command, target, text))
}

// lineTags gives a stored line the tags it arrived with.
func lineTags(m domain.Message) map[string]string {
	tags := map[string]string{"time": time.UnixMilli(int64(m.Time)).UTC().Format("2006-01-02T15:04:05.000Z")}
	if m.MsgID != "" {
		tags["msgid"] = m.MsgID
	}
	if m.Origin.Account != "" {
		tags["account"] = m.Origin.Account
	}
	if m.Origin.ReplyTo != "" {
		tags["+draft/reply"] = m.Origin.ReplyTo
	}
	return tags
}

// serve handles what the client sends until it leaves.
func (a *attached) serve() {
	for {
		message, err := a.c.read()
		switch {
		case errors.Is(err, ircmsg.ErrorBodyTooLong):
			a.c.reply("417", "Input line was too long")
			continue
		case errors.Is(err, errLineTooLong):
			a.c.quit("Closing link: line too long")
			return
		case err != nil:
			return
		}
		if err := a.commands.Wait(a.c.ctx); err != nil {
			return
		}
		if !a.command(message) {
			return
		}
	}
}

// command handles one line. It reports whether the client stays attached.
func (a *attached) command(message ircmsg.Message) bool {
	c, params := a.c, message.Params
	switch message.Command {
	case "PING":
		c.send(ircmsg.MakeMessage(nil, serverName, "PONG", serverName, firstOr(params, "")))
	case "PONG":
	case "QUIT":
		// Only this client leaves. The network stays connected.
		c.quit("Closing link")
		return false
	case "CAP":
		c.handleCap(params, false)
	case "PASS", "USER", "AUTHENTICATE":
		c.reply("462", "You may not reregister")
	case "PRIVMSG", "NOTICE":
		a.speak(message)
	case "JOIN":
		a.join(params)
	case "PART":
		a.part(params)
	case "NICK":
		a.rename(params)
	default:
		a.raw(message)
	}
	return true
}

func (a *attached) speak(message ircmsg.Message) {
	c, params := a.c, message.Params
	switch {
	case len(params) == 0 || params[0] == "":
		c.reply("411", "No recipient given ("+message.Command+")")
		return
	case len(params) < 2 || params[1] == "":
		c.reply("412", "No text to send")
		return
	}
	text := params[1]
	speech := bouncer.Speech{Text: text, Notice: message.Command == "NOTICE", ReplyTo: replyTag(message)}
	if body, ok := strings.CutPrefix(text, "\x01ACTION "); ok && !speech.Notice {
		speech.Action, speech.Text = true, strings.TrimSuffix(body, "\x01")
	}
	for target := range strings.SplitSeq(params[0], ",") {
		if target == "" {
			continue
		}
		speech.Target = target
		speech.ClientTag = a.tagPrefix + strconv.FormatUint(a.sent.Add(1), 10)
		if _, err := a.chat.Say(a.c.ctx, a.network.ID, speech); err != nil && !speech.Notice {
			c.reply("404", target, "Cannot send to "+target+": "+reason(err))
		}
	}
}

// replyTag returns the msgid a line answers, from its +draft/reply or +reply
// tag.
func replyTag(message ircmsg.Message) string {
	if present, reply := message.GetTag("+draft/reply"); present && reply != "" {
		return reply
	}
	_, reply := message.GetTag("+reply")
	return reply
}

func (a *attached) join(params []string) {
	if len(params) == 0 || params[0] == "" {
		a.c.reply("461", "JOIN", "Not enough parameters")
		return
	}
	if params[0] == "0" {
		a.c.notice("JOIN 0 would leave every channel. Part them one by one instead")
		return
	}
	var keys []string
	if len(params) > 1 {
		keys = strings.Split(params[1], ",")
	}
	for index, channel := range strings.Split(params[0], ",") {
		key := ""
		if index < len(keys) {
			key = keys[index]
		}
		if err := a.chat.Join(a.c.ctx, a.network.ID, channel, key); err != nil {
			a.c.reply("403", channel, "Cannot join "+channel+": "+reason(err))
		}
	}
}

func (a *attached) part(params []string) {
	if len(params) == 0 || params[0] == "" {
		a.c.reply("461", "PART", "Not enough parameters")
		return
	}
	why := ""
	if len(params) > 1 {
		why = params[1]
	}
	for channel := range strings.SplitSeq(params[0], ",") {
		if err := a.chat.Part(a.c.ctx, a.network.ID, channel, why); err != nil {
			a.c.reply("403", channel, "Cannot leave "+channel+": "+reason(err))
		}
	}
}

func (a *attached) rename(params []string) {
	if len(params) == 0 || params[0] == "" {
		a.c.reply("431", "No nickname given")
		return
	}
	note, err := a.chat.Rename(a.c.ctx, a.network.ID, params[0])
	switch {
	case errors.Is(err, bouncer.ErrInvalid):
		a.c.reply("432", params[0], "Erroneous nickname")
	case errors.Is(err, bouncer.ErrRefused):
		a.c.reply("433", params[0], reason(err))
	case err != nil:
		a.c.notice("Cannot change your nick: " + reason(err))
	case note != "":
		a.c.notice(note)
	}
}

// raw passes any other command to the network and sends the answer back to
// this client only.
func (a *attached) raw(message ircmsg.Message) {
	line, err := message.Line()
	if err != nil {
		return
	}
	reply := func(answer ircconn.Answer) {
		a.c.send(ircmsg.MakeMessage(answer.Tags, answer.Source, answer.Command, answer.Params...))
	}
	result, err := a.chat.Raw(a.c.ctx, a.network.ID, strings.TrimRight(line, "\r\n"), reply)
	switch {
	case err != nil:
		a.c.notice(message.Command + " failed: " + reason(err))
	case result.Outcome == bouncer.RawDetach:
		a.c.quit("Closing link")
		a.c.close()
	}
}

// reason words an error from the chat for the person at the IRC client.
func reason(err error) string {
	switch {
	case errors.Is(err, bouncer.ErrOffline):
		return "the network is not connected"
	case errors.Is(err, context.DeadlineExceeded):
		return "the network did not answer in time"
	}
	text := err.Error()
	for _, prefix := range []string{"bouncer: invalid request: ", "bouncer: the server refused the message: ", "bouncer: "} {
		if trimmed, ok := strings.CutPrefix(text, prefix); ok {
			return trimmed
		}
	}
	return text
}
