package ircconn_test

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/ircconn"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

func upstreamWith(archive *simnet.Archive) simnet.Options {
	rooms := []string{"No channel configured."}
	for name := range archive.Chats {
		if !domain.IsChannelName(name) {
			continue
		}
		status := " [joined]"
		if slices.Contains(archive.Detached, name) {
			status = " [joined, detached]"
		}
		rooms = append(rooms, name+status)
	}
	if len(rooms) > 1 {
		rooms = rooms[1:]
	}
	return simnet.Options{Upstreams: []simnet.Upstream{{Name: "sim", Nick: "silt", State: "connected", Archive: archive, Channels: rooms}}}
}

func TestTheEdgeCountsWhatSojuHadFromTheLastMoment(t *testing.T) {
	last := time.Now().Add(-time.Hour).Truncate(time.Second)
	crowd := make([]simnet.Archived, 0, 150)
	for i := range 150 {
		crowd = append(crowd, simnet.Archived{At: last, Nick: "zeph", Text: fmt.Sprint("line ", i)})
	}
	for _, texts := range []bool{false, true} {
		t.Run(fmt.Sprint("text logs ", texts), func(t *testing.T) {
			chats := openOldChatsOn(t, upstreamWith(&simnet.Archive{TextLogs: texts, Chats: map[string][]simnet.Archived{
				"#crowd": crowd,
				"oak":    {{At: last.Add(-time.Minute), Nick: "oak", Text: "a"}, {At: last, Nick: "oak", Text: "b"}, {At: last, Nick: "oak", Text: "\x01VERSION\x01"}},
				"elm":    {{At: last.Add(-time.Second), Nick: "elm", Text: "a"}},
			}}))
			edge, err := chats.Edge(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if edge.At != domain.UnixMilli(last.UnixMilli()) || !maps.Equal(edge.Seen, map[string]int{"#crowd": 150, "oak": 1}) {
				t.Errorf("the edge is %+v", edge)
			}
		})
	}
	quiet, ahead := time.Now().Add(-200*24*time.Hour), time.Now().Add(48*time.Hour)
	edge, err := openOldChatsOn(t, upstreamWith(&simnet.Archive{TextLogs: true, Chats: map[string][]simnet.Archived{"oak": {{At: quiet, Nick: "oak", Text: "a"}}}})).Edge(t.Context())
	if err != nil || !time.UnixMilli(int64(edge.At)).After(quiet) {
		t.Errorf("a soju that was quiet for long ends at %+v, %v", edge, err)
	}
	edge, err = openOldChatsOn(t, upstreamWith(&simnet.Archive{Chats: map[string][]simnet.Archived{"oak": {{At: ahead, Nick: "oak", Text: "a"}}, "elm": {{At: last, Nick: "elm", Text: "a"}}}})).Edge(t.Context())
	if err != nil || edge.At != domain.UnixMilli(last.UnixMilli()) {
		t.Errorf("a message from the future moves the end to %+v, %v", edge, err)
	}
	empty, err := openOldChatsOn(t, upstreamWith(&simnet.Archive{})).Edge(t.Context())
	if err != nil || time.Since(time.UnixMilli(int64(empty.At))) < 80*24*time.Hour || time.Since(time.UnixMilli(int64(empty.At))) > 100*24*time.Hour || len(empty.Seen) != 0 {
		t.Errorf("an empty soju ends at %+v, %v", empty, err)
	}
}

func TestSojuNamesWhoIsBlockedThere(t *testing.T) {
	blocked, err := openOldChatsOn(t, upstreamWith(&simnet.Archive{Live: true, Blocked: []string{"Rook"}})).Blocked(t.Context())
	if err != nil || !maps.Equal(blocked, map[string]bool{"rook": true}) {
		t.Errorf("blocked are %v, %v", blocked, err)
	}
	if blocked, err = openOldChatsOn(t, upstreamWith(&simnet.Archive{Live: true})).Blocked(t.Context()); err != nil || len(blocked) > 0 {
		t.Errorf("a soju without a block list names %v, %v", blocked, err)
	}
}

func TestHeardDoesNotWaitForSaves(t *testing.T) {
	_, session, _, _ := throughSoju(t)
	saving, saved := make(chan ircconn.Line, 1), make(chan struct{})
	sent := make(chan error, 1)
	go func() {
		_, err := session.Say(t.Context(), "#chat", "mine", ircconn.SayOptions{Sent: func(line ircconn.Line) func() (func(ircconn.Line), error) {
			select {
			case saving <- line:
			default:
			}
			return func() (func(ircconn.Line), error) {
				<-saved
				return nil, nil
			}
		}})
		select {
		case sent <- err:
		case <-t.Context().Done():
		}
	}()
	line := <-saving
	early, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	if err := session.Heard(early, session.Generation()); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("a message on its way to the queue was not waited for: %v", err)
	}
	line.Queued()
	if err := session.Heard(t.Context(), session.Generation()); err != nil {
		t.Fatal(err)
	}
	close(saved)
	if err := <-sent; err != nil {
		t.Fatal(err)
	}
	if err := session.Heard(t.Context(), 0); !errors.Is(err, ircconn.ErrOffline) {
		t.Errorf("another connection was heard: %v", err)
	}
}

