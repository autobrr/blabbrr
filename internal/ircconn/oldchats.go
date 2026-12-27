package ircconn

import (
	"cmp"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"log"
	"maps"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ergochat/irc-go/ircevent"
	"github.com/ergochat/irc-go/ircmsg"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/guard"
)

const (
	historyCap        = "draft/chathistory"
	historyBatch      = "chathistory"
	historyListBatch  = "draft/chathistory-targets"
	historyStamp      = "2006-01-02T15:04:05.000Z"
	historyPage       = 1000
	historyWait       = 2 * time.Minute
	historyBatchBytes = 128 << 20
	discoveryAttempts = 3
	staleLists        = 3
	quietStretch      = 90 * 24 * time.Hour
	probesAtOnce      = 32
	settledAfter      = 2000
	recentTail        = 100
	fileDrift         = 60 * 60_000
	futureAfter       = 10 * time.Minute
	metadataCap       = "draft/metadata-2"
	blockedKey        = "soju.im/blocked"
	metadataEnd       = "770"
)

var (
	historyStart = domain.UnixMilli(time.Date(1988, 1, 1, 0, 0, 0, 0, time.UTC).UnixMilli())
	historyEnd   = domain.UnixMilli(time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC).UnixMilli())
)

var (
	ErrNoHistory     = errors.New("ircconn: the bouncer keeps no messages")
	ErrHistoryLost   = errors.New("ircconn: the connection for old messages was lost")
	ErrHistoryFailed = errors.New("ircconn: the bouncer could not read its messages")
)

type HistoryLogin struct {
	Pins     []string
	Address  string
	TLS      bool
	Account  string
	Password string
	Nick     string
	Network  string
}

type OldChats struct {
	conn     *ircevent.Connection
	nick     string
	network  string
	page     int
	lost     chan struct{}
	sending  guard.Mutex
	asking   guard.Mutex
	answers  []chan historyAnswer
	blocked  map[string]bool
	listed   chan struct{}
	requests atomic.Int64
}

type historyAnswer struct {
	batch *ircevent.Batch
	err   error
}

type OldChat struct {
	Name   string
	Latest domain.UnixMilli
}

type OldPage struct {
	Name    string
	Lines   []Line
	Through string
	Skipped bool
	// Crowded is set when its last moment can have more messages between the
	// first and the last of them than soju hands out.
	Crowded bool
	// Last is set when soju had nothing after this page when it answered.
	Last bool
}

type oldLine struct {
	at      domain.UnixMilli
	sum     string
	message ircmsg.Message
}

type historyPlace struct {
	At   domain.UnixMilli `json:"at"`
	End  domain.UnixMilli `json:"end,omitzero"`
	Seen []string         `json:"seen,omitempty"`
}

func OpenOldChats(ctx context.Context, login HistoryLogin) (*OldChats, error) {
	conn := &ircevent.Connection{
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
			return dial(ctx, listingWait, network, address, login.TLS, login.Pins)
		},
	}
	chats := &OldChats{conn: conn, nick: login.Nick, network: login.Network, page: historyPage, lost: make(chan struct{}), blocked: make(map[string]bool), listed: make(chan struct{}, 1)}
	lost := sync.OnceFunc(func() { close(chats.lost) })
	var refused atomic.Bool
	conn.AddCallback(ircevent.ERR_SASLFAIL, func(ircmsg.Message) { refused.Store(true) })
	conn.AddDisconnectCallback(func(ircmsg.Message) { lost() })
	conn.AddBatchCallback(func(batch *ircevent.Batch) bool {
		if len(batch.Params) < 2 || batch.Params[1] != historyBatch && batch.Params[1] != historyListBatch {
			return false
		}
		chats.answer(historyAnswer{batch: batch})
		return true
	})
	conn.AddCallback("FAIL", func(message ircmsg.Message) {
		if len(message.Params) > 0 && strings.EqualFold(message.Params[0], "CHATHISTORY") {
			chats.answer(historyAnswer{err: fmt.Errorf("%w: %s", ErrHistoryFailed, message.Params[len(message.Params)-1])})
		}
	})
	conn.AddCallback(ircevent.ERR_UNKNOWNCOMMAND, func(message ircmsg.Message) {
		if len(message.Params) > 1 && strings.EqualFold(message.Params[1], "CHATHISTORY") {
			chats.answer(historyAnswer{err: ErrNoHistory})
		}
	})
	chats.learnBlocked()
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
			return nil, connectError(err, refused.Load())
		}
	case <-ctx.Done():
		go func() {
			if <-connected == nil {
				conn.Quit()
			}
		}()
		return nil, context.Cause(ctx)
	}
	if _, acked := conn.AcknowledgedCaps()[historyCap]; !acked {
		chats.Close()
		return nil, ErrNoHistory
	}
	if limit, err := strconv.Atoi(conn.ISupport()["CHATHISTORY"]); err == nil && limit > 0 {
		chats.page = min(limit, historyPage)
	}
	return chats, nil
}

