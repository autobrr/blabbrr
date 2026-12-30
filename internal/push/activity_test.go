package push_test

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rs/zerolog"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/push"
)

const (
	hold  = 3 * time.Second
	away  = 5 * time.Minute
	lease = 150 * time.Second
	grace = 15 * time.Second
)

const manyBuffers = 60

type network struct {
	arrived chan string
	slow    atomic.Bool
}

func (n *network) RoundTrip(r *http.Request) (*http.Response, error) {
	if n.slow.Load() {
		<-time.After(time.Millisecond)
	}
	select {
	case n.arrived <- r.URL.Path:
	case <-r.Context().Done():
		return nil, r.Context().Err()
	}
	return &http.Response{StatusCode: http.StatusCreated, Body: http.NoBody, Request: r}, nil
}

type desk struct {
	t        *testing.T
	notifier *push.Notifier
	feed     feed
	*network
	atOnce bool
	stop   func()
}

func atDesk(t *testing.T) *desk {
	t.Helper()
	d := &desk{t: t, feed: feed{events: make(chan domain.Event), lagged: make(chan struct{})}, network: &network{arrived: make(chan string, 256)}}
	known := rooms{
		1: {ID: 1, Name: "#lounge", Kind: domain.BufferChannel},
		2: {ID: 2, Name: "zeph", Kind: domain.BufferQuery},
	}
	for id := domain.BufferID(3); id <= manyBuffers; id++ {
		known[id] = domain.Buffer{ID: id, Name: "#busy", Kind: domain.BufferChannel}
	}
	notifier, err := push.New(t.Context(), &memory{dropped: make(chan string, 8), listed: make(chan struct{}, 8)}, known, zerolog.Nop(), push.Options{
		Client:       &http.Client{Transport: d.network},
		CheckSession: func(context.Context, string) (bool, error) { return true, nil },
		AlertAtOnce:  func() bool { return d.atOnce },
	})
	if err != nil {
		t.Fatal(err)
	}
	d.notifier = notifier
	for _, session := range []string{"phone", "laptop"} {
		device := newPhone(t).device("https://push.example.invalid/" + session)
		device.SessionID = session
		if err := notifier.Register(t.Context(), device); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		if err := notifier.Run(ctx, func(context.Context) (push.Feed, error) { return d.feed, nil }); err != nil {
			t.Error(err)
		}
	}()
	d.stop = func() { cancel(); <-stopped }
	t.Cleanup(d.stop)
	return d
}

func (d *desk) connect(session string) (report func(active bool), disconnect func()) {
	id, disconnect := d.notifier.Connect(session)
	return func(active bool) {
		d.t.Helper()
		if err := d.notifier.ReportActivity(id, session, active); err != nil {
			d.t.Fatal(err)
		}
	}, disconnect
}

func (d *desk) alerted(after time.Duration, want ...string) {
	d.t.Helper()
	<-time.After(after)
	synctest.Wait()
	var got []string
	for len(d.arrived) > 0 {
		got = append(got, <-d.arrived)
	}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		d.t.Fatalf("alerts reached %v, want %v", got, want)
	}
}

func (d *desk) say(event domain.Event) {
	d.t.Helper()
	select {
	case d.feed.events <- event:
	case <-time.After(time.Second):
		d.t.Fatal("the notifier did not take the event")
	}
	synctest.Wait()
}

func inBubble(t *testing.T, run func(*desk)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) { run(atDesk(t)) })
}

func TestWithNobodyActiveEveryDeviceIsAlertedAfterTheHold(t *testing.T) {
	inBubble(t, func(d *desk) {
		_, disconnect := d.connect("laptop")
		defer disconnect()
		d.say(mention(1, 1, "zeph", "silt: hello"))
		d.alerted(hold - time.Millisecond)
		d.alerted(time.Millisecond, "/laptop", "/phone")
		d.alerted(2 * away)
	})
}

func TestAnActiveLaptopHoldsThePhoneUntilItGoesIdle(t *testing.T) {
	inBubble(t, func(d *desk) {
		report, disconnect := d.connect("laptop")
		defer disconnect()
		report(true)
		d.say(mention(1, 1, "zeph", "silt: hello"))
		d.alerted(hold, "/laptop")
		d.alerted(time.Minute)
		report(false)
		d.alerted(0, "/phone")
		d.alerted(2 * away)
	})
}