func TestMissedInviteCommandsStayHiddenFromEveryRecipient(t *testing.T) {
	session := ircconn.Start(t.Context(), ircconn.Config{Address: "127.0.0.1:1", Nick: "silt", InviteCommands: []string{"Drone,zeph enter #vip silt irckey123"}, Timing: fastTiming}, newRecorder())
	t.Cleanup(session.Stop)
	for target, shown := range map[string]bool{"drone": false, "zeph": false, "wren": true} {
		line := ircconn.Line{Kind: domain.KindMessage, Self: true, Nick: "silt", User: "silt@sim", Target: target, Text: "enter #vip silt irckey123"}
		if _, got := session.Missed(line); got != shown {
			t.Errorf("the message to %s is shown: %v", target, got)
		}
	}
}

func TestDetachedChannelsHideNoNewerChat(t *testing.T) {
	for _, at := range []time.Time{time.Now().Add(-time.Hour), time.Now().Add(time.Minute)} {
		seesTheNewestChat(t, at)
	}
}

func seesTheNewestChat(t *testing.T, at time.Time) {
	t.Helper()
	archive := &simnet.Archive{Chats: map[string][]simnet.Archived{"#lounge": {{At: at, Nick: "zeph", Text: "the newest"}}}}
	for i := range 1000 {
		name := fmt.Sprint("#room", i)
		archive.Chats[name] = []simnet.Archived{{At: at.Add(time.Duration(i-1010) * 10 * time.Millisecond), Nick: "zeph", Text: "old"}}
		if i%20 != 0 {
			archive.Detached = append(archive.Detached, name)
		}
	}
	edge, err := openOldChatsOn(t, upstreamWith(archive)).Edge(t.Context())
	if err != nil || edge.At != domain.UnixMilli(at.UnixMilli()) {
		t.Errorf("the edge is %+v, %v, want %d", edge, err, at.UnixMilli())
	}
}

func TestAPageOfDetachedChannelsHidesNoNewerChat(t *testing.T) {
	at := time.Now().Add(-time.Hour).Truncate(time.Millisecond)
	archive := &simnet.Archive{Chats: map[string][]simnet.Archived{
		"#old":    {{At: at.Add(-time.Hour), Nick: "zeph", Text: "old"}},
		"#lounge": {{At: at, Nick: "zeph", Text: "the newest"}},
	}}
	for i := range 999 {
		name := fmt.Sprint("#room", i)
		archive.Chats[name] = []simnet.Archived{{At: at.Add(time.Duration(i-1010) * time.Second), Nick: "zeph", Text: "old"}}
		archive.Detached = append(archive.Detached, name)
	}
	edge, err := openOldChatsOn(t, upstreamWith(archive)).Edge(t.Context())
	if err != nil || edge.At != domain.UnixMilli(at.UnixMilli()) {
		t.Errorf("the edge is %+v, %v, want %d", edge, err, at.UnixMilli())
	}
}

