package bouncer

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/moderation"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

func TestAKeySetFromBlabbrrIsKeptForTheNextJoin(t *testing.T) {
	started := startChat(t)
	ctx := t.Context()
	started.becomeOperator(t)
	saved := func() string {
		t.Helper()
		networks, err := started.bouncer.store.Networks(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return networks[0].Config.Secrets.ChannelKeys["#lounge"]
	}
	send := func(text string) Sent {
		t.Helper()
		sent, err := started.bouncer.Send(ctx, SendRequest{Buffer: started.lounge, Text: text, ClientTag: text})
		if err != nil {
			t.Fatalf("%s: %v", text, err)
		}
		return sent
	}

	send("/mode +k hunter2")
	if got := saved(); got != "hunter2" {
		t.Fatalf("after /mode +k the saved key is %q", got)
	}
	settings, err := started.bouncer.ChannelSettings(ctx, started.lounge)
	if err != nil || settings.Settings.Key != "hunter2" {
		t.Fatalf("the settings read back %+v, %v", settings.Settings, err)
	}
	send("/mode -k hunter2")
	if got := saved(); got != "" {
		t.Fatalf("after /mode -k the saved key is %q", got)
	}
	if _, err := started.bouncer.ChannelSettings(ctx, started.status); !errors.Is(err, ErrInvalid) {
		t.Fatalf("settings of the server buffer gave %v", err)
	}
	if _, err := started.bouncer.Moderate(ctx, started.lounge, moderation.Action{Kind: moderation.Key, On: true, Text: "two words"}); moderation.Sentence(err) != "A key cannot have spaces or commas, or start with a colon." {
		t.Fatalf("a key with a space gave %v", err)
	}
	if got := saved(); got != "" {
		t.Fatalf("a refused key was saved as %q", got)
	}
}

func TestOneCommandGivesARankToSeveralPeople(t *testing.T) {
	c := startChat(t)
	c.server.Join("zeph", "#lounge")
	c.server.Join("mira", "#lounge")
	c.becomeOperator(t)
	_, err := c.bouncer.Send(t.Context(), SendRequest{Buffer: c.lounge, Text: "/voice zeph gone  mira away", ClientTag: "voice"})
	if err == nil || moderation.Sentence(err) != "gone is not in #lounge. away is not in #lounge." {
		t.Errorf("two nicks that are not there gave %v", err)
	}
	members, err := c.bouncer.Members(t.Context(), c.lounge)
	if err != nil {
		t.Fatal(err)
	}
	for _, nick := range []string{"zeph", "mira"} {
		if !slices.ContainsFunc(members, func(m domain.Member) bool { return m.Nick == nick && m.Role == domain.RoleVoice }) {
			t.Errorf("%s has no voice: %v", nick, members)
		}
	}
}

func (c chat) becomeOperator(t *testing.T) {
	t.Helper()
	c.server.Mode("ChanServ", "#lounge", "+o", "reader")
	poll := time.NewTicker(20 * time.Millisecond)
	defer poll.Stop()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for {
		settings, err := c.bouncer.ChannelSettings(t.Context(), c.lounge)
		if err == nil && len(settings.May) > 0 && settings.May[0] == moderation.Kick {
			break
		}
		select {
		case <-poll.C:
		case <-deadline.C:
			t.Fatalf("reader never got op in #lounge: %v", err)
		}
	}
}

func TestAMoveThatBeginsDuringAListOfNicksWaitsForAllOfThem(t *testing.T) {
	arrived, answer := make(chan struct{}, 4), make(chan struct{})
	c := startChatOn(t, simnet.Options{Received: func(line string) {
		if !strings.HasPrefix(line, "MODE #lounge +v") {
			return
		}
		select {
		case arrived <- struct{}{}:
		case <-t.Context().Done():
		}
		select {
		case <-answer:
		case <-t.Context().Done():
		}
	}})
	c.server.Join("zeph", "#lounge")
	c.server.Join("mira", "#lounge")
	c.becomeOperator(t)
	done := make(chan error, 1)
	go func() {
		_, err := c.bouncer.Send(t.Context(), SendRequest{Buffer: c.lounge, Text: "/voice zeph mira", ClientTag: "voice"})
		select {
		case done <- err:
		case <-t.Context().Done():
		}
	}()
	<-arrived
	running, err := c.bouncer.running(1)
	if err != nil {
		t.Fatal(err)
	}
	c.bouncer.holdSends(running)
	defer c.bouncer.releaseSends(running)
	close(answer)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(waitLimit):
		t.Fatal("the rest of the list waits for the move")
	}
	if len(arrived) != 1 {
		t.Errorf("the server heard %d more changes, want one", len(arrived))
	}
}
