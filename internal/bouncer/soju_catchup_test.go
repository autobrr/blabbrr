package bouncer

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"golang.org/x/sync/errgroup"

	"github.com/s0up4200/blabbrr/internal/backlog/backlogtest"
	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/hub"
	"github.com/s0up4200/blabbrr/internal/ircconn"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

type awaySoju struct {
	server  *simnet.Server
	archive *simnet.Archive
	path    string
	network domain.NetworkConfig
	id      domain.NetworkID
	signIns atomic.Int64
	options Options
	// chatters spoils soju's answer about its channels.
	chatters atomic.Bool
	log      zerolog.Logger

	b    *Bouncer
	stop func()
}

func sojuThatKeeps(t *testing.T, archive *simnet.Archive, change func(*domain.NetworkConfig)) *awaySoju {
	t.Helper()
	s := &awaySoju{archive: archive, path: filepath.Join(t.TempDir(), "chat.db"), options: Options{Timing: fastTiming}}
	options := simnet.Options{Accounts: map[string]string{"silt": "hunter2"}, Channels: []simnet.ChannelOptions{{Name: "#locked", Key: "sesame"}}, Upstreams: []simnet.Upstream{{Name: "sim", Nick: "silt", State: "connected", Archive: archive, Channels: []string{"#lounge [joined]", "#quiet [joined]"}}}}
	options.Upstreams[0].ChattersOverChannels = s.chatters.Load
	if archive != nil {
		for _, name := range archive.Detached {
			if channel := name + " [joined]"; !slices.Contains(options.Upstreams[0].Channels, channel) {
				options.Upstreams[0].Channels = append(options.Upstreams[0].Channels, channel)
			}
		}
	}
	options.Registration = func(command string, params []string) {
		if command == "AUTHENTICATE" && len(params) > 0 && params[0] == "PLAIN" {
			s.signIns.Add(1)
		}
	}
	server, err := simnet.Listen(t.Context(), "127.0.0.1:0", options)
	if err != nil {
		t.Fatal(err)
	}
	s.server = server
	for _, nick := range []string{"zeph", "wren"} {
		server.Join(nick, "#lounge")
	}
	s.network = domain.NetworkConfig{Name: "sim", Address: server.Addr(), Nick: "silt", Account: "silt/sim@blabbrr", Channels: []domain.ChannelConfig{{Name: "#lounge"}}}
	s.network.Secrets.AccountPassword = "hunter2"
	if change != nil {
		change(&s.network)
	}
	return s
}

func (s *awaySoju) start(t *testing.T) {
	t.Helper()
	store, err := history.Open(t.Context(), s.path)
	if err != nil {
		t.Fatal(err)
	}
	s.b = New(store, hub.New(), s.log, s.options)
	ctx, cancel := context.WithCancel(t.Context())
	var running sync.WaitGroup
	running.Go(func() {
		if err := s.b.Run(ctx); err != nil {
			t.Error(err)
		}
	})
	s.stop = sync.OnceFunc(func() {
		cancel()
		running.Wait()
		_ = store.Close(context.WithoutCancel(t.Context()))
	})
	t.Cleanup(s.stop)
	if s.id == 0 {
		added, err := s.b.AddNetwork(t.Context(), s.network)
		if err != nil {
			t.Fatal(err)
		}
		s.id = added.ID
	}
}