func (o *OldChats) Close() { o.conn.Quit() }

func (o *OldChats) Requests() int64 { return o.requests.Load() }

func (o *OldChats) answer(got historyAnswer) {
	o.asking.Lock()
	defer o.asking.Unlock()
	if len(o.answers) == 0 {
		return
	}
	select {
	case o.answers[0] <- got:
	default:
	}
	o.answers = o.answers[1:]
}

func (o *OldChats) ask(ctx context.Context, requests ...[]string) ([]*ircevent.Batch, error) {
	asked, err := o.send(requests)
	if err != nil {
		return nil, err
	}
	timer := time.NewTimer(historyWait)
	defer timer.Stop()
	batches := make([]*ircevent.Batch, 0, len(requests))
	var failed error
	for _, each := range asked {
		select {
		case got := <-each.answer:
			if got.err != nil && failed == nil {
				failed = unread(each.request, got.err)
			}
			batches = append(batches, got.batch)
		case <-o.lost:
			return nil, ErrHistoryLost
		case <-timer.C:
			return nil, fmt.Errorf("%w: no answer", ErrHistoryLost)
		case <-ctx.Done():
			return nil, context.Cause(ctx)
		}
	}
	return batches, failed
}

// UnreadError names the chat whose messages soju could not read.
type UnreadError struct {
	Chat string
	Err  error
}

func (u *UnreadError) Error() string { return u.Chat + ": " + u.Err.Error() }

func (u *UnreadError) Unwrap() error { return u.Err }

func unread(request []string, err error) error {
	if request[0] == "TARGETS" {
		return err
	}
	return &UnreadError{Chat: request[1], Err: err}
}

type askedHistory struct {
	request []string
	answer  chan historyAnswer
}

func (o *OldChats) send(requests [][]string) ([]askedHistory, error) {
	o.sending.Lock()
	defer o.sending.Unlock()
	asked := make([]askedHistory, 0, len(requests))
	for _, request := range requests {
		answer := make(chan historyAnswer, 1)
		o.asking.Lock()
		o.answers = append(o.answers, answer)
		o.asking.Unlock()
		o.requests.Add(1)
		if err := o.conn.Send("CHATHISTORY", request...); err != nil {
			return nil, fmt.Errorf("%w: %w", ErrHistoryLost, err)
		}
		asked = append(asked, askedHistory{request, answer})
	}
	return asked, nil
}

func stamped(at domain.UnixMilli) string {
	return "timestamp=" + time.UnixMilli(int64(at)).UTC().Format(historyStamp)
}

// List returns every chat that soju saved. Channels that no page names are
// added at the end, because soju still hands out their messages by name.
func (o *OldChats) List(ctx context.Context) (chats []OldChat, complete bool, err error) {
	list := o.ChatsSince(historyStart)
	list.asked = discoveryAttempts
	for range discoveryAttempts {
		if list.rooms = discoverChannels(ctx, o.conn, o.network); list.rooms.Complete || ctx.Err() != nil {
			break
		}
	}
	for !list.Last {
		more, err := list.More(ctx)
		if err != nil {
			return nil, false, err
		}
		chats = append(chats, more...)
	}
	return append(chats, o.unnamed(list.rooms.Rooms, chats)...), !list.partial, context.Cause(ctx)
}

