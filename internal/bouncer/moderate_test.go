package bouncer

import (
	"errors"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/moderation"
)

func TestAKeySetFromBlabbrrIsKeptForTheNextJoin(t *testing.T) {
	started := startChat(t)
	ctx := t.Context()
	started.server.Mode("ChanServ", "#lounge", "+o", "reader")
	poll := time.NewTicker(20 * time.Millisecond)
	defer poll.Stop()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for {
		settings, err := started.bouncer.ChannelSettings(ctx, started.lounge)
		if err == nil && len(settings.May) > 0 && settings.May[0] == moderation.Kick {
			break
		}
		select {
		case <-poll.C:
		case <-deadline.C:
			t.Fatalf("reader never got op in #lounge: %v", err)
		}
	}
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