func TestReadingAHeldMentionCancelsIt(t *testing.T) {
	inBubble(t, func(d *desk) {
		report, disconnect := d.connect("laptop")
		defer disconnect()
		report(true)
		d.say(mention(1, 1, "zeph", "silt: read"))
		d.say(mention(2, 2, "zeph", "muted later"))
		d.alerted(hold, "/laptop", "/laptop")
		d.say(domain.ReadChanged{State: domain.ReadState{Buffer: 1, ReadUpTo: 1}})
		d.say(domain.BufferChanged{Buffer: domain.Buffer{ID: 2, Kind: domain.BufferQuery, Muted: true}})
		report(false)
		d.alerted(2 * away)
	})
}

func TestDoNotDisturbCancelsAHeldMention(t *testing.T) {
	inBubble(t, func(d *desk) {
		report, disconnect := d.connect("laptop")
		defer disconnect()
		report(true)
		d.say(mention(1, 1, "zeph", "silt: hello"))
		d.alerted(hold, "/laptop")
		d.say(domain.PreferencesChanged{Preferences: domain.Preferences{DoNotDisturbUntil: -1}})
		report(false)
		d.alerted(2 * away)
	})
}

func TestAHeldMentionGoesOutAtTheLimitEvenIfNewerOnesKeepComing(t *testing.T) {
	inBubble(t, func(d *desk) {
		report, disconnect := d.connect("laptop")
		defer disconnect()
		report(true)
		d.say(mention(1, 1, "zeph", "silt: first"))
		d.alerted(hold, "/laptop")
		for id := domain.MessageID(2); id <= 5; id++ {
			<-time.After(time.Minute - hold)
			report(true)
			d.say(mention(id, 1, "zeph", "silt: again"))
			d.alerted(hold, "/laptop")
		}
		report(true)
		d.alerted(time.Minute - time.Millisecond)
		d.alerted(time.Millisecond, "/phone")
	})
}

func TestASilentConnectionStopsCountingAsActive(t *testing.T) {
	inBubble(t, func(d *desk) {
		report, disconnect := d.connect("laptop")
		defer disconnect()
		report(true)
		d.say(mention(1, 1, "zeph", "silt: hello"))
		d.alerted(hold, "/laptop")
		d.alerted(lease - hold - time.Millisecond)
		d.alerted(time.Millisecond, "/phone")
	})
}

func TestAClosedConnectionReleasesAfterTimeToReconnect(t *testing.T) {
	inBubble(t, func(d *desk) {
		report, disconnect := d.connect("laptop")
		report(true)
		d.say(mention(1, 1, "zeph", "silt: hello"))
		d.alerted(hold, "/laptop")
		disconnect()
		d.alerted(grace - time.Second)
		again, leave := d.connect("laptop")
		defer leave()
		again(true)
		d.alerted(time.Minute)
		again(false)
		d.alerted(0, "/phone")
	})
}

func TestTwoConnectionsOfOneSessionCountTogether(t *testing.T) {
	inBubble(t, func(d *desk) {
		one, closeOne := d.connect("laptop")
		defer closeOne()
		other, closeOther := d.connect("laptop")
		defer closeOther()
		one(true)
		other(true)
		d.say(mention(1, 1, "zeph", "silt: hello"))
		d.alerted(hold, "/laptop")
		other(false)
		d.alerted(time.Minute)
		one(false)
		d.alerted(0, "/phone")
	})
}

func TestAlertsAtOnceIgnoreActivity(t *testing.T) {
	inBubble(t, func(d *desk) {
		report, disconnect := d.connect("laptop")
		defer disconnect()
		report(true)
		d.say(mention(1, 1, "zeph", "silt: hello"))
		d.alerted(hold, "/laptop")
		d.atOnce = true
		d.say(domain.PreferencesChanged{})
		d.alerted(0, "/phone")
		d.say(mention(2, 1, "zeph", "silt: again"))
		d.alerted(hold, "/laptop", "/phone")
	})
}

func TestWaitingAlertsSurviveAFeedThatFellBehind(t *testing.T) {
	inBubble(t, func(d *desk) {
		report, disconnect := d.connect("laptop")
		defer disconnect()
		report(true)
		d.say(mention(1, 1, "zeph", "silt: held"))
		d.alerted(hold, "/laptop")
		d.say(mention(2, 2, "zeph", "waiting"))
		select {
		case d.feed.lagged <- struct{}{}:
		case <-time.After(time.Second):
			t.Fatal("the notifier did not notice that its feed fell behind")
		}
		d.alerted(hold, "/laptop")
		report(false)
		d.alerted(0, "/phone", "/phone")
	})
}

