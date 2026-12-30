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
	"github.com/s0up4200/blabbrr/internal/guard"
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
	// echoWait bounds how long a labeled message waits for its own echo.
	echoWait = 2 * time.Second
	// rawWait bounds how long a labeled command waits for the network's
	// answer.
	rawWait = 10 * time.Second
	// waitingLookups is how many lookups wait before the client does.
	waitingLookups = 512
)

var defaultISupport = []string{"CASEMAPPING=rfc1459", "CHANTYPES=#&", "PREFIX=(ov)@+", "CHANMODES=beI,k,l,imnpst"}

var relayedISupport = map[string]bool{
	"ACCOUNTEXTBAN": true, "AWAYLEN": true, "BOT": true, "CASEMAPPING": true, "CHANLIMIT": true, "CHANMODES": true,
	"CHANNELLEN": true, "CHANTYPES": true, "CLIENTTAGDENY": true, "ELIST": true, "EXCEPTS": true, "EXTBAN": true,
	"HOSTLEN": true, "INVEX": true, "KICKLEN": true, "LINELEN": true, "MAXLIST": true, "MAXTARGETS": true,
	"MODES": true, "NAMELEN": true, "NETWORK": true, "NICKLEN": true, "PREFIX": true, "SAFELIST": true,
	"STATUSMSG": true, "TARGMAX": true, "TOPICLEN": true, "USERLEN": true, "UTF8ONLY": true, "WHOX": true,
	"draft/ICON": true,
}

// attached is a signed-in client following one network.
type attached struct {
	c       *client
	chat    *bouncer.Bouncer
	network domain.NetworkStatus
	down    *bouncer.Downstream
	// tagPrefix starts the client tag of every line this client sends, so
	// its own echoes can be told apart.
	tagPrefix string
	sent      atomic.Uint64
	commands  *rate.Limiter
	backlog   int

	// echoes holds labeled messages waiting for their echo, by client tag.
	echoMu guard.Mutex
	echoes map[string]*pendingEcho
	// markers holds the read marker state of each folded target.
	markerMu guard.Mutex
	markers  map[string]*marker
	// selfUser is the user@host part of the client's own prefix, or "" when
	// the network has not said. A host change of the person's own sets it
	// while the client's commands read it.
	selfMu   guard.Mutex
	selfUser string

	// lookups holds what the client asked the network and waits to ask.
	lookups chan waitingLookup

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
	// replayed is the newest line of each buffer the backlog sent. The
	// events then skip conversation lines up to it, which the backlog sent
	// or left out as too old. Joins and other events are never in the
	// backlog, so they still go out.
	replayed     map[domain.BufferID]domain.MessageID
	watch        *networkWatch
	phase        domain.NetworkPhase
	toldISupport []string
	netID        string
	// shared holds the QUIT and NICK lines sent last. The network reports
	// one in each shared channel, and the client needs it once.
	shared     [sharedMemory]string
	nextShared int
}

// marker is what the client knows of the read marker of one target.
type marker struct {
	sent  domain.UnixMilli
	known bool
	// busy counts the client's own MARKREAD commands under way, which the
	// client sends one at a time. Changes that arrive meanwhile wait in
	// held, so the answer comes first.
	busy int
	held *domain.UnixMilli
}

// pendingEcho is a labeled message whose echoes go into its answer.
type pendingEcho struct {
	out    *response
	seen   atomic.Int64
	signal chan struct{}
}