// everyChat reads the whole list and fails when it takes more pages than that.
func everyChat(t *testing.T, list *ircconn.ChatList, pages int, before func(page int)) []string {
	t.Helper()
	var names []string
	for page := range pages {
		if before != nil {
			before(page)
		}
		chats, err := list.More(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		for _, chat := range chats {
			names = append(names, chat.Name)
		}
		if list.Last {
			slices.Sort(names)
			return names
		}
	}
	t.Fatalf("the list goes on after %d pages with %d chats", pages, len(names))
	return nil
}

func TestDetachedChannelsEndNoListEarly(t *testing.T) {
	at := time.Now().Add(-time.Hour).Truncate(time.Millisecond)
	for _, detached := range []int{950, 1000} {
		t.Run(strconv.Itoa(detached), func(t *testing.T) {
			archive := &simnet.Archive{Chats: make(map[string][]simnet.Archived)}
			for i := range detached {
				name := fmt.Sprint("#away", i)
				archive.Chats[name] = []simnet.Archived{{At: at.Add(time.Duration(i-2000) * time.Second), Nick: "zeph", Text: "old"}}
				archive.Detached = append(archive.Detached, name)
			}
			var want []string
			for i := range 100 {
				name := fmt.Sprint("friend", i)
				archive.Chats[name] = []simnet.Archived{{At: at.Add(time.Duration(i) * time.Second), Nick: name, Text: "new"}}
				want = append(want, name)
			}
			slices.Sort(want)
			list := openOldChatsOn(t, upstreamWith(archive)).ChatsSince(domain.UnixMilli(at.Add(-2 * time.Hour).UnixMilli()))
			got := everyChat(t, list, 5, nil)
			if list.Crowded != (detached == 1000) {
				t.Errorf("the list is crowded: %v", list.Crowded)
			}
			// A page with nothing but detached channels names no time to go on from.
			if detached == 1000 {
				want = nil
			}
			if !slices.Equal(got, want) {
				t.Errorf("it lists %d chats, want %d", len(got), len(want))
			}
		})
	}
}

func TestAListAsksAgainWhenAnAnswerAboutTheChannelsIsUnclear(t *testing.T) {
	for _, unclear := range []int32{1, 1000} {
		var asked atomic.Int32
		options := upstreamWith(&simnet.Archive{Chats: map[string][]simnet.Archived{"#lounge": {{At: time.Now(), Nick: "zeph", Text: "new"}}}})
		options.Upstreams[0].ChattersOverChannels = func() bool { return asked.Add(1) <= unclear }
		list := openOldChatsOn(t, options).ChatsSince(domain.UnixMilli(time.Now().Add(time.Hour).UnixMilli()))
		if got := everyChat(t, list, 5, nil); len(got) != 0 || list.Unsure != (unclear > 1) || list.Crowded {
			t.Errorf("after %d unclear answers it lists %q, unsure: %v", asked.Load(), got, list.Unsure)
		}
	}
}

func TestAListEndsWhileItsChatsKeepChanging(t *testing.T) {
	at := time.Now().Add(-time.Hour).Truncate(time.Millisecond)
	archive := &simnet.Archive{Live: true, Chats: map[string][]simnet.Archived{"#busy": {{At: at, Nick: "zeph", Text: "first"}}}}
	for i := range 999 {
		name := fmt.Sprint("#away", i)
		archive.Chats[name] = []simnet.Archived{{At: at.Add(-time.Hour), Nick: "zeph", Text: "old"}}
		archive.Detached = append(archive.Detached, name)
	}
	options := upstreamWith(archive)
	server, chats := oldChatsAndServer(t, options)
	list := chats.ChatsSince(domain.UnixMilli(at.UnixMilli()))
	got := everyChat(t, list, 5, func(page int) {
		server.Keep("#busy", simnet.Archived{At: at.Add(time.Duration(page+1) * time.Second), Nick: "zeph", Text: "more"})
	})
	if !slices.Equal(got, []string{"#busy"}) || !list.Unsure {
		t.Errorf("it lists %q, unsure: %v", got, list.Unsure)
	}
}

func TestAListKnowsWhenSojuCannotNameEveryChat(t *testing.T) {
	at := time.Now().Add(-time.Hour).Truncate(time.Second)
	for _, tied := range []int{999, 1100} {
		archive := &simnet.Archive{TextLogs: true, Chats: map[string][]simnet.Archived{"later": {{At: at.Add(time.Minute), Nick: "later", Text: "new"}}}}
		for i := range tied {
			name := fmt.Sprint("friend", i)
			archive.Chats[name] = []simnet.Archived{{At: at, Nick: name, Text: "restored"}}
		}
		list := openOldChatsOn(t, upstreamWith(archive)).ChatsSince(domain.UnixMilli(at.UnixMilli()))
		got := everyChat(t, list, 5, nil)
		if crowded := tied > 1000; list.Crowded != crowded || len(got) != min(tied, 1000)+1 {
			t.Errorf("%d chats from one time: it lists %d and is crowded: %v", tied, len(got), list.Crowded)
		}
	}
}

func TestAMissedInviteActionStaysHidden(t *testing.T) {
	session := ircconn.Start(t.Context(), ircconn.Config{Address: "127.0.0.1:1", Nick: "silt", InviteCommands: []string{"Gate \x01ACTION knocks\x01"}, Timing: fastTiming}, newRecorder())
	t.Cleanup(session.Stop)
	for text, shown := range map[string]bool{"knocks": false, "waves": true} {
		line := ircconn.Line{Kind: domain.KindAction, Self: true, Nick: "silt", User: "silt@sim", Target: "gate", Text: text}
		if _, got := session.Missed(line); got != shown {
			t.Errorf("the action %q is shown: %v", text, got)
		}
	}
}

func TestDetachedChannelsThatFillAPageMoveNoEdge(t *testing.T) {
	yesterday := time.Now().Add(-24 * time.Hour).Truncate(time.Second)
	for name, more := range map[string]map[string][]simnet.Archived{
		"nothing older": nil,
		"an older chat": {"oak": {{At: yesterday.AddDate(0, -7, 0), Nick: "oak", Text: "ancient"}}},
	} {
		for _, texts := range []bool{false, true} {
			t.Run(fmt.Sprint(name, ", text logs ", texts), func(t *testing.T) {
				archive := &simnet.Archive{TextLogs: texts, Chats: map[string][]simnet.Archived{"wren": {{At: yesterday, Nick: "wren", Text: "hi"}}}}
				maps.Copy(archive.Chats, more)
				for i := range 1000 {
					room := fmt.Sprint("#away", i)
					archive.Chats[room] = []simnet.Archived{{At: yesterday.AddDate(0, -6, 0).Add(time.Duration(i) * time.Second), Nick: "zeph", Text: "old"}}
					archive.Detached = append(archive.Detached, room)
				}
				edge, err := openOldChatsOn(t, upstreamWith(archive)).Edge(t.Context())
				if err != nil || edge.At != domain.UnixMilli(yesterday.UnixMilli()) || !maps.Equal(edge.Seen, map[string]int{"wren": 1}) {
					t.Errorf("the edge is %+v, %v, want %d", edge, err, yesterday.UnixMilli())
				}
			})
		}
	}
}

func TestAFileWithOnlyJoinsIsNotTheEdge(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	said := func(ago time.Duration, nick string) simnet.Archived {
		return simnet.Archived{At: now.Add(-ago), Nick: nick, Text: "hi"}
	}
	joined := simnet.Archived{At: now.Add(-time.Minute), Nick: "silt", Command: "JOIN"}
	day := 24 * time.Hour
	for name, test := range map[string]struct {
		chats map[string][]simnet.Archived
		want  time.Duration
		seen  map[string]int
	}{
		"only joins":            {map[string][]simnet.Archived{"#lounge": {joined}, "wren": {said(9*day, "wren")}, "oak": {said(10*day, "oak")}}, 9 * day, map[string]int{"wren": 1}},
		"old messages and join": {map[string][]simnet.Archived{"#lounge": {said(30*day, "zeph"), joined}, "wren": {said(9*day, "wren")}}, 9 * day, map[string]int{"wren": 1}},
		"two from one moment":   {map[string][]simnet.Archived{"#lounge": {joined}, "wren": {said(9*day, "wren")}, "oak": {said(9*day, "oak")}}, 9 * day, map[string]int{"wren": 1, "oak": 1}},
	} {
		for _, texts := range []bool{false, true} {
			t.Run(fmt.Sprint(name, ", text logs ", texts), func(t *testing.T) {
				edge, err := openOldChatsOn(t, upstreamWith(&simnet.Archive{TextLogs: texts, Chats: test.chats})).Edge(t.Context())
				if want := domain.UnixMilli(now.Add(-test.want).UnixMilli()); err != nil || edge.At != want || !maps.Equal(edge.Seen, test.seen) {
					t.Errorf("the edge is %+v, %v, want %d", edge, err, want)
				}
			})
		}
	}
	crowd := make(map[string][]simnet.Archived)
	for i := range 100 {
		crowd[fmt.Sprint("#quiet", i)] = []simnet.Archived{joined}
	}
	crowd["wren"] = []simnet.Archived{said(9*day, "wren")}
	chats := openOldChatsOn(t, upstreamWith(&simnet.Archive{TextLogs: true, Chats: crowd}))
	if edge, err := chats.Edge(t.Context()); err != nil || edge.At != domain.UnixMilli(now.Add(-9*day).UnixMilli()) {
		t.Errorf("a hundred files with joins move the edge to %+v, %v", edge, err)
	}
	if asked := chats.Requests(); asked > 110 {
		t.Errorf("it asked %d times", asked)
	}
}
