package bouncer

import (
	"slices"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

func TestOldMessagesSayWhenTheirAudienceIsUnknown(t *testing.T) {
	long := time.Now().Add(-90 * 24 * time.Hour).Truncate(time.Second)
	for name, test := range map[string]struct {
		textLogs bool
		unknown  []string
	}{
		"text logs": {true, []string{"for the ops", "a notice"}},
		"database":  {},
	} {
		t.Run(name, func(t *testing.T) {
			server, login, names := startSojuWith(t, &simnet.Archive{TextLogs: test.textLogs, Chats: map[string][]simnet.Archived{
				"#lounge": {{At: long, Nick: "zeph", Target: "@#lounge", Text: "for the ops"}, {At: long.Add(time.Second), Nick: "zeph", Command: "NOTICE", Text: "a notice"}},
				"oak":     {{At: long, Nick: "oak", Text: "just you"}},
			}})
			heard := make(chan simnet.Heard, 32)
			server.OnHeard(func(line simnet.Heard) {
				select {
				case heard <- line:
				case <-t.Context().Done():
				}
			})
			started := startChat(t)
			network := started.importOld(t, login, names...)[0]
			started.waitForJob(t, network, domain.SojuDone)
			room := slices.DeleteFunc(wholeRoom(t, started.bouncer, started.room(t, network, "#lounge").ID), func(m domain.Message) bool { return !m.Kind.Conversational() })
			if got := unknownAudiences(room); !slices.Equal(got, test.unknown) {
				t.Errorf("the audience is unknown of %q, want %q", got, test.unknown)
			}
			if private := wholeRoom(t, started.bouncer, started.room(t, network, "oak").ID); len(private) != 1 || len(unknownAudiences(private)) != 0 {
				t.Errorf("the private chat reads %+v", private)
			}
			if test.textLogs {
				refusesToAnswer(t, started.bouncer, room[0])
			}
			select {
			case got := <-heard:
				t.Errorf("the network heard %+v", got)
			default:
			}
		})
	}
}
