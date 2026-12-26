package bouncer

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/moderation"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

func TestThePauseWaitsForEveryLineOnItsWay(t *testing.T) {
	for name, test := range map[string]struct {
		line string
		do   func(ctx context.Context, started chat) error
	}{
		"a nick change": {"NICK elsewhere", func(ctx context.Context, started chat) error {
			_, err := started.bouncer.Rename(ctx, 1, "elsewhere")
			return err
		}},
		"a channel key": {"MODE #lounge +k", func(ctx context.Context, started chat) error {
			_, err := started.bouncer.Moderate(ctx, started.lounge, moderation.Action{Kind: moderation.Key, On: true, Text: "sesame"})
			return err
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			arrived, answer := make(chan struct{}), make(chan struct{})
			started := startChatOn(t, simnet.Options{Received: func(line string) {
				if !strings.HasPrefix(line, test.line) {
					return
				}
				close(arrived)
				select {
				case <-answer:
				case <-t.Context().Done():
				}
			}})
			started.server.Mode("ChanServ", "#lounge", "+o", "reader")
			holds(t, "the operator role", func() bool {
				powers, err := started.bouncer.Powers(t.Context(), started.lounge)
				return err == nil && slices.Contains(powers.May, moderation.Key)
			})
			done := make(chan error, 1)
			go func() {
				select {
				case done <- test.do(t.Context(), started):
				case <-t.Context().Done():
				}
			}()
			select {
			case <-arrived:
			case err := <-done:
				t.Fatalf("it ended before the server heard it: %v", err)
			case <-time.After(waitLimit):
				t.Fatalf("the server never heard %q", test.line)
			}
			running, err := started.bouncer.running(1)
			if err != nil {
				t.Fatal(err)
			}
			short, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
			defer cancel()
			if err := started.bouncer.awaitSpeakers(short, running); err == nil {
				t.Error("nothing waited for it")
			}
			close(answer)
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			if err := started.bouncer.awaitSpeakers(t.Context(), running); err != nil {
				t.Fatal(err)
			}
		})
	}
}
