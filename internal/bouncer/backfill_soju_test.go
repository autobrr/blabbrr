package bouncer

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/s0up4200/blabbrr/internal/backlog/backlogtest"
	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/guard"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/hub"
	"github.com/s0up4200/blabbrr/internal/ircconn"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

const (
	sojuPage  = 1000
	sojuWaits = 30 * time.Second
	// soju lets ten messages through to the network at once and one every two seconds after that, and it just used most of them to sign in.
	sojuCalms = 14 * time.Second
	talkPace  = 20 * time.Millisecond
)

type spoken = backlogtest.SojuLine

type sojuTrouble struct {
	name         string
	lose         string
	stop         bool
	mayShowTwice bool
}

func TestOldMessagesFromSojuEndUpBelowLiveChat(t *testing.T) {
	t.Parallel()
	for _, version := range []string{"v0.6.0", "v0.8.2", "v0.11.1"} {
		for _, store := range []string{"db", "fs"} {
			for _, upstream := range []string{"with message IDs", "without message IDs"} {
				troubles := []sojuTrouble{{name: "undisturbed"}}
				if (version == "v0.8.2") == (upstream == "without message IDs") {
					troubles = append(troubles,
						sojuTrouble{name: "blabbrr stops", stop: true, mayShowTwice: true},
						sojuTrouble{name: "the live connection drops", lose: "live", mayShowTwice: true},
						sojuTrouble{name: "the connection for old messages drops", lose: "history"},
					)
				}
				for _, trouble := range troubles {
					t.Run(strings.Join([]string{version, store, upstream, trouble.name}, " "), func(t *testing.T) {
						t.Parallel()
						var options simnet.Options
						if upstream == "without message IDs" {
							options.Lacks = []string{"message-tags", "labeled-response", "echo-message"}
						}
						bringOldMessagesFromSoju(t, version, store, options, trouble)
					})
				}
			}
		}
	}
}

