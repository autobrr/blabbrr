package bouncer

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/hub"
	"github.com/s0up4200/blabbrr/internal/ircconn"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

func oldLines(lines int, nick string, from time.Time, text string) []simnet.Archived {
	said := make([]simnet.Archived, 0, lines)
	for i := range lines {
		said = append(said, simnet.Archived{At: from.Add(time.Duration(i) * 1500 * time.Millisecond), Nick: nick, Text: fmt.Sprintf(text, i), MsgID: fmt.Sprintf("%s-%d", nick, i)})
	}
	return said
}

func startSojuWith(t *testing.T, archives ...*simnet.Archive) (*simnet.Server, SojuLogin, []string) {
	t.Helper()
	options := simnet.Options{Accounts: map[string]string{"silt": "hunter2"}}
	var names []string
	for i, archive := range archives {
		names = append(names, fmt.Sprintf("net%d", i))
		options.Upstreams = append(options.Upstreams, simnet.Upstream{Name: names[i], Host: names[i] + ".test", Port: 6697, TLS: true, Nick: "silt", State: "connected", Archive: archive, Channels: []string{"No channel configured."}})
	}
	server, err := simnet.Listen(t.Context(), "127.0.0.1:0", options)
	if err != nil {
		t.Fatal(err)
	}
	return server, SojuLogin{Address: server.Addr(), Username: "silt", Password: "hunter2"}, names
}

func (c chat) importOld(t *testing.T, login SojuLogin, names ...string) []domain.NetworkID {
	t.Helper()
	statuses, err := c.bouncer.ImportSoju(t.Context(), login, names, true)
	if err != nil {
		t.Fatal(err)
	}
	ids := make([]domain.NetworkID, 0, len(statuses))
	for _, status := range statuses {
		ids = append(ids, status.ID)
	}
	return ids
}

func (c chat) waitForJob(t *testing.T, network domain.NetworkID, state domain.SojuState) domain.SojuJob {
	t.Helper()
	// Each batch yields to live chat. Bound the time without progress.
	var job domain.SojuJob
	for {
		event := c.waitFor(t, "old messages to be "+string(state), func(event domain.Event) bool {
			if appended, ok := event.(domain.MessageAppended); ok && appended.Message.Kind.Conversational() {
				t.Errorf("an old message was announced as new: %+v", appended.Message)
			}
			changed, ok := event.(domain.SojuJobChanged)
			return ok && changed.Job.Network == network && changed.Job != job
		})
		job = event.(domain.SojuJobChanged).Job
		if job.State == state {
			return job
		}
		if !job.Active() {
			t.Fatalf("the job ended as %+v, want %s", job, state)
		}
	}
}