func (s *server) attach(c *client, reg registration) {
	if !reg.bound {
		s.control(c, reg)
		return
	}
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
		network:   down.Network,
		down:      down,
		tagPrefix: "irc-" + strings.ToLower(rand.Text()) + "-",
		commands:  rate.NewLimiter(s.limits.commands, s.limits.commandBurst),
		backlog:   s.limits.backlog,
		echoes:    make(map[string]*pendingEcho),
		markers:   make(map[string]*marker),
		buffers:   make(map[domain.BufferID]domain.Buffer),
		joined:    make(map[string]string),
		pending:   make(map[domain.BufferID]time.Time),
		partial:   make(map[domain.BufferID]bool),
		replayed:  make(map[domain.BufferID]domain.MessageID),
		lookups:   make(chan waitingLookup, waitingLookups),
		watch:     newNetworkWatch(c, reg.chat),
		phase:     down.Network.Phase,
	}
	c.log.Info().Str("user", reg.grant.Username).Str("network", down.Network.Name).Msg("IRC client attached")
	a.welcome(reg)
	a.replay()
	a.playBacklog()
	var running sync.WaitGroup
	defer running.Wait()
	defer c.close()
	running.Go(c.keepAlive)
	running.Go(func() { stayAuthorized(c, s.parts.Accounts, reg.grant) })
	running.Go(a.follow)
	running.Go(a.answerLookups)
	c.serve(a.commands, a.command)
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
	if c.has("soju.im/bouncer-networks") {
		a.netID = strconv.FormatInt(int64(a.network.ID), 10)
	}
	a.toldISupport = isupportFor(a.chat.ServerSupport(a.network.ID), a.netID)
	sendISupport(c, a.toldISupport)
	c.reply("375", "- "+serverName+" message of the day -")
	c.reply("372", "- You are attached to "+a.network.Name+" through blabbrr.")
	if !a.network.Phase.CanSend() {
		c.reply("372", "- "+a.network.Name+" is "+string(a.network.Phase)+" right now. blabbrr keeps trying.")
	}
	c.reply("376", "End of /MOTD command")
	a.watch.start(c.ctx)
}

func isupportFor(network ircconn.ServerSupport, netID string) []string {
	upstream := network.Tokens
	if len(upstream) == 0 {
		upstream = defaultISupport
	}
	tokens := make([]string, 0, len(upstream)+4)
	for _, token := range upstream {
		name := isupportName(token)
		if relayedISupport[name] && (network.ClientTags || name != "CLIENTTAGDENY") {
			tokens = append(tokens, token)
		}
	}
	if !network.ClientTags {
		tokens = append(tokens, "CLIENTTAGDENY=*")
	}
	tokens = append(tokens, "CHATHISTORY="+strconv.Itoa(bouncer.HistoryLimit), "MSGREFTYPES=timestamp,msgid")
	if netID != "" {
		tokens = append(tokens, "BOUNCER_NETID="+netID)
	}
	return tokens
}

func isupportName(token string) string {
	name, _, _ := strings.Cut(token, "=")
	return name
}

func isupportChanges(told, now []string) []string {
	var changes []string
	for _, token := range now {
		if !slices.Contains(told, token) {
			changes = append(changes, token)
		}
	}
	for _, token := range told {
		name := isupportName(token)
		if !slices.ContainsFunc(now, func(kept string) bool { return isupportName(kept) == name }) {
			changes = append(changes, "-"+name)
		}
	}
	return changes
}

func (a *attached) refreshISupport() {
	network := a.chat.ServerSupport(a.network.ID)
	if !network.Online {
		return
	}
	now := isupportFor(network, a.netID)
	sendISupport(a.c, isupportChanges(a.toldISupport, now))
	a.toldISupport = now
}

func sendISupport(c *client, tokens []string) {
	for start := 0; start < len(tokens); start += isupportPerLine {
		chunk := tokens[start:min(start+isupportPerLine, len(tokens))]
		c.reply("005", append(append([]string{}, chunk...), "are supported by this server")...)
	}
}

// replay brings the client up to date with the channels the network is in.
func (a *attached) replay() {
	for _, buffer := range a.down.Buffers {
		a.buffers[buffer.ID] = buffer
	}
	me := a.c.currentNick()
	// The member lists say how the network knows the person right now. Only
	// these JOINs use the account and real name, so neither outlives the
	// connection they came from.
	self := a.down.Self
	if self.Host != "" {
		a.setSelfUser(cmp.Or(self.User, "~"+me) + "@" + self.Host)
	}
	for _, joined := range a.down.Channels {
		a.joined[domain.Fold(joined.Name)] = joined.Name
		a.c.send(a.joinLine(nil, a.selfSource(me), joined.Name, self.Account, cmp.Or(self.Realname, me)))
		if !joined.Listed {
			// The network is still sending the member list.
			a.pending[joined.Buffer.ID] = time.Now()
			continue
		}
		a.sendTopic(joined.Name, joined.Buffer.Topic)
		a.sendNames(joined.Buffer, joined.Name, joined.Members)
	}
	if a.down.Away != "" {
		a.c.reply("306", "You have been marked as being away")
	}
}