// ChatList goes through the chats with a message since a time, those that went
// quiet first. soju counts detached channels in a page and then leaves them
// out, and any channel can detach meanwhile. So a page is only known to be the
// last one when it had room for all channels.
type ChatList struct {
	old   *OldChats
	rooms *BouncerChannels
	asked int
	since domain.UnixMilli
	seen  map[string]bool
	stale int
	// partial is set when soju can have more chats than it listed.
	partial bool

	Last bool
	// Crowded is set when more chats share one time than fit in a page, or when
	// detached channels fill one. No request returns the chats that soju left out.
	Crowded bool
	// Unsure is set when detached channels can hide chats behind the last page,
	// because soju did not name them or the page can have been full.
	Unsure bool
}

func (o *OldChats) ChatsSince(since domain.UnixMilli) *ChatList {
	return &ChatList{old: o, since: since, seen: make(map[string]bool)}
}

// More returns the chats of the next page that no page before it had.
func (l *ChatList) More(ctx context.Context) (fresh []OldChat, err error) {
	discovering, stop := context.WithCancel(ctx)
	defer stop()
	var discovery sync.WaitGroup
	if l.rooms == nil || !l.rooms.Complete && l.asked < discoveryAttempts {
		l.asked++
		discovery.Go(func() { l.rooms = discoverChannels(discovering, l.old.conn, l.old.network) })
	}
	listed, err := l.old.targets(ctx, max(l.since, historyStart)-1, historyEnd)
	if err != nil {
		stop()
	}
	if discovery.Wait(); err != nil {
		return nil, err
	}
	newest := l.since
	for _, chat := range listed {
		newest = max(newest, chat.Latest)
		if !l.seen[chat.Name] {
			l.seen[chat.Name] = true
			fresh = append(fresh, chat)
		}
	}
	if l.stale++; len(fresh) > 0 {
		l.stale = 0
	}
	detached := 0
	for _, room := range l.rooms.Rooms {
		if room.Detached {
			detached++
		}
	}
	switch {
	case l.rooms.Complete && len(listed)+len(l.rooms.Rooms) < l.old.page:
		l.Last = true
	case len(listed) == 0 && detached >= l.old.page:
		l.Last, l.partial, l.Crowded = true, true, true
	case len(listed) == 0 || l.stale >= staleLists:
		if l.rooms.Complete || l.asked >= discoveryAttempts {
			l.Last, l.partial, l.Unsure = true, true, !l.rooms.Complete || len(listed)+detached >= l.old.page
		}
	case newest == l.since:
		l.Crowded, l.partial = l.Crowded || len(listed)+detached >= l.old.page, true
		l.since++
	default:
		l.since = newest
	}
	return fresh, nil
}

func (o *OldChats) targets(ctx context.Context, from, to domain.UnixMilli) ([]OldChat, error) {
	batches, err := o.ask(ctx, []string{"TARGETS", stamped(from), stamped(to), strconv.Itoa(o.page)})
	if err != nil {
		return nil, err
	}
	chats := make([]OldChat, 0, len(batches[0].Items))
	for _, item := range batches[0].Items {
		if len(item.Params) < 3 {
			continue
		}
		at, err := time.Parse(time.RFC3339Nano, item.Params[2])
		if err != nil {
			return nil, fmt.Errorf("%w: it lists a chat with the time %q", ErrHistoryFailed, item.Params[2])
		}
		chats = append(chats, OldChat{Name: item.Params[1], Latest: domain.UnixMilli(at.UnixMilli())})
	}
	return chats, nil
}