func (s *awaySoju) state(t *testing.T) (caught bool, held int) {
	t.Helper()
	type state struct {
		caught bool
		held   int
	}
	got, err := perform(t.Context(), s.b, func(context.Context) (state, error) {
		running, err := s.b.running(s.id)
		if err != nil || running.catchUp == nil {
			return state{}, err
		}
		now := state{caught: running.catchUp.current && running.session.Generation() == running.catchUp.registration}
		if running.catchUp.hold != nil {
			now.held = len(running.catchUp.hold.entries)
		}
		return now, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return got.caught, got.held
}

func (s *awaySoju) catchesUp(t *testing.T) {
	t.Helper()
	holds(t, "the network to catch up with soju", func() bool {
		caught, _ := s.state(t)
		return caught && slices.Contains(s.server.Members("#lounge"), "silt")
	})
}

func (s *awaySoju) room(t *testing.T, name string) []domain.Message {
	t.Helper()
	buffer, err := s.b.reader.BufferNamed(t.Context(), s.id, name)
	if errors.Is(err, history.ErrNotFound) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return slices.DeleteFunc(wholeRoom(t, s.b, buffer.ID), func(m domain.Message) bool { return !m.Kind.Conversational() })
}

func (s *awaySoju) reads(t *testing.T, name string, want ...string) {
	t.Helper()
	var got []string
	for expired := time.After(waitLimit); ; {
		if got = textsOf(s.room(t, name)); slices.Equal(got, want) {
			return
		}
		select {
		case <-time.After(5 * time.Millisecond):
		case <-expired:
			t.Fatalf("%s reads %q, want %q", name, got, want)
		}
	}
}

func inBothStores(t *testing.T, test func(t *testing.T, archive *simnet.Archive)) {
	t.Helper()
	for _, texts := range []bool{false, true} {
		t.Run(map[bool]string{false: "database", true: "text logs"}[texts], func(t *testing.T) {
			t.Parallel()
			test(t, &simnet.Archive{Live: true, TextLogs: texts})
		})
	}
}

func TestWhatSojuGotWhileBlabbrrWasStoppedArrivesOnceAndInOrder(t *testing.T) {
	inBothStores(t, func(t *testing.T, archive *simnet.Archive) {
		s := sojuThatKeeps(t, archive, nil)
		s.server.Say("zeph", "#lounge", "long before")
		s.server.Say("zeph", "silt", "before you came")
		s.start(t)
		s.catchesUp(t)
		s.server.Say("zeph", "#lounge", "hello")
		s.server.Say("zeph", "#lounge", "hello")
		s.reads(t, "#lounge", "hello", "hello")
		s.stop()

		s.server.Say("zeph", "#lounge", "hello")
		s.server.Say("wren", "#lounge", "silt: are you there?")
		s.server.Say("wren", "silt", "you missed this")
		s.server.Say("zeph", "silt", "and this")
		s.server.Notice("zeph", "silt", "a private notice")
		s.start(t)
		s.signsIn(t)
		s.server.Say("zeph", "#lounge", "hello")
		s.server.Say("wren", "silt", "back already")
		s.catchesUp(t)
		s.reads(t, "#lounge", "hello", "hello", "hello", "silt: are you there?", "hello")
		s.reads(t, "wren", "you missed this", "back already")
		s.reads(t, "zeph", "and this")
		s.reads(t, domain.ServerBufferName, "a private notice")
		if missed := s.room(t, "#lounge"); !missed[3].Highlight {
			t.Error("a missed mention is not marked as one")
		}
		buffers, err := s.b.reader.Buffers(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		for _, buffer := range buffers {
			if buffer.Name == "#lounge" && (buffer.Unread != 5 || buffer.Mentions != 1) {
				t.Errorf("%d unread and %d mentions", buffer.Unread, buffer.Mentions)
			}
		}
		s.stop()
		s.start(t)
		s.catchesUp(t)
		s.reads(t, "#lounge", "hello", "hello", "hello", "silt: are you there?", "hello")
		s.reads(t, domain.ServerBufferName, "a private notice")
	})
}

func TestWhatSojuGotDuringALostConnectionComesBeforeLiveChat(t *testing.T) {
	inBothStores(t, func(t *testing.T, archive *simnet.Archive) {
		s := sojuThatKeeps(t, archive, nil)
		s.start(t)
		s.catchesUp(t)
		var want []string
		for round := range 6 {
			s.server.DropConnections()
			for i := range 3 {
				want = append(want, fmt.Sprintf("round %d, missed %d", round, i))
				s.server.Say("zeph", "#lounge", want[len(want)-1])
			}
			s.signsIn(t)
			want = append(want, fmt.Sprintf("round %d, live", round))
			s.server.Say("zeph", "#lounge", want[len(want)-1])
			if round == 1 {
				s.catchesUp(t)
			}
		}
		s.catchesUp(t)
		got := textsOf(s.room(t, "#lounge"))
		slices.Sort(got)
		if slices.Sort(want); !slices.Equal(got, want) {
			t.Fatalf("got %q, want %q", got, want)
		}
	})
}

func TestSendingGoesOnWhileMissedMessagesArrive(t *testing.T) {
	s := sojuThatKeeps(t, &simnet.Archive{Live: true}, nil)
	s.start(t)
	s.catchesUp(t)
	s.server.Say("zeph", "silt", "hi")
	s.reads(t, "zeph", "hi")
	room, err := s.b.reader.BufferNamed(t.Context(), s.id, "zeph")
	if err != nil {
		t.Fatal(err)
	}
	s.stop()
	s.server.Say("zeph", "silt", "are you there?")
	s.server.HoldArchive()
	heard := make(chan string, 1)
	s.server.OnHeard(func(said simnet.Heard) {
		select {
		case heard <- said.Text:
		default:
		}
	})
	s.start(t)
	s.signsIn(t)
	sent := make(chan error, 1)
	go func() {
		_, err := s.b.Send(t.Context(), SendRequest{Buffer: room.ID, Text: "yes", ClientTag: "one"})
		select {
		case sent <- err:
		case <-t.Context().Done():
		}
	}()
	select {
	case text := <-heard:
		if text != "yes" {
			t.Fatalf("soju heard %q", text)
		}
	case <-time.After(waitLimit):
		t.Fatal("the message waited for soju")
	}
	holds(t, "the message to wait for its place", func() bool { _, held := s.state(t); return held > 0 })
	s.server.ReleaseArchive()
	if err := <-sent; err != nil {
		t.Fatal(err)
	}
	s.catchesUp(t)
	s.reads(t, "zeph", "hi", "are you there?", "yes")
}

func TestLiveChatGoesOnWhenSojuIsSlow(t *testing.T) {
	s := sojuThatKeeps(t, &simnet.Archive{Live: true}, nil)
	s.start(t)
	s.catchesUp(t)
	s.stop()
	s.server.Say("zeph", "#lounge", "missed")
	s.server.HoldArchive()
	s.start(t)
	s.signsIn(t)
	began := time.Now()
	s.server.Say("zeph", "#lounge", "live")
	s.reads(t, "#lounge", "live")
	if waited := time.Since(began); waited > holdLimit+time.Second {
		t.Errorf("a live message waited %s", waited)
	}
	s.server.ReleaseArchive()
	s.catchesUp(t)
	s.reads(t, "#lounge", "live", "missed")
}

func TestASojuThatFailsIsAskedAgainWithAGrowingWait(t *testing.T) {
	var asked atomic.Int64
	var broken atomic.Bool
	archive := &simnet.Archive{Live: true, Refuses: func([]string) string {
		asked.Add(1)
		if broken.Load() {
			return "Failed to retrieve targets"
		}
		return ""
	}}
	s := sojuThatKeeps(t, archive, nil)
	s.start(t)
	s.catchesUp(t)
	s.stop()
	s.server.Say("zeph", "#lounge", "missed")
	broken.Store(true)
	asked.Store(0)
	s.start(t)
	s.signsIn(t)
	for i := range 20 {
		s.server.Say("zeph", "#lounge", fmt.Sprint("live ", i))
		rest(t.Context(), 100*time.Millisecond)
	}
	if count := asked.Load(); count < 2 || count > 5 {
		t.Errorf("soju was asked %d times in two seconds", count)
	}
	if signIns := s.signIns.Load(); signIns > 10 {
		t.Errorf("%d sign-ins", signIns)
	}
	broken.Store(false)
	s.catchesUp(t)
	got := textsOf(s.room(t, "#lounge"))
	if len(got) != 21 || got[20] != "missed" {
		t.Fatalf("reads %q", got)
	}
}

func (s *awaySoju) signsIn(t *testing.T) {
	t.Helper()
	holds(t, "the sign-in", func() bool { return slices.Contains(s.server.Members("#lounge"), "silt") })
}

func (s *awaySoju) buffer(t *testing.T, name string) domain.Buffer {
	t.Helper()
	buffer, err := s.b.reader.BufferNamed(t.Context(), s.id, name)
	if err != nil {
		t.Fatal(err)
	}
	return buffer
}

func TestOnlyWhatWasMissedArrivesEvenWhenTheFirstLookFails(t *testing.T) {
	inBothStores(t, func(t *testing.T, archive *simnet.Archive) {
		s := sojuThatKeeps(t, archive, nil)
		before := time.Now().Add(-time.Hour)
		for i := range 5 {
			s.server.Keep("#lounge", simnet.Archived{At: before.Add(time.Duration(i) * time.Minute), Nick: "zeph", Text: fmt.Sprint("old ", i)})
			s.server.Keep("wren", simnet.Archived{At: before.Add(time.Duration(i) * time.Minute), Nick: "wren", Text: fmt.Sprint("old ", i)})
		}
		s.server.HoldArchive()
		s.start(t)
		s.signsIn(t)
		s.server.Say("zeph", "#lounge", "the first")
		s.reads(t, "#lounge", "the first")
		s.stop()
		s.server.Say("zeph", "#lounge", "missed")
		s.server.Say("wren", "silt", "missed too")
		s.server.ReleaseArchive()
		s.start(t)
		s.catchesUp(t)
		s.reads(t, "#lounge", "the first", "missed")
		s.reads(t, "wren", "missed too")
	})
}

func TestALongAbsenceArrivesInPagesBeforeLiveChat(t *testing.T) {
	inBothStores(t, func(t *testing.T, archive *simnet.Archive) {
		s := sojuThatKeeps(t, archive, nil)
		// A slow machine can need more than holdLimit for this many messages.
		s.options.SojuHold = waitLimit
		began := time.Now().Add(-2 * time.Hour).Truncate(time.Second)
		s.server.Keep("#lounge", simnet.Archived{At: began, Nick: "zeph", Text: "old"})
		s.start(t)
		s.catchesUp(t)
		s.stop()
		var want []string
		for i := range 2500 {
			want = append(want, fmt.Sprint("missed ", i))
			s.server.Keep("#lounge", simnet.Archived{At: began.Add(time.Duration(i+1) * time.Second), Nick: "zeph", Text: want[i]})
		}
		s.start(t)
		s.signsIn(t)
		s.server.Say("zeph", "#lounge", "live")
		s.catchesUp(t)
		s.reads(t, "#lounge", append(want, "live")...)
	})
}

func TestAClosedChatOpensForAMissedMessageAndADeletedOneStaysGone(t *testing.T) {
	s := sojuThatKeeps(t, &simnet.Archive{Live: true}, nil)
	s.server.Join("elm", "#lounge")
	s.start(t)
	s.catchesUp(t)
	for _, nick := range []string{"zeph", "wren", "elm"} {
		s.server.Say(nick, "silt", "first")
		s.reads(t, nick, "first")
	}
	if err := s.b.closeQuery(t.Context(), s.buffer(t, "zeph")); err != nil {
		t.Fatal(err)
	}
	for _, nick := range []string{"wren", "elm"} {
		if err := s.b.DeleteConversation(t.Context(), s.buffer(t, nick).ID); err != nil {
			t.Fatal(err)
		}
	}
	s.stop()
	s.server.Say("zeph", "silt", "missed")
	s.server.Say("wren", "silt", "missed")
	s.start(t)
	s.catchesUp(t)
	s.reads(t, "zeph", "first", "missed")
	s.reads(t, "wren", "missed")
	if s.buffer(t, "zeph").Closed {
		t.Error("the closed chat did not open")
	}
	if left := s.room(t, "elm"); len(left) > 0 {
		t.Errorf("the deleted chat came back with %q", textsOf(left))
	}
}

func TestWhatRetentionRemovedStaysGone(t *testing.T) {
	s := sojuThatKeeps(t, &simnet.Archive{Live: true}, nil)
	s.start(t)
	s.catchesUp(t)
	want := []string{"one", "two", "three", "four"}
	for _, text := range want {
		s.server.Say("zeph", "#lounge", text)
	}
	s.reads(t, "#lounge", want...)
	preview, err := s.b.PreviewRetention(t.Context(), history.RetentionChange{Rule: &history.Retention{Count: 1}})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.b.ConfirmRetention(t.Context(), preview.Confirmation); err != nil {
		t.Fatal(err)
	}
	for err = history.ErrStaleRetention; errors.Is(err, history.ErrStaleRetention); {
		err = s.b.expire(t.Context(), time.Now())
	}
	if err != nil {
		t.Fatal(err)
	}
	s.reads(t, "#lounge", "four")
	for range 2 {
		s.stop()
		s.start(t)
		s.catchesUp(t)
		s.reads(t, "#lounge", "four")
	}
}

func TestWhatLiveChatHidesStaysHiddenAfterAnAbsence(t *testing.T) {
	inBothStores(t, func(t *testing.T, archive *simnet.Archive) {
		archive.Blocked = []string{"rook"}
		s := sojuThatKeeps(t, archive, func(network *domain.NetworkConfig) {
			network.Ignored = []string{"*!*@finch.sim"}
			network.Invites = []domain.InviteCommand{{ID: "gate", Template: "wren invite silt ${secret:key}"}}
			network.Secrets.InviteSecrets = map[string]string{"key": "abc123"}
		})
		for _, nick := range []string{"rook", "finch"} {
			s.server.Join(nick, "#lounge")
		}
		asked := make(chan string, 10)
		s.server.OnHeard(func(said simnet.Heard) {
			select {
			case asked <- said.Text:
			default:
			}
		})
		invited := func() {
			t.Helper()
			select {
			case text := <-asked:
				if text != "invite silt abc123" {
					t.Fatalf("soju heard %q", text)
				}
			case <-time.After(waitLimit):
				t.Fatal("no invite command")
			}
		}
		s.start(t)
		invited()
		s.catchesUp(t)
		s.stop()
		for _, nick := range []string{"rook", "finch", "zeph"} {
			s.server.Say(nick, "#lounge", "hello from "+nick)
			s.server.Say(nick, "silt", "psst")
		}
		s.start(t)
		invited()
		s.catchesUp(t)
		s.reads(t, "#lounge", "hello from zeph")
		s.reads(t, "zeph", "psst")
		if _, err := perform(t.Context(), s.b, func(context.Context) (struct{}, error) {
			s.b.networks[s.id].session.Stop()
			return struct{}{}, nil
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.b.EditNetwork(t.Context(), s.id, NetworkEdit{Name: "sim", Address: s.network.Address, Nick: "silt", Account: s.network.Account, Invites: []InviteEdit{}}); err != nil {
			t.Fatal(err)
		}
		s.stop()
		s.start(t)
		s.catchesUp(t)
		for _, name := range []string{"wren", "rook", "finch"} {
			if got := s.room(t, name); len(got) > 0 {
				t.Errorf("%s shows %q", name, textsOf(got))
			}
		}
	})
}

func TestASojuWithoutHistoryIsNeverAsked(t *testing.T) {
	for name, change := range map[string]func(*domain.NetworkConfig){"memory store": nil, "no soju": func(network *domain.NetworkConfig) { network.Account = "" }} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := sojuThatKeeps(t, nil, change)
			for range 3 {
				s.start(t)
				s.signsIn(t)
				s.server.Say("zeph", "#lounge", "hello")
				holds(t, "a message", func() bool { return len(s.room(t, "#lounge")) > 0 })
				s.server.DropConnections()
				s.server.Say("zeph", "#lounge", "missed")
				s.signsIn(t)
				s.server.Say("zeph", "#lounge", "back")
				holds(t, "live chat", func() bool { return slices.Contains(textsOf(s.room(t, "#lounge")), "back") })
				if _, held := s.state(t); held > 0 {
					t.Error("live chat is held")
				}
				if _, err := s.b.reader.SojuMark(t.Context(), s.id); !errors.Is(err, history.ErrNotFound) {
					t.Errorf("the network has a mark: %v", err)
				}
				s.stop()
			}
			if signIns := s.signIns.Load(); signIns > 6 {
				t.Errorf("%d sign-ins for 6 connections", signIns)
			}
		})
	}
}

func (s *awaySoju) do(t *testing.T, work func(*catchUp)) {
	t.Helper()
	if _, err := perform(t.Context(), s.b, func(context.Context) (struct{}, error) {
		work(s.b.networks[s.id].catchUp)
		return struct{}{}, nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestWhatSojuRepeatsWithoutAHoldShowsOnce(t *testing.T) {
	s := sojuThatKeeps(t, &simnet.Archive{Live: true}, nil)
	s.start(t)
	s.catchesUp(t)
	s.server.Say("zeph", "#lounge", "one")
	s.server.Say("zeph", "#lounge", "two")
	s.reads(t, "#lounge", "one", "two")
	var sink networkSink
	s.do(t, func(c *catchUp) {
		sink = networkSink{bouncer: s.b, ctx: t.Context(), id: s.id, generation: s.b.networks[s.id].generation, catchUp: c}
	})
	saved := s.room(t, "#lounge")
	later := time.UnixMilli(int64(saved[1].Time)).Add(time.Millisecond)
	for _, line := range []ircconn.Line{
		{Text: "one", Time: time.UnixMilli(int64(saved[0].Time)), MsgID: saved[0].MsgID, Repeated: true},
		{Text: "two", Time: time.UnixMilli(int64(saved[1].Time)), MsgID: saved[1].MsgID, Repeated: true},
		{Text: "two", Time: later, MsgID: "another", Repeated: true},
		{Text: "live", Time: later, MsgID: "live"},
	} {
		line.Kind, line.Target, line.Nick = domain.KindMessage, "#lounge", "zeph"
		sink.Line(line)
	}
	s.reads(t, "#lounge", "one", "two", "two", "live")
}

func TestAMessageThatCouldNotBeSavedIsFetched(t *testing.T) {
	s := sojuThatKeeps(t, &simnet.Archive{Live: true}, nil)
	s.start(t)
	s.catchesUp(t)
	s.server.Say("zeph", "#lounge", "one")
	s.reads(t, "#lounge", "one")
	s.server.Keep("#lounge", simnet.Archived{At: time.Now(), Nick: "zeph", Text: "refused"})
	s.do(t, func(c *catchUp) {
		refused := loungeLine("refused", time.Now())
		s.b.sent(s.id, &refused, false)
		if c.current {
			t.Error("the network still counts as caught up")
		}
	})
	s.catchesUp(t)
	s.reads(t, "#lounge", "one", "refused")
}

func (s *awaySoju) refuses(t *testing.T, text string) {
	t.Helper()
	backlogtest.Alter(t, s.path, `CREATE TRIGGER refuse BEFORE INSERT ON message_log WHEN new.text='`+text+`' BEGIN SELECT RAISE(ABORT,'no room'); END`)
}

func TestAChatWaitsForItsMessageThatCouldNotBeSaved(t *testing.T) {
	inBothStores(t, func(t *testing.T, archive *simnet.Archive) {
		s := sojuThatKeeps(t, archive, nil)
		s.start(t)
		s.catchesUp(t)
		s.refuses(t, "refused")
		s.server.HoldArchive()
		s.server.Say("zeph", "#lounge", "refused")
		holds(t, "the failed save", func() bool { caught, _ := s.state(t); return !caught })
		backlogtest.Alter(t, s.path, `DROP TRIGGER refuse`)
		s.server.Say("zeph", "#lounge", "later")
		s.server.Say("wren", "silt", "another chat")
		s.reads(t, "wren", "another chat")
		if _, held := s.state(t); held != 1 {
			t.Errorf("%d messages are held", held)
		}
		s.server.ReleaseArchive()
		s.catchesUp(t)
		s.reads(t, "#lounge", "refused", "later")
	})
}

func TestAChatWaitsWhileItsMessageIsRefusedAgain(t *testing.T) {
	s := sojuThatKeeps(t, &simnet.Archive{Live: true}, nil)
	s.start(t)
	s.catchesUp(t)
	s.refuses(t, "refused")
	s.server.Say("zeph", "#lounge", "refused")
	holds(t, "the failed save", func() bool { caught, _ := s.state(t); return !caught })
	s.server.Say("zeph", "#lounge", "later")
	holds(t, "a second look", func() bool { return s.b.ingestStats.failures.Load() > 2 })
	if said := textsOf(s.room(t, "#lounge")); len(said) > 0 {
		t.Errorf("%q did not wait", said)
	}
	backlogtest.Alter(t, s.path, `DROP TRIGGER refuse`)
	s.reads(t, "#lounge", "refused", "later")
}

func TestMessagesSavedTogetherWaitForTheOneThatWasRefused(t *testing.T) {
	s := sojuThatKeeps(t, &simnet.Archive{Live: true}, nil)
	s.start(t)
	s.catchesUp(t)
	s.refuses(t, "refused")
	s.server.HoldArchive()
	at := time.Now()
	settled := make(map[string]int)
	s.do(t, func(c *catchUp) {
		for i, text := range []string{"before", "refused", "later", "elsewhere"} {
			line := loungeLine(text, at.Add(time.Duration(i)*time.Millisecond))
			line.MsgID = text
			if text == "elsewhere" {
				line.Target, line.Nick = "wren", "wren"
			} else {
				s.server.Keep("#lounge", simnet.Archived{At: line.Time, Nick: "zeph", Text: text, MsgID: text})
			}
			line.Settled = func(bool) { settled[text]++ }
			c.follow(&line)
			s.receives(line)
		}
		s.b.intake.flush()
	})
	s.reads(t, "wren", "elsewhere")
	s.reads(t, "#lounge", "before")
	backlogtest.Alter(t, s.path, `DROP TRIGGER refuse`)
	s.server.ReleaseArchive()
	s.reads(t, "#lounge", "before", "refused", "later")
	s.do(t, func(*catchUp) {
		if want := map[string]int{"before": 1, "refused": 1, "later": 1, "elsewhere": 1}; !maps.Equal(settled, want) {
			t.Errorf("the messages were settled %v times", settled)
		}
	})
}

func TestMissedMessagesWaitForTheOneThatWasRefused(t *testing.T) {
	for _, forever := range []bool{false, true} {
		t.Run(fmt.Sprint("refused forever ", forever), func(t *testing.T) {
			inBothStores(t, func(t *testing.T, archive *simnet.Archive) {
				s := sojuThatKeeps(t, archive, nil)
				s.start(t)
				s.catchesUp(t)
				s.server.Say("zeph", "#lounge", "seen")
				s.reads(t, "#lounge", "seen")
				s.stop()
				at := time.Now().Truncate(time.Second).Add(time.Second)
				for _, text := range []string{"before", "refused", "ok", "ok"} {
					s.server.Keep("#lounge", simnet.Archived{At: at, Nick: "zeph", Text: text})
				}
				s.server.Keep("wren", simnet.Archived{At: at, Nick: "wren", Text: "elsewhere"})
				s.refuses(t, "refused")
				began := time.Now()
				s.start(t)
				holds(t, "a second look", func() bool { return s.b.ingestStats.failures.Load() > 2 })
				if time.Since(began) < holdLimit/2 {
					s.reads(t, "#lounge", "seen", "before")
				}
				if forever {
					s.reads(t, "#lounge", "seen", "before", "ok", "ok")
					if waited := time.Since(began); waited > 2*holdLimit+waitLimit/10 {
						t.Errorf("the other messages waited %s", waited)
					}
					return
				}
				backlogtest.Alter(t, s.path, `DROP TRIGGER refuse`)
				s.catchesUp(t)
				s.reads(t, "#lounge", "seen", "before", "refused", "ok", "ok")
				s.reads(t, "wren", "elsewhere")
			})
		})
	}
}

func TestALostConnectionKeepsTheOrderBehindARefusedMessage(t *testing.T) {
	inBothStores(t, func(t *testing.T, archive *simnet.Archive) {
		s := sojuThatKeeps(t, archive, nil)
		s.start(t)
		s.catchesUp(t)
		s.refuses(t, "first")
		s.server.Say("wren", "silt", "first")
		holds(t, "the failed save", func() bool { return s.b.ingestStats.failures.Load() > 0 })
		s.server.Say("wren", "silt", "second")
		s.server.Say("zeph", "#lounge", "elsewhere")
		s.reads(t, "#lounge", "elsewhere")
		s.server.HoldArchive()
		var before uint64
		s.do(t, func(c *catchUp) { before = c.registration })
		s.server.DropConnections()
		holds(t, "another sign-in", func() (again bool) {
			s.do(t, func(c *catchUp) { again = c.registration != before && c.hold != nil })
			return again
		})
		// soju sends again what has no receipt.
		repeats := slices.Clone(s.archive.Chats["wren"])
		s.do(t, func(c *catchUp) {
			for _, said := range repeats {
				line := ircconn.Line{Kind: domain.KindMessage, Nick: "wren", Target: "wren", Text: said.Text, MsgID: said.MsgID, Time: said.At, Repeated: true}
				c.follow(&line)
				if archive.TextLogs {
					line.Time, line.MsgID = said.At.Truncate(time.Second), ""
				}
				s.receives(line)
			}
		})
		failures := s.b.ingestStats.failures.Load()
		s.server.ReleaseArchive()
		holds(t, "a look that fails", func() bool { return s.b.ingestStats.failures.Load() > failures })
		s.do(t, func(c *catchUp) {
			if c.hold == nil {
				t.Error("nothing is held any more")
			}
		})
		if said := textsOf(s.room(t, "wren")); len(said) > 0 {
			t.Errorf("%q did not wait", said)
		}
		backlogtest.Alter(t, s.path, `DROP TRIGGER refuse`)
		s.catchesUp(t)
		s.reads(t, "wren", "first", "second")
		s.reads(t, "#lounge", "elsewhere")
	})
}

func TestWhatWasLetGoWaitsForTheOneThatWasRefused(t *testing.T) {
	for _, test := range []struct{ repeated, answered bool }{{false, false}, {true, false}, {false, true}, {true, true}} {
		t.Run(fmt.Sprintf("repeated %t, after the answer %t", test.repeated, test.answered), func(t *testing.T) {
			t.Parallel()
			s := sojuThatKeeps(t, &simnet.Archive{Live: true}, nil)
			s.start(t)
			s.catchesUp(t)
			s.server.HoldArchive()
			var before uint64
			s.do(t, func(c *catchUp) { before = c.registration })
			s.server.DropConnections()
			holds(t, "another sign-in", func() (again bool) {
				s.do(t, func(c *catchUp) { again = c.registration != before && c.hold != nil })
				return again
			})
			s.refuses(t, "first")
			at := time.Now()
			said := func(text string) simnet.Archived {
				return simnet.Archived{At: at.Add(time.Duration(len(text)) * time.Millisecond), Nick: "zeph", Text: text, MsgID: text}
			}
			hears := func(repeated bool, texts ...string) {
				t.Helper()
				s.do(t, func(c *catchUp) {
					for _, text := range texts {
						line := loungeLine(text, said(text).At)
						line.MsgID, line.Repeated = text, repeated
						c.follow(&line)
						s.receives(line)
					}
				})
			}
			keeps := func(texts ...string) {
				for _, text := range texts {
					s.server.Keep("#lounge", said(text))
				}
			}
			if !test.answered {
				keeps("first", "second")
			}
			hears(test.repeated, "first", "second")
			failures := s.b.ingestStats.failures.Load
			s.server.ReleaseArchive()
			holds(t, "the failed save", func() bool { return failures() > 0 })
			hears(false, "retry gap")
			if test.answered {
				keeps("first", "second")
			}
			keeps("retry gap")
			seen := failures()
			holds(t, "another look", func() bool { return failures() > seen })
			if said := textsOf(s.room(t, "#lounge")); len(said) > 0 {
				t.Errorf("%q did not wait", said)
			}
			s.server.Say("wren", "silt", "another chat")
			s.reads(t, "wren", "another chat")
			backlogtest.Alter(t, s.path, `DROP TRIGGER refuse`)
			s.catchesUp(t)
			s.reads(t, "#lounge", "first", "second", "retry gap")
		})
	}
}

func TestAChatWaitsAgainWhenWhatItLetGoIsRefused(t *testing.T) {
	s := sojuThatKeeps(t, &simnet.Archive{Live: true}, nil)
	s.start(t)
	s.catchesUp(t)
	s.refuses(t, "first")
	s.server.HoldArchive()
	s.server.Say("zeph", "#lounge", "first")
	holds(t, "the failed save", func() bool { caught, _ := s.state(t); return !caught })
	backlogtest.Alter(t, s.path, `DROP TRIGGER refuse`)
	s.refuses(t, "second")
	at := time.Now().Add(5 * time.Millisecond)
	hears := func(text string, at time.Time, settled func(bool)) {
		t.Helper()
		s.do(t, func(c *catchUp) {
			line := loungeLine(text, at)
			line.MsgID, line.Settled = text, settled
			c.follow(&line)
			s.receives(line)
		})
	}
	refused := make(chan struct{})
	hears("second", at, func(bool) {
		for i, text := range []string{"second", "third"} {
			s.server.Keep("#lounge", simnet.Archived{At: at.Add(time.Duration(i) * time.Millisecond), Nick: "zeph", Text: text, MsgID: text})
		}
		close(refused)
	})
	s.server.ReleaseArchive()
	<-refused
	hears("third", at.Add(time.Millisecond), nil)
	if _, held := s.state(t); held != 1 {
		t.Errorf("%d messages are held", held)
	}
	s.reads(t, "#lounge", "first")
	backlogtest.Alter(t, s.path, `DROP TRIGGER refuse`)
	s.catchesUp(t)
	s.reads(t, "#lounge", "first", "second", "third")
}

func TestAChatGoesOnWhenItsMessageCanNeverBeSaved(t *testing.T) {
	s := sojuThatKeeps(t, &simnet.Archive{Live: true}, nil)
	s.start(t)
	s.catchesUp(t)
	s.refuses(t, "refused")
	began := time.Now()
	s.server.Say("zeph", "#lounge", "refused")
	holds(t, "the failed save", func() bool { caught, _ := s.state(t); return !caught })
	s.server.Say("zeph", "#lounge", "one")
	s.reads(t, "#lounge", "one")
	if waited := time.Since(began); waited > holdLimit+holdLimit/2 {
		t.Errorf("a live message waited %s", waited)
	}
	began = time.Now()
	s.server.Say("zeph", "#lounge", "refused")
	s.server.Say("zeph", "#lounge", "two")
	s.reads(t, "#lounge", "one", "two")
	if waited := time.Since(began); waited > holdLimit/2 {
		t.Errorf("a live message waited %s after the hold", waited)
	}
}

func TestManyLostConnectionsAskSojuOneAtATime(t *testing.T) {
	s := sojuThatKeeps(t, &simnet.Archive{Live: true}, nil)
	s.start(t)
	s.catchesUp(t)
	before := s.signIns.Load()
	var want []string
	drops := int64(25)
	for i := range drops {
		s.server.DropConnections()
		want = append(want, fmt.Sprint("missed ", i))
		s.server.Say("zeph", "#lounge", want[i])
		s.signsIn(t)
	}
	if looks := s.signIns.Load() - before - drops; looks > 6 {
		t.Errorf("soju was asked %d times", looks)
	}
	s.catchesUp(t)
	got := textsOf(s.room(t, "#lounge"))
	slices.Sort(got)
	if slices.Sort(want); !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestOldMessagesWaitForTheMissedOnes(t *testing.T) {
	inBothStores(t, func(t *testing.T, archive *simnet.Archive) {
		s := sojuThatKeeps(t, archive, nil)
		moment := time.Now().Add(-time.Hour).Truncate(time.Second)
		s.server.Keep("#lounge", simnet.Archived{At: moment, Nick: "zeph", Text: "ok"})
		s.start(t)
		s.catchesUp(t)
		s.server.Keep("#lounge", simnet.Archived{At: moment, Nick: "zeph", Text: "ok"})
		s.do(t, func(c *catchUp) { c.behind() })
		before := s.signIns.Load()
		if _, err := s.b.BringOldMessages(t.Context(), s.id); err != nil {
			t.Fatal(err)
		}
		done := func() bool {
			job, err := s.b.reader.SojuJob(t.Context(), s.id)
			if err != nil {
				t.Fatal(err)
			}
			return job.State == domain.SojuDone
		}
		rest(t.Context(), 300*time.Millisecond)
		if done() || len(s.room(t, "#lounge")) > 0 {
			t.Error("the old messages did not wait")
		}
		if s.signIns.Load() != before {
			t.Error("the import took a connection that the catch-up can need")
		}
		s.do(t, func(c *catchUp) { c.start() })
		holds(t, "the old messages", done)
		s.reads(t, "#lounge", "ok", "ok")
		s.stop()
		s.server.Say("zeph", "#lounge", "missed")
		s.start(t)
		s.catchesUp(t)
		s.reads(t, "#lounge", "ok", "ok", "missed")
	})
}

func TestAnImportThatWaitedTooLongSaysWhatForAndGoesOnLater(t *testing.T) {
	s := sojuThatKeeps(t, &simnet.Archive{Live: true}, nil)
	s.options.SojuPatience = time.Second
	s.server.Keep("#lounge", simnet.Archived{At: time.Now().Add(-time.Hour), Nick: "zeph", Text: "old"})
	s.start(t)
	s.catchesUp(t)
	s.do(t, func(c *catchUp) { c.behind() })
	ends := func(state domain.SojuState) domain.SojuJob {
		t.Helper()
		if _, err := s.b.BringOldMessages(t.Context(), s.id); err != nil {
			t.Fatal(err)
		}
		var job domain.SojuJob
		holds(t, "the import to be "+string(state), func() bool {
			var err error
			if job, err = s.b.reader.SojuJob(t.Context(), s.id); err != nil {
				t.Fatal(err)
			}
			return job.State == state
		})
		return job
	}
	if job := ends(domain.SojuFailed); !strings.Contains(job.Reason, "still catching up with soju") {
		t.Errorf("the import ended with %q", job.Reason)
	}
	s.do(t, func(c *catchUp) { c.start() })
	s.catchesUp(t)
	ends(domain.SojuDone)
	s.reads(t, "#lounge", "old")
}

func TestAnImportNamesTheChatThatSojuCannotRead(t *testing.T) {
	var unreadable atomic.Bool
	archive := &simnet.Archive{Live: true, TextLogs: true, Refuses: func(request []string) string {
		if unreadable.Load() && slices.Contains(request, "#quiet") {
			return "Failed to retrieve messages"
		}
		return ""
	}}
	s := sojuThatKeeps(t, archive, func(config *domain.NetworkConfig) {
		config.Channels = append(config.Channels, domain.ChannelConfig{Name: "#quiet"})
	})
	s.options.SojuPatience = time.Second
	s.server.Join("zeph", "#quiet")
	s.start(t)
	s.catchesUp(t)
	s.server.Say("zeph", "#quiet", "first")
	s.reads(t, "#quiet", "first")
	s.stop()
	s.server.Say("zeph", "#quiet", "missed")
	unreadable.Store(true)
	s.start(t)
	s.signsIn(t)
	if _, err := s.b.BringOldMessages(t.Context(), s.id); err != nil {
		t.Fatal(err)
	}
	job := func(state domain.SojuState) (job domain.SojuJob) {
		t.Helper()
		holds(t, "the import to be "+string(state), func() (is bool) {
			var err error
			if job, err = s.b.reader.SojuJob(t.Context(), s.id); err != nil {
				t.Fatal(err)
			}
			return job.State == state
		})
		return job
	}
	if asking := job(domain.SojuFetching); asking.Chats != 0 {
		t.Errorf("while it waits, the import knows of %d chats", asking.Chats)
	}
	if failed := job(domain.SojuFailed); !strings.Contains(failed.Reason, "could not read the missed messages from #quiet, so blabbrr is still catching up. Check soju’s server logs and try again.") {
		t.Errorf("the import ended with %q", failed.Reason)
	}
	unreadable.Store(false)
	s.catchesUp(t)
	if _, err := s.b.BringOldMessages(t.Context(), s.id); err != nil {
		t.Fatal(err)
	}
	job(domain.SojuDone)
	s.reads(t, "#quiet", "first", "missed")
}

func TestAnImportNamesNoChatThatSojuCanReadAgain(t *testing.T) {
	var refused atomic.Bool
	archive := &simnet.Archive{Live: true, TextLogs: true}
	s := sojuThatKeeps(t, archive, func(config *domain.NetworkConfig) {
		config.Channels = append(config.Channels, domain.ChannelConfig{Name: "#quiet"})
	})
	archive.Refuses = func(request []string) string {
		if !slices.Contains(request, "#quiet") {
			return ""
		}
		if refused.CompareAndSwap(true, false) {
			return "Failed to retrieve messages"
		}
		return ""
	}
	s.options.SojuPatience = 2 * time.Second
	s.server.Join("zeph", "#quiet")
	s.start(t)
	s.catchesUp(t)
	s.server.Say("zeph", "#quiet", "first")
	s.reads(t, "#quiet", "first")
	s.stop()
	s.server.Say("zeph", "#quiet", "missed")
	refused.Store(true)
	s.start(t)
	s.signsIn(t)
	holds(t, "soju to refuse the chat", func() bool { return !refused.Load() })
	s.server.HoldArchive()
	if err := s.b.awaitCatchUp(t.Context(), s.id, s.registration(t)); !errors.Is(err, errCatchingUp) || errors.As(err, new(*ircconn.UnreadError)) {
		t.Errorf("the import ended with %v", err)
	}
	s.server.ReleaseArchive()
	s.catchesUp(t)
	s.reads(t, "#quiet", "first", "missed")
}

func TestAnImportIntoANewNetworkNamesTheChatThatSojuCannotRead(t *testing.T) {
	var unreadable atomic.Bool
	unreadable.Store(true)
	archive := &simnet.Archive{Live: true, TextLogs: true, Refuses: func(request []string) string {
		if unreadable.Load() && slices.Contains(request, "#quiet") {
			return "Failed to retrieve messages"
		}
		return ""
	}}
	s := sojuThatKeeps(t, archive, nil)
	s.options.SojuPatience = time.Second
	s.server.Keep("#quiet", simnet.Archived{At: time.Now().Add(-time.Minute), Nick: "zeph", Text: "old"})
	s.start(t)
	s.signsIn(t)
	if err := s.b.awaitCatchUp(t.Context(), s.id, s.registration(t)); !errors.Is(err, errCatchingUp) || !strings.Contains((&sojuImport{}).because(err), "could not read the missed messages from #quiet, so blabbrr is still catching up. Check soju’s server logs and try again.") {
		t.Errorf("the import ended with %v", err)
	}
	unreadable.Store(false)
	s.catchesUp(t)
	s.do(t, func(c *catchUp) {
		if problem := c.problem.Load(); problem != nil {
			t.Errorf("after the look, the problem is still %v", *problem)
		}
	})
}

func (w *sojuImport) because(err error) string {
	_, reason, _ := w.ending(err)
	return reason
}

func TestAnImportWaitsAgainAfterANewSignIn(t *testing.T) {
	s := sojuThatKeeps(t, &simnet.Archive{Live: true}, nil)
	s.server.HoldArchive()
	s.start(t)
	s.signsIn(t)
	registration := s.registration(t)
	var waiting errgroup.Group
	waiting.Go(func() error { return s.b.awaitCatchUp(t.Context(), s.id, registration) })
	rest(t.Context(), 100*time.Millisecond)
	s.connects(t, false)
	if err := waiting.Wait(); !errors.Is(err, ircconn.ErrOffline) {
		t.Errorf("the wait ended with %v", err)
	}
	s.server.ReleaseArchive()
}

func (s *awaySoju) registration(t *testing.T) (registration uint64) {
	t.Helper()
	s.do(t, func(c *catchUp) { registration = c.registration })
	return registration
}

func TestOlderMessagesFromTheSecondOfTheFirstLiveOneStayOut(t *testing.T) {
	s := sojuThatKeeps(t, &simnet.Archive{Live: true, TextLogs: true}, nil)
	s.server.HoldArchive()
	s.start(t)
	s.signsIn(t)
	rest(t.Context(), time.Until(time.Now().Truncate(time.Second).Add(time.Second)))
	second := time.Now().Truncate(time.Second)
	for _, text := range []string{"one", "two", "three"} {
		for _, chat := range []string{"#lounge", "wren"} {
			s.server.Keep(chat, simnet.Archived{At: second, Nick: "wren", Text: text})
		}
	}
	s.server.Say("wren", "#lounge", "two")
	s.server.Say("wren", "#lounge", "live")
	s.reads(t, "#lounge", "two", "live")
	rest(t.Context(), time.Until(second.Add(time.Second)))
	s.server.Say("wren", "silt", "the first")
	s.reads(t, "wren", "the first")
	s.stop()
	s.server.Say("wren", "#lounge", "missed")
	s.server.ReleaseArchive()
	s.start(t)
	s.catchesUp(t)
	s.reads(t, "#lounge", "two", "live", "missed")
	s.reads(t, "wren", "the first")
}

func TestTheSameWordsFromTheSecondOfTheMarkAreNotLost(t *testing.T) {
	s := sojuThatKeeps(t, &simnet.Archive{Live: true, TextLogs: true}, nil)
	moment := time.Now().Add(-time.Hour).Truncate(time.Second)
	keep := func(texts ...string) {
		for _, text := range texts {
			s.server.Keep("#lounge", simnet.Archived{At: moment, Nick: "zeph", Text: text})
		}
	}
	keep("ok", "old", "ok")
	s.start(t)
	s.catchesUp(t)
	for _, step := range []struct{ missed, want []string }{
		{[]string{"ok", "new"}, []string{"ok", "new"}},
		{[]string{"new", "ok"}, []string{"ok", "new", "new", "ok"}},
	} {
		s.stop()
		keep(step.missed...)
		s.start(t)
		s.catchesUp(t)
		s.reads(t, "#lounge", step.want...)
	}
}

func TestAnEqualMessageThatArrivesMeanwhileAsksForAnotherLook(t *testing.T) {
	at := time.Now().Truncate(time.Second)
	line := func(text string) ircconn.Line {
		return ircconn.Line{Kind: domain.KindMessage, Target: "#lounge", Nick: "zeph", Text: text, Time: at}
	}
	first, later := line("ok"), line("ok")
	held := []heldEntry{{operation: operation{line: &first}}, {operation: operation{line: &later}, number: 1}}
	for _, test := range []struct {
		page []string
		sure bool
	}{{[]string{"ok", "ok"}, false}, {[]string{"missed", "ok"}, true}} {
		copies := new(history.Copies)
		var lines []ircconn.Line
		for _, entry := range held {
			copies.Hold(said(*entry.line))
		}
		for _, text := range test.page {
			lines = append(lines, line(text))
		}
		if _, sure := new(catchUp).compare(copies, lines, 0, held, missedPage{number: 1}); sure != test.sure {
			t.Errorf("%q is sure: %v", test.page, sure)
		}
	}
}

func TestMissedChatsAfterAThousandFromOneMomentArrive(t *testing.T) {
	s := sojuThatKeeps(t, &simnet.Archive{Live: true}, nil)
	moment := time.Now().Add(-time.Hour)
	s.server.Keep("#lounge", simnet.Archived{At: moment, Nick: "zeph", Text: "old"})
	s.start(t)
	s.catchesUp(t)
	s.stop()
	for i := range 1000 {
		s.server.Keep(fmt.Sprint("friend", i), simnet.Archived{At: moment, Nick: "zeph", Command: "TOPIC", Text: "no message"})
	}
	s.server.Say("zeph", "#lounge", "missed")
	s.start(t)
	s.catchesUp(t)
	s.reads(t, "#lounge", "missed")
}

func TestTheLogSaysOnceThatSojuCannotNameEveryChat(t *testing.T) {
	for _, tied := range []int{999, 1100} {
		t.Run(strconv.Itoa(tied), func(t *testing.T) {
			t.Parallel()
			s := sojuThatKeeps(t, &simnet.Archive{Live: true, TextLogs: true}, nil)
			var logged bytes.Buffer
			s.log = zerolog.New(zerolog.SyncWriter(&logged)).Level(zerolog.WarnLevel)
			moment := time.Now().Add(-time.Hour)
			s.server.Keep("#lounge", simnet.Archived{At: moment, Nick: "zeph", Text: "old"})
			s.start(t)
			s.catchesUp(t)
			s.stop()
			for i := range tied {
				s.server.Keep(fmt.Sprint("friend", i), simnet.Archived{At: moment, Nick: "zeph", Command: "TOPIC", Text: "no message"})
			}
			s.server.Say("zeph", "#lounge", "missed")
			s.start(t)
			s.catchesUp(t)
			s.reads(t, "#lounge", "missed")
			s.stop()
			want := 0
			if tied > 1000 {
				want = 1
			}
			if got := strings.Count(logged.String(), "in more chats than it lists"); got != want || strings.Contains(logged.String(), "friend") {
				t.Errorf("the log has %d warnings, want %d:\n%s", got, want, logged.String())
			}
		})
	}
}

func TestYourOwnMissedMessageKeepsItsWords(t *testing.T) {
	s := sojuThatKeeps(t, &simnet.Archive{Live: true}, nil)
	s.start(t)
	s.catchesUp(t)
	s.stop()
	s.server.Keep("#lounge", simnet.Archived{At: time.Now(), Nick: "silt", Text: "release 2.0 is ready"})
	s.start(t)
	s.catchesUp(t)
	s.reads(t, "#lounge", "release 2.0 is ready")
}

func TestAHiddenMessageHidesNoOther(t *testing.T) {
	s := sojuThatKeeps(t, &simnet.Archive{Live: true, TextLogs: true}, nil)
	s.start(t)
	s.catchesUp(t)
	moment := time.Now().Truncate(time.Second)
	s.do(t, func(c *catchUp) {
		c.hides("wren", history.HiddenMessage{At: domain.UnixMilli(moment.UnixMilli()), Length: len("a secret")})
	})
	s.stop()
	s.server.Keep("wren", simnet.Archived{At: moment, Nick: "silt", Text: "a secret"})
	s.server.Keep("wren", simnet.Archived{At: moment, Nick: "silt", Text: "hello wren"})
	s.start(t)
	s.catchesUp(t)
	s.reads(t, "wren", "hello wren")
}

func TestADeletedChatStaysGoneUnderTheNameOfItsLog(t *testing.T) {
	s := sojuThatKeeps(t, &simnet.Archive{Live: true, TextLogs: true}, nil)
	s.start(t)
	s.catchesUp(t)
	moment := time.Now()
	s.server.Say("zeph", "#lounge", "one")
	s.reads(t, "#lounge", "one")
	s.do(t, func(c *catchUp) { c.forget("#a/b", history.SojuDeletion{}) })
	s.stop()
	s.server.Keep("#a-b", simnet.Archived{At: moment, Nick: "zeph", Text: "deleted"})
	s.start(t)
	s.catchesUp(t)
	if left := s.room(t, "#a-b"); len(left) > 0 {
		t.Errorf("the deleted chat came back with %q", textsOf(left))
	}
}

func loungeLine(text string, at time.Time) ircconn.Line {
	return ircconn.Line{Kind: domain.KindMessage, Target: "#lounge", Nick: "zeph", Text: text, Time: at}
}

func TestAMessageThatCouldNotBeSavedBeforeTheFirstLookIsFetched(t *testing.T) {
	inBothStores(t, func(t *testing.T, archive *simnet.Archive) {
		for _, before := range [][]string{nil, {"one"}} {
			s := sojuThatKeeps(t, &simnet.Archive{Live: true, TextLogs: archive.TextLogs}, nil)
			s.server.Keep("wren", simnet.Archived{At: time.Now().Add(-time.Hour), Nick: "wren", Text: "old"})
			s.server.HoldArchive()
			s.start(t)
			s.signsIn(t)
			for _, text := range before {
				s.server.Say("zeph", "#lounge", text)
			}
			s.reads(t, "#lounge", before...)
			at := time.Now()
			if archive.TextLogs {
				at = at.Truncate(time.Second)
			}
			s.server.Keep("#lounge", simnet.Archived{At: at, Nick: "zeph", Text: "refused"})
			s.do(t, func(*catchUp) {
				refused := loungeLine("refused", at)
				s.b.sent(s.id, &refused, false)
			})
			s.server.ReleaseArchive()
			s.catchesUp(t)
			s.reads(t, "#lounge", append(before, "refused")...)
			s.reads(t, "wren")
		}
	})
}

func TestYourOwnMessageMovesTheMark(t *testing.T) {
	s := sojuThatKeeps(t, &simnet.Archive{Live: true}, nil)
	s.server.HoldArchive()
	s.start(t)
	s.signsIn(t)
	send := func(room, text string) {
		t.Helper()
		if _, err := s.b.Send(t.Context(), SendRequest{Buffer: s.buffer(t, room).ID, Text: text, ClientTag: text}); err != nil {
			t.Fatal(err)
		}
	}
	send("#lounge", "first")
	s.stop()
	s.server.Say("zeph", "#lounge", "missed")
	s.server.ReleaseArchive()
	s.start(t)
	s.catchesUp(t)
	s.reads(t, "#lounge", "first", "missed")

	s.server.Say("zeph", "silt", "hi")
	s.reads(t, "zeph", "hi")
	send("zeph", "bye")
	if err := s.b.DeleteConversation(t.Context(), s.buffer(t, "zeph").ID); err != nil {
		t.Fatal(err)
	}
	s.stop()
	s.start(t)
	s.catchesUp(t)
	if left := s.room(t, "zeph"); len(left) > 0 {
		t.Errorf("the deleted chat came back with %q", textsOf(left))
	}
}

func TestStoppingLetsHeldMessagesGoInTime(t *testing.T) {
	s := sojuThatKeeps(t, &simnet.Archive{Live: true}, nil)
	s.start(t)
	s.catchesUp(t)
	s.stop()
	s.server.Say("zeph", "#lounge", "missed")
	s.server.HoldArchive()
	s.start(t)
	s.signsIn(t)
	s.server.Say("zeph", "#lounge", "live")
	holds(t, "the message to be held", func() bool { _, held := s.state(t); return held > 0 })
	began := time.Now()
	s.stop()
	if took := time.Since(began); took >= sojuGoodbye {
		t.Errorf("stopping took %s", took)
	}
	s.server.ReleaseArchive()
	s.start(t)
	s.catchesUp(t)
	s.reads(t, "#lounge", "live", "missed")
}

func TestAMessageThatWasMissedIsNoProofThatTheNextWasNot(t *testing.T) {
	s := sojuThatKeeps(t, &simnet.Archive{Live: true, TextLogs: true}, nil)
	s.start(t)
	s.catchesUp(t)
	at := time.Now().Truncate(time.Second)
	s.do(t, func(c *catchUp) {
		take := func(line ircconn.Line) {
			c.hand(heldEntry{operation: operation{network: s.id, generation: s.b.networks[s.id].generation, line: &line}})
			s.b.intake.flush()
		}
		take(loungeLine("missed", at))
		cut, err := c.cut(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		take(loungeLine("ok", at))
		c.mixed = false
		page := []ircconn.Line{loungeLine("missed", at), loungeLine("ok", at)}
		copies, err := c.copies("#lounge", page, true)
		if err != nil {
			t.Fatal(err)
		}
		if _, sure := c.compare(copies, page, 0, nil, missedPage{head: cut.head}); sure {
			t.Error("the live message stands in for the missed one")
		}
	})
}

func TestRemovingANetworkSavesWhatItHeldFirst(t *testing.T) {
	s := sojuThatKeeps(t, &simnet.Archive{Live: true}, nil)
	s.start(t)
	s.catchesUp(t)
	s.server.HoldArchive()
	defer s.server.ReleaseArchive()
	s.do(t, func(c *catchUp) {
		c.startHold()
		for i := range 3 {
			line := loungeLine(fmt.Sprint("held ", i), time.Now())
			s.b.intake.receive(operation{network: s.id, generation: s.b.networks[s.id].generation, line: &line})
		}
		if len(c.hold.entries) != 3 {
			t.Errorf("%d lines are held", len(c.hold.entries))
		}
	})
	if err := s.b.RemoveNetwork(t.Context(), s.id); err != nil {
		t.Fatal(err)
	}
	rest(t.Context(), 5*burstDelay)
	if failures := s.b.ingestStats.failures.Load(); failures != 0 {
		t.Errorf("%d lines were saved too late", failures)
	}
}

func TestLiveChatNeverWaitsForALookThatIsStillFarAway(t *testing.T) {
	s := sojuThatKeeps(t, &simnet.Archive{Live: true}, nil)
	s.start(t)
	s.catchesUp(t)
	for range 3 {
		s.server.DropConnections()
		s.signsIn(t)
		s.catchesUp(t)
	}
	rest(t.Context(), 2100*time.Millisecond)
	s.server.DropConnections()
	s.signsIn(t)
	began := time.Now()
	s.server.Say("zeph", "#lounge", "live")
	s.reads(t, "#lounge", "live")
	if waited := time.Since(began); waited > holdLimit/2 {
		t.Errorf("a live message waited %s", waited)
	}
}

func TestLiveChatWaitsForAMissedMessageAfterEveryReconnect(t *testing.T) {
	s := sojuThatKeeps(t, &simnet.Archive{Live: true, TextLogs: true}, nil)
	s.start(t)
	s.catchesUp(t)
	for range 3 {
		s.server.DropConnections()
		s.signsIn(t)
		s.catchesUp(t)
	}
	s.server.Say("zeph", "#lounge", "ok")
	s.reads(t, "#lounge", "ok")
	at := time.UnixMilli(int64(s.room(t, "#lounge")[0].Time)).Truncate(time.Second)
	s.server.HoldArchive()
	s.server.DropConnections()
	s.signsIn(t)
	for _, text := range []string{"ok", "later"} {
		s.server.Keep("#lounge", simnet.Archived{At: at, Nick: "zeph", Text: text})
		again := loungeLine(text, at)
		again.Repeated = true
		s.do(t, func(*catchUp) { s.receives(again) })
	}
	rest(t.Context(), 2*siftWait)
	s.server.ReleaseArchive()
	s.catchesUp(t)
	s.reads(t, "#lounge", "ok", "ok", "later")
}

func TestAHeldMessageThatSojuRepeatsAfterAReconnectLeavesEqualOnesAlone(t *testing.T) {
	for _, held := range []struct {
		name   string
		letGo  bool
		msgids bool
	}{{name: "text logs"}, {name: "message ids", msgids: true}, {name: "after the limit", letGo: true}} {
		t.Run(held.name, func(t *testing.T) {
			t.Parallel()
			s := sojuThatKeeps(t, &simnet.Archive{Live: true, TextLogs: !held.msgids}, nil)
			s.start(t)
			s.catchesUp(t)
			s.server.Say("zeph", "#lounge", "hello")
			s.reads(t, "#lounge", "hello")
			at := time.UnixMilli(int64(s.room(t, "#lounge")[0].Time)).Truncate(time.Second).Add(time.Second)
			said := func(text, msgid string) ircconn.Line {
				line := loungeLine(text, at)
				if held.msgids {
					line.MsgID = msgid
				}
				s.server.Keep("#lounge", simnet.Archived{At: at, Nick: "zeph", Text: text, MsgID: line.MsgID})
				return line
			}
			again := func(line ircconn.Line) ircconn.Line {
				line.Repeated = true
				return line
			}
			var before uint64
			signsInAgain := func() {
				t.Helper()
				s.do(t, func(c *catchUp) { before = c.registration })
				s.server.DropConnections()
				holds(t, "the hold of another sign-in", func() (held bool) {
					s.do(t, func(c *catchUp) { held = c.registration != before && c.hold != nil })
					return held
				})
			}
			s.server.HoldArchive()
			signsInAgain()
			first, second := said("ok", "one"), said("ok", "two")
			s.do(t, func(*catchUp) {
				s.receives(first)
				s.receives(second)
			})
			signsInAgain()
			missed, another, live, later := said("missed", "three"), said("ok", "four"), said("ok", "five"), said("later", "six")
			s.do(t, func(c *catchUp) {
				for _, line := range []ircconn.Line{again(first), again(second), again(missed), again(another), live, later} {
					s.receives(line)
				}
				if c.hold == nil || len(c.hold.entries) < 8 {
					t.Error("the messages are not held")
				}
				if held.letGo {
					c.giveUp()
				}
			})
			want := []string{"hello", "ok", "ok", "missed", "ok", "ok", "later"}
			if held.letGo {
				s.reads(t, "#lounge", want...)
			}
			s.server.ReleaseArchive()
			s.catchesUp(t)
			s.reads(t, "#lounge", want...)
		})
	}
}

func TestASavedMessageThatSojuRepeatsDoesNotStandInForAnEqualOne(t *testing.T) {
	for name, missed := range map[string]bool{"all were live": false, "one was missed": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := sojuThatKeeps(t, &simnet.Archive{Live: true, TextLogs: true}, nil)
			s.start(t)
			s.catchesUp(t)
			at := time.Now().Truncate(time.Second).Add(time.Second)
			said := func(text string) ircconn.Line {
				s.server.Keep("#lounge", simnet.Archived{At: at, Nick: "zeph", Text: text})
				return loungeLine(text, at)
			}
			saved := said("ok")
			s.do(t, func(*catchUp) { s.receives(saved) })
			s.reads(t, "#lounge", "ok")
			before := s.registration(t)
			s.server.HoldArchive()
			s.server.DropConnections()
			holds(t, "the hold of the next sign-in", func() (held bool) {
				s.do(t, func(c *catchUp) { held = c.registration != before && c.hold != nil })
				return held
			})
			want, repeats := []string{"ok"}, []ircconn.Line{saved}
			if missed {
				want, repeats = append(want, "ok"), append(repeats, said("ok"))
			}
			live := []ircconn.Line{said("between"), said("ok"), said("later")}
			want = append(want, "between", "ok", "later")
			s.do(t, func(*catchUp) {
				for _, line := range repeats {
					line.Repeated = true
					s.receives(line)
				}
				for _, line := range live {
					s.receives(line)
				}
			})
			s.server.ReleaseArchive()
			s.catchesUp(t)
			s.reads(t, "#lounge", want...)
		})
	}
}

func TestWhatSojuRepeatsIsComparedHoweverItIsLetGo(t *testing.T) {
	s := sojuThatKeeps(t, &simnet.Archive{Live: true}, nil)
	s.start(t)
	s.catchesUp(t)
	s.server.Say("zeph", "#lounge", "saved")
	s.reads(t, "#lounge", "saved")
	saved := s.room(t, "#lounge")[0]
	at := time.UnixMilli(int64(saved.Time))
	repeat := func(nick, text, msgid string) {
		line := loungeLine(text, at)
		line.MsgID, line.Repeated = msgid, true
		if nick != "" {
			line.Target, line.Nick = nick, nick
		}
		s.b.intake.receive(operation{network: s.id, generation: s.b.networks[s.id].generation, line: &line})
	}
	s.do(t, func(c *catchUp) {
		c.gone("wren", c.mark.At)
		c.startHold()
		repeat("", "saved", saved.MsgID)
		repeat("", "unknown", "one")
		repeat("wren", "deleted", "two")
		c.narrow(nil, true)
		if len(c.hold.entries) != 0 {
			t.Errorf("%d lines are still held", len(c.hold.entries))
		}
		c.giveUp()
	})
	s.reads(t, "#lounge", "saved", "unknown")
	if left := s.room(t, "wren"); len(left) > 0 {
		t.Errorf("the deleted chat came back with %q", textsOf(left))
	}
}

func (s *awaySoju) receives(line ircconn.Line) {
	s.b.intake.receive(operation{network: s.id, generation: s.b.networks[s.id].generation, line: &line})
}

func TestAFailedSaveEndsWhatLiveMessagesProve(t *testing.T) {
	s := sojuThatKeeps(t, &simnet.Archive{Live: true, TextLogs: true}, nil)
	s.start(t)
	s.catchesUp(t)
	holds(t, "the end of the first look", func() (ended bool) {
		s.do(t, func(c *catchUp) { ended = c.earliest.Load() != 0 })
		return ended
	})
	at := time.Now().Truncate(time.Second)
	for name, fail := range map[string]func(*catchUp, *ircconn.Line){
		"a failed save": func(c *catchUp, line *ircconn.Line) { c.saved(line, false) },
		"your own":      func(_ *catchUp, line *ircconn.Line) { s.b.sent(s.id, line, true) },
	} {
		s.do(t, func(c *catchUp) {
			c.earliest.Store(time.Now().Add(time.Hour).UnixMilli())
			first, ok := loungeLine(name, at), loungeLine("ok "+name, at)
			s.receives(first)
			s.b.intake.flush()
			fail(c, &ok)
			cut, err := c.cut(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			s.receives(ok)
			s.b.intake.flush()
			page := []ircconn.Line{first, ok}
			copies, err := c.copies("#lounge", page, true)
			if err != nil {
				t.Fatal(err)
			}
			if _, sure := c.compare(copies, page, 0, nil, missedPage{head: cut.head}); sure {
				t.Errorf("%s: the later message stands in for the missed one", name)
			}
		})
	}
}

func TestYourOwnHeldMessageProvesNothing(t *testing.T) {
	at := time.Now().Truncate(time.Second)
	hi, ok := loungeLine("hi", at), loungeLine("ok", at)
	held := []heldEntry{{operation: operation{line: &hi, run: func(context.Context) {}}}, {operation: operation{line: &ok}, number: 1}}
	copies := new(history.Copies)
	for _, entry := range held {
		copies.Hold(said(*entry.line))
	}
	if _, sure := new(catchUp).compare(copies, []ircconn.Line{hi, ok}, 0, held, missedPage{number: 1}); sure {
		t.Error("the later message stands in for the missed one")
	}
}

func TestAnUnsavedMessageFromBeforeTheFirstSavedOneIsFetched(t *testing.T) {
	inBothStores(t, func(t *testing.T, archive *simnet.Archive) {
		s := sojuThatKeeps(t, archive, nil)
		s.server.HoldArchive()
		s.start(t)
		s.signsIn(t)
		at := time.Now()
		if archive.TextLogs {
			at = at.Truncate(time.Second)
		}
		s.server.Keep("#lounge", simnet.Archived{At: at, Nick: "zeph", Text: "refused"})
		s.server.Say("zeph", "#lounge", "one")
		s.reads(t, "#lounge", "one")
		s.do(t, func(*catchUp) {
			refused := loungeLine("refused", at)
			s.b.sent(s.id, &refused, false)
		})
		s.server.ReleaseArchive()
		s.catchesUp(t)
		s.reads(t, "#lounge", "one", "refused")
	})
}

func TestASentMessageIsSavedWhenItsSenderLeaves(t *testing.T) {
	s := sojuThatKeeps(t, &simnet.Archive{Live: true}, nil)
	s.start(t)
	s.catchesUp(t)
	s.server.Say("zeph", "#lounge", "one")
	s.reads(t, "#lounge", "one")
	heard := make(chan struct{}, 1)
	s.server.OnHeard(func(simnet.Heard) {
		select {
		case heard <- struct{}{}:
		default:
		}
	})
	ctx, leave := context.WithCancel(t.Context())
	sent := make(chan error, 1)
	s.do(t, func(*catchUp) {
		go func() {
			_, err := s.b.Say(ctx, s.id, Speech{Target: "#lounge", Text: "two"})
			select {
			case sent <- err:
			case <-t.Context().Done():
			}
		}()
		<-heard
		rest(t.Context(), 100*time.Millisecond)
		leave()
		rest(t.Context(), 50*time.Millisecond)
	})
	if err := <-sent; err != nil {
		t.Error(err)
	}
	s.reads(t, "#lounge", "one", "two")
}

func TestRepeatsAreSavedBeforeTheNetworkCountsAsCaughtUp(t *testing.T) {
	s := sojuThatKeeps(t, &simnet.Archive{Live: true}, nil)
	s.start(t)
	s.catchesUp(t)
	s.server.HoldArchive()
	s.do(t, func(c *catchUp) { c.behind(); c.start() })
	rest(t.Context(), 300*time.Millisecond)
	line := loungeLine("again", time.Now())
	line.Repeated, line.MsgID = true, "one"
	var done <-chan struct{}
	s.do(t, func(c *catchUp) {
		s.receives(line)
		c.sifting.Stop()
		done = c.done
	})
	s.server.ReleaseArchive()
	select {
	case <-done:
	case <-time.After(waitLimit):
		t.Fatal("the network never caught up")
	}
	s.do(t, func(c *catchUp) {
		if len(c.repeats) != 0 {
			t.Errorf("%d repeats still wait", len(c.repeats))
		}
	})
	s.reads(t, "#lounge", "again")
}

func TestARepeatThatWaitsGoesWithItsDeletedChat(t *testing.T) {
	s := sojuThatKeeps(t, &simnet.Archive{Live: true}, nil)
	s.start(t)
	s.catchesUp(t)
	s.server.Say("zeph", "silt", "hi")
	s.reads(t, "zeph", "hi")
	s.do(t, func(*catchUp) {
		line := loungeLine("again", time.Now().Add(time.Second))
		line.Target, line.Repeated, line.MsgID = "zeph", true, "one"
		s.receives(line)
	})
	if err := s.b.DeleteConversation(t.Context(), s.buffer(t, "zeph").ID); err != nil {
		t.Fatal(err)
	}
	rest(t.Context(), 2*siftWait)
	if left := s.room(t, "zeph"); len(left) > 0 {
		t.Errorf("the deleted chat came back with %q", textsOf(left))
	}
}

func TestARepeatOnAFullSecondIsNotTheOneAfterIt(t *testing.T) {
	s := sojuThatKeeps(t, &simnet.Archive{Live: true}, nil)
	s.start(t)
	s.catchesUp(t)
	at := time.Now().Truncate(time.Second)
	s.do(t, func(*catchUp) {
		s.receives(loungeLine("ok", at.Add(500*time.Millisecond)))
		again := loungeLine("ok", at)
		again.Repeated = true
		s.receives(again)
	})
	s.reads(t, "#lounge", "ok", "ok")
}

func TestARepeatWithoutItsHostIsStillIgnored(t *testing.T) {
	s := sojuThatKeeps(t, &simnet.Archive{Live: true, TextLogs: true}, func(network *domain.NetworkConfig) { network.Ignored = []string{"*!*@finch.sim"} })
	s.server.Join("finch", "#lounge")
	s.start(t)
	s.catchesUp(t)
	s.do(t, func(c *catchUp) {
		line := loungeLine("psst", time.Now().Truncate(time.Second))
		line.Nick, line.Repeated = "finch", true
		s.receives(line)
		c.sift()
		c.startHold()
		s.receives(line)
		c.giveUp()
	})
	s.server.Say("zeph", "#lounge", "hello")
	s.reads(t, "#lounge", "hello")
}

func TestAnotherSojuWithTheSameLoginStartsAnew(t *testing.T) {
	inBothStores(t, func(t *testing.T, archive *simnet.Archive) {
		s := sojuThatKeeps(t, archive, nil)
		s.start(t)
		s.catchesUp(t)
		s.server.Say("zeph", "#lounge", "first soju")
		s.reads(t, "#lounge", "first soju")
		s.stop()
		s.start(t)
		s.catchesUp(t)

		other := sojuThatKeeps(t, &simnet.Archive{Live: true, TextLogs: archive.TextLogs}, nil)
		rest(t.Context(), 1100*time.Millisecond)
		for _, text := range []string{"old one", "old two"} {
			other.server.Say("wren", "#lounge", text)
			other.server.Say("oak", "silt", text)
		}
		rest(t.Context(), 1100*time.Millisecond)
		s.server = other.server
		s.edit(t, other.network.Address, nil)
		s.catchesUp(t)
		s.server.Say("wren", "#lounge", "second soju")
		s.reads(t, "#lounge", "first soju", "second soju")
		if got := textsOf(s.room(t, "oak")); len(got) > 0 {
			t.Errorf("a chat from before shows %q", got)
		}

		s.stop()
		rest(t.Context(), 1100*time.Millisecond)
		s.server.Say("oak", "silt", "missed")
		s.start(t)
		s.catchesUp(t)
		s.reads(t, "oak", "missed")
	})
}

func TestAnUpgradedMarkBelongsToTheSojuThatItMeetsFirst(t *testing.T) {
	inBothStores(t, func(t *testing.T, archive *simnet.Archive) {
		s := sojuThatKeeps(t, archive, nil)
		s.start(t)
		s.catchesUp(t)
		s.server.Say("zeph", "#lounge", "before")
		s.reads(t, "#lounge", "before")
		s.stop()
		store, err := history.Open(t.Context(), s.path)
		if err != nil {
			t.Fatal(err)
		}
		mark, err := store.Reader().SojuMark(t.Context(), s.id)
		if err != nil {
			t.Fatal(err)
		}
		if err := store.SaveSojuMark(t.Context(), s.id, history.SojuMark{At: mark.At, Floor: mark.Floor, Saved: mark.Saved}); err != nil {
			t.Fatal(err)
		}
		if err := store.Close(t.Context()); err != nil {
			t.Fatal(err)
		}
		rest(t.Context(), 1100*time.Millisecond)
		s.server.Say("oak", "silt", "missed")
		s.start(t)
		s.catchesUp(t)
		s.reads(t, "oak", "missed")
		if mark, err := s.b.reader.SojuMark(t.Context(), s.id); err != nil || mark.Source == "" {
			t.Errorf("the mark names no soju: %+v, %v", mark, err)
		}
	})
}

func TestANewPasswordForTheSameSojuKeepsItsMark(t *testing.T) {
	inBothStores(t, func(t *testing.T, archive *simnet.Archive) {
		s := sojuThatKeeps(t, archive, nil)
		s.start(t)
		s.catchesUp(t)
		s.server.Say("zeph", "#lounge", "before")
		s.reads(t, "#lounge", "before")
		s.edit(t, s.network.Address, new("wrong"))
		holds(t, "soju to refuse the login", func() bool { return !slices.Contains(s.server.Members("#lounge"), "silt") })
		rest(t.Context(), 1100*time.Millisecond)
		s.server.Say("oak", "silt", "missed")
		s.edit(t, s.network.Address, new("hunter2"))
		s.catchesUp(t)
		s.reads(t, "oak", "missed")
	})
}

func (s *awaySoju) edit(t *testing.T, address string, password *string) {
	t.Helper()
	if _, err := s.b.EditNetwork(t.Context(), s.id, NetworkEdit{Name: "sim", Address: address, Nick: "silt", Account: s.network.Account, AccountPassword: password}); err != nil {
		t.Fatal(err)
	}
}