func bringOldMessagesFromSoju(t *testing.T, version, store string, upstream simnet.Options, trouble sojuTrouble) {
	server, err := simnet.Listen(t.Context(), "127.0.0.1:0", upstream)
	if err != nil {
		t.Fatal(err)
	}
	server.Join("zeph", "#lounge")
	server.Join("elm", "#lounge")
	server.Join("zephyr", "#lounge")
	unit := time.Millisecond
	if store == "fs" {
		unit = time.Second
	}
	began := time.Now().Add(-60 * 24 * time.Hour).UTC().Truncate(time.Second)
	soju := backlogtest.StartSoju(t, version, store, server.Addr(), backlogtest.SojuTalk{Detached: []string{"#quiet"}, Chats: map[string][]spoken{
		"#lounge": oldTalk("#lounge", "zeph", 2600, began, 1500*time.Second, unit),
		"zephyr":  oldTalk("zephyr", "zephyr", 700, began.Add(time.Hour), 5000*time.Second, unit),
		"#gone":   oldTalk("#gone", "oak", 300, began.Add(24*time.Hour), 9000*time.Second, unit),
		"elm":     oldTalk("elm", "silt", 40, began.Add(time.Minute), 80000*time.Second, unit),
		"#quiet":  oldTalk("#quiet", "fern", 30, began, 40000*time.Second, unit),
		"#years":  talkWithSilences(began),
	}})
	wire := listenBetween(t, soju.Address)
	follower := follow(t, soju.Address)
	talk := &liveTalk{server: server, follower: follower, okOncePerLogSecond: store == "fs" && trouble.lose == "live"}
	stopTalking := talk.start(t)
	talk.sayEverywhere("before blabbrr")

	if !rest(t.Context(), sojuCalms) {
		t.Fatal("the test ended")
	}

	path := filepath.Join(t.TempDir(), "chat.db")
	reader := startReader(t, path)
	imported, err := reader.chat.ImportSoju(t.Context(), SojuLogin{Address: wire.address, Username: "silt", Password: "disposable"}, []string{"sim"}, true)
	if err != nil {
		t.Fatal(err)
	}
	network := imported[0].ID
	reader.hearsLive(t, network)
	var sent atomic.Int64
	speak := func(say func()) { say() }
	if sojuStampsOwn := slices.Contains(upstream.Lacks, "echo-message"); sojuStampsOwn && !trouble.mayShowTwice {
		speak = func(say func()) { talk.whileNobodyTalks(t, say) }
	}
	send := func(reader *sojuReader) (stop func()) {
		ended := make(chan struct{})
		var sending sync.WaitGroup
		sending.Go(func() { reader.send(t, ended, network, &sent, speak, trouble == sojuTrouble{name: "undisturbed"}) })
		stop = sync.OnceFunc(func() { close(ended); sending.Wait() })
		t.Cleanup(stop)
		return stop
	}
	stopSending := send(reader)
	for news, restarts := 0, 1; ; {
		reader.news(t)
		if reader.done() {
			break
		}
		news++
		if trouble.lose != "" && news%3 == 1 {
			wire.drop(trouble.lose == "history")
		}
		if trouble.stop && news > restarts {
			news, restarts = 0, restarts+1
			reader.stop()
			stopSending()
			reader = startReader(t, path)
			job, err := reader.chat.reader.SojuJob(t.Context(), network)
			if err != nil {
				t.Fatal(err)
			}
			if reader.state = job.State; reader.done() {
				break
			}
			stopSending = send(reader)
		}
	}
	stopSending()
	stopTalking()
	rest(t.Context(), talkPace)
	if trouble.lose == "live" {
		reader.hearsLive(t, network)
		reader.catchesUp(t, network)
	}
	talk.sayEverywhere("the end")
	follower.send("PRIVMSG elm :the end")
	for _, name := range []string{"#lounge", "zephyr", "elm"} {
		waitForLine(t, reader.chat, network, name, "the end")
	}
	if sent.Load() == 0 {
		t.Error("nothing was sent from blabbrr during the import")
	}

	job, err := reader.chat.reader.SojuJob(t.Context(), network)
	if err != nil {
		t.Fatal(err)
	}
	if job.State != domain.SojuDone || job.Partial || job.Present == 0 || job.Added+job.Present != job.Fetched {
		t.Errorf("the job counted %+v", job)
	}
	twice := 0
	for name, closed := range map[string]bool{"#lounge": false, "zephyr": false, "#gone": true, "elm": false, "#quiet": true, "#years": true} {
		room, err := reader.chat.reader.BufferNamed(t.Context(), network, name)
		if err != nil {
			t.Fatal(err)
		}
		said := wholeRoom(t, reader.chat, room.ID)
		twice += checkRoom(t, name, said, soju.Said(t, name))
		checkOldMentions(t, name, said)
		if room.Closed != closed {
			t.Errorf("%s is closed: %v, want %v", name, room.Closed, closed)
		}
	}
	if twice > 0 && !trouble.mayShowTwice {
		t.Errorf("%d messages show twice", twice)
	}
	t.Logf("%d fetched, %d added, %d were here, %d sent, %d twice", job.Fetched, job.Added, job.Present, sent.Load(), twice)
	follower.check(t, talk)
}

func talkWithSilences(began time.Time) []spoken {
	midnight := began.Truncate(24 * time.Hour)
	var talk []spoken
	for i, at := range []time.Time{
		midnight.AddDate(-2, 0, 0), midnight.AddDate(-2, 0, 0).Add(time.Hour), midnight.AddDate(-1, 0, 0), midnight.AddDate(-1, 0, 3),
		midnight.AddDate(0, 0, -150), midnight.AddDate(0, 0, -150).Add(9 * time.Hour), midnight, midnight.Add(time.Second), midnight.AddDate(0, 0, 1),
	} {
		talk = append(talk, spoken{At: at, Nick: "oak", Text: "after a silence " + strconv.Itoa(i), Kind: domain.KindMessage})
	}
	return talk
}