// playBacklog sends a client that cannot ask for history the latest lines
// of each joined channel, and the unread lines of private conversations
// from the oldest, up to bouncer.HistoryLimit of each. A notice says when a
// conversation has more.
func (a *attached) playBacklog() {
	if a.backlog <= 0 || a.c.has("draft/chathistory") {
		return
	}
	for _, joined := range a.down.Channels {
		a.playback(joined.Buffer, bouncer.HistoryQuery{Kind: bouncer.HistoryLatest, Limit: a.backlog})
	}
	for _, buffer := range a.down.Buffers {
		if buffer.Kind != domain.BufferQuery || buffer.Closed || buffer.Unread == 0 {
			continue
		}
		// The read marker is blabbrr's own cursor, so it counts even when
		// its line has expired.
		last := a.playback(buffer, bouncer.HistoryQuery{Kind: bouncer.HistoryAfter, Since: buffer.ReadUpTo, Limit: bouncer.HistoryLimit})
		if last == 0 {
			continue
		}
		more, err := a.chat.History(a.c.ctx, a.network.ID, bouncer.HistoryQuery{Kind: bouncer.HistoryAfter, Target: buffer.Name, Since: last, Limit: 1})
		if err == nil && len(more.Messages) > 0 {
			a.c.notice("More unread messages with " + buffer.Name + " are waiting in blabbrr")
		}
	}
}

// playback sends the lines a query finds as a backlog of one buffer and
// returns the newest, or 0 when there was none.
func (a *attached) playback(buffer domain.Buffer, query bouncer.HistoryQuery) domain.MessageID {
	query.Target = buffer.Name
	page, err := a.chat.History(a.c.ctx, a.network.ID, query)
	messages := page.Messages
	if err != nil || len(messages) == 0 {
		return 0
	}
	stamped := !a.c.has("server-time")
	lines := make([]ircmsg.Message, 0, len(messages))
	for _, m := range messages {
		if line, ok := a.render(m, buffer); ok {
			if stamped {
				line = withStamp(line, m.Time)
			}
			lines = append(lines, line)
		}
	}
	// Lines come in the order they were sent, so the newest stored may come
	// before the end.
	last := slices.MaxFunc(messages, func(x, y domain.Message) int { return cmp.Compare(x.ID, y.ID) }).ID
	a.replayed[buffer.ID] = last
	a.c.direct().batch("chathistory", []string{buffer.Name}, lines)
	return last
}

// withStamp starts the text of a replayed line with the time it was sent,
// for a client that cannot read the time tag.
func withStamp(line ircmsg.Message, at domain.UnixMilli) ircmsg.Message {
	if (line.Command != "PRIVMSG" && line.Command != "NOTICE") || len(line.Params) < 2 {
		return line
	}
	stamp := "[" + time.UnixMilli(int64(at)).UTC().Format("2006-01-02 15:04") + " UTC] "
	params := append([]string{}, line.Params...)
	text := params[len(params)-1]
	if body, ok := strings.CutPrefix(text, "\x01ACTION "); ok {
		params[len(params)-1] = "\x01ACTION " + stamp + body
	} else {
		params[len(params)-1] = stamp + text
	}
	return ircmsg.MakeMessage(line.AllTags(), line.Source, line.Command, params...)
}

func (a *attached) selfSource(nick string) string {
	a.selfMu.Lock()
	defer a.selfMu.Unlock()
	return domain.Origin{User: a.selfUser}.Prefix(nick)
}

func (a *attached) setSelfUser(user string) {
	a.selfMu.Lock()
	defer a.selfMu.Unlock()
	a.selfUser = user
}