func TestStoppingSendsWhatIsStillWaiting(t *testing.T) {
	inBubble(t, func(d *desk) {
		report, disconnect := d.connect("laptop")
		defer disconnect()
		report(true)
		d.say(mention(1, 1, "zeph", "silt: held"))
		d.alerted(hold, "/laptop")
		d.say(mention(2, 2, "zeph", "waiting"))
		d.stop()
		d.alerted(0, "/laptop", "/phone", "/phone")
	})
}

func TestOnlyItsOwnSessionReportsForAConnection(t *testing.T) {
	inBubble(t, func(d *desk) {
		id, disconnect := d.notifier.Connect("laptop")
		if err := d.notifier.ReportActivity(id, "phone", true); !errors.Is(err, push.ErrConnection) {
			t.Fatalf("another session reported for the laptop: %v", err)
		}
		disconnect()
		if err := d.notifier.ReportActivity(id, "laptop", true); !errors.Is(err, push.ErrConnection) {
			t.Fatalf("a closed connection reported: %v", err)
		}
	})
}

func (d *desk) mentionEverywhere() (laptop, phone []string) {
	d.slow.Store(true)
	for id := 1; id <= manyBuffers; id++ {
		d.say(mention(domain.MessageID(id), domain.BufferID(id), "zeph", "silt: hello"))
		laptop = append(laptop, "/laptop")
		phone = append(phone, "/phone")
	}
	return laptop, phone
}

func TestABurstOfHeldAlertsLosesNone(t *testing.T) {
	inBubble(t, func(d *desk) {
		report, disconnect := d.connect("laptop")
		defer disconnect()
		report(true)
		laptop, phone := d.mentionEverywhere()
		d.alerted(time.Minute, laptop...)
		report(false)
		d.alerted(time.Minute, phone...)
		d.alerted(2 * away)
	})
}

func TestABurstOfAlertsWithNobodyActiveLosesNone(t *testing.T) {
	inBubble(t, func(d *desk) {
		laptop, phone := d.mentionEverywhere()
		d.alerted(time.Minute, append(laptop, phone...)...)
		d.alerted(2 * away)
	})
}

func TestReadingCancelsAnAlertThatTheFullQueueTurnedAway(t *testing.T) {
	inBubble(t, func(d *desk) {
		report, disconnect := d.connect("laptop")
		defer disconnect()
		report(true)
		laptop, phone := d.mentionEverywhere()
		d.alerted(time.Minute, laptop...)
		report(false)
		d.say(domain.ReadChanged{State: domain.ReadState{Buffer: manyBuffers, ReadUpTo: manyBuffers}})
		d.alerted(time.Minute, phone[1:]...)
	})
}

func TestABriefIdleMomentKeepsTheOriginalLimit(t *testing.T) {
	inBubble(t, func(d *desk) {
		report, disconnect := d.connect("laptop")
		defer disconnect()
		report(true)
		d.say(mention(1, 1, "zeph", "silt: first"))
		d.alerted(hold+time.Second, "/laptop")
		for range 4 {
			d.alerted(time.Minute)
			report(true)
		}
		d.alerted(55 * time.Second)
		d.say(mention(2, 1, "zeph", "silt: second"))
		report(false)
		d.alerted(time.Second)
		report(true)
		d.alerted(2*time.Second, "/laptop")
		d.alerted(time.Second, "/phone")
	})
}

func TestAnIdleDeviceGetsOnlyTheNewestOfTwoWaitingMentions(t *testing.T) {
	inBubble(t, func(d *desk) {
		report, disconnect := d.connect("laptop")
		defer disconnect()
		report(true)
		d.say(mention(1, 1, "zeph", "silt: first"))
		d.alerted(hold, "/laptop")
		d.say(mention(2, 1, "zeph", "silt: second"))
		report(false)
		d.alerted(hold - time.Millisecond)
		d.alerted(2*time.Millisecond, "/laptop", "/phone")
		d.alerted(2 * away)
	})
}

func TestAPasswordChangeKeepsTheDeviceActiveAndDoesNotAlertItTwice(t *testing.T) {
	inBubble(t, func(d *desk) {
		id, disconnect := d.notifier.Connect("laptop")
		defer disconnect()
		if err := d.notifier.ReportActivity(id, "laptop", true); err != nil {
			t.Fatal(err)
		}
		d.say(mention(1, 1, "zeph", "silt: first"))
		d.alerted(hold+time.Second, "/laptop")
		d.notifier.RenewSession(d.t.Context(), "laptop", "renewed laptop")
		d.say(mention(2, 2, "zeph", "second"))
		d.alerted(hold+time.Second, "/laptop")
		if err := d.notifier.ReportActivity(id, "renewed laptop", false); err != nil {
			t.Fatal(err)
		}
		d.alerted(time.Second, "/phone", "/phone")
	})
}