var inFileName = strings.NewReplacer("/", "-", `\`, "-")

func SameChat(name, listed string) bool {
	folded := domain.Fold(listed)
	return domain.Fold(name) == folded || domain.Fold(inFileName.Replace(name)) == folded
}

// SameFile reports whether soju keeps two chats in one text log.
func SameFile(a, b string) bool {
	return FileName(a) == FileName(b)
}

// FileName is what soju calls a chat in its text logs.
func FileName(chat string) string { return domain.Fold(inFileName.Replace(chat)) }

// unnamed returns the channels that are not among the listed chats. Only text
// logs, which have whole seconds, list a channel by the name of its file, and
// channels with one file are one chat there.
func (o *OldChats) unnamed(rooms []BouncerChannel, listed []OldChat) []OldChat {
	files := len(listed) > 0 && !slices.ContainsFunc(listed, func(chat OldChat) bool { return chat.Latest%1000 != 0 })
	casemap := o.conn.ISupport()["CASEMAPPING"]
	stored := func(name string) string {
		if name = foldLikeSoju(casemap, name); files {
			return inFileName.Replace(name)
		}
		return name
	}
	names := make(map[string]bool, len(listed))
	for _, chat := range listed {
		names[stored(chat.Name)] = true
	}
	var left []OldChat
	for _, room := range rooms {
		if name := stored(room.Name); !names[name] {
			names[name] = true
			left = append(left, OldChat{Name: room.Name})
		}
	}
	return left
}

// foldLikeSoju folds a name the way soju does before it saves a message. It
// leaves letters outside ASCII alone.
func foldLikeSoju(casemap, name string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case 'A' <= r && r <= 'Z':
			return r + 'a' - 'A'
		case casemap == "ascii":
			return r
		case r == '[':
			return '{'
		case r == ']':
			return '}'
		case r == '\\':
			return '|'
		case r == '~' && casemap != "rfc1459-strict":
			return '^'
		}
		return r
	}, name)
}

func (o *OldChats) Page(ctx context.Context, chat, through string) (OldPage, error) {
	place := historyPlace{At: historyStart}
	if through != "" {
		if err := json.Unmarshal([]byte(through), &place); err != nil {
			return OldPage{}, fmt.Errorf("read how far a chat was fetched: %w", err)
		}
	}
	read, err := o.read(ctx, chat, place.At)
	if err != nil {
		return OldPage{}, err
	}
	fresh := unseen(read.lines, place)
	next := place
	if len(fresh) > 0 {
		next = place.after(read.lines)
	}
	switch {
	case read.crowded && len(fresh) == 0:
		next = historyPlace{At: read.past(place.At), End: place.End}
	case read.more:
		covered := read.through
		if covered == place.At {
			covered = read.past(place.At)
		}
		if len(fresh) == 0 && (place.End == 0 || covered < place.End) {
			next = historyPlace{At: covered, End: place.End}
		}
	case len(fresh) == 0:
		if next.At, err = o.beyondSilence(ctx, chat, place.At, read.exact); err != nil {
			return OldPage{}, err
		}
		if next.At != place.At {
			next.Seen = nil
		}
	case next.End == 0 && (read.exact || read.through > tomorrow()):
		next.End = next.At - next.At%1000 + settledAfter
	}
	encoded, err := json.Marshal(next)
	if err != nil {
		return OldPage{}, fmt.Errorf("record how far a chat was fetched: %w", err)
	}
	page := OldPage{Name: chat, Through: string(encoded), Skipped: read.crowded && len(fresh) == 0, Crowded: read.crowded, Last: !read.more && (read.exact || read.through > tomorrow())}
	if len(fresh) == 0 && next.At == place.At {
		page.Through = through
	}
	for _, old := range fresh {
		page.name(old.message)
		if line, readable := o.line(chat, old); readable {
			page.Lines = append(page.Lines, line)
		}
	}
	return page, nil
}

func (p *OldPage) name(message ircmsg.Message) {
	if len(message.Params) == 0 {
		return
	}
	spelled := message.Nick()
	if domain.IsChannelName(p.Name) {
		if spelled = message.Params[0]; PartOf(spelled, p.Name) {
			spelled = spelled[strings.IndexByte(spelled, '#'):]
		}
	}
	if SameChat(spelled, p.Name) {
		p.Name = spelled
	}
}

func (o *OldChats) line(chat string, old oldLine) (Line, bool) {
	line, readable := archivedLine(old.message, chat, cmp.Or(o.nick, o.conn.CurrentNick()))
	if !readable || !line.Kind.Conversational() {
		return Line{}, false
	}
	line.Target, line.Time = chat, time.UnixMilli(int64(old.at))
	line.AudienceUnknown = line.WithoutTarget(chat, line.Time)
	if !domain.IsChannelName(chat) {
		line.Self = line.Self || !SameChat(line.Nick, chat)
	}
	return line, true
}

func (p historyPlace) after(lines []oldLine) historyPlace {
	next := historyPlace{At: p.At, End: p.End, Seen: nil}
	for _, line := range lines {
		if next.End == 0 || line.at < next.End {
			next.At = max(next.At, line.at)
		}
	}
	for _, line := range lines {
		if line.at == next.At {
			next.Seen = append(next.Seen, line.sum)
		}
	}
	return next
}

func unseen(lines []oldLine, place historyPlace) []oldLine {
	seen := make(map[string]int, len(place.Seen))
	for _, sum := range place.Seen {
		seen[sum]++
	}
	var fresh []oldLine
	for _, line := range lines {
		if place.End != 0 && line.at >= place.End {
			continue
		}
		if line.at == place.At && seen[line.sum] > 0 {
			seen[line.sum]--
			continue
		}
		fresh = append(fresh, line)
	}
	return fresh
}

type historyRead struct {
	lines   []oldLine
	through domain.UnixMilli
	exact   bool
	more    bool
	crowded bool
}

func (r historyRead) past(at domain.UnixMilli) domain.UnixMilli {
	if r.exact {
		return at + 1
	}
	return at + 1000
}

func (o *OldChats) read(ctx context.Context, chat string, since domain.UnixMilli) (historyRead, error) {
	limit := max(1, o.page*9/10)
	forward, err := o.between(ctx, chat, since-1, historyEnd, limit)
	if err != nil {
		return historyRead{}, err
	}
	newest := since
	for _, line := range forward {
		newest = max(newest, line.at)
	}
	read := historyRead{lines: forward, through: newest, exact: since%1000 != 0 || slices.ContainsFunc(forward, inMilliseconds), more: len(forward) >= limit}
	read.crowded = read.more && newest == since
	if !read.crowded && (read.exact || len(forward) == 0 && since == historyStart) {
		return read, nil
	}
	if read.crowded && !read.exact {
		later, err := o.between(ctx, chat, since, since+1000, 1)
		if err != nil {
			return historyRead{}, err
		}
		read.exact = len(later) > 0
	}
	if !read.more {
		read.through += domain.UnixMilli(quietStretch.Milliseconds())
	}
	for {
		backward, err := o.between(ctx, chat, read.through+1, since-1, o.page)
		if err != nil {
			return historyRead{}, err
		}
		read.lines = slices.DeleteFunc(slices.Clone(forward), func(line oldLine) bool { return line.at > read.through })
		if len(backward) < o.page {
			read.crowded = false
			if read.through == since || !slices.ContainsFunc(backward, inMilliseconds) && !sameLines(read.lines, backward) {
				read.lines = withMissing(backward, read.lines)
				slices.SortStableFunc(read.lines, func(a, b oldLine) int { return cmp.Compare(a.at, b.at) })
			}
			return read, nil
		}
		read.more = true
		if read.through == since {
			read.lines, read.crowded = joinMoment(read.lines, backward)
			return read, nil
		}
		read.through = nearer(since, read.through, newest, read.lines)
	}
}

// joinMoment puts both ends of a crowded moment together, with what they share
// once. soju on PostgreSQL gives the messages of one moment in any order, so
// the ends can share more than where they meet. Then only what the first end
// lacks is added. Only IDs show that nothing is missing in between, since
// people can repeat a text.
func joinMoment(first, last []oldLine) (lines []oldLine, unsure bool) {
	shared := min(len(first), len(last))
	for !slices.EqualFunc(first[len(first)-shared:], last[:shared], func(a, b oldLine) bool { return a.key() == b.key() }) {
		shared--
	}
	inFirst, inLast := countLines(first), countLines(last)
	once := func(line oldLine) bool { return inFirst[line.key()] == 1 && inLast[line.key()] == 1 }
	if !slices.ContainsFunc(last[:shared], once) || slices.ContainsFunc(last[shared:], once) {
		return withMissing(first, last), true
	}
	return slices.Concat(first, last[shared:]), !slices.ContainsFunc(last[:shared], hasID)
}

func withMissing(lines, others []oldLine) []oldLine {
	have, all := countLines(lines), slices.Clone(lines)
	for _, line := range others {
		if have[line.key()] > 0 {
			have[line.key()]--
			continue
		}
		all = append(all, line)
	}
	return all
}

func hasID(line oldLine) bool {
	present, id := line.message.GetTag("msgid")
	return present && id != ""
}

func nearer(since, through, newest domain.UnixMilli, lines []oldLine) domain.UnixMilli {
	if since < newest && newest < through {
		return newest
	}
	if len(lines) > 0 {
		if middle := lines[len(lines)/2].at; since < middle && middle < through {
			return middle
		}
	}
	half := since + (through-since)/2
	return max(since, half-half%1000)
}

func inMilliseconds(line oldLine) bool { return line.at%1000 != 0 }

func sameLines(a, b []oldLine) bool { return maps.Equal(countLines(a), countLines(b)) }

type lineKey struct {
	at          domain.UnixMilli
	target, sum string
}

func (l oldLine) key() lineKey {
	key := lineKey{at: l.at, sum: l.sum}
	if len(l.message.Params) > 0 {
		key.target = l.message.Params[0]
	}
	return key
}

func countLines(lines []oldLine) map[lineKey]int {
	counts := make(map[lineKey]int, len(lines))
	for _, line := range lines {
		counts[line.key()]++
	}
	return counts
}

func betweenRequest(chat string, from, to domain.UnixMilli, limit int) []string {
	return []string{"BETWEEN", chat, stamped(from), stamped(to), strconv.Itoa(limit)}
}

func (o *OldChats) between(ctx context.Context, chat string, from, to domain.UnixMilli, limit int) ([]oldLine, error) {
	batches, err := o.ask(ctx, betweenRequest(chat, from, to, limit))
	if err != nil {
		return nil, err
	}
	return readOldLines(batches[0])
}

func readOldLines(batch *ircevent.Batch) ([]oldLine, error) {
	lines := make([]oldLine, 0, len(batch.Items))
	for _, item := range batch.Items {
		_, sent := item.GetTag("time")
		at, err := time.Parse(time.RFC3339Nano, sent)
		if err != nil {
			return nil, fmt.Errorf("%w: a message has the time %q", ErrHistoryFailed, sent)
		}
		lines = append(lines, oldLine{at: domain.UnixMilli(at.UnixMilli()), sum: footprint(item.Message), message: item.Message})
	}
	return lines, nil
}

func footprint(message ircmsg.Message) string {
	hash := fnv.New64a()
	_, id := message.GetTag("msgid")
	for _, part := range slices.Concat([]string{id, message.Nick(), message.Command}, message.Params[min(1, len(message.Params)):]) {
		_, _ = hash.Write([]byte(part))
		_, _ = hash.Write([]byte{0})
	}
	return strconv.FormatUint(hash.Sum64(), 36)
}

func tomorrow() domain.UnixMilli { return domain.UnixMilli(time.Now().AddDate(0, 0, 1).UnixMilli()) }

func (o *OldChats) beyondSilence(ctx context.Context, chat string, since domain.UnixMilli, exact bool) (domain.UnixMilli, error) {
	if exact {
		return since, nil
	}
	stretch := domain.UnixMilli(quietStretch.Milliseconds())
	from := since
	if since != historyStart {
		from += stretch
	}
	for from < tomorrow() {
		var starts []domain.UnixMilli
		var requests [][]string
		for ; len(requests) < probesAtOnce && from < tomorrow(); from += stretch {
			starts = append(starts, from)
			requests = append(requests, []string{"BETWEEN", chat, stamped(from + stretch + 1), stamped(from - 1), "1"})
		}
		batches, err := o.ask(ctx, requests...)
		if err != nil {
			return since, err
		}
		for i, batch := range batches {
			if len(batch.Items) > 0 {
				return max(starts[i], since+1000), nil
			}
		}
	}
	return since, nil
}
