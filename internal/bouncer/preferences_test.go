package bouncer

import (
	"context"
	"errors"
	"reflect"
	"strconv"
	"sync"
	"testing"

	"github.com/rs/zerolog"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/hub"
)

func TestPreferencesAreSharedAndOutliveARestart(t *testing.T) {
	started := startChat(t)
	ctx := t.Context()
	if got, err := started.bouncer.Preferences(ctx); err != nil || got.StatusMessages != domain.StatusGrouped || got.Revision != 0 {
		t.Fatalf("a new bouncer groups joins and leaves, got %+v (%v)", got, err)
	}
	snapshot, events, err := started.bouncer.Watch(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(events.Close)
	if snapshot.Preferences.StatusMessages != domain.StatusGrouped {
		t.Errorf("the snapshot carries the preferences, got %+v", snapshot.Preferences)
	}

	hidden := domain.StatusHidden
	changed, err := started.bouncer.ChangePreferences(ctx, domain.PreferencesChange{StatusMessages: &hidden})
	if err != nil || changed.StatusMessages != domain.StatusHidden || changed.Revision != 1 {
		t.Fatalf("a change is applied with the next revision, got %+v (%v)", changed, err)
	}
	started.waitFor(t, "the change to be shared", func(event domain.Event) bool {
		shared, ok := event.(domain.PreferencesChanged)
		return ok && reflect.DeepEqual(shared.Preferences, changed)
	})
	if same, err := started.bouncer.ChangePreferences(ctx, domain.PreferencesChange{StatusMessages: &hidden}); err != nil || !reflect.DeepEqual(same, changed) {
		t.Errorf("a change to the same value keeps the revision, got %+v (%v)", same, err)
	}

	odd := domain.StatusMode("sometimes")
	if _, err := started.bouncer.ChangePreferences(ctx, domain.PreferencesChange{StatusMessages: &odd}); !errors.Is(err, ErrInvalid) {
		t.Errorf("an unknown mode is refused as invalid, got %v", err)
	}
	if got, err := started.bouncer.Preferences(ctx); err != nil || !reflect.DeepEqual(got, changed) {
		t.Errorf("a refused change keeps the old preferences, got %+v (%v)", got, err)
	}

	reopened := restart(t, started)
	if got, err := reopened.Preferences(ctx); err != nil || !reflect.DeepEqual(got, changed) {
		t.Errorf("the preferences outlive a restart, got %+v (%v)", got, err)
	}
	if snapshot, err := reopened.Snapshot(ctx); err != nil || !reflect.DeepEqual(snapshot.Preferences, changed) {
		t.Errorf("the first snapshot after a restart has the saved preferences, got %+v (%v)", snapshot.Preferences, err)
	}
}

func TestSettingsWaitUntilTheyAreLoaded(t *testing.T) {
	started := startChat(t)
	idle := New(started.bouncer.store, hub.New(), zerolog.Nop(), Options{Timing: fastTiming})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := idle.Preferences(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("preferences are not read before they are loaded, got %v", err)
	}
	if _, err := idle.MentionWords(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("mention words are not read before they are loaded, got %v", err)
	}
	if _, err := idle.Snapshot(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("a snapshot is not taken before the settings are loaded, got %v", err)
	}
}

func restart(t *testing.T, started chat) *Bouncer {
	t.Helper()
	reopened := New(started.bouncer.store, hub.New(), zerolog.Nop(), Options{Timing: fastTiming})
	runCtx, stop := context.WithCancel(t.Context())
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		if err := reopened.Run(runCtx); err != nil {
			t.Error(err)
		}
	}()
	t.Cleanup(func() {
		stop()
		<-stopped
	})
	return reopened
}

func TestOnlyOneDeviceSharesItsAppearanceFirst(t *testing.T) {
	started := startChat(t)
	ctx := t.Context()
	const devices = 8
	type result struct {
		theme string
		saved domain.Preferences
		err   error
	}
	var results [devices]result
	var sharing sync.WaitGroup
	start := make(chan struct{})
	for device := range devices {
		sharing.Go(func() {
			theme := "theme-" + strconv.Itoa(device)
			<-start
			saved, err := started.bouncer.ChangePreferences(ctx, domain.PreferencesChange{
				ShareAppearance: &domain.AppearanceWrite{UserID: "a1", Choices: domain.Appearance{Theme: theme}},
			})
			results[device] = result{theme, saved, err}
		})
	}
	close(start)
	sharing.Wait()
	var winners []result
	for _, got := range results {
		if got.err == nil {
			winners = append(winners, got)
		} else if !errors.Is(got.err, ErrConflict) {
			t.Errorf("%s was refused with %v", got.theme, got.err)
		}
	}
	if len(winners) != 1 || winners[0].saved.Appearance.Theme != winners[0].theme || winners[0].saved.Revision != 1 {
		t.Fatalf("want exactly one winner that got its own appearance back, got %+v", winners)
	}
	hidden := domain.StatusHidden
	if _, err := started.bouncer.ChangePreferences(ctx, domain.PreferencesChange{StatusMessages: &hidden}); err != nil {
		t.Fatal(err)
	}
	if got, err := restart(t, started).Preferences(ctx); err != nil || got.Appearance == nil || got.Appearance.Theme != winners[0].theme {
		t.Errorf("after an older change and a restart the appearance is %+v (%v)", got.Appearance, err)
	}
}

func TestDevicesEditingASharedAppearanceAtOnceLoseNoSetting(t *testing.T) {
	started := startChat(t)
	ctx := t.Context()
	edit := func(choices domain.Appearance) (domain.Preferences, error) {
		return started.bouncer.ChangePreferences(ctx, domain.PreferencesChange{ChangeAppearance: &domain.AppearanceWrite{UserID: "a1", Choices: choices}})
	}
	if _, err := edit(domain.Appearance{Theme: "nord"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("an edit before the first publication gave %v, want a conflict", err)
	}
	if _, err := started.bouncer.ChangePreferences(ctx, domain.PreferencesChange{ShareAppearance: &domain.AppearanceWrite{UserID: "a1", Choices: domain.Appearance{Font: "inter"}}}); err != nil {
		t.Fatal(err)
	}
	const devices = 8
	var saved [devices]domain.Preferences
	var editing sync.WaitGroup
	start := make(chan struct{})
	for device := range devices {
		editing.Go(func() {
			name := strconv.Itoa(device)
			<-start
			got, err := edit(domain.Appearance{Size: "size-" + name, Variations: map[string]string{"theme-" + name: "red"}})
			if err != nil {
				t.Error(err)
			}
			saved[device] = got
		})
	}
	close(start)
	editing.Wait()
	latest := saved[0]
	for device, got := range saved {
		if got.Appearance.Size != "size-"+strconv.Itoa(device) {
			t.Errorf("device %d was answered with %+v", device, got.Appearance)
		}
		if got.Revision > latest.Revision {
			latest = got
		}
	}
	if latest.Revision != 1+devices || latest.Appearance.Font != "inter" || len(latest.Appearance.Variations) != devices {
		t.Fatalf("the last accepted edit left %+v at %d", latest.Appearance, latest.Revision)
	}
	if got, err := restart(t, started).Preferences(ctx); err != nil || !reflect.DeepEqual(got, latest) {
		t.Errorf("after a restart the appearance is %+v (%v), want %+v", got.Appearance, err, latest.Appearance)
	}
}
