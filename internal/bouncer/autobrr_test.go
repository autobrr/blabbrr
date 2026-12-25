package bouncer

import (
	"context"
	"errors"
	"strconv"
	"testing"
	"testing/synctest"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/ircconn"
)

func feedFixture(t *testing.T) (*Bouncer, networkSink, string) {
	t.Helper()
	b, sink, _ := queuedWithOptions(t, operationQueue, Options{Autobrr: true})
	ctx := t.Context()
	pass, err := IssueAutobrrGrant(ctx, b.store, "local", []string{"#lounge"})
	if err != nil {
		t.Fatal(err)
	}
	return b, sink, pass
}

func openFeedFixture(t *testing.T, b *Bouncer, sink networkSink, password string) *Feed {
	t.Helper()
	sink.Status(ircconn.Status{Phase: domain.PhaseReady, Nick: "reader"})
	sink.Line(ircconn.Line{Target: "#lounge", Kind: domain.KindJoin, Self: true, Nick: "reader", Time: time.Now(), Joined: &ircconn.Support{CaseMapping: "ascii", ChanTypes: "#"}})
	feed, err := b.OpenFeed(t.Context(), password)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(feed.Close)
	return feed
}

func TestFeedRequiresCurrentMembershipAndOnlyFollowsCommittedLines(t *testing.T) {
	b, sink, password := feedFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), waitLimit)
	defer cancel()
	if _, err := b.OpenFeed(ctx, "other"); !errors.Is(err, ErrAutobrrLogin) {
		t.Fatalf("invalid password: %v", err)
	}
	sink.Status(ircconn.Status{Phase: domain.PhaseReady})
	if _, err := b.OpenFeed(ctx, password); !errors.Is(err, ErrOffline) {
		t.Fatalf("joined without upstream membership: %v", err)
	}
	feed := openFeedFixture(t, b, sink, password)
	if _, err := b.OpenFeed(ctx, password); !errors.Is(err, ErrFeedBusy) {
		t.Fatalf("second reader: %v", err)
	}
	if err := feed.Join(ctx, "#elsewhere"); !errors.Is(err, ErrRefused) {
		t.Fatalf("ungranted JOIN: %v", err)
	}
	post := func(target, text string, at time.Time) {
		sink.Line(ircconn.Line{Target: target, Nick: "bot", Kind: domain.KindMessage, Text: text, LiveText: "\x02" + text, Received: at, Time: time.Unix(12345, 0)})
	}
	old := time.Now()
	post("#lounge", "before", old)
	for range 2 {
		if err := feed.Join(ctx, "#LOUNGE"); err != nil {
			t.Fatal(err)
		}
	}
	post("#lounge", "delayed", old)
	post("#secret", "elsewhere", time.Now())
	post("#lounge", "first", time.Now())
	post("#lounge", "second", time.Now())
	for _, want := range []string{"first", "second"} {
		select {
		case got := <-feed.Messages():
			if got.Text != "\x02"+want || got.Target != "#lounge" || got.Nick != "bot" {
				t.Fatalf("got %+v", got)
			}
			page, complete, err := b.reader.Since(ctx, 0, 20)
			if err != nil || !complete || len(page) < 5 || page[4].Text != "first" {
				t.Fatalf("read before commit %+v (%v)", page, err)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	sink.Line(ircconn.Line{Target: "#lounge", Nick: "operator", Kind: domain.KindKick, Left: true, Time: time.Now()})
	select {
	case <-feed.Done():
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if _, err := b.OpenFeed(ctx, password); !errors.Is(err, ErrOffline) {
		t.Fatalf("resumed after kick: %v", err)
	}
}

func TestFeedDropsOnStorageFailureOrOverloadWithoutLosingChat(t *testing.T) {
	for _, which := range []string{"rollback", "lagging"} {
		t.Run(which, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				b, sink, password := feedFixture(t)
				before := savedHead(t, b)
				feed := openFeedFixture(t, b, sink, password)
				ctx, cancel := context.WithTimeout(t.Context(), waitLimit)
				defer cancel()
				if err := feed.Join(ctx, "#lounge"); err != nil {
					t.Fatal(err)
				}
				total := 4
				if which == "lagging" {
					total = maxFeedLines + 2
				}
				for i := range total {
					line := ircconn.Line{Target: "#lounge", Nick: "bot", Kind: domain.KindMessage, Text: "announce", LiveText: "announce", Received: time.Now(), Time: time.Now()}
					if which == "rollback" && i == 1 {
						line.Style = []domain.Span{{Text: "\xff"}}
					}
					sink.Line(line)
				}
				head, err := perform(ctx, b, b.reader.Head)
				if err != nil {
					t.Fatal(err)
				}
				if which == "rollback" {
					total--
				}
				stats := b.Ingestion()
				var failures int64
				if which == "rollback" {
					failures = 1
				}
				if stats.Failures != failures {
					t.Fatalf("ingest report: %+v", stats)
				}
				reason := "queue full"
				if which == "rollback" {
					reason = "history write failed"
				}
				if err := feed.RecordInterruption(); err != "autobrr: "+reason {
					t.Fatalf("interruption reason %v, want %q", err, reason)
				}
				if head != before+domain.MessageID(total+1) || feed.Err() == nil {
					t.Fatalf("head=%d, wanted %d and a terminal error, got %v", head-before, total+1, feed.Err())
				}
			})
		})
	}
}

