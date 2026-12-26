package bouncer

import (
	"errors"
	"slices"
	"testing"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/hub"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

func (c chat) line(t *testing.T, events *hub.Subscription, text string) domain.Message {
	t.Helper()
	c.events = events
	return c.waitFor(t, "the line "+text, func(event domain.Event) bool {
		appended, ok := event.(domain.MessageAppended)
		return ok && appended.Message.Text == text
	}).(domain.MessageAppended).Message
}

func TestBothDevicesFollowTheMentionChoicesOnEveryNetwork(t *testing.T) {
	c := startChat(t)
	ctx := t.Context()
	other, err := simnet.Listen(ctx, "127.0.0.1:0", simnet.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(other.Close)
	second, err := c.bouncer.AddNetwork(ctx, domain.NetworkConfig{Name: "othernet", Address: other.Addr(), Nick: "reader"})
	if err != nil {
		t.Fatal(err)
	}
	c.waitFor(t, "the second network", func(event domain.Event) bool {
		changed, ok := event.(domain.NetworkChanged)
		return ok && changed.Status.ID == second.ID && changed.Status.Phase == domain.PhaseReady
	})
	otherWindow, err := c.reader.BufferNamed(ctx, second.ID, domain.ServerBufferName)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.bouncer.SetMentionWords(ctx, []string{"release day"}); err != nil {
		t.Fatal(err)
	}
	_, phone, err := c.bouncer.Watch(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(phone.Close)

	say := func(server *simnet.Server, nick, target, text string, notice, counts bool) domain.Message {
		t.Helper()
		if notice {
			server.Notice(nick, target, text)
		} else {
			server.Say(nick, target, text)
		}
		message := c.line(t, c.events, text)
		if message.Highlight != counts || c.line(t, phone, text).Highlight != counts {
			t.Fatalf("%q counts as a mention: %t, want %t", text, message.Highlight, counts)
		}
		return message
	}
	choose := func(buffer domain.BufferID, excluded bool) domain.Buffer {
		t.Helper()
		room, err := c.bouncer.ExcludeMentions(ctx, buffer, excluded)
		if err != nil {
			t.Fatal(err)
		}
		for _, events := range []*hub.Subscription{c.events, phone} {
			device := c
			device.events = events
			device.waitFor(t, "the choice", func(event domain.Event) bool {
				changed, ok := event.(domain.BufferChanged)
				return ok && changed.Buffer.ID == buffer && changed.Buffer.MentionsExcluded == excluded
			})
		}
		return room
	}
	listed := func(want ...domain.Message) {
		t.Helper()
		got, err := c.reader.Mentions(ctx, 0, 50)
		if err != nil {
			t.Fatal(err)
		}
		slices.Reverse(got)
		id := func(message domain.Message) domain.MessageID { return message.ID }
		if len(got) != len(want) || !slices.EqualFunc(got, want, func(a, b domain.Message) bool { return id(a) == id(b) }) {
			t.Fatalf("mentions %+v, want %+v", got, want)
		}
	}

	named := say(c.server, "HelpServ", "reader", "reader, your memo box is full", true, false)
	worded := say(c.server, "mira", "reader", "it is release day here", true, false)
	say(c.server, "HelpServ", "reader", "nothing in particular", true, false)
	say(other, "HelpServ", "reader", "reader, welcome back", true, false)
	c.server.Join("mira", "#attic")
	c.server.Invite("mira", "reader", "#attic")
	invite := c.line(t, c.events, "You are invited to #attic.")
	channel := say(c.server, "mira", "#lounge", "reader: over here", true, true)
	private := say(c.server, "mira", "reader", "a private hello", false, true)
	listed(invite, channel, private)

	if room := choose(c.status, false); room.Mentions != 3 {
		t.Fatalf("the window has %d mentions, want 3", room.Mentions)
	}
	listed(named, worded, invite, channel, private)
	live := say(c.server, "HelpServ", "reader", "reader, another memo", true, true)
	say(other, "HelpServ", "reader", "reader, still hidden here", true, false)
	choose(private.Buffer, true)
	hidden := say(c.server, "mira", "reader", "a second private hello", false, false)
	listed(named, worded, invite, channel, live)

	preview, err := c.bouncer.PreviewMentions(ctx, []string{"particular", "hidden", "invited"})
	if err != nil || preview.Count != 1 || preview.Hits[0].Match != "particular" {
		t.Fatalf("the preview counts lines that stay out of Mentions: %+v (%v)", preview, err)
	}
	if again, err := c.bouncer.ExcludeMentions(ctx, private.Buffer, true); err != nil || again.MentionsVersion != 1 {
		t.Fatalf("the same choice counted as a change: %+v (%v)", again, err)
	}
	if _, err := c.bouncer.ExcludeMentions(ctx, c.lounge, true); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a channel took a mention choice: %v", err)
	}
	if _, err := c.bouncer.ExcludeMentions(ctx, 9999, true); !errors.Is(err, history.ErrNotFound) {
		t.Fatalf("a missing conversation took a mention choice: %v", err)
	}

	restarted := restart(t, c)
	for id, excluded := range map[domain.BufferID]bool{c.status: false, otherWindow.ID: true, private.Buffer: true} {
		if room, err := c.reader.Buffer(ctx, id); err != nil || room.MentionsExcluded != excluded {
			t.Fatalf("after a restart %s is excluded %t, want %t (%v)", room.Name, room.MentionsExcluded, excluded, err)
		}
	}
	if _, err := restarted.ExcludeMentions(ctx, private.Buffer, false); err != nil {
		t.Fatal(err)
	}
	if _, err := restarted.ExcludeMentions(ctx, c.status, true); err != nil {
		t.Fatal(err)
	}
	listed(invite, channel, private, hidden)
}