func oldTalk(target, nick string, lines int, at time.Time, every, unit time.Duration) []spoken {
	talk := make([]spoken, 0, lines)
	for i := range lines {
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

func checkRoom(t *testing.T, name string, got []domain.Message, want []spoken) (twice int) {
	t.Helper()
	count := make(map[string]int)
	var saved, saidBySoju []string
	for _, message := range got {
		if message.Kind.Conversational() {
			line := spoken{Nick: message.Nick, Text: message.Text, Kind: message.Kind}.String()
			count[line]++
			saved = append(saved, line)
		}
	}
	for _, line := range want {
		count[line.String()]--
		saidBySoju = append(saidBySoju, line.String())
	}
	for line, more := range count {
		if more < 0 {
			t.Errorf("%s lost %q %d times", name, line, -more)
		}
		if more > 0 {
			t.Logf("%s shows %q %d times too often", name, line, more)
			twice += more
		}
	}
	mine := func(line string) bool {
		return name != "elm" && strings.Contains(line, "silt: ") && !strings.Contains(line, "did you see")
	}
	saved, saidBySoju = slices.DeleteFunc(saved, mine), slices.DeleteFunc(saidBySoju, mine)
	next := 0
	for _, line := range saved {
		if next < len(saidBySoju) && line == saidBySoju[next] {
			next++
		}
	}
	if next < len(saidBySoju) {
		t.Errorf("%s has %d of %d messages in the order of soju. The next is %q", name, next, len(saidBySoju), saidBySoju[next])
	}
	return twice
}

func checkOldMentions(t *testing.T, name string, said []domain.Message) {
	t.Helper()
	for _, message := range said {
		if !strings.Contains(message.Text, " old ") && !strings.Contains(message.Text, "did you see") {
			continue
		}
		want := message.Nick != "silt" && (!strings.HasPrefix(name, "#") && message.Kind != domain.KindNotice || strings.Contains(message.Text, "silt:"))
		if message.Highlight != want {
			t.Errorf("%s: mention mark %v on the old line %q", name, message.Highlight, message.Text)
			return
		}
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
	expired := time.After(sojuWaits)
	for tick := time.Tick(20 * time.Millisecond); ; {
		if room, err := chat.reader.BufferNamed(t.Context(), network, name); err == nil {
			page, err := chat.reader.Page(t.Context(), room.ID, history.Latest(), 50)
			if err != nil {
				t.Fatal(err)
			}
			if slices.ContainsFunc(page.Messages, func(m domain.Message) bool { return m.Text == text }) {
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

type sojuReader struct {
	chat    *Bouncer
	events  *hub.Subscription
	running context.Context
	stop    func()
	state   domain.SojuState
}

func startReader(t *testing.T, path string) *sojuReader {
	t.Helper()
	return startReaderWith(t, path, Options{Move: MoveTiming{Retry: 200 * time.Millisecond, Patience: movePatience}})
}

func startReaderWith(t *testing.T, path string, options Options) *sojuReader {
	t.Helper()
	ctx := context.WithoutCancel(t.Context())
	store, err := history.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	options.Timing = ircconn.Timing{ReconnectDelay: 50 * time.Millisecond, InitialBackoff: 20 * time.Millisecond, MaxBackoff: 100 * time.Millisecond}
	reader := &sojuReader{chat: New(store, hub.New(), zerolog.New(zerolog.NewTestWriter(t)).Level(zerolog.WarnLevel), options)}
	running, cancel := context.WithCancel(ctx)
	reader.running = running
	var run sync.WaitGroup
	run.Go(func() {
		if err := reader.chat.Run(running); err != nil {
			t.Error(err)
		}
	})
	reader.stop = sync.OnceFunc(func() {
		cancel()
		run.Wait()
		reader.events.Close()
		if err := store.Close(ctx); err != nil {
			t.Error(err)
		}
	})
	if _, reader.events, err = reader.chat.Watch(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(reader.stop)
	return reader
}

func (r *sojuReader) done() bool { return r.state == domain.SojuDone }

func (r *sojuReader) hearsLive(t *testing.T, network domain.NetworkID) {
	t.Helper()
	expired := time.After(sojuWaits)
	for tick := time.Tick(20 * time.Millisecond); ; {
		session, err := r.chat.sessionOf(network)
		if err == nil {
			err = session.CaughtUp(t.Context(), session.Generation())
		}
		if err == nil {
			return
		}
		select {
		case <-tick:
		case <-expired:
			t.Fatalf("the live connection never answered: %v", err)
		}
	}
}

func (r *sojuReader) news(t *testing.T) {
	t.Helper()
	for expired := time.After(2 * sojuWaits); ; {
		select {
		case event := <-r.events.Events():
			switch event := event.(type) {
			case domain.MessageAppended:
				if strings.Contains(event.Message.Text, " old ") {
					t.Errorf("an old message was announced as new: %q", event.Message.Text)
				}
			case domain.SojuJobChanged:
				r.state = event.Job.State
				if r.state == domain.SojuFailed || r.state == domain.SojuUnavailable {
					t.Fatalf("the job ended as %+v", event.Job)
				}
				return
			}
		case <-r.events.Lagged():
			t.Fatal("the test fell behind")
		case <-expired:
			t.Fatal("the job stopped telling how far it is")
		}
	}
}

func (r *sojuReader) send(t *testing.T, ended <-chan struct{}, network domain.NetworkID, sent *atomic.Int64, speak func(say func()), undisturbed bool) {
	for {
		pace := 300 * time.Millisecond
		if sent.Load() >= 3 {
			pace = 4 * time.Second
		}
		select {
		case <-time.After(pace):
		case <-ended:
			return
		}
		i := sent.Load()
		name, text := "#lounge", "from blabbrr "+strconv.FormatInt(i, 10)
		if i%3 == 1 {
			name = "zephyr"
		}
		if i%4 == 3 {
			text = "ok"
		}
		room, err := r.chat.reader.BufferNamed(r.running, network, name)
		if err != nil {
			continue
		}
		speak(func() {
			_, err = r.chat.Send(r.running, SendRequest{Buffer: room.ID, Text: text, ClientTag: rand.Text()})
		})
		if err == nil {
			sent.Add(1)
		} else if undisturbed {
			t.Errorf("sending %q to %s failed: %v", text, name, err)
		}
	}
}

type sojuWire struct {
	address string
	// passing sees what a connection sends before it goes on, and closes the connection if it returns false.
	passing func(out bool, text string) bool
	mu      guard.Mutex
	open    map[net.Conn]bool
}

func listenBetween(t *testing.T, soju string) *sojuWire {
	t.Helper()
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	wire := &sojuWire{address: listener.Addr().String(), open: make(map[net.Conn]bool)}
	go func() {
		for {
			client, err := listener.Accept()
			if err != nil {
				return
			}
			server, err := (&net.Dialer{}).DialContext(context.WithoutCancel(t.Context()), "tcp", soju)
			if err != nil {
				_ = client.Close()
				return
			}
			wire.mark(client, false)
			go wire.copy(client, server)
			go func() {
				_, _ = io.Copy(wireEnd{client, wire}, server)
				_ = client.Close()
			}()
		}
	}()
	return wire
}

func (w *sojuWire) mark(client net.Conn, history bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.open[client] = history
}

type wireEnd struct {
	net.Conn
	wire *sojuWire
}

func (e wireEnd) Write(data []byte) (int, error) {
	if !e.wire.passes(false, data) {
		return 0, net.ErrClosed
	}
	return e.Conn.Write(data)
}

func (w *sojuWire) passes(out bool, data []byte) bool {
	w.mu.Lock()
	passing := w.passing
	w.mu.Unlock()
	return passing == nil || passing(out, string(data))
}

func (w *sojuWire) watch(passing func(out bool, text string) bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.passing = passing
}

func (w *sojuWire) copy(client, server net.Conn) {
	defer server.Close()
	defer func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		delete(w.open, client)
	}()
	buffer := make([]byte, 32<<10)
	for {
		n, err := client.Read(buffer)
		if bytes.Contains(buffer[:n], []byte("draft/chathistory")) {
			w.mark(client, true)
		}
		if n > 0 && !w.passes(true, buffer[:n]) {
			_ = client.Close()
			return
		}
		if _, failed := server.Write(buffer[:n]); err != nil || failed != nil {
			return
		}
	}
}

func (w *sojuWire) drop(history bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for client, forHistory := range w.open {
		if forHistory == history {
			_ = client.Close()
		}
	}
}

type liveTalk struct {
	server             *simnet.Server
	follower           *sojuFollower
	okOncePerLogSecond bool
	mu                 guard.Mutex
	said               []string
}

func (l *liveTalk) start(t *testing.T) (stop func()) {
	ctx, cancel := context.WithCancel(t.Context())
	okEvery := 3
	if l.okOncePerLogSecond {
		okEvery = int(1200 * time.Millisecond / talkPace)
	}
	var talking sync.WaitGroup
	talking.Go(func() {
		// soju may repeat two messages from the same millisecond in either order.
		for i := 0; rest(ctx, talkPace); i++ {
			text := "live " + strconv.Itoa(i)
			if i%okEvery == 0 {
				text = "ok"
			}
			l.say("zeph", "#lounge", text)
			if i%4 == 0 {
				l.say("zephyr", "silt", text)
			}
			if i == 0 || i == 60 || i%500 == 120 {
				l.follower.send("PRIVMSG elm :" + text)
			}
		}
	})
	stop = func() { cancel(); talking.Wait() }
	t.Cleanup(stop)
	return stop
}

func (l *liveTalk) pause() (resume func()) {
	l.mu.Lock()
	return sync.OnceFunc(l.mu.Unlock)
}

func (l *liveTalk) whileNobodyTalks(t *testing.T, act func()) {
	t.Helper()
	defer l.pause()()
	for expired, tick := time.After(sojuWaits), time.Tick(time.Millisecond); l.follower.heardFrom("zeph", "zephyr") < len(l.said); {
		select {
		case <-tick:
		case <-expired:
			t.Error("soju did not hand over what was said")
			return
		}
	}
	act()
}

func (l *liveTalk) length() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.said)
}

func (l *liveTalk) sayEverywhere(text string) {
	l.say("zeph", "#lounge", text)
	l.say("zephyr", "silt", text)
}

func (l *liveTalk) say(nick, target, text string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.server.Say(nick, target, text)
	l.said = append(l.said, nick+" "+text)
}

type sojuFollower struct {
	conn  net.Conn
	mu    guard.Mutex
	heard []string
	lost  error
}

func follow(t *testing.T, address string) *sojuFollower {
	t.Helper()
	return followAs(t, address, "phone")
}

func followAs(t *testing.T, address, client string) *sojuFollower {
	t.Helper()
	conn, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	follower := &sojuFollower{conn: conn}
	follower.send("PASS disposable\r\nNICK silt\r\nUSER silt/sim@" + client + " 0 * :silt")
	joined := make(chan struct{})
	seen := sync.OnceFunc(func() { close(joined) })
	go func() {
		for lines := bufio.NewReader(conn); ; {
			raw, err := lines.ReadString('\n')
			if err != nil {
				follower.mu.Lock()
				follower.lost = err
				follower.mu.Unlock()
				return
			}
			source, sentence, _ := strings.Cut(strings.TrimRight(raw, "\r\n"), " ")
			command, rest, _ := strings.Cut(sentence, " ")
			target, text, _ := strings.Cut(rest, " ")
			switch {
			case source == "PING":
				follower.send("PONG " + sentence)
			case command == "JOIN" && strings.TrimPrefix(target, ":") == "#lounge", command == "353" && strings.Contains(text, "#lounge"):
				seen()
			case command == "PRIVMSG":
				nick, _, _ := strings.Cut(strings.TrimPrefix(source, ":"), "!")
				follower.mu.Lock()
				follower.heard = append(follower.heard, nick+" "+strings.TrimPrefix(text, ":"))
				follower.mu.Unlock()
			}
		}
	}()
	// soju tells a client nothing about a channel that it joins at the same moment.
	for expired, tick := time.After(sojuWaits), time.Tick(time.Second); ; {
		select {
		case <-joined:
			return follower
		case <-tick:
			follower.send("NAMES #lounge")
		case <-expired:
			t.Fatal("the other client never joined")
		}
	}
}

func (f *sojuFollower) send(line string) { _, _ = f.conn.Write([]byte(line + "\r\n")) }

func (f *sojuFollower) heardFrom(speakers ...string) (lines int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, line := range f.heard {
		if nick, _, _ := strings.Cut(line, " "); slices.Contains(speakers, nick) {
			lines++
		}
	}
	return lines
}

func (f *sojuFollower) check(t *testing.T, talk *liveTalk) {
	t.Helper()
	deadline := time.After(sojuWaits)
	for {
		f.mu.Lock()
		lost := f.lost
		heard := slices.DeleteFunc(slices.Clone(f.heard), func(line string) bool { return !strings.HasPrefix(line, "zeph") })
		f.mu.Unlock()
		if lost != nil {
			t.Fatalf("the other client was disconnected: %v", lost)
		}
		if len(heard) >= len(talk.said) {
			slices.Sort(heard)
			slices.Sort(talk.said)
			if !slices.Equal(heard, talk.said) {
				t.Error("the other client heard something else than what was said")
			}
			return
		}
		select {
		case <-time.After(20 * time.Millisecond):
		case <-deadline:
			t.Fatalf("the other client heard %d of %d messages", len(heard), len(talk.said))
		}
	}
}

func TestMoreThanAThousandChatsComeFromSoju(t *testing.T) {
	t.Parallel()
	chats := make(map[string][]spoken)
	began := time.Now().Add(-60 * 24 * time.Hour).UTC().Truncate(time.Second)
	for i := range 1150 {
		name := fmt.Sprintf("friend%d", i)
		chats[name] = oldTalk(name, name, 3, began.Add(time.Duration(i/3)*time.Hour), time.Minute, time.Second)
	}
	job, reader, network := importFrom(t, "v0.11.1", "db", backlogtest.SojuTalk{Chats: chats})
	if job.State != domain.SojuDone || job.Partial || job.Chats < len(chats) || job.Added != 3*int64(len(chats)) {
		t.Fatalf("the job counted %+v", job)
	}
	buffers, err := reader.chat.reader.Buffers(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, buffer := range buffers {
		if want, private := chats[buffer.Name]; private {
			checkRoom(t, buffer.Name, wholeRoom(t, reader.chat, buffer.ID), want)
			delete(chats, buffer.Name)
		}
	}
	if len(chats) > 0 || buffers[0].Network != network {
		t.Errorf("%d chats are missing", len(chats))
	}
}

func TestASojuThatKeepsNothingSaysSo(t *testing.T) {
	for _, version := range []string{"v0.6.0", "v0.8.2", "v0.11.1"} {
		t.Run(version, func(t *testing.T) {
			t.Parallel()
			job, _, _ := importFrom(t, version, "memory", backlogtest.SojuTalk{})
			if job.State != domain.SojuUnavailable || job.Reason == "" {
				t.Errorf("the job ended as %+v", job)
			}
		})
	}
}

func importFrom(t *testing.T, version, store string, talk backlogtest.SojuTalk) (domain.SojuJob, *sojuReader, domain.NetworkID) {
	t.Helper()
	server, err := simnet.Listen(t.Context(), "127.0.0.1:0", simnet.Options{})
	if err != nil {
		t.Fatal(err)
	}
	soju := backlogtest.StartSoju(t, version, store, server.Addr(), talk)
	reader := startReader(t, filepath.Join(t.TempDir(), "chat.db"))
	imported, err := reader.chat.ImportSoju(t.Context(), SojuLogin{Address: soju.Address, Username: "silt", Password: "disposable"}, []string{"sim"}, true)
	if err != nil {
		t.Fatal(err)
	}
	for expired := time.After(2 * sojuWaits); ; {
		select {
		case event := <-reader.events.Events():
			if changed, ok := event.(domain.SojuJobChanged); ok && !changed.Job.Active() {
				return changed.Job, reader, imported[0].ID
			}
		case <-expired:
			t.Fatal("the job never ended")
		}
	}
}