func TestGrantRotationRevocationAndNetworkEdits(t *testing.T) {
	b, sink, password := feedFixture(t)
	ctx := t.Context()
	for _, channels := range [][]string{nil, {"#elsewhere"}, {"#lounge", "#lounge"}, {"#lounge\r\n"}} {
		if _, err := IssueAutobrrGrant(ctx, b.store, "local", channels); err == nil {
			t.Fatalf("allowed %q", channels)
		}
	}
	issue := func() string {
		t.Helper()
		pass, err := IssueAutobrrGrant(ctx, b.store, "local", []string{"#lounge"})
		if err != nil {
			t.Fatal(err)
		}
		return pass
	}
	first := openFeedFixture(t, b, sink, password)
	second := issue()
	if first.Check(ctx) == nil {
		t.Fatal("old password still active")
	}
	first.Close()
	feed := openFeedFixture(t, b, sink, second)
	if err := b.store.RevokeAutobrr(ctx, "local"); err != nil {
		t.Fatal(err)
	}
	if feed.Check(ctx) == nil {
		t.Fatal("revoked feed still active")
	}
	feed.Close()
	account := openFeedFixture(t, b, sink, issue())
	if err := b.store.RevokeAllAutobrr(ctx); err != nil {
		t.Fatal(err)
	}
	if account.Check(ctx) == nil {
		t.Fatal("password reset left autofeed active")
	}
	account.Close()
	endpoint := openFeedFixture(t, b, sink, issue())
	networks, err := b.store.Networks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	network := networks[0]
	network.Config.Address = "127.0.0.1:2"
	warning, ok := errors.AsType[*history.AutobrrRevocationError](b.store.UpdateNetwork(ctx, network, ""))
	if !ok || endpoint.Check(ctx) != nil {
		t.Fatal("the server change should warn and leave the feed active")
	}
	if err := b.store.UpdateNetwork(ctx, network, warning.Revision); err != nil {
		t.Fatal(err)
	}
	if endpoint.Check(ctx) == nil {
		t.Fatal("network edit left old password active")
	}
}

func TestFeedDoesNotCrossIRCCasemaps(t *testing.T) {
	for _, test := range []struct {
		mapping         string
		brackets, tilde bool
	}{
		{"rfc1459", true, true}, {"strict-rfc1459", true, false}, {"ascii", false, false},
	} {
		rules := feedRules{mapping: test.mapping, types: "#"}
		if (rules.key("#A[") == rules.key("#a{")) != test.brackets || (rules.key("#A^") == rules.key("#a~")) != test.tilde || rules.key("#A") != rules.key("#a") || rules.key("&a") != "" {
			t.Errorf("wrong scope for %s", test.mapping)
		}
	}
}

