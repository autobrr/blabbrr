package bouncer

import (
	"bufio"
	"cmp"
	"context"
	"fmt"
	"net"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/s0up4200/blabbrr/internal/backlog/backlogtest"
	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/guard"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/hub"
	"github.com/s0up4200/blabbrr/internal/ircconn"
	"github.com/s0up4200/blabbrr/internal/mentions"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

const (
	sojuPage     = 1000
	sojuStamp    = "2006-01-02T15:04:05.000Z"
	sojuPatience = 30 * time.Second
)

type spoken = backlogtest.SojuLine

func TestOldMessagesFromSojuEndUpBelowLiveChat(t *testing.T) {
	for _, version := range []string{"v0.8.2", "v0.11.1"} {
		for _, store := range []string{"db", "fs"} {
			for _, upstream := range []string{"with message IDs", "without message IDs"} {
				t.Run(version+" "+store+" "+upstream, func(t *testing.T) {
					t.Parallel()
					var options simnet.Options
					if upstream == "without message IDs" {
						options.Lacks = []string{"message-tags", "labeled-response", "echo-message"}
					}
					bringOldMessagesFromSoju(t, version, store, options)
				})
			}
		}
	}
}

func bringOldMessagesFromSoju(t *testing.T, version, store string, upstream simnet.Options) {
	ctx := t.Context()
	server, err := simnet.Listen(ctx, "127.0.0.1:0", upstream)
	if err != nil {
		t.Fatal(err)
	}
	server.Join("zeph", "#lounge")
	server.Join("elm", "#lounge")
	unit := time.Millisecond
	if store == "fs" {
		unit = time.Second
	}
	began := time.Now().Add(-60 * 24 * time.Hour).UTC().Truncate(time.Second)
	old := map[string][]spoken{
		"#lounge": oldTalk("#lounge", "zeph", 2600, began, 1500*time.Second, unit),
		"zephyr":  oldTalk("zephyr", "zephyr", 700, began.Add(time.Hour), 5000*time.Second, unit),
		"#gone":   oldTalk("#gone", "oak", 300, began.Add(24*time.Hour), 9000*time.Second, unit),
		"elm":     oldTalk("elm", "silt", 40, began.Add(time.Minute), 80000*time.Second, unit),
	}
	archive := openSojuArchive(t, backlogtest.StartSoju(t, version, store, server.Addr(), old))
	talk := &liveTalk{server: server, archive: archive, said: make(map[string][]spoken)}
	stopTalking := talk.start(t)
	talk.sayEverywhere("before blabbrr")
	talk.say("silt", "elm", "before blabbrr")

	saved, err := history.Open(ctx, filepath.Join(t.TempDir(), "chat.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := saved.Close(context.WithoutCancel(ctx)); err != nil {
			t.Error(err)
		}
	})
	chat := New(saved, hub.New(), zerolog.Nop(), Options{})
	running, stop := context.WithCancel(ctx)
	var run sync.WaitGroup
	run.Go(func() {
		if err := chat.Run(running); err != nil {
			t.Error(err)
		}
	})
	t.Cleanup(func() { stop(); run.Wait() })
	network, err := chat.AddNetwork(ctx, domain.NetworkConfig{
		Name: "sim", Address: archive.address, Nick: "silt", Account: "silt/sim@blabbrr",
		Secrets:  domain.NetworkSecrets{AccountPassword: "disposable"},
		Channels: []domain.ChannelConfig{{Name: "#lounge"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	waitForLine(t, chat, network.ID, "#lounge", "")
	talk.sayEverywhere("after blabbrr")
	talk.say("silt", "elm", "after blabbrr")
	waitForLine(t, chat, network.ID, "zephyr", "after blabbrr")
	waitForLine(t, chat, network.ID, "elm", "after blabbrr")
	markers := 0
	catchUp := func() {
		markers++
		text := "marker " + strconv.Itoa(markers)
		server.Say("marker", "silt", text)
		waitForLine(t, chat, network.ID, "marker", text)
	}

	rooms := make(map[string]domain.BufferID)
	for _, name := range []string{"zephyr", "#gone", "#lounge", "elm"} {
		kind := domain.BufferQuery
		if strings.HasPrefix(name, "#") {
			kind = domain.BufferChannel
		}
		rooms[name] = fetchRoom(t, chat, archive, network.ID, name, kind, catchUp)
	}
	talk.sayEverywhere("everything is fetched")
	waitForLine(t, chat, network.ID, "zephyr", "everything is fetched")
	waitForLine(t, chat, network.ID, "#lounge", "everything is fetched")
	if err := saved.SettleBackfill(ctx, network.ID); err != nil {
		t.Fatal(err)
	}
	for done := false; !done; {
		step, err := perform(ctx, chat, func(ctx context.Context) (history.BackfillStep, error) {
			return saved.PlaceBackfill(ctx, network.ID)
		})
		if err != nil {
			t.Fatal(err)
		}
		done = step.Done
	}
	stopTalking()
	talk.sayEverywhere("the end")
	waitForLine(t, chat, network.ID, "zephyr", "the end")
	waitForLine(t, chat, network.ID, "#lounge", "the end")

	state, err := chat.reader.Backfill(ctx, network.ID)
	if err != nil {
		t.Fatal(err)
	}
	if state.Skipped == 0 || state.Placed+state.Skipped != state.Staged {
		t.Errorf("%d fetched, %d placed and %d already saved, want lines that arrived both ways", state.Staged, state.Placed, state.Skipped)
	}
	var everything []domain.Message
	saidIn := make(map[string][]domain.Message)
	for name, id := range rooms {
		saidIn[name] = wholeRoom(t, chat, id)
		everything = append(everything, saidIn[name]...)
	}
	slices.SortFunc(everything, func(a, b domain.Message) int { return cmp.Compare(a.ID, b.ID) })
	placed := everything[:state.Placed]
	if !slices.IsSortedFunc(placed, func(a, b domain.Message) int { return cmp.Compare(a.Time, b.Time) }) {
		t.Error("the old lines of all conversations together are out of time order")
	}
	for name, id := range rooms {
		checkRoom(t, name, saidIn[name], append(old[name], talk.said[name]...))
		checkOldMentions(t, name, saidIn[name][:len(old[name])])
		checkUnread(t, chat, id, saidIn[name], placed[len(placed)-1].ID)
	}
}

func oldTalk(target, nick string, lines int, at time.Time, every, unit time.Duration) []spoken {
	talk := make([]spoken, 0, lines)
	for i := range lines {
		if sojuSkips := at.Truncate(24 * time.Hour); at.Sub(sojuSkips) < time.Second {
			at = sojuSkips.Add(time.Second)
		}
		line := spoken{At: at, Nick: nick, Text: fmt.Sprintf("%s old %d", target, i), Kind: domain.KindMessage}
		switch i % 50 {
		case 7:
			line.Text = "ok"
		case 20:
			line.Kind = domain.KindAction
		case 30:
			line.Kind = domain.KindNotice
		case 40:
			line.Text = "silt: did you see this?"
		}
		talk = append(talk, line)
		if around := i % sojuPage; around < 20 || around >= sojuPage-20 {
			continue
		}
		at = at.Add(every/2 + time.Duration(i%7)*unit)
	}
	return talk
}

func checkRoom(t *testing.T, name string, got []domain.Message, want []spoken) {
	t.Helper()
	saved := make([]string, 0, len(got))
	for _, message := range got {
		if message.Kind.Conversational() {
			saved = append(saved, spoken{Nick: message.Nick, Text: message.Text, Kind: message.Kind}.String())
		}
	}
	for i := range max(len(saved), len(want)) {
		if i >= len(saved) || i >= len(want) || saved[i] != want[i].String() {
			t.Errorf("%s has %d lines, want %d. They part at line %d: got %q, want %q", name, len(saved), len(want), i, saved[min(i, len(saved)):min(i+4, len(saved))], want[min(i, len(want)):min(i+4, len(want))])
			return
		}
	}
}

func checkOldMentions(t *testing.T, name string, old []domain.Message) {
	t.Helper()
	for _, message := range old {
		want := message.Nick != "silt" && (!strings.HasPrefix(name, "#") || strings.Contains(message.Text, "silt"))
		if message.Highlight != want {
			t.Errorf("%s: mention mark %v on the old line %q", name, message.Highlight, message.Text)
			return
		}
	}
}

func checkUnread(t *testing.T, chat *Bouncer, id domain.BufferID, messages []domain.Message, newestPlaced domain.MessageID) {
	t.Helper()
	live := 0
	for _, message := range messages {
		if message.ID > newestPlaced && message.Kind.Conversational() && !message.Self {
			live++
		}
	}
	room, err := chat.reader.Buffer(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if room.Unread != min(live, 1000) {
		t.Errorf("%s has %d unread lines, want the %d live ones", room.Name, room.Unread, live)
	}
}

func wholeRoom(t *testing.T, chat *Bouncer, id domain.BufferID) []domain.Message {
	t.Helper()
	var messages []domain.Message
	for cursor := history.Latest(); ; cursor = history.Before(messages[0].ID) {
		page, err := chat.reader.Page(t.Context(), id, cursor, 200)
		if err != nil {
			t.Fatal(err)
		}
		if len(page.Messages) == 0 {
			return messages
		}
		messages = append(page.Messages, messages...)
	}
}

func waitForLine(t *testing.T, chat *Bouncer, network domain.NetworkID, name, text string) {
	t.Helper()
	var after domain.MessageID
	expired := time.After(sojuPatience)
	for tick := time.Tick(5 * time.Millisecond); ; {
		arrived, _, err := chat.reader.Since(t.Context(), after, 100_000)
		if err != nil {
			t.Fatal(err)
		}
		if len(arrived) > 0 {
			after = arrived[len(arrived)-1].ID
			room, err := chat.reader.BufferNamed(t.Context(), network, name)
			if err == nil && slices.ContainsFunc(arrived, func(m domain.Message) bool {
				return m.Buffer == room.ID && m.Kind.Conversational() && (text == "" || m.Text == text)
			}) {
				return
			}
		}
		select {
		case <-tick:
		case <-expired:
			t.Fatalf("%s never received %q", name, text)
		}
	}
}

func fetchRoom(t *testing.T, chat *Bouncer, archive *sojuArchive, network domain.NetworkID, name string, kind domain.BufferKind, catchUp func()) domain.BufferID {
	t.Helper()
	ctx := t.Context()
	room, err := perform(ctx, chat, func(ctx context.Context) (domain.Buffer, error) {
		room, _, err := chat.store.EnsureBuffer(ctx, network, name, kind, false)
		return room, err
	})
	if err != nil {
		t.Fatal(err)
	}
	for {
		state, err := chat.reader.Backfill(ctx, network)
		if err != nil {
			t.Fatal(err)
		}
		place := state.Fetched[room.ID]
		since, taken := readSojuPlace(t, place.Through)
		fetched := archive.between(t, name, since)
		page := history.BackfillPage{Buffer: room.ID, After: place, Through: place.Through}
		newest, atNewest, skip := since, 0, taken
		for _, raw := range fetched {
			at := raw.at
			if at.After(newest) {
				newest, atNewest = at, 0
			}
			atNewest++
			if at.Equal(since) && skip > 0 {
				skip--
				continue
			}
			line, ok := ircconn.ArchiveLine(raw.text, "silt")
			if !ok {
				t.Fatalf("soju answered with %q", raw.text)
			}
			_, pinged := mentions.Rule{}.Find(line.Text, "silt")
			page.Lines = append(page.Lines, history.Draft{
				Buffer: room.ID, Time: domain.UnixMilli(at.UnixMilli()), Kind: line.Kind, Nick: line.Nick, Text: line.Text,
				Style: line.Style, Self: line.Self, MsgID: line.MsgID, Highlight: !line.Self && (kind == domain.BufferQuery || pinged),
			})
		}
		if len(page.Lines) > 0 {
			page.Through = newest.Format(sojuStamp) + " " + strconv.Itoa(atNewest)
		}
		catchUp()
		if err := chat.store.StageBackfill(ctx, network, page); err != nil {
			t.Fatal(err)
		}
		if len(page.Lines) == 0 {
			return room.ID
		}
	}
}

func readSojuPlace(t *testing.T, place string) (time.Time, int) {
	t.Helper()
	if place == "" {
		return time.Now().Add(-90 * 24 * time.Hour).UTC(), 0
	}
	stamp, count, _ := strings.Cut(place, " ")
	at, err := time.Parse(sojuStamp, stamp)
	if err != nil {
		t.Fatal(err)
	}
	taken, err := strconv.Atoi(count)
	if err != nil {
		t.Fatal(err)
	}
	return at, taken
}

type liveTalk struct {
	server  *simnet.Server
	archive *sojuArchive
	mu      guard.Mutex
	said    map[string][]spoken
}

func (l *liveTalk) start(t *testing.T) (stop func()) {
	ctx, cancel := context.WithCancel(t.Context())
	var talking sync.WaitGroup
	talking.Go(func() {
		tick := time.Tick(20 * time.Millisecond)
		for i := 0; ; i++ {
			select {
			case <-tick:
			case <-ctx.Done():
				return
			}
			text := "live " + strconv.Itoa(i)
			if i%3 == 0 {
				text = "ok"
			}
			l.say("zeph", "#lounge", text)
			if i%4 == 0 {
				l.say("zephyr", "zephyr", text)
			}
		}
	})
	stop = func() { cancel(); talking.Wait() }
	t.Cleanup(stop)
	return stop
}

func (l *liveTalk) sayEverywhere(text string) {
	l.say("zeph", "#lounge", text)
	l.say("zephyr", "zephyr", text)
}

func (l *liveTalk) say(nick, room, text string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	switch room {
	case "elm":
		l.archive.send("PRIVMSG elm :" + text)
	case "zephyr":
		l.server.Say(nick, "silt", text)
	default:
		l.server.Say(nick, room, text)
	}
	l.said[room] = append(l.said[room], spoken{Nick: nick, Text: text, Kind: domain.KindMessage})
}

type sojuArchive struct {
	address string
	conn    net.Conn
	lines   *bufio.Reader
}

type sojuReply struct {
	tags    map[string]string
	command string
	params  []string
}

func readSojuReply(raw string) sojuReply {
	reply := sojuReply{tags: make(map[string]string)}
	rest := raw
	if strings.HasPrefix(rest, "@") {
		tags, line, _ := strings.Cut(rest[1:], " ")
		for tag := range strings.SplitSeq(tags, ";") {
			name, value, _ := strings.Cut(tag, "=")
			reply.tags[name] = value
		}
		rest = line
	}
	if strings.HasPrefix(rest, ":") {
		_, rest, _ = strings.Cut(rest, " ")
	}
	rest, trailing, spoken := strings.Cut(rest, " :")
	fields := strings.Fields(rest)
	reply.command, reply.params = fields[0], fields[1:]
	if spoken {
		reply.params = append(reply.params, trailing)
	}
	return reply
}

type archived struct {
	at   time.Time
	text string
}

func openSojuArchive(t *testing.T, address string) *sojuArchive {
	t.Helper()
	conn, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	archive := &sojuArchive{address: address, conn: conn, lines: bufio.NewReader(conn)}
	archive.send("CAP LS 302\r\nPASS disposable\r\nNICK silt\r\nUSER silt/sim@archive 0 * :silt\r\nCAP REQ :batch server-time message-tags draft/chathistory\r\nCAP END")
	for {
		if _, message := archive.next(t); message.command == "JOIN" && message.params[0] == "#lounge" {
			return archive
		}
	}
}

func (a *sojuArchive) send(line string) { _, _ = a.conn.Write([]byte(line + "\r\n")) }

func (a *sojuArchive) next(t *testing.T) (string, sojuReply) {
	t.Helper()
	if err := a.conn.SetReadDeadline(time.Now().Add(sojuPatience)); err != nil {
		t.Fatal(err)
	}
	raw, err := a.lines.ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	raw = strings.TrimRight(raw, "\r\n")
	message := readSojuReply(raw)
	switch {
	case message.command == "PING":
		a.send("PONG :" + message.params[0])
	case message.command == "FAIL", message.command == "ERROR", message.command == "CAP" && message.params[1] == "NAK":
		t.Fatalf("soju refused: %s", raw)
	}
	return raw, message
}

func (a *sojuArchive) between(t *testing.T, target string, since time.Time) []archived {
	t.Helper()
	a.send(fmt.Sprintf("CHATHISTORY BETWEEN %s timestamp=%s timestamp=%s %d", target,
		since.Add(-time.Millisecond).Format(sojuStamp), time.Now().Add(24*time.Hour).UTC().Format(sojuStamp), sojuPage))
	var batch string
	var fetched []archived
	for {
		raw, message := a.next(t)
		switch {
		case message.command == "BATCH" && message.params[0] == "-"+batch:
			return fetched
		case message.command == "BATCH" && len(message.params) > 1 && message.params[1] == "chathistory":
			batch = message.params[0][1:]
		case batch != "" && message.tags["batch"] == batch:
			at, err := time.Parse(sojuStamp, message.tags["time"])
			if err != nil {
				t.Fatal(err)
			}
			fetched = append(fetched, archived{at: at, text: raw})
		}
	}
}