// joinLine is a JOIN the way the client asked for it. With extended-join the
// account, or * for none, and the real name follow the channel.
func (a *attached) joinLine(tags map[string]string, source, channel, account, realname string) ircmsg.Message {
	if !a.c.has("extended-join") {
		return ircmsg.MakeMessage(tags, source, "JOIN", channel)
	}
	return ircmsg.MakeMessage(tags, source, "JOIN", channel, cmp.Or(account, "*"), realname)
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

// sendNames sends the member list of a channel and, for a client with
// draft/read-marker, its read marker before the end of the list.
func (a *attached) sendNames(buffer domain.Buffer, channel string, members []domain.Member) {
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
	if a.c.has("draft/read-marker") {
		if at, err := a.chat.MessageTime(a.c.ctx, buffer.ReadUpTo); err == nil {
			a.pushMarker(channel, at)
		}
	}
	a.c.reply("366", channel, "End of /NAMES list")
}

// pushMarker tells the client where it read up to in a conversation,
// unless it already knows. Markers go out under markerMu, so they reach the
// client in the order they were decided.
func (a *attached) pushMarker(target string, at domain.UnixMilli) {
	a.markerMu.Lock()
	defer a.markerMu.Unlock()
	state := a.markerOf(target)
	switch {
	case state.busy > 0:
		state.held = &at
		return
	case state.known && state.sent == at:
		return
	}
	state.sent, state.known = at, true
	a.c.send(markerLine(target, at))
}

// forgetMarker drops what the client knows of a channel's read marker once
// it leaves, so the next join brings the marker again.
func (a *attached) forgetMarker(target string) {
	a.markerMu.Lock()
	defer a.markerMu.Unlock()
	a.markerOf(target).known = false
}

// markerOf returns the marker state of a target. The caller holds markerMu.
func (a *attached) markerOf(target string) *marker {
	state := a.markers[domain.Fold(target)]
	if state == nil {
		state = &marker{}
		a.markers[domain.Fold(target)] = state
	}
	return state
}

// holdMarkers keeps read marker changes of a target back while the client's
// own MARKREAD is under way.
func (a *attached) holdMarkers(target string) {
	a.markerMu.Lock()
	defer a.markerMu.Unlock()
	a.markerOf(target).busy++
}

// answerMarker ends the client's MARKREAD with the marker at, or with what
// failed sends when there is none, followed by any later marker that
// arrived meanwhile. The answer goes out before markerMu is released, even
// when labeled, so no other marker overtakes it.
func (a *attached) answerMarker(target string, at *domain.UnixMilli, out *response, failed func()) {
	a.markerMu.Lock()
	defer a.markerMu.Unlock()
	state := a.markerOf(target)
	state.busy--
	held := state.held
	state.held = nil
	if at != nil {
		out.send(markerLine(target, *at))
		state.sent, state.known = *at, true
	} else {
		failed()
	}
	out.flush()
	if held == nil || (state.known && (state.sent == *held || (at != nil && *held < *at))) {
		return
	}
	state.sent, state.known = *held, true
	a.c.send(markerLine(target, *held))
}

// markerLine tells the client where it read up to in a conversation, or *
// when nothing there was read.
func markerLine(target string, at domain.UnixMilli) ircmsg.Message {
	if at == 0 {
		return ircmsg.MakeMessage(nil, serverName, "MARKREAD", target, "*")
	}
	return ircmsg.MakeMessage(nil, serverName, "MARKREAD", target, "timestamp="+formatTime(at))
}

// stayAuthorized checks the credential a client signed in with whenever
// access may have changed, and at least every recheck interval, and drops
// the client once it stops working. Attached and unbound clients alike run
// it. It checks once as it starts, since a change made while the client was
// welcomed and caught up came before it listened for one.
func stayAuthorized(c *client, accounts *auth.Accounts, grant auth.IRCGrant) {
	tick := time.NewTicker(c.limits.recheck)
	defer tick.Stop()
	for {
		// Take the next signal before checking, so a change during the check
		// is not missed.
		changed := accounts.IRCAccessChanged()
		err := accounts.CheckIRC(c.ctx, grant)
		switch {
		case errors.Is(err, auth.ErrRefused):
			c.log.Info().Msg("an IRC client's sign-in stopped working")
			c.quit("Closing link: your IRC token or password no longer works, sign in again")
			c.close()
			return
		case err != nil && c.ctx.Err() == nil:
			c.log.Warn().Err(err).Msg("could not check an IRC client's sign-in")
		}
		select {
		case <-c.ctx.Done():
			return
		case <-changed:
		case <-tick.C:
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
			a.refreshISupport()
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
	a.watch.event(event)
	switch changed := event.(type) {
	case domain.BufferChanged:
		if changed.Buffer.Network == a.network.ID {
			a.buffers[changed.Buffer.ID] = changed.Buffer
		}
	case domain.ReadChanged:
		a.readChanged(changed.State)
	case domain.NetworkChanged:
		if changed.Status.ID == a.network.ID {
			a.refreshISupport()
			a.networkChanged(changed.Status)
		}
	case domain.BufferRemoved:
		a.removed(changed.ID)
	case domain.NetworkRemoved:
		if changed.ID == a.network.ID {
			a.c.quit("Closing link: the network was removed from blabbrr")
			return false
		}
	case domain.MembersChanged:
		a.membersChanged(changed.Buffer)
	case domain.PersonChanged:
		if changed.Network == a.network.ID {
			a.personChanged(changed.Change)
		}
	case domain.MessageAppended:
		a.appended(changed.Message)
	case domain.ActivityUnlogged:
		// The line was never stored, so neither the backlog nor an echo
		// holds it.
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
	a.sendNames(buffer, buffer.Name, members)
}

// personChanged passes on an account, away or host change of someone in one
// of the client's channels, when the client asked for such lines. The
// person's own host change also updates the prefix of the client's own lines.
func (a *attached) personChanged(change domain.PersonChange) {
	source := domain.Origin{User: change.User}.Prefix(change.Nick)
	if change.Self {
		if change.User == "" {
			source = a.selfSource(change.Nick)
		}
		if change.Kind == domain.PersonHost {
			a.setSelfUser(change.Ident + "@" + change.Host)
		}
	}
	shared := change.Self || slices.ContainsFunc(change.Channels, func(name string) bool { return a.joined[domain.Fold(name)] != "" })
	if !shared {
		return
	}
	var asked string
	var params []string
	switch change.Kind {
	case domain.PersonAccount:
		asked, params = "account-notify", []string{cmp.Or(change.Account, "*")}
	case domain.PersonAway:
		asked = "away-notify"
		if change.Away != "" {
			params = []string{change.Away}
		}
	case domain.PersonHost:
		asked, params = "chghost", []string{change.Ident, change.Host}
	}
	if asked != "" && a.c.has(asked) {
		a.c.send(ircmsg.MakeMessage(map[string]string{"time": formatTime(change.Time)}, source, string(change.Kind), params...))
	}
}

func (a *attached) appended(m domain.Message) {
	if m.ID <= a.replayed[m.Buffer] && m.Kind.Conversational() {
		return
	}
	buffer, known := a.buffers[m.Buffer]
	if echo := a.labeledEcho(m); echo != nil {
		if line, ok := a.render(m, buffer); ok && known {
			echo.out.send(line)
		}
		echo.seen.Add(1)
		select {
		case echo.signal <- struct{}{}:
		default:
		}
		return
	}
	if known {
		a.message(m, buffer)
	}
}

// labeledEcho returns the labeled message a line echoes, or nil.
func (a *attached) labeledEcho(m domain.Message) *pendingEcho {
	if !m.Self || !strings.HasPrefix(m.ClientTag, a.tagPrefix) {
		return nil
	}
	tag, _, _ := strings.Cut(m.ClientTag, "#")
	a.echoMu.Lock()
	defer a.echoMu.Unlock()
	return a.echoes[tag]
}

func (a *attached) readChanged(state domain.ReadState) {
	buffer, known := a.buffers[state.Buffer]
	if !known {
		return
	}
	buffer.ReadUpTo = state.ReadUpTo
	a.buffers[state.Buffer] = buffer
	if !a.c.has("draft/read-marker") || buffer.Kind == domain.BufferServer {
		return
	}
	if buffer.Kind == domain.BufferChannel && a.joined[domain.Fold(buffer.Name)] == "" {
		return
	}
	if at, err := a.chat.MessageTime(a.c.ctx, state.ReadUpTo); err == nil {
		a.pushMarker(buffer.Name, at)
	}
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
		a.setSelfUser("")
	}
	switch {
	case was == status.Phase:
	case status.Phase == domain.PhaseReady:
		a.c.notice(a.network.Name + " is connected")
	case was == domain.PhaseReady && !status.Phase.CanSend():
		a.c.notice(a.network.Name + " is disconnected. blabbrr reconnects and joins your channels again")
	}
}

// removed drops a deleted conversation. The network's echo of the PART
// never reaches the client, so a channel it is in gets the PART here.
func (a *attached) removed(id domain.BufferID) {
	buffer, known := a.buffers[id]
	delete(a.buffers, id)
	if !known || buffer.Kind != domain.BufferChannel {
		return
	}
	name := a.joined[domain.Fold(buffer.Name)]
	if name == "" {
		return
	}
	a.c.send(ircmsg.MakeMessage(nil, a.selfSource(a.c.currentNick()), "PART", name, "Deleted in blabbrr"))
	a.forget(name, id)
}

// leaveAll parts the client from every channel when the network connection
// ends. The member lists it holds go stale, and a channel may not take the
// network back. Each channel the network rejoins comes back with a fresh
// JOIN, topic and member list.
func (a *attached) leaveAll() {
	source := a.selfSource(a.c.currentNick())
	for _, name := range slices.Sorted(maps.Values(a.joined)) {
		a.c.send(ircmsg.MakeMessage(nil, source, "PART", name, "Disconnected from "+a.network.Name))
		a.forgetMarker(name)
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
	a.sendNames(buffer, buffer.Name, members)
}

// message sends one new stored line the way the network sent it, and keeps
// track of the channels the client is in.
func (a *attached) message(m domain.Message, buffer domain.Buffer) {
	line, ok := a.render(m, buffer)
	if !ok {
		return
	}
	me := a.c.currentNick()
	channel := domain.Fold(buffer.Name)
	switch m.Kind {
	case domain.KindMessage, domain.KindAction, domain.KindNotice:
		if m.Self && strings.HasPrefix(m.ClientTag, a.tagPrefix) && !a.c.has("echo-message") {
			return
		}
	case domain.KindJoin:
		if m.Self {
			if m.Origin.User != "" {
				a.setSelfUser(m.Origin.User)
			}
			if a.joined[channel] != "" {
				return
			}
			a.joined[channel] = buffer.Name
			a.pending[buffer.ID] = time.Now()
		}
	case domain.KindPart:
		if m.Self {
			if a.joined[channel] == "" {
				return
			}
			a.forget(buffer.Name, buffer.ID)
		}
	case domain.KindKick:
		victim, _, _ := strings.Cut(m.Text, " ")
		if domain.Fold(victim) == domain.Fold(me) {
			a.forget(buffer.Name, buffer.ID)
		}
	case domain.KindQuit:
		if !a.once(m) {
			return
		}
	case domain.KindNick:
		// The client hears of its own nick change from the network status.
		if m.Self || domain.Fold(m.Nick) == domain.Fold(me) || !a.once(m) {
			return
		}
	case domain.KindTopic, domain.KindMode, domain.KindError:
	}
	a.c.send(line)
}

// render turns one stored line into the line the network sent, or reports
// false when it has none. It changes nothing, so history uses it too.
func (a *attached) render(m domain.Message, buffer domain.Buffer) (ircmsg.Message, bool) {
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
	line := func(command string, params ...string) (ircmsg.Message, bool) {
		return ircmsg.MakeMessage(tags, source, command, params...), true
	}
	switch m.Kind {
	case domain.KindMessage, domain.KindAction, domain.KindNotice:
		return a.speech(m, buffer, tags, source, text), true
	case domain.KindError:
		target := me
		if buffer.Kind == domain.BufferChannel {
			target = channel
		}
		return ircmsg.MakeMessage(tags, serverName, "NOTICE", target, text), true
	case domain.KindJoin:
		// A JOIN goes out with the account and real name it came with,
		// the person's own too. A stored JOIN, and one from a network
		// without extended-join, has no real name. The nick stands in, as
		// it does for a client that registers without one.
		return a.joinLine(tags, source, channel, m.Origin.Account, cmp.Or(m.Origin.Realname, nick)), true
	case domain.KindPart:
		return line("PART", channel, m.Text)
	case domain.KindKick:
		victim, reason, _ := strings.Cut(m.Text, " ")
		return line("KICK", channel, victim, reason)
	case domain.KindQuit:
		return line("QUIT", m.Text)
	case domain.KindNick:
		return line("NICK", m.Text)
	case domain.KindTopic:
		return line("TOPIC", channel, text)
	case domain.KindMode:
		return line("MODE", append([]string{channel}, strings.Fields(m.Text)...)...)
	}
	return ircmsg.Message{}, false
}

// forget drops a channel the client left, and what it knows of the
// channel's read marker, so the next join brings the marker again.
func (a *attached) forget(channel string, id domain.BufferID) {
	delete(a.joined, domain.Fold(channel))
	delete(a.pending, id)
	delete(a.partial, id)
	a.forgetMarker(channel)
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

func (a *attached) speech(m domain.Message, buffer domain.Buffer, tags map[string]string, source, text string) ircmsg.Message {
	target := a.c.currentNick()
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
	return ircmsg.MakeMessage(tags, source, command, target, text)
}

// msgidPrefix starts the msgid blabbrr gives a stored line that arrived
// without one.
const msgidPrefix = "blabbrr-"

// msgID returns the msgid of a stored line.
func msgID(m domain.Message) string {
	if m.MsgID != "" || m.ID == 0 {
		return m.MsgID
	}
	return msgidPrefix + strconv.FormatInt(int64(m.ID), 10)
}

func formatTime(at domain.UnixMilli) string {
	return time.UnixMilli(int64(at)).UTC().Format("2006-01-02T15:04:05.000Z")
}

// lineTags gives a stored line the tags it arrived with.
func lineTags(m domain.Message) map[string]string {
	tags := map[string]string{"time": formatTime(m.Time)}
	if id := msgID(m); id != "" {
		tags["msgid"] = id
	}
	if m.Origin.Account != "" {
		tags["account"] = m.Origin.Account
	}
	if m.Origin.ReplyTo != "" {
		tags["+draft/reply"] = m.Origin.ReplyTo
	}
	return tags
}

// lookup reports whether a command only asks the network something, so that
// what the client sends next need not wait for it.
func lookup(message ircmsg.Message) bool {
	switch message.Command {
	case "WHO", "WHOIS", "WHOWAS", "NAMES", "LIST", "USERHOST", "ISON":
		return true
	case "TOPIC":
		return len(message.Params) == 1
	case "MODE":
		// A lone mode such as b asks for a list.
		return len(message.Params) == 1 || (len(message.Params) == 2 && domain.IsChannelName(message.Params[0]) && listModes[strings.TrimPrefix(message.Params[1], "+")])
	}
	return false
}

var listModes = map[string]bool{"b": true, "e": true, "I": true, "q": true}

// waitingLookup carries its answer along, because the client may turn labels
// off before the lookup gets its turn.
type waitingLookup struct {
	message ircmsg.Message
	out     *response
}

// answerLookups asks the network one lookup at a time. Clients ask about
// every channel as they connect, and the network takes such lines slowly.
// On their own they hold up neither a message nor a PING.
func (a *attached) answerLookups() {
	for {
		select {
		case <-a.c.ctx.Done():
			return
		case next := <-a.lookups:
			a.raw(next.message, next.out)
			next.out.flush()
		}
	}
}

// command handles one line. It reports whether the client stays attached.
func (a *attached) command(message ircmsg.Message) bool {
	if lookup(message) {
		select {
		case a.lookups <- waitingLookup{message, a.c.respond(message)}:
		case <-a.c.ctx.Done():
		}
		return true
	}
	c, params := a.c, message.Params
	out := c.respond(message)
	defer out.flush()
	switch message.Command {
	case "PING":
		out.send(ircmsg.MakeMessage(nil, serverName, "PONG", serverName, firstOr(params, "")))
	case "PONG":
	case "QUIT":
		// Only this client leaves. The network stays connected.
		c.quit("Closing link")
		return false
	case "CAP":
		c.handleCap(out, params, false)
	case "PASS", "USER", "AUTHENTICATE":
		out.reply("462", "You may not reregister")
	case "PRIVMSG", "NOTICE":
		a.speak(message, out)
	case "JOIN":
		a.join(params, out)
	case "PART":
		a.part(params, out)
	case "NICK":
		a.rename(params, out)
	case "CHATHISTORY":
		a.history(params, out)
	case "MARKREAD":
		a.markRead(params, out)
	case "TAGMSG":
		if a.chat.ServerSupport(a.network.ID).ClientTags {
			a.raw(message, out)
		}
	case "MONITOR", "WATCH", "METADATA", "REDACT", "WEBPUSH":
		out.reply("421", message.Command, "Unknown command")
	case "BOUNCER":
		manageNetworks(c.ctx, a.chat, a.watch, params, out)
	default:
		a.raw(message, out)
	}
	return true
}

func (a *attached) speak(message ircmsg.Message, out *response) {
	params := message.Params
	switch {
	case len(params) == 0 || params[0] == "":
		out.reply("411", "No recipient given ("+message.Command+")")
		return
	case len(params) < 2 || params[1] == "":
		out.reply("412", "No text to send")
		return
	}
	text := params[1]
	speech := bouncer.Speech{Text: text, Notice: message.Command == "NOTICE", ReplyTo: replyTag(message)}
	speech.ReplyLine = madeUp(speech.ReplyTo)
	if body, ok := strings.CutPrefix(text, "\x01ACTION "); ok && !speech.Notice {
		speech.Action, speech.Text = true, strings.TrimSuffix(body, "\x01")
	}
	// A labeled message gets its echo as the answer.
	echo := out.labeled() && a.c.has("echo-message")
	for target := range strings.SplitSeq(params[0], ",") {
		if target == "" {
			continue
		}
		speech.Target = target
		speech.ClientTag = a.tagPrefix + strconv.FormatUint(a.sent.Add(1), 10)
		var pending *pendingEcho
		if echo {
			pending = a.expectEcho(speech.ClientTag, out)
		}
		stored, err := a.chat.Say(a.c.ctx, a.network.ID, speech)
		if pending != nil {
			a.awaitEcho(speech.ClientTag, pending, len(stored))
		}
		if err != nil && !speech.Notice {
			out.reply("404", target, "Cannot send to "+target+": "+reason(err))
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

func (a *attached) expectEcho(tag string, out *response) *pendingEcho {
	pending := &pendingEcho{out: out, signal: make(chan struct{}, 1)}
	a.echoMu.Lock()
	defer a.echoMu.Unlock()
	a.echoes[tag] = pending
	return pending
}

// awaitEcho waits until the events brought the echo of every stored line,
// so the echoes go out in the answer.
func (a *attached) awaitEcho(tag string, pending *pendingEcho, lines int) {
	defer func() {
		a.echoMu.Lock()
		delete(a.echoes, tag)
		a.echoMu.Unlock()
	}()
	timeout := time.NewTimer(echoWait)
	defer timeout.Stop()
	for pending.seen.Load() < int64(lines) {
		select {
		case <-pending.signal:
		case <-timeout.C:
			return
		case <-a.c.ctx.Done():
			return
		}
	}
}

func (a *attached) join(params []string, out *response) {
	if len(params) == 0 || params[0] == "" {
		out.reply("461", "JOIN", "Not enough parameters")
		return
	}
	if params[0] == "0" {
		out.notice("JOIN 0 would leave every channel. Part them one by one instead")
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
			out.reply("403", channel, "Cannot join "+channel+": "+reason(err))
		}
	}
}

func (a *attached) part(params []string, out *response) {
	if len(params) == 0 || params[0] == "" {
		out.reply("461", "PART", "Not enough parameters")
		return
	}
	why := ""
	if len(params) > 1 {
		why = params[1]
	}
	for channel := range strings.SplitSeq(params[0], ",") {
		if err := a.chat.Part(a.c.ctx, a.network.ID, channel, why); err != nil {
			out.reply("403", channel, "Cannot leave "+channel+": "+reason(err))
		}
	}
}

func (a *attached) rename(params []string, out *response) {
	if len(params) == 0 || params[0] == "" {
		out.reply("431", "No nickname given")
		return
	}
	note, err := a.chat.Rename(a.c.ctx, a.network.ID, params[0])
	switch {
	case errors.Is(err, bouncer.ErrInvalid):
		out.reply("432", params[0], "Erroneous nickname")
	case errors.Is(err, bouncer.ErrRefused):
		out.reply("433", params[0], reason(err))
	case err != nil:
		out.notice("Cannot change your nick: " + reason(err))
	case note != "":
		out.notice(note)
	}
}

// raw passes any other command to the network and sends the answer back to
// this client only.
func (a *attached) raw(message ircmsg.Message, out *response) {
	message.DeleteTag("label")
	line, err := message.Line()
	if err != nil {
		return
	}
	// A labeled answer ends when this command does. Replies that come after
	// it are dropped, since they could no longer carry the label.
	reply := func(answer ircconn.Answer) {
		if answer.Command == "005" {
			return
		}
		out.within(ircmsg.MakeMessage(answer.Tags, answer.Source, answer.Command, answer.Params...))
	}
	result, err := a.chat.Raw(a.c.ctx, a.network.ID, strings.TrimRight(line, "\r\n"), reply)
	switch {
	case err != nil:
		out.notice(message.Command + " failed: " + reason(err))
	case result.Outcome == bouncer.RawDetach:
		a.c.quit("Closing link")
		a.c.close()
	case out.labeled() && result.Done != nil:
		// The answer is labeled as a whole, so wait for all of it.
		timeout := time.NewTimer(rawWait)
		defer timeout.Stop()
		select {
		case <-result.Done:
		case <-timeout.C:
			out.fail(message.Command, "TIMEOUT", "The network did not answer in time")
		case <-a.c.ctx.Done():
		}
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