func TestRemovingAGrantedChannelRevokesAccessEvenAfterRejoining(t *testing.T) {
	b, sink, password := feedFixture(t)
	ctx := t.Context()
	feed := openFeedFixture(t, b, sink, password)
	networks, err := b.store.Networks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	saved := networks[0]
	update := func(channels ...domain.ChannelConfig) {
		t.Helper()
		saved.Config.Channels = channels
		err := b.store.UpdateNetwork(ctx, saved, "")
		if warning, ok := errors.AsType[*history.AutobrrRevocationError](err); ok {
			err = b.store.UpdateNetwork(ctx, saved, warning.Revision)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	kept := domain.ChannelConfig{Name: "#lounge", Muted: true}
	unrelated := domain.ChannelConfig{Name: "#other"}
	update(kept, unrelated)
	update(kept)
	if err := feed.Check(ctx); err != nil {
		t.Fatalf("editing another channel revoked the grant: %v", err)
	}
	update(unrelated)
	update(kept, unrelated)
	if !errors.Is(feed.Check(ctx), ErrAutobrrLogin) {
		t.Fatal("removing then adding the granted channel restored an old grant")
	}
}

func TestClosingAFeedReleasesItsQueueWithoutDetachingANewReader(t *testing.T) {
	b, sink, pass := feedFixture(t)
	one := openFeedFixture(t, b, sink, pass)
	one.Close()
	ctx, cancel := context.WithTimeout(t.Context(), waitLimit)
	defer cancel()
	attached := func() *Feed {
		t.Helper()
		now, err := perform(ctx, b, func(context.Context) (*Feed, error) {
			n, err := b.running(sink.id)
			if err != nil {
				return nil, err
			}
			return n.live.feed, nil
		})
		if err != nil {
			t.Fatal(err)
		}
		return now
	}
	if attached() != nil {
		t.Fatal("closed connection retained its pending messages")
	}
	two, err := b.OpenFeed(ctx, pass)
	if err != nil {
		t.Fatal(err)
	}
	defer two.Close()
	one.Close()
	if attached() != two {
		t.Fatal("late cleanup detached the current reader")
	}
}

func TestFeedRequiresADirectEnabledNetwork(t *testing.T) {
	b, sink, pass := feedFixture(t)
	ctx := t.Context()
	plain, _, _ := queuedChat(t, operationQueue)
	if _, err := plain.OpenFeed(ctx, pass); !errors.Is(err, ErrAutobrrLogin) {
		t.Fatalf("disabled adapter: %v", err)
	}
	sink.Status(ircconn.Status{Phase: domain.PhaseReady, Nick: "reader"})
	sink.Line(ircconn.Line{Target: "#lounge", Kind: domain.KindJoin, Self: true, Nick: "reader", Time: time.Now(), Joined: &ircconn.Support{CaseMapping: "unexpected", ChanTypes: "#"}})
	if _, err := b.OpenFeed(ctx, pass); !errors.Is(err, ErrOffline) {
		t.Fatalf("unknown channel mapping allowed: %v", err)
	}
	networks, err := b.store.Networks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	saved := networks[0]
	if err := b.store.RevokeAutobrr(ctx, saved.Config.Name); err != nil {
		t.Fatal(err)
	}
	check := func(n domain.Network) {
		t.Helper()
		if err := b.store.UpdateNetwork(ctx, n, ""); err != nil {
			t.Fatal(err)
		}
		if _, err := IssueAutobrrGrant(ctx, b.store, "local", []string{"#lounge"}); err == nil {
			t.Fatal("granted access to an indirect connection")
		}
	}
	upstream := saved
	upstream.Config.Upstream = "other.invalid"
	check(upstream)
	saved.Config.Account = "user/network"
	saved.Config.Secrets.AccountPassword = "test-only"
	check(saved)
}

func TestFeedCatchesUpOnAFreshBurstAfterTheWriterStalls(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b, sink, password := feedFixture(t)
		feed := openFeedFixture(t, b, sink, password)
		ctx, cancel := context.WithTimeout(t.Context(), waitLimit)
		defer cancel()
		if err := feed.Join(ctx, "#lounge"); err != nil {
			t.Fatal(err)
		}
		const burst = 1000
		for n := range burst {
			text := strconv.Itoa(n)
			sink.Line(ircconn.Line{Target: "#lounge", Nick: "bot", Kind: domain.KindMessage, Text: text, LiveText: text, Received: time.Now(), Time: time.Now()})
		}
		if _, err := perform(ctx, b, b.reader.Head); err != nil {
			t.Fatal(err)
		}
		if err := feed.Check(ctx); err != nil {
			t.Fatalf("fresh burst stopped after %d lines: %v", len(feed.Messages()), err)
		}
		for n := range burst {
			select {
			case msg := <-feed.Messages():
				if msg.Text != strconv.Itoa(n) {
					t.Fatalf("line %d was %q", n, msg.Text)
				}
			case <-ctx.Done():
				t.Fatalf("missing announcement %d", n)
			}
		}
	})
}

