package ircconn_test

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/ircconn"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

func upstreamWith(archive *simnet.Archive) simnet.Options {
	return simnet.Options{Upstreams: []simnet.Upstream{{Name: "sim", Nick: "silt", State: "connected", Archive: archive}}}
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
