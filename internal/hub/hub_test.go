package hub

import (
	"testing"

	"github.com/s0up4200/blabbrr/internal/domain"
)

func appended(id domain.MessageID) domain.Event {
	return domain.MessageAppended{Message: domain.Message{ID: id}}
}

func drain(subscription *Subscription) []domain.MessageID {
	var got []domain.MessageID
	for {
		select {
		case event := <-subscription.Events():
			got = append(got, event.(domain.MessageAppended).Message.ID)
		default:
			return got
		}
	}
}

func lagged(subscription *Subscription) bool {
	select {
	case <-subscription.Lagged():
		return true
	default:
		return false
	}
}

func TestSubscribersGetEventsInPublishOrder(t *testing.T) {
	events := New()
	first, second := events.Subscribe(8), events.Subscribe(8)
	events.Publish(appended(1), appended(2))
	events.Publish(appended(3))
	for name, subscription := range map[string]*Subscription{"first": first, "second": second} {
		if got := drain(subscription); len(got) != 3 || got[0] != 1 || got[1] != 2 || got[2] != 3 {
			t.Errorf("the %s subscriber got %v, want 1 2 3", name, got)
		}
		if lagged(subscription) {
			t.Errorf("the %s subscriber was dropped though it had room", name)
		}
	}
}

func TestSlowSubscriberIsDroppedAndTheRestKeepGoing(t *testing.T) {
	events := New()
	slow, quick := events.Subscribe(2), events.Subscribe(8)
	events.Publish(appended(1), appended(2), appended(3), appended(4))

	if !lagged(slow) {
		t.Fatal("the subscriber that fell behind was not told, so it would show a gap without knowing")
	}
	if got := drain(slow); len(got) != 2 || got[0] != 1 || got[1] != 2 {
		t.Fatalf("the slow subscriber got %v, want only the 1 2 that fit before it was dropped", got)
	}
	if got := drain(quick); len(got) != 4 || lagged(quick) {
		t.Fatalf("the quick subscriber got %v (dropped=%v), want all four events", got, lagged(quick))
	}
	events.Publish(appended(5))
	if got := drain(slow); len(got) != 0 {
		t.Fatalf("a dropped subscriber still got %v", got)
	}
}

func TestClosedSubscriptionGetsNothingMore(t *testing.T) {
	events := New()
	subscription := events.Subscribe(4)
	events.Publish(appended(1))
	subscription.Close()
	subscription.Close()
	events.Publish(appended(2))
	if got := drain(subscription); len(got) != 1 || got[0] != 1 {
		t.Fatalf("got %v, want only the event from before the close", got)
	}
	if lagged(subscription) {
		t.Fatal("closing a subscription marked it as fallen behind")
	}
}

func TestPublishingToNobodyReturns(t *testing.T) {
	events := New()
	events.Publish()
	events.Publish(appended(1))
	late := events.Subscribe(0)
	if got := drain(late); len(got) != 0 {
		t.Fatalf("a new subscriber got old events %v", got)
	}
	events.Publish(appended(2))
	if got := drain(late); len(got) != 1 {
		t.Fatalf("a subscriber that asked for no buffer got %v, want room for one event", got)
	}
}

func TestUnwantedEventsTakeNoRoomInASubscribersQueue(t *testing.T) {
	events := New()
	odd := events.SubscribeTo(2, func(event domain.Event) bool { return event.(domain.MessageAppended).Message.ID%2 == 1 })
	all := events.Subscribe(8)
	// Four events would overrun a queue of two. The two it wants fit.
	events.Publish(appended(1), appended(2), appended(4), appended(3))
	if got := drain(odd); len(got) != 2 || got[0] != 1 || got[1] != 3 || lagged(odd) {
		t.Fatalf("the choosy subscriber got %v (dropped=%v), want 1 3 and no lag", got, lagged(odd))
	}
	if got := drain(all); len(got) != 4 {
		t.Fatalf("the other subscriber got %v, want all four events", got)
	}
}