func TestFeedDropsOldMessagesAndResumesWithoutReplayingTheGap(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b, sink, password := feedFixture(t)
		before := savedHead(t, b)
		old := openFeedFixture(t, b, sink, password)
		ctx := t.Context()
		if err := old.Join(ctx, "#lounge"); err != nil {
			t.Fatal(err)
		}
		send := func(text string) {
			sink.Line(ircconn.Line{Target: "#lounge", Nick: "bot", Kind: domain.KindMessage, Text: text, LiveText: text, Received: time.Now(), Time: time.Now()})
		}
		if err := b.enqueue(ctx, func(ctx context.Context) {
			select {
			case <-time.After(MaxAnnounceDelay + time.Second):
			case <-ctx.Done():
			}
		}); err != nil {
			t.Fatal(err)
		}
		send("first")
		send("second")
		if head, err := perform(ctx, b, b.reader.Head); err != nil || head != before+3 {
			t.Fatal(head, err)
		}
		if old.RecordInterruption() != "autobrr: announcement too old" || len(old.Messages()) != 0 {
			t.Fatal("missing gap or delivered stale messages")
		}
		send("detached")
		next, err := b.OpenFeed(ctx, password)
		if err != nil {
			t.Fatal(err)
		}
		defer next.Close()
		if err := next.Join(ctx, "#lounge"); err != nil {
			t.Fatal(err)
		}
		old.Close()
		send("fresh")
		if head, err := perform(ctx, b, b.reader.Head); err != nil || head != before+5 {
			t.Fatal(head, err)
		}
		if err := next.Check(ctx); err != nil {
			t.Fatal(err)
		}
		if len(next.Messages()) != 1 {
			t.Fatalf("after reconnect received %d messages", len(next.Messages()))
		}
		select {
		case item := <-next.Messages():
			if item.Text != "fresh" {
				t.Fatalf("replayed %q", item.Text)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		lines, done, err := b.reader.Since(ctx, before+1, 6)
		if err != nil || !done || len(lines) != 4 {
			t.Fatalf("history count=%d, complete=%t: %v", len(lines), done, err)
		}
		for i, text := range []string{"first", "second", "detached", "fresh"} {
			if lines[i].Text != text || lines[i].ID != before+domain.MessageID(i+2) {
				t.Fatalf("lost or reordered line %d", i)
			}
		}
		if stats := b.Ingestion(); stats.Failures != 0 || stats.Interruptions != 1 || stats.Queued != 0 {
			t.Fatalf("unexpected health %+v", stats)
		}
	})
}
