package bouncer

import (
	"cmp"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/guard"
	"github.com/s0up4200/blabbrr/internal/ircconn"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

type awayStep struct {
	name     string
	event    awayEvent
	policy   *domain.AutoAway
	upstream string
	waits    bool
	// wait is the grace period the step should start, 30s when unset.
	wait time.Duration
}

func clients(n int) awayEvent        { return awayEvent{kind: awayClients, clients: n} }
func manual(text string) awayEvent   { return awayEvent{kind: awayManual, message: text} }
func elapsed(token uint64) awayEvent { return awayEvent{kind: awayElapsed, token: token} }

// changed reports a new auto away setting the given time after the last
// client left.
func changed(after time.Duration) awayEvent {
	return awayEvent{kind: awayPolicy, at: time.Time{}.Add(after)}
}

func TestAwayStateFollowsClientsGraceAndTheirOwnAway(t *testing.T) {
	on := domain.AutoAway{Enabled: true, Message: "detached", Delay: 30}
	sooner := domain.AutoAway{Enabled: true, Message: "detached", Delay: 20}
	later := domain.AutoAway{Enabled: true, Message: "detached", Delay: 60}
	off := domain.AutoAway{}
	cases := []struct {
		name  string
		steps []awayStep
	}{
		{"the last client leaving starts the grace period, which then sets auto away", []awayStep{
			{name: "two clients", event: clients(2)},
			{name: "one leaves", event: clients(1)},
			{name: "the last leaves", event: clients(0), waits: true},
			{name: "the grace period ends", event: elapsed(3), upstream: "detached"},
		}},
		{"a client returning within the grace period cancels it", []awayStep{
			{name: "the last leaves", event: clients(0), waits: true},
			{name: "one returns", event: clients(1)},
			{name: "the old grace period ends", event: elapsed(1)},
			{name: "it leaves again", event: clients(0), waits: true},
			{name: "the first timer is stale", event: elapsed(1)},
			{name: "the second timer counts", event: elapsed(4), upstream: "detached"},
		}},
		{"the first client back clears auto away", []awayStep{
			{name: "the last leaves", event: clients(0), waits: true},
			{name: "the grace period ends", event: elapsed(1), upstream: "detached"},
			{name: "a client attaches", event: clients(1)},
			{name: "a late timer does nothing", event: elapsed(1)},
		}},
		{"their own away outlasts attaching and detaching", []awayStep{
			{name: "they set away", event: manual("lunch"), upstream: "lunch"},
			{name: "the last leaves", event: clients(0), upstream: "lunch"},
			{name: "a client attaches", event: clients(1), upstream: "lunch"},
			{name: "it leaves", event: clients(0), upstream: "lunch"},
			{name: "they come back with nobody attached", event: manual(""), waits: true},
			{name: "auto away follows", event: elapsed(5), upstream: "detached"},
			{name: "they set away again", event: manual("later"), upstream: "later"},
			{name: "the auto message never returns while theirs is set", event: elapsed(5), upstream: "later"},
		}},
		{"turning auto away off clears it and on starts the grace period", []awayStep{
			{name: "the last leaves", event: clients(0), waits: true},
			{name: "the grace period ends", event: elapsed(1), upstream: "detached"},
			{name: "auto away turns off", event: awayEvent{kind: awayPolicy}, policy: &off},
			{name: "auto away turns on", event: awayEvent{kind: awayPolicy}, policy: &on, waits: true},
			{name: "the grace period ends", event: elapsed(4), upstream: "detached"},
		}},
		{"a shorter delay counts from the last client leaving", []awayStep{
			{name: "the last leaves", event: clients(0), waits: true},
			{name: "the same delay again", event: changed(5 * time.Second)},
			{name: "a shorter delay", event: changed(10 * time.Second), policy: &sooner, waits: true, wait: 10 * time.Second},
			{name: "the first timer is stale", event: elapsed(1)},
			{name: "the new timer counts", event: elapsed(3), upstream: "detached"},
		}},
		{"a longer delay holds auto away back", []awayStep{
			{name: "the last leaves", event: clients(0), waits: true},
			{name: "a longer delay", event: changed(10 * time.Second), policy: &later, waits: true, wait: 50 * time.Second},
			{name: "the first timer is stale", event: elapsed(1)},
			{name: "the new timer counts", event: elapsed(2), upstream: "detached"},
		}},
		{"a delay that has already run out sets auto away at once", []awayStep{
			{name: "the last leaves", event: clients(0), waits: true},
			{name: "a delay already over", event: changed(25 * time.Second), policy: &sooner, upstream: "detached"},
			{name: "the first timer does nothing", event: elapsed(1), upstream: "detached"},
		}},
		{"with auto away off nothing happens", []awayStep{
			{name: "the last leaves", event: clients(0), policy: &off},
			{name: "a timer cannot set it", event: elapsed(1), policy: &off},
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			state := awayState{clients: 1}
			policy := on
			for index, step := range c.steps {
				if step.policy != nil {
					policy = *step.policy
				}
				var wait time.Duration
				state, wait = state.next(step.event, policy, uint64(index+1))
				if got := state.upstream(policy); got != step.upstream {
					t.Fatalf("%s: the server should have %q, want %q (state %+v)", step.name, got, step.upstream, state)
				}
				want := cmp.Or(step.wait, 30*time.Second)
				if (wait > 0) != step.waits || step.waits && wait != want {
					t.Fatalf("%s: waits %v, want a %v grace period: %v", step.name, wait, want, step.waits)
				}
			}
		})
	}
}

func eventually(t *testing.T, what string, done func() bool) {
	t.Helper()
	poll := time.NewTicker(10 * time.Millisecond)
	defer poll.Stop()
	deadline := time.NewTimer(waitLimit)
	defer deadline.Stop()
	for !done() {
		select {
		case <-poll.C:
		case <-deadline.C:
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

func pause(t *testing.T, wait time.Duration) {
	t.Helper()
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-t.Context().Done():
	}
}

func (c chat) network(t *testing.T) domain.NetworkID {
	t.Helper()
	snapshot, err := c.bouncer.Snapshot(t.Context())
	if err != nil || len(snapshot.Networks) == 0 {
		t.Fatalf("no network: %v", err)
	}
	return snapshot.Networks[0].ID
}

type rawReplies struct {
	mu  guard.Mutex
	got []ircconn.Answer
}

func (r *rawReplies) take(message ircconn.Answer) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.got = append(r.got, message)
}

func (r *rawReplies) commands() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var commands []string
	for _, message := range r.got {
		commands = append(commands, message.Command)
	}
	return commands
}

func (c chat) raw(t *testing.T, id domain.NetworkID, line string) (RawResult, *rawReplies) {
	t.Helper()
	got := &rawReplies{}
	result, err := c.bouncer.Raw(t.Context(), id, line, got.take)
	if err != nil {
		t.Fatalf("raw %q: %v", line, err)
	}
	select {
	case <-result.Done:
	case <-time.After(waitLimit):
		t.Fatalf("the answer to %q never finished", line)
	}
	return result, got
}

func TestAutoAwayWaitsForTheLastClientAndYourOwnAwayWins(t *testing.T) {
	started := startChat(t)
	ctx := t.Context()
	id := started.network(t)
	away := func() string { return started.server.AwayOf("reader") }
	if err := started.bouncer.SetAutoAway(ctx, domain.AutoAway{Enabled: true, Message: "detached", Delay: 1}); err != nil {
		t.Fatal(err)
	}
	phone := started.bouncer.Attach(id)
	started.unwatch()
	phone()
	pause(t, 300*time.Millisecond)
	reattached := started.bouncer.Attach()
	pause(t, 1200*time.Millisecond)
	if got := away(); got != "" {
		t.Fatalf("a client back within the grace period still left the away message %q", got)
	}
	reattached()
	eventually(t, "auto away after the grace period", func() bool { return away() == "detached" })

	irc := started.bouncer.Attach(id)
	eventually(t, "auto away cleared by the first client back", func() bool { return away() == "" })

	if result, got := started.raw(t, id, "AWAY :gone fishing"); result.Outcome != RawAnswered || !slices.Equal(got.commands(), []string{"306"}) {
		t.Fatalf("AWAY answered %v with %v, want 306", result.Outcome, got.commands())
	}
	irc()
	pause(t, 1500*time.Millisecond)
	if got := away(); got != "gone fishing" {
		t.Fatalf("auto away replaced your own away message with %q", got)
	}
	back := started.bouncer.Attach()
	if got := away(); got != "gone fishing" {
		t.Fatalf("attaching cleared your own away message: %q", got)
	}
	back()
	if _, got := started.raw(t, id, "AWAY"); !slices.Equal(got.commands(), []string{"305"}) {
		t.Fatalf("AWAY without a message answered %v, want 305", got.commands())
	}
	eventually(t, "auto away once your own message is gone and nobody is attached", func() bool { return away() == "detached" })

	if err := started.bouncer.SetNetworkAutoAway(ctx, id, &domain.AutoAway{}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "auto away turned off for the network", func() bool { return away() == "" })
	running, err := started.bouncer.running(id)
	if err != nil {
		t.Fatal(err)
	}
	if got := started.bouncer.configOf(running).AutoAway; got == nil || got.Enabled {
		t.Fatalf("the network setting saved as %+v", got)
	}
}

func TestAutoAwayFollowsANewDelayWhileTheGracePeriodRuns(t *testing.T) {
	started := startChat(t)
	away := func() string { return started.server.AwayOf("reader") }
	if err := started.bouncer.SetAutoAway(t.Context(), domain.AutoAway{Enabled: true, Message: "detached", Delay: 3600}); err != nil {
		t.Fatal(err)
	}
	started.unwatch()
	pause(t, 300*time.Millisecond)
	if got := away(); got != "" {
		t.Fatalf("auto away set %q within an hour's grace period", got)
	}
	if err := started.bouncer.SetAutoAway(t.Context(), domain.AutoAway{Enabled: true, Message: "detached", Delay: 1}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "auto away after the shorter delay", func() bool { return away() == "detached" })
}

func TestAutoAwayCarriesOverAReconnect(t *testing.T) {
	started := startChat(t)
	id := started.network(t)
	if err := started.bouncer.SetAutoAway(t.Context(), domain.AutoAway{Enabled: true, Delay: 1}); err != nil {
		t.Fatal(err)
	}
	started.unwatch()
	eventually(t, "auto away", func() bool { return started.server.AwayOf("reader") == domain.DefaultAutoAwayMessage })
	started.server.DropConnections()
	started.waitFor(t, "the network ready again", func(event domain.Event) bool {
		changed, ok := event.(domain.NetworkChanged)
		return ok && changed.Status.ID == id && changed.Status.Phase == domain.PhaseReady
	})
	eventually(t, "auto away set again on the new connection", func() bool { return started.server.AwayOf("reader") == domain.DefaultAutoAwayMessage })
	detach := started.bouncer.Attach()
	t.Cleanup(detach)
	eventually(t, "back after the reconnect", func() bool { return started.server.AwayOf("reader") == "" })
}

func TestRawCommandsReachTheServerExceptTheOnesThatWouldEndTheSession(t *testing.T) {
	started := startChatOn(t, simnet.Options{LabelAll: true})
	id := started.network(t)
	if result, got := started.raw(t, id, "WHOIS reader"); result.Outcome != RawForwarded || !slices.Contains(got.commands(), "311") {
		t.Fatalf("WHOIS answered %v with %v", result.Outcome, got.commands())
	}
	if result, _ := started.raw(t, id, "QUIT :bye"); result.Outcome != RawDetach {
		t.Fatalf("QUIT = %v, want a detach", result.Outcome)
	}
	for _, line := range []string{"CAP LS 302", "PASS secret", "AUTHENTICATE PLAIN", "USER a 0 * :b", "PONG :x"} {
		if result, _ := started.raw(t, id, line); result.Outcome != RawLocal {
			t.Errorf("%q = %v, want it kept local", line, result.Outcome)
		}
	}
	for _, line := range []string{"PRIVMSG #lounge :hi", "JOIN #elsewhere", "NICK other"} {
		if _, err := started.bouncer.Raw(t.Context(), id, line, func(ircconn.Answer) {}); !errors.Is(err, ErrOwnCall) {
			t.Errorf("%q said %v, want ErrOwnCall", line, err)
		}
	}
	if _, err := started.bouncer.Raw(t.Context(), id, "OPER admin secret", func(ircconn.Answer) {}); !errors.Is(err, ErrInvalid) {
		t.Errorf("OPER said %v, want the operator sign-in form", err)
	}
	if _, got := started.raw(t, id, "PING :still"); !slices.Equal(got.commands(), []string{"PONG"}) {
		t.Fatalf("the network did not stay connected after QUIT: %v", got.commands())
	}
}

func TestAStoredLineKeepsItsIRCOrigin(t *testing.T) {
	started := startChat(t)
	started.server.SignIn("zeph", "zephacct")
	started.server.Join("zeph", "#lounge")
	started.server.SayTagged("zeph", "#lounge", "agreed", map[string]string{"+draft/reply": "abc"})
	event := started.waitFor(t, "zeph's line", func(event domain.Event) bool {
		appended, ok := event.(domain.MessageAppended)
		return ok && appended.Message.Text == "agreed"
	})
	message, err := started.reader.Message(t.Context(), event.(domain.MessageAppended).Message.ID)
	if err != nil {
		t.Fatal(err)
	}
	want := domain.Origin{User: "zeph@zeph.sim", Account: "zephacct", Command: "PRIVMSG", ReplyTo: "abc"}
	if message.Origin != want || message.MsgID == "" || message.Origin.Prefix(message.Nick) != "zeph!zeph@zeph.sim" {
		t.Fatalf("stored %+v %q, want %+v and a msgid", message.Origin, message.MsgID, want)
	}
}

func TestYourOwnAwayMessageWaitsForAutoAwayToClear(t *testing.T) {
	started := startChat(t)
	id := started.network(t)
	away := func() string { return started.server.AwayOf("reader") }
	if err := started.bouncer.SetAutoAway(t.Context(), domain.AutoAway{Enabled: true, Message: "detached", Delay: 1}); err != nil {
		t.Fatal(err)
	}
	started.unwatch()
	eventually(t, "auto away with nobody attached", func() bool { return away() == "detached" })

	started.server.HoldAnswers()
	defer started.server.ReleaseAnswers()
	defer started.bouncer.Attach(id)()
	eventually(t, "auto away cleared", func() bool { return away() == "" })
	got := &rawReplies{}
	var err error
	answered := make(chan struct{})
	go func() {
		defer close(answered)
		_, err = started.bouncer.Raw(t.Context(), id, "AWAY :lunch", got.take)
	}()
	select {
	case <-answered:
		t.Fatalf("AWAY finished with %v before auto away had cleared", err)
	case <-time.After(100 * time.Millisecond):
	}
	started.server.ReleaseAnswers()
	<-answered
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got.commands(), []string{"306"}) || away() != "lunch" {
		t.Fatalf("AWAY answered %v and left the away message %q", got.commands(), away())
	}
}