func (c chat) room(t *testing.T, network domain.NetworkID, name string) domain.Buffer {
	t.Helper()
	buffers, err := c.reader.Buffers(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	at := slices.IndexFunc(buffers, func(b domain.Buffer) bool { return b.Network == network && b.Name == name })
	if at < 0 {
		t.Fatalf("no conversation named %s in %+v", name, buffers)
	}
	return buffers[at]
}

func textsOf(messages []domain.Message) []string {
	texts := make([]string, 0, len(messages))
	for _, message := range messages {
		texts = append(texts, message.Text)
	}
	return texts
}

func TestOldMessagesFromSojuArriveAsReadInEveryNetwork(t *testing.T) {
	long, recent := time.Now().Add(-90*24*time.Hour), time.Now().Add(-48*time.Hour)
	busy := oldLines(2100, "zeph", long, "busy %d")
	busy[3].Text = "silt: are you there?"
	_, login, names := startSojuWith(t,
		&simnet.Archive{Chats: map[string][]simnet.Archived{
			"#busy": busy, "oak": oldLines(3, "oak", recent, "hello %d"), "elm": oldLines(3, "elm", long, "long ago %d"),
			"ivy": {{At: recent, Nick: "silt", Text: "my own words"}, {At: recent.Add(time.Second), Nick: "ivy", Command: "NOTICE", Text: "a notice"}},
		}},
		&simnet.Archive{Chats: map[string][]simnet.Archived{"#other": oldLines(2, "fern", long, "other %d")}},
		&simnet.Archive{},
	)
	started := startChat(t)
	networks := started.importOld(t, login, names...)
	job := started.waitForJob(t, networks[0], domain.SojuDone)
	if job.Chats != 4 || job.ChatsFetched != 4 || job.Fetched != 2108 || job.Added != 2108 || job.Present != 0 || job.Partial {
		t.Errorf("the job counted %+v", job)
	}
	started.waitForJob(t, networks[1], domain.SojuDone)
	if empty := started.waitForJob(t, networks[2], domain.SojuDone); empty.Chats != 0 || empty.Added != 0 {
		t.Errorf("a network without old messages counted %+v", empty)
	}
	for _, room := range []struct {
		name             string
		closed           bool
		lines, mentioned int
	}{{"#busy", true, 2100, 1}, {"oak", false, 3, 3}, {"elm", true, 3, 3}, {"ivy", false, 2, 0}} {
		buffer := started.room(t, networks[0], room.name)
		if buffer.Closed != room.closed || buffer.Unread != 0 || buffer.Mentions != 0 || buffer.HistoryAdded != 1 || buffer.HistoryVersion != 1 {
			t.Errorf("%s arrived as %+v", room.name, buffer)
		}
		said := wholeRoom(t, started.bouncer, buffer.ID)
		mentioned := 0
		for i, message := range said {
			if message.Highlight {
				mentioned++
			}
			if i > 0 && message.Time < said[i-1].Time {
				t.Fatalf("%s is out of order at %d", room.name, i)
			}
		}
		if len(said) != room.lines || mentioned != room.mentioned {
			t.Errorf("%s has %d messages and %d mentions, want %d and %d", room.name, len(said), mentioned, room.lines, room.mentioned)
		}
	}
	if own := wholeRoom(t, started.bouncer, started.room(t, networks[0], "ivy").ID); !own[0].Self || own[1].Self {
		t.Errorf("your own old message is marked %v and theirs %v", own[0].Self, own[1].Self)
	}
	snapshot, err := started.bouncer.Snapshot(t.Context())
	if err != nil || len(snapshot.SojuJobs) != 3 || snapshot.SojuJobs[0] != job {
		t.Fatalf("the snapshot holds the jobs %+v: %v", snapshot.SojuJobs, err)
	}
	if again, err := started.bouncer.BringOldMessages(t.Context(), networks[0]); err != nil || again.State != domain.SojuDone {
		t.Fatalf("asking again for messages that are here answered %+v: %v", again, err)
	}
	found, err := started.bouncer.SojuNetworks(t.Context(), login)
	if err != nil || found[0].Network != networks[0] || found[0].History != SojuHistoryAvailable {
		t.Fatalf("soju lists the network as %+v: %v", found, err)
	}
}

func TestAPrivateChatWithOldMessagesTakesItsPlaceInTheList(t *testing.T) {
	recent := time.Now().Add(-48 * time.Hour)
	_, login, names := startSojuWith(t, &simnet.Archive{Chats: map[string][]simnet.Archived{"oak": oldLines(3, "oak", recent, "hello %d")}})
	started := startChat(t)
	networks := started.importOld(t, login, names...)
	shown := started.waitFor(t, "the chat with old messages", func(event domain.Event) bool {
		changed, ok := event.(domain.BufferChanged)
		return ok && changed.Buffer.Name == "oak" && !changed.Buffer.Closed
	}).(domain.BufferChanged)
	if shown.Order == nil || !slices.Contains(shown.Order.Direct, shown.Buffer.ID) || shown.Buffer.HistoryAdded != 1 {
		t.Errorf("devices heard %+v with the order %+v", shown.Buffer, shown.Order)
	}
	started.waitForJob(t, networks[0], domain.SojuDone)
}

func TestOldMessagesSayWhySojuHasNone(t *testing.T) {
	started := startChat(t)
	_, login := startSoju(t)
	networks := started.importOld(t, login, "Libera")
	if job := started.waitForJob(t, networks[0], domain.SojuUnavailable); !strings.Contains(job.Reason, "soju has none saved") {
		t.Errorf("a soju without messages gave the reason %q", job.Reason)
	}
	if _, err := started.bouncer.BringOldMessages(t.Context(), 1); !errors.Is(err, ErrInvalid) {
		t.Errorf("a network without soju took the job: %v", err)
	}
}

func TestAFailedFetchOfOldMessagesGoesOnWithTryAgain(t *testing.T) {
	var broken atomic.Bool
	broken.Store(true)
	pages := 0
	archive := &simnet.Archive{Chats: map[string][]simnet.Archived{"#busy": oldLines(2500, "zeph", time.Now().Add(-90*24*time.Hour), "busy %d")}}
	archive.Refuses = func(request []string) string {
		if request[0] == "TARGETS" {
			return ""
		}
		if pages++; pages > 2 && broken.Load() {
			return "Failed to load messages"
		}
		return ""
	}
	_, login, names := startSojuWith(t, archive)
	started := startChat(t)
	networks := started.importOld(t, login, names...)
	job := started.waitForJob(t, networks[0], domain.SojuFailed)
	if !strings.Contains(job.Reason, "#busy") || job.Fetched == 0 || job.Added != 0 {
		t.Errorf("the failed job is %+v", job)
	}
	if err := started.bouncer.sojuJobEnded(t.Context(), networks[0]); err != nil {
		t.Errorf("a failed job still counts as running: %v", err)
	}
	broken.Store(false)
	if job, err := started.bouncer.BringOldMessages(t.Context(), networks[0]); err != nil || job.State != domain.SojuWaiting || job.Reason != "" {
		t.Fatalf("trying again answered %+v: %v", job, err)
	}
	if err := started.bouncer.sojuJobEnded(t.Context(), networks[0]); !errors.Is(err, ErrInvalid) {
		t.Errorf("a running job does not hold back a move: %v", err)
	}
	if job := started.waitForJob(t, networks[0], domain.SojuDone); job.Added != 2500 {
		t.Errorf("after trying again %d messages were added, want 2500", job.Added)
	}
}

func TestOldMessagesSurviveLostConnections(t *testing.T) {
	var asked atomic.Int64
	var server *simnet.Server
	archive := &simnet.Archive{Chats: map[string][]simnet.Archived{
		"#busy": oldLines(4000, "zeph", time.Now().Add(-90*24*time.Hour), "busy %d"),
		"oak":   oldLines(1200, "oak", time.Now().Add(-50*24*time.Hour), "oak %d"),
	}}
	archive.Asked = func([]string) {
		if n := asked.Add(1); n == 1 || n == 4 || n == 7 {
			go server.DropConnections()
		}
	}
	server, login, names := startSojuWith(t, archive)
	started := startChat(t)
	networks := started.importOld(t, login, names...)
	if job := started.waitForJob(t, networks[0], domain.SojuDone); job.Added != 5200 {
		t.Errorf("%d messages were added, want 5200", job.Added)
	}
	said := textsOf(wholeRoom(t, started.bouncer, started.room(t, networks[0], "#busy").ID))
	for i, text := range said {
		if text != fmt.Sprintf("busy %d", i) {
			t.Fatalf("message %d reads %q", i, text)
		}
	}
}

func TestAJobThatCannotReachItsNetworkEnds(t *testing.T) {
	archive := &simnet.Archive{Chats: map[string][]simnet.Archived{"#busy": oldLines(5, "zeph", time.Now().Add(-time.Hour), "busy %d")}}
	server, login, names := startSojuWith(t, archive, archive)
	started := startChatWith(t, simnet.Options{}, Options{SojuPatience: 50 * time.Millisecond})
	networks, err := started.bouncer.ImportSoju(t.Context(), login, names, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := started.bouncer.SetConnected(t.Context(), networks[0].ID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := started.bouncer.BringOldMessages(t.Context(), networks[0].ID); err != nil {
		t.Fatal(err)
	}
	if job := started.waitForJob(t, networks[0].ID, domain.SojuFailed); !strings.Contains(job.Reason, "disconnected") {
		t.Errorf("a network that is turned off gave %q", job.Reason)
	}
	server.Close()
	started.waitFor(t, "the network to lose its connection", func(event domain.Event) bool {
		changed, ok := event.(domain.NetworkChanged)
		return ok && changed.Status.ID == networks[1].ID && changed.Status.Phase == domain.PhaseWaiting
	})
	if _, err := started.bouncer.BringOldMessages(t.Context(), networks[1].ID); err != nil {
		t.Fatal(err)
	}
	if job := started.waitForJob(t, networks[1].ID, domain.SojuFailed); !strings.Contains(job.Reason, "not connected") {
		t.Errorf("a network without a connection gave %q", job.Reason)
	}
}

func TestARemovedNetworkTakesItsJobAlong(t *testing.T) {
	var server *simnet.Server
	stuck := make(chan struct{}, 1)
	first := &simnet.Archive{Chats: map[string][]simnet.Archived{"#busy": oldLines(5, "zeph", time.Now().Add(-time.Hour), "busy %d")}}
	first.Refuses = func([]string) string {
		select {
		case stuck <- struct{}{}:
		default:
		}
		return "Failed"
	}
	server, login, names := startSojuWith(t, first, &simnet.Archive{Chats: map[string][]simnet.Archived{"#calm": oldLines(5, "zeph", time.Now().Add(-time.Hour), "calm %d")}})
	defer server.Close()
	started := startChat(t)
	networks := started.importOld(t, login, names...)
	<-stuck
	if err := started.bouncer.RemoveNetwork(t.Context(), networks[0]); err != nil {
		t.Fatal(err)
	}
	started.waitForJob(t, networks[1], domain.SojuDone)
	if jobs, err := started.reader.SojuJobs(t.Context()); err != nil || len(jobs) != 1 {
		t.Errorf("the jobs left are %+v: %v", jobs, err)
	}
}

func TestOldMessagesOfAlikeNamesShareAConversation(t *testing.T) {
	long := time.Now().Add(-90 * 24 * time.Hour)
	_, login, names := startSojuWith(t, &simnet.Archive{Chats: map[string][]simnet.Archived{
		"oak[a]": oldLines(1000, "oak[a]", long, "square %d"), "oak{a}": oldLines(950, "oak{a}", long.Add(24*time.Hour), "curly %d"),
	}})
	started := startChat(t)
	networks := started.importOld(t, login, names...)
	if job := started.waitForJob(t, networks[0], domain.SojuDone); job.Added != 1950 {
		t.Errorf("%d messages were added, want 1950", job.Added)
	}
}

func TestOldLinesOfARelayShowUnderTheNamesItRelays(t *testing.T) {
	var lines []simnet.Archived
	for i := range 60 {
		lines = append(lines, simnet.Archived{At: time.Now().Add(time.Duration(i-100) * time.Minute), Nick: "bridge", Text: fmt.Sprintf("<%s> silt said %d", []string{"fern", "moss", "silt"}[i%3], i), MsgID: strconv.Itoa(i)})
	}
	_, login, names := startSojuWith(t, &simnet.Archive{Chats: map[string][]simnet.Archived{"#lounge": lines}})
	started := startChat(t)
	networks := started.importOld(t, login, names...)
	started.waitForJob(t, networks[0], domain.SojuDone)
	for i, message := range wholeRoom(t, started.bouncer, started.room(t, networks[0], "#lounge").ID) {
		speaker := []string{"fern", "moss", "silt"}[i%3]
		if message.Nick != speaker || message.Via != "bridge" || message.Highlight != (speaker != "silt") {
			t.Fatalf("line %d is %+v", i, message)
		}
	}
}

func TestTryAgainStartsOverOnAnotherSojuNetwork(t *testing.T) {
	long := time.Now().Add(-90 * 24 * time.Hour)
	var broken atomic.Bool
	broken.Store(true)
	first := &simnet.Archive{Chats: map[string][]simnet.Archived{"#busy": oldLines(950, "zeph", long, "wrong %d"), "#calm": oldLines(5, "zeph", long.Add(-time.Hour), "calm %d"), "elm": oldLines(2, "elm", time.Now(), "elm %d")}}
	first.Refuses = func(request []string) string {
		if request[0] != "TARGETS" && request[1] == "#calm" && broken.Load() {
			return "Failed to load messages"
		}
		return ""
	}
	second := &simnet.Archive{Chats: map[string][]simnet.Archived{"#busy": oldLines(3, "zeph", long, "right %d"), "oak": oldLines(2, "oak", time.Now().Add(-time.Hour), "hello %d")}}
	_, login, names := startSojuWith(t, first, second)
	started := startChat(t)
	network := started.importOld(t, login, names[0])[0]
	started.waitForJob(t, network, domain.SojuFailed)
	if _, err := started.bouncer.EditNetwork(t.Context(), network, NetworkEdit{Address: login.Address, Nick: "silt", Account: "silt/" + names[1] + "@blabbrr"}); err != nil {
		t.Fatal(err)
	}
	if _, err := started.bouncer.BringOldMessages(t.Context(), network); err != nil {
		t.Fatal(err)
	}
	if job := started.waitForJob(t, network, domain.SojuDone); job.Added != 5 || job.Chats != 2 {
		t.Errorf("the job counted %+v", job)
	}
	if said := textsOf(wholeRoom(t, started.bouncer, started.room(t, network, "#busy").ID)); !slices.Equal(said, []string{"right 0", "right 1", "right 2"}) {
		t.Errorf("#busy holds %q", said)
	}
	snapshot, err := started.bouncer.Snapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(snapshot.Buffers, func(room domain.Buffer) bool { return room.Network == network && room.Name == "elm" }) {
		t.Error("an empty chat of the first soju network is left")
	}
}

func TestAnAcceptedImportNeedsNoSojuAfterARestart(t *testing.T) {
	var broken atomic.Bool
	broken.Store(true)
	archive := &simnet.Archive{Chats: map[string][]simnet.Archived{"#busy": oldLines(3, "zeph", time.Now().Add(-90*24*time.Hour), "old %d")}}
	archive.Refuses = func([]string) string {
		if broken.Load() {
			return "Failed to load messages"
		}
		return ""
	}
	_, login, names := startSojuWith(t, archive)
	started := startChat(t)
	network := started.importOld(t, login, names...)[0]
	started.waitForJob(t, network, domain.SojuFailed)
	broken.Store(false)
	before := &sojuImport{bouncer: started.bouncer, network: network}
	if err := before.fetch(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := before.accept(t.Context()); err != nil {
		t.Fatal(err)
	}
	before.old.Close()
	if _, err := started.bouncer.SetConnected(t.Context(), network, false); err != nil {
		t.Fatal(err)
	}
	started.bouncer.runSojuJob(t.Context(), network)
	if job := started.waitForJob(t, network, domain.SojuDone); job.Added != 3 {
		t.Errorf("the job counted %+v", job)
	}
}

func TestAnEditWhileSojuListsNoChatsStartsItOver(t *testing.T) {
	asked, edited := make(chan struct{}), make(chan struct{})
	var once sync.Once
	first := &simnet.Archive{Asked: func([]string) {
		once.Do(func() {
			close(asked)
			<-edited
		})
	}}
	second := &simnet.Archive{Chats: map[string][]simnet.Archived{"#busy": oldLines(3, "zeph", time.Now().Add(-90*24*time.Hour), "right %d")}}
	_, login, names := startSojuWith(t, first, second)
	started := startChat(t)
	network := started.importOld(t, login, names[0])[0]
	<-asked
	_, err := started.bouncer.EditNetwork(t.Context(), network, NetworkEdit{Address: login.Address, Nick: "silt", Account: "silt/" + names[1] + "@blabbrr"})
	close(edited)
	if err != nil {
		t.Fatal(err)
	}
	if job := started.waitForJob(t, network, domain.SojuDone); job.Added != 3 {
		t.Errorf("the job counted %+v", job)
	}
}

func TestAnEditDuringTheFetchStartsItOver(t *testing.T) {
	long := time.Now().Add(-90 * 24 * time.Hour)
	reached := make(chan struct{})
	var once sync.Once
	first := &simnet.Archive{Chats: map[string][]simnet.Archived{"#busy": oldLines(3000, "zeph", long, "wrong %d")}}
	pages := 0
	first.Refuses = func(request []string) string {
		if request[0] != "TARGETS" {
			pages++
		}
		if pages == 2 {
			once.Do(func() { close(reached) })
		}
		return ""
	}
	second := &simnet.Archive{Chats: map[string][]simnet.Archived{"#busy": oldLines(3, "zeph", long, "right %d")}}
	_, login, names := startSojuWith(t, first, second)
	started := startChat(t)
	network := started.importOld(t, login, names[0])[0]
	<-reached
	if _, err := started.bouncer.EditNetwork(t.Context(), network, NetworkEdit{Address: login.Address, Nick: "silt", Account: "silt/" + names[1] + "@blabbrr"}); err != nil {
		t.Fatal(err)
	}
	job := started.waitForJob(t, network, domain.SojuDone)
	said := textsOf(wholeRoom(t, started.bouncer, started.room(t, network, "#busy").ID))
	if job.Added != 3 || !slices.Equal(said, []string{"right 0", "right 1", "right 2"}) {
		t.Errorf("the job counted %+v and #busy holds %d messages", job, len(said))
	}
}

func TestAHiddenChannelShowsOnceSomeoneTalksThere(t *testing.T) {
	server, login, names := startSojuWith(t, &simnet.Archive{Chats: map[string][]simnet.Archived{"#left": oldLines(4, "zeph", time.Now().Add(-90*24*time.Hour), "left %d")}})
	started := startChat(t)
	network := started.importOld(t, login, names...)[0]
	started.waitForJob(t, network, domain.SojuDone)
	if room := started.room(t, network, "#left"); !room.Closed {
		t.Fatalf("a channel that was left is open: %+v", room)
	}
	server.Join("zeph", "#left")
	session, err := started.bouncer.sessionOf(network)
	if err != nil {
		t.Fatal(err)
	}
	session.Join(ircconn.Channel{Name: "#left"})
	started.waitFor(t, "the channel to open", func(event domain.Event) bool {
		changed, ok := event.(domain.BufferChanged)
		return ok && changed.Buffer.Name == "#left" && !changed.Buffer.Closed
	})
}

func TestMessagesThatSojuCannotHandOutAreReported(t *testing.T) {
	at := time.Now().UTC().Truncate(time.Second).AddDate(0, 0, -1)
	crowd := make([]simnet.Archived, 1500)
	for i := range crowd {
		crowd[i] = simnet.Archived{At: at, Nick: "zeph", Text: strconv.Itoa(i)}
	}
	_, login, names := startSojuWith(t, &simnet.Archive{TextLogs: true, Chats: map[string][]simnet.Archived{"#crowd": crowd}})
	started := startChat(t)
	network := started.importOld(t, login, names...)[0]
	if job := started.waitForJob(t, network, domain.SojuDone); !job.Partial || job.Added < 900 {
		t.Errorf("the job says nothing about the messages it missed: %+v", job)
	}
}

func TestIgnoredPeopleStayOutOfOldMessages(t *testing.T) {
	from := time.Now().Add(-time.Hour)
	archive := &simnet.Archive{Chats: map[string][]simnet.Archived{
		"#lounge": append(oldLines(3, "oak", from, "oak %d"), oldLines(3, "troll", from.Add(time.Minute), "troll %d")...),
		"troll":   oldLines(3, "troll", from, "troll %d"),
	}}
	_, login, names := startSojuWith(t, archive)
	started := startChat(t)
	statuses, err := started.bouncer.ImportSoju(t.Context(), login, names, false)
	if err != nil {
		t.Fatal(err)
	}
	running, err := started.bouncer.running(statuses[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	session, err := started.bouncer.sessionOf(statuses[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	session.SetIgnored([]string{"troll!*@*"})
	if _, err := started.bouncer.BringOldMessages(t.Context(), running.id); err != nil {
		t.Fatal(err)
	}
	if job := started.waitForJob(t, running.id, domain.SojuDone); job.Added != 3 || job.ChatsFetched != 2 {
		t.Errorf("the job counted %+v", job)
	}
	if _, err := started.reader.BufferNamed(t.Context(), running.id, "troll"); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("an ignored person got a conversation: %v", err)
	}
}

type offlineArchive []history.ArchiveLine

func (a offlineArchive) ReadRoom(_ context.Context, _ history.ArchiveRoom, emit func(history.ArchiveLine) error) error {
	for _, line := range a {
		if err := emit(line); err != nil {
			return err
		}
	}
	return nil
}

// importOffline writes a copy of a stopped database with one older message in the network.
func importOffline(t *testing.T, path string, into domain.NetworkID) string {
	t.Helper()
	archive := history.Archive{Format: "soju", Owner: 1, Network: 1, Name: "net0", Nick: "silt", Rooms: []history.ArchiveRoom{{ID: 1, Name: "#busy", Kind: domain.BufferChannel}}}
	lines := offlineArchive{{ID: 1, Draft: history.Draft{Time: domain.UnixMilli(time.Now().Add(-100 * 24 * time.Hour).UnixMilli()), Kind: domain.KindMessage, Nick: "zeph", Text: "added offline"}}}
	plan, err := history.PreviewImport(t.Context(), path, archive, lines, history.ImportOptions{Into: into, Overlap: "match"})
	if err != nil {
		t.Fatal(err)
	}
	// The copy needs the key file next to the original.
	target := path + ".copy"
	if _, err := plan.Write(t.Context(), history.CopyOptions{Target: target}); err != nil {
		t.Fatal(err)
	}
	return target
}

func TestAnOfflineImportEndsAJobThatWaitsOrFailed(t *testing.T) {
	archive := &simnet.Archive{Chats: map[string][]simnet.Archived{"#busy": oldLines(3, "zeph", time.Now().Add(-90*24*time.Hour), "old %d")}}
	_, login, names := startSojuWith(t, archive, archive, archive)
	path := filepath.Join(t.TempDir(), "chat.db")
	running := func(path string, use func(chat)) {
		store, err := history.Open(t.Context(), path)
		if err != nil {
			t.Fatal(err)
		}
		run, stop := context.WithCancel(t.Context())
		c := chat{bouncer: New(store, hub.New(), zerolog.Nop(), Options{Timing: fastTiming}), reader: store.Reader()}
		if _, c.events, err = watchRunning(run, t, c.bouncer); err != nil {
			t.Fatal(err)
		}
		use(c)
		c.events.Close()
		stop()
		<-c.bouncer.stopped
		if err := store.Close(context.WithoutCancel(t.Context())); err != nil {
			t.Fatal(err)
		}
	}
	var networks []domain.NetworkID
	running(path, func(c chat) {
		statuses, err := c.bouncer.ImportSoju(t.Context(), login, names, false)
		if err != nil {
			t.Fatal(err)
		}
		networks = []domain.NetworkID{statuses[0].ID, statuses[1].ID, statuses[2].ID}
	})
	store, err := history.Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	for _, network := range networks {
		if _, err := store.QueueSojuJob(t.Context(), network); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.SetSojuJob(t.Context(), networks[1], domain.SojuFailed, "The connection to soju dropped. Progress is saved."); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	running(importOffline(t, importOffline(t, path, networks[0]), networks[1]), func(c chat) {
		c.waitForJob(t, networks[2], domain.SojuDone)
		snapshot, err := c.bouncer.Snapshot(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		for _, network := range networks[:2] {
			at := slices.IndexFunc(snapshot.SojuJobs, func(job domain.SojuJob) bool { return job.Network == network })
			if job := snapshot.SojuJobs[at]; job.State != domain.SojuUnavailable || !strings.Contains(job.Reason, "blabbrr import-soju") {
				t.Errorf("the job of a network with an offline import is %+v", job)
			}
			if said := textsOf(wholeRoom(t, c.bouncer, c.room(t, network, "#busy").ID)); !slices.Equal(said, []string{"added offline"}) {
				t.Errorf("the network with an offline import has %q", said)
			}
			if _, err := c.bouncer.BringOldMessages(t.Context(), network); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "blabbrr import-soju") {
				t.Errorf("trying again answered %v", err)
			}
		}
	})
}

func TestAFetchThatStoppedSaysWhatToDo(t *testing.T) {
	for _, check := range []struct {
		chat, reason string
		err          error
	}{
		{"#lounge", "soju could not read old messages from #lounge. Progress is saved. Check that soju can read them and try again.", ircconn.ErrHistoryFailed},
		{"", "soju could not list chats with old messages. Check that soju can read them and try again.", ircconn.ErrHistoryFailed},
		{"#lounge", "The connection to soju dropped. Progress is saved. Check that soju is running and try again.", ircconn.ErrHistoryLost},
	} {
		if reason := (&sojuImport{chat: check.chat}).because(fmt.Errorf("fetch: %w", check.err)); reason != check.reason {
			t.Errorf("%v reads %q, want %q", check.err, reason, check.reason)
		}
	}
}

func TestReasonsNeverNameTheLogin(t *testing.T) {
	work := &sojuImport{chat: "#lounge"}
	for _, err := range []error{ircconn.ErrNoHistory, ircconn.ErrLoginRefused, ircconn.ErrHistoryFailed, ircconn.ErrHistoryLost, ErrOffline, errSojuLeft, errSojuDisabled, history.ErrTooManyMessages, context.DeadlineExceeded} {
		if state, reason, _ := work.ending(fmt.Errorf("silt/net0 hunter2: %w", err)); (domain.SojuJob{State: state}).Active() || reason == "" || strings.Contains(reason, "hunter2") {
			t.Errorf("%v ends as %q with %q", err, state, reason)
		}
	}
}

func TestOldMessagesContinueAfterEveryRestart(t *testing.T) {
	long := time.Now().Add(-90 * 24 * time.Hour)
	chats := map[string][]simnet.Archived{"#busy": oldLines(2500, "zeph", long, "busy %d"), "oak": oldLines(1100, "oak", long.Add(time.Hour), "oak %d"), "#quiet": oldLines(4, "elm", long, "quiet %d")}
	for _, textLogs := range []bool{false, true} {
		t.Run(fmt.Sprintf("text logs %v", textLogs), func(t *testing.T) {
			t.Parallel()
			asked := make(chan struct{}, 10_000)
			_, login, names := startSojuWith(t, &simnet.Archive{TextLogs: textLogs, Chats: chats, Asked: func([]string) {
				select {
				case asked <- struct{}{}:
				case <-t.Context().Done():
				}
			}})
			path := filepath.Join(t.TempDir(), "chat.db")
			var network domain.NetworkID
			ended := false
			restarts := 0
			for ; !ended; restarts++ {
				store, err := history.Open(t.Context(), path)
				if err != nil {
					t.Fatal(err)
				}
				run, stop := context.WithCancel(t.Context())
				b := New(store, hub.New(), zerolog.Nop(), Options{Timing: fastTiming})
				_, events, err := watchRunning(run, t, b)
				if err != nil {
					t.Fatal(err)
				}
				if restarts == 0 {
					statuses, err := b.ImportSoju(t.Context(), login, names, true)
					if err != nil {
						t.Fatal(err)
					}
					network = statuses[0].ID
				}
				ended = stopAt(t, events, asked, restarts)
				if ended {
					for name, lines := range chats {
						room, err := store.Reader().BufferNamed(t.Context(), network, name)
						if err != nil {
							t.Fatal(err)
						}
						said := textsOf(wholeRoom(t, b, room.ID))
						if len(said) != len(lines) {
							t.Fatalf("%s has %d messages, want %d", name, len(said), len(lines))
						}
						for i, text := range said {
							if text != lines[i].Text {
								t.Fatalf("message %d of %s reads %q, want %q", i, name, text, lines[i].Text)
							}
						}
					}
				}
				events.Close()
				stop()
				<-b.stopped
				if err := store.Close(context.WithoutCancel(t.Context())); err != nil {
					t.Fatal(err)
				}
			}
			if restarts < 6 {
				t.Errorf("blabbrr restarted %d times, want it stopped along the way", restarts)
			}
		})
	}
}

func watchRunning(ctx context.Context, t *testing.T, b *Bouncer) (Snapshot, *hub.Subscription, error) {
	t.Helper()
	go func() {
		if err := b.Run(ctx); err != nil {
			t.Error(err)
		}
	}()
	return b.Watch(t.Context())
}

func stopAt(t *testing.T, events *hub.Subscription, asked <-chan struct{}, restarts int) (ended bool) {
	t.Helper()
	requests := restarts * restarts
	deadline := time.After(waitLimit)
	for len(asked) > 0 {
		<-asked
	}
	var adding <-chan time.Time
	for {
		select {
		case event := <-events.Events():
			changed, ok := event.(domain.SojuJobChanged)
			switch {
			case !ok:
			case changed.Job.State == domain.SojuDone:
				return true
			case changed.Job.State == domain.SojuAdding:
				adding = time.After(time.Duration(restarts) * 5 * time.Millisecond)
			}
		case <-asked:
			if requests--; requests < 0 {
				return false
			}
		case <-adding:
			return false
		case <-deadline:
			t.Fatal("the job stopped telling how far it is")
		}
	}
}
