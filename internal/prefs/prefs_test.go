package prefs_test

import (
	"errors"
	"maps"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/prefs"
)

func differs(left, right domain.Preferences) bool {
	return !reflect.DeepEqual(left, right)
}

func status(mode domain.StatusMode) domain.PreferencesChange {
	return domain.PreferencesChange{StatusMessages: &mode}
}

func TestDoNotDisturbSurvivesSavingAndExpiresAtTheChosenTime(t *testing.T) {
	current := prefs.Default()
	for _, until := range []domain.UnixMilli{900, -1, 0} {
		next, err := prefs.Apply(current, domain.PreferencesChange{DoNotDisturbUntil: &until})
		if err != nil || next.Revision != current.Revision+1 {
			t.Fatalf("update %d: %+v (%v)", until, next, err)
		}
		document, err := prefs.Encode(next)
		if err != nil {
			t.Fatal(err)
		}
		current = prefs.Decode(document)
		if differs(current, next) {
			t.Fatalf("lost preference: %+v", current)
		}
		for _, instant := range []domain.UnixMilli{0, 899, 900, 901} {
			if current.Quiet(instant) != (until == -1 || until > instant) {
				t.Fatalf("quiet until %d at %d", until, instant)
			}
		}
	}
	invalid := domain.UnixMilli(-2)
	if _, err := prefs.Apply(current, domain.PreferencesChange{DoNotDisturbUntil: &invalid}); err == nil {
		t.Fatal("accepted invalid pause")
	}
}

func TestAChangeMovesTheRevisionOnlyWhenSomethingChanged(t *testing.T) {
	start := prefs.Default()
	if start.StatusMessages != domain.StatusGrouped || start.Revision != 0 {
		t.Fatalf("joins and leaves start grouped at revision 0, got %+v", start)
	}
	hidden, err := prefs.Apply(start, status(domain.StatusHidden))
	if err != nil || hidden.StatusMessages != domain.StatusHidden || hidden.Revision != 1 {
		t.Fatalf("hiding them should give revision 1, got %+v (%v)", hidden, err)
	}
	again, err := prefs.Apply(hidden, status(domain.StatusHidden))
	if err != nil || differs(again, hidden) {
		t.Errorf("the same value again changes nothing, got %+v (%v)", again, err)
	}
	if same, err := prefs.Apply(hidden, domain.PreferencesChange{}); err != nil || differs(same, hidden) {
		t.Errorf("an empty change changes nothing, got %+v (%v)", same, err)
	}
}

func TestAnUnknownValueIsRefusedAndLeavesTheOldOne(t *testing.T) {
	start := prefs.Default()
	kept, err := prefs.Apply(start, status("sometimes"))
	if err == nil || differs(kept, start) {
		t.Fatalf("want an error and the old preferences, got %+v (%v)", kept, err)
	}
}

func TestGIFPlaybackDefaultsToAutomaticAndSavesWithoutEnablingPreviews(t *testing.T) {
	start := prefs.Default()
	if start.GIFPlayback != domain.GIFAutomatic {
		t.Fatalf("GIFs start at %q", start.GIFPlayback)
	}
	for _, raw := range []string{`{"linkPreviews":true}`, `{"linkPreviews":true,"gifPlayback":"sometimes"}`, `{"linkPreviews":true,"gifPlayback":false}`} {
		if got := prefs.Decode([]byte(raw)); got.GIFPlayback != domain.GIFAutomatic || !got.LinkPreviews {
			t.Errorf("%s decoded as %+v", raw, got)
		}
	}
	changed, err := prefs.Apply(start, domain.PreferencesChange{GIFPlayback: new(domain.GIFHoverOrTap)})
	if err != nil || changed.GIFPlayback != domain.GIFHoverOrTap || changed.Revision != 1 || changed.LinkPreviews {
		t.Fatalf("changing GIFs gave %+v, %v", changed, err)
	}
	document, err := prefs.Encode(changed)
	if err != nil || differs(prefs.Decode(document), changed) {
		t.Fatalf("saving GIFs gave %s, %v", document, err)
	}
	if kept, err := prefs.Apply(changed, domain.PreferencesChange{GIFPlayback: new(domain.GIFPlayback("sometimes"))}); err == nil || differs(kept, changed) {
		t.Fatalf("unknown playback gave %+v, %v", kept, err)
	}
}

func TestAlertTimingDefaultsToAwayAndKeepsOnlyKnownChoices(t *testing.T) {
	for _, raw := range []string{`{}`, `{"alertTiming":"sometimes"}`, `{"alertTiming":3}`} {
		if got := prefs.Decode([]byte(raw)); got.AlertTiming != domain.AlertWhenAway {
			t.Errorf("%s decoded as %q", raw, got.AlertTiming)
		}
	}
	changed, err := prefs.Apply(prefs.Default(), domain.PreferencesChange{AlertTiming: new(domain.AlertAlways)})
	if err != nil || changed.AlertTiming != domain.AlertAlways {
		t.Fatalf("changing the timing gave %+v, %v", changed, err)
	}
	document, err := prefs.Encode(changed)
	if err != nil || differs(prefs.Decode(document), changed) {
		t.Fatalf("saving the timing gave %s, %v", document, err)
	}
	if kept, err := prefs.Apply(changed, domain.PreferencesChange{AlertTiming: new(domain.AlertTiming("sometimes"))}); err == nil || differs(kept, changed) {
		t.Fatalf("an unknown timing gave %+v, %v", kept, err)
	}
}

func TestAStoredDocumentIsReadBackAndBadPartsFallBackToTheDefault(t *testing.T) {
	saved, err := prefs.Apply(prefs.Default(), status(domain.StatusEach))
	if err != nil {
		t.Fatal(err)
	}
	document, err := prefs.Encode(saved)
	if err != nil {
		t.Fatal(err)
	}
	if got := prefs.Decode(document); differs(got, saved) {
		t.Errorf("want %+v back, got %+v", saved, got)
	}
	for name, raw := range map[string]string{
		"empty":         "",
		"not json":      "{",
		"unknown value": `{"revision":4,"statusMessages":"sometimes"}`,
		"negative":      `{"revision":-3}`,
	} {
		got := prefs.Decode([]byte(raw))
		if got.StatusMessages != domain.StatusGrouped || got.Revision < 0 {
			t.Errorf("%s: want the default status mode and no negative revision, got %+v", name, got)
		}
	}
	if got := prefs.Decode([]byte(`{"revision":4,"statusMessages":"sometimes","later":true}`)); got.Revision != 4 {
		t.Errorf("a bad field keeps the good ones, got %+v", got)
	}
}

func TestAClickOnANetworkNameOpensItsMessagesUntilItIsSetToFold(t *testing.T) {
	start := prefs.Default()
	if start.NetworkClick != domain.NetworkClickMessages {
		t.Fatalf("a click opens the server messages at first, got %+v", start)
	}
	fold := domain.NetworkClickFold
	folding, err := prefs.Apply(start, domain.PreferencesChange{NetworkClick: &fold})
	if err != nil || folding.NetworkClick != domain.NetworkClickFold || folding.Revision != 1 || folding.StatusMessages != start.StatusMessages {
		t.Fatalf("setting it to fold gave %+v (%v), want fold at revision 1 with the rest kept", folding, err)
	}
	odd := domain.NetworkClick("teleport")
	if kept, err := prefs.Apply(folding, domain.PreferencesChange{NetworkClick: &odd}); err == nil || differs(kept, folding) {
		t.Errorf("an unknown click gave %+v (%v), want an error and the old value", kept, err)
	}
	document, err := prefs.Encode(folding)
	if err != nil {
		t.Fatal(err)
	}
	if got := prefs.Decode(document); differs(got, folding) {
		t.Errorf("want %+v back, got %+v", folding, got)
	}
	if got := prefs.Decode([]byte(`{"revision":2,"statusMessages":"each","networkClick":"teleport"}`)); got.NetworkClick != domain.NetworkClickMessages || got.StatusMessages != domain.StatusEach {
		t.Errorf("an unknown click falls back to opening the messages and keeps the rest, got %+v", got)
	}
}

func TestNetworkIconsStayOnUntilTurnedOffAndAnOlderDocumentKeepsThemOn(t *testing.T) {
	start := prefs.Default()
	if !start.NetworkIcons {
		t.Fatalf("network icons start on, got %+v", start)
	}
	off := false
	quiet, err := prefs.Apply(start, domain.PreferencesChange{NetworkIcons: &off})
	if err != nil || quiet.NetworkIcons || quiet.Revision != 1 {
		t.Fatalf("turning icons off gave %+v (%v), want them off at revision 1", quiet, err)
	}
	document, err := prefs.Encode(quiet)
	if err != nil {
		t.Fatal(err)
	}
	if got := prefs.Decode(document); differs(got, quiet) {
		t.Errorf("want %+v back, got %+v", quiet, got)
	}
	if got := prefs.Decode([]byte(`{"revision":4,"statusMessages":"each"}`)); !got.NetworkIcons {
		t.Errorf("a document saved before the setting existed turns icons off: %+v", got)
	}
}

func TestMutedNetworksGatherAtTheEndUntilTurnedOffAndAnOlderDocumentGathersThem(t *testing.T) {
	start := prefs.Default()
	if !start.GatherMuted {
		t.Fatalf("muted networks gather at the end at first, got %+v", start)
	}
	off := false
	spread, err := prefs.Apply(start, domain.PreferencesChange{GatherMuted: &off})
	if err != nil || spread.GatherMuted || spread.Revision != 1 || !spread.NetworkIcons {
		t.Fatalf("turning it off gave %+v (%v), want it off at revision 1 with the rest kept", spread, err)
	}
	document, err := prefs.Encode(spread)
	if err != nil {
		t.Fatal(err)
	}
	if got := prefs.Decode(document); differs(got, spread) {
		t.Errorf("want %+v back, got %+v", spread, got)
	}
	if got := prefs.Decode([]byte(`{"revision":4,"networkIcons":false}`)); !got.GatherMuted || got.NetworkIcons {
		t.Errorf("a document saved before the setting existed reads as %+v, want muted networks gathered and icons kept off", got)
	}
}

func TestLinkPreviewsStartOffAndTheHiddenSitesAreAListOfSiteNames(t *testing.T) {
	start := prefs.Default()
	if start.LinkPreviews || len(start.NeverPreview) != 0 {
		t.Fatalf("previews start off with no hidden sites, got %+v", start)
	}
	on := true
	shown, err := prefs.Apply(start, domain.PreferencesChange{LinkPreviews: &on})
	if err != nil || !shown.LinkPreviews || shown.Revision != 1 {
		t.Fatalf("turning previews on gave %+v (%v)", shown, err)
	}
	sites := []string{"youtube.com", "example.org", "youtube.com"}
	hidden, err := prefs.Apply(shown, domain.PreferencesChange{NeverPreview: &sites})
	if err != nil || !reflect.DeepEqual(hidden.NeverPreview, []string{"example.org", "youtube.com"}) || hidden.Revision != 2 {
		t.Errorf("hiding youtube.com twice and example.org gave %v at revision %d (%v), want both once, in order, at revision 2", hidden.NeverPreview, hidden.Revision, err)
	}
	reordered := []string{"youtube.com", "example.org"}
	if same, err := prefs.Apply(hidden, domain.PreferencesChange{NeverPreview: &reordered}); err != nil || same.Revision != hidden.Revision {
		t.Errorf("the same sites in another order gave revision %d (%v), want no change", same.Revision, err)
	}
	for _, bad := range []string{"localhost", "Example.org", "https://example.org/", "a b.com"} {
		list := []string{"fine.com", bad}
		if kept, err := prefs.Apply(hidden, domain.PreferencesChange{NeverPreview: &list}); err == nil || differs(kept, hidden) {
			t.Errorf("hiding %q gave %+v (%v), want an error and the old list", bad, kept, err)
		}
	}
	fewer := []string{"example.org"}
	again, err := prefs.Apply(hidden, domain.PreferencesChange{NeverPreview: &fewer})
	if err != nil || !reflect.DeepEqual(again.NeverPreview, []string{"example.org"}) || !reflect.DeepEqual(hidden.NeverPreview, []string{"example.org", "youtube.com"}) {
		t.Errorf("showing youtube.com again gave %v and left the old list as %v", again.NeverPreview, hidden.NeverPreview)
	}
	document, err := prefs.Encode(again)
	if err != nil {
		t.Fatal(err)
	}
	if got := prefs.Decode(document); differs(got, again) {
		t.Errorf("want %+v back, got %+v", again, got)
	}
	if got := prefs.Decode([]byte(`{"linkPreviews":true,"neverPreview":["b.com","a.com","b.com","not a site"]}`)); !got.LinkPreviews || !reflect.DeepEqual(got.NeverPreview, []string{"a.com", "b.com"}) {
		t.Errorf("a stored list reads back as %v, want it sorted with the bad and repeated entries dropped", got.NeverPreview)
	}
	if got := prefs.Decode([]byte(`{"revision":4}`)); got.LinkPreviews {
		t.Errorf("a document saved before the setting existed turns previews on: %+v", got)
	}
	many := make([]string, 501)
	for index := range many {
		many[index] = "site" + strconv.Itoa(index) + ".com"
	}
	if _, err := prefs.Apply(start, domain.PreferencesChange{NeverPreview: &many}); err == nil {
		t.Errorf("501 hidden sites were taken, want a refusal above 500")
	}
}

func TestCleanedImagePreferences(t *testing.T) {
	old := prefs.Decode([]byte(`{"revision":4,"networkIcons":false}`))
	if old.ImageMode != "optimized" || old.ImageFormat != "webp" || old.ImageQuality != 85 || old.ImageEdge != 2048 {
		t.Fatalf("existing account: %+v", old)
	}
	change := domain.PreferencesChange{ImageMode: new(domain.ImageResolution), ImageFormat: new(domain.ImageJPEG), ImageQuality: new(70), ImageEdge: new(4096)}
	next, err := prefs.Apply(old, change)
	if err != nil || next.NetworkIcons || next.Revision != 5 || next.ImageMode != "resolution" || next.ImageFormat != "jpeg" || next.ImageQuality != 70 || next.ImageEdge != 4096 {
		t.Fatalf("saved: %+v (%v)", next, err)
	}
	doc, err := prefs.Encode(next)
	if err != nil || differs(prefs.Decode(doc), next) {
		t.Fatalf("reload: %s (%v)", doc, err)
	}
	for _, bad := range []domain.PreferencesChange{
		{ImageMode: new(domain.ImageMode("original"))}, {ImageFormat: new(domain.ImageFormat("gif"))},
		{ImageQuality: new(0)}, {ImageQuality: new(96)}, {ImageEdge: new(0)}, {ImageEdge: new(4097)},
	} {
		bad.NetworkIcons = new(true)
		if kept, err := prefs.Apply(next, bad); err == nil || differs(kept, next) {
			t.Fatalf("accepted invalid choice: %+v", kept)
		}
	}
}

func TestEmojiPreferences(t *testing.T) {
	old := prefs.Decode([]byte(`{"revision":7}`))
	if !old.Emoticons || old.EmojiTone != 0 {
		t.Fatalf("unexpected defaults: %+v", old)
	}
	for tone := range 6 {
		next, err := prefs.Apply(old, domain.PreferencesChange{EmojiTone: &tone, Emoticons: new(false)})
		if err != nil || next.Emoticons || next.EmojiTone != tone || next.Revision != 8 {
			t.Fatalf("tone %d: %+v (%v)", tone, next, err)
		}
		raw, err := prefs.Encode(next)
		if err != nil || differs(prefs.Decode(raw), next) {
			t.Fatalf("round trip: %s (%v)", raw, err)
		}
	}
	for _, tone := range []int{-1, 6} {
		if got, err := prefs.Apply(old, domain.PreferencesChange{EmojiTone: &tone}); err == nil || differs(got, old) {
			t.Errorf("accepted invalid tone %d", tone)
		}
	}
}

func TestUnreadBadges(t *testing.T) {
	for _, raw := range []string{`{"networkIcons":false}`, `{"networkIcons":false,"unreadBadges":"none"}`, `{"networkIcons":false,"unreadBadges":3}`} {
		if got := prefs.Decode([]byte(raw)); got.UnreadBadges != domain.BadgesAll || got.NetworkIcons {
			t.Fatalf("decoding %s gave %+v", raw, got)
		}
	}
	start := prefs.Default()
	changed, err := prefs.Apply(start, domain.PreferencesChange{UnreadBadges: new(domain.BadgesMentions)})
	if err != nil || changed.UnreadBadges != domain.BadgesMentions || changed.Revision != 1 {
		t.Fatalf("saving mentions only gave %+v, %v", changed, err)
	}
	document, err := prefs.Encode(changed)
	if err != nil || differs(prefs.Decode(document), changed) {
		t.Fatalf("saved badges did not survive a reload: %s, %v", document, err)
	}
	if got, err := prefs.Apply(changed, domain.PreferencesChange{UnreadBadges: new(domain.UnreadBadges("none")), NetworkIcons: new(false)}); err == nil || differs(got, changed) {
		t.Fatalf("invalid change gave %+v, %v", got, err)
	}
	if got, err := prefs.Apply(changed, domain.PreferencesChange{UnreadBadges: new(domain.BadgesAll)}); err != nil || got.UnreadBadges != domain.BadgesAll || got.Revision != 2 {
		t.Fatalf("restoring all unread gave %+v, %v", got, err)
	}
}

func sharing(choices domain.Appearance) domain.PreferencesChange {
	return domain.PreferencesChange{ShareAppearance: &domain.AppearanceWrite{UserID: "a1", Choices: choices}}
}

func TestAnAppearanceIsSharedOnceAndSurvivesOlderChanges(t *testing.T) {
	look := domain.Appearance{Theme: "from-a-newer-client", Mode: "system", Font: "inter", Variations: map[string]string{"nord": "frost", "wave": "green", "catppuccin": "peach"}}
	for name, choices := range map[string]domain.Appearance{"custom": look, "untouched": {}} {
		shared, err := prefs.Apply(prefs.Default(), sharing(choices))
		if err != nil || shared.Revision != 1 || shared.Appearance == nil || !reflect.DeepEqual(*shared.Appearance, choices) {
			t.Fatalf("%s: got %+v (%v)", name, shared, err)
		}
		again, err := prefs.Apply(shared, sharing(domain.Appearance{Theme: "nord"}))
		if !errors.Is(err, prefs.ErrAppearanceShared) || differs(again, shared) {
			t.Errorf("%s: a second first publication gave %+v (%v)", name, again, err)
		}
		hidden, err := prefs.Apply(shared, status(domain.StatusHidden))
		if err != nil || !reflect.DeepEqual(hidden.Appearance, shared.Appearance) {
			t.Errorf("%s: a change without the field gave %+v (%v)", name, hidden, err)
		}
		document, err := prefs.Encode(hidden)
		if err != nil {
			t.Fatal(err)
		}
		if stored := prefs.Decode(document); differs(stored, hidden) {
			t.Errorf("%s: stored %+v, read %+v", name, hidden, stored)
		}
		for range 32 {
			if same, err := prefs.Apply(hidden, status(domain.StatusHidden)); err != nil || same.Revision != hidden.Revision {
				t.Fatalf("%s: repeating a change moved the revision to %d (%v)", name, same.Revision, err)
			}
		}
	}
}

func editing(choices domain.Appearance) domain.PreferencesChange {
	return domain.PreferencesChange{ChangeAppearance: &domain.AppearanceWrite{UserID: "a1", Choices: choices}}
}

func TestAnEditOfASharedAppearanceKeepsWhatItLeavesOut(t *testing.T) {
	if got, err := prefs.Apply(prefs.Default(), editing(domain.Appearance{Theme: "nord"})); !errors.Is(err, prefs.ErrAppearanceUnshared) || differs(got, prefs.Default()) {
		t.Fatalf("an edit before the first publication gave %+v (%v)", got, err)
	}
	untouched, err := prefs.Apply(prefs.Default(), sharing(domain.Appearance{}))
	if err != nil {
		t.Fatal(err)
	}
	first, err := prefs.Apply(untouched, editing(domain.Appearance{Variations: map[string]string{"nord": "frost"}}))
	if want := (domain.Appearance{Variations: map[string]string{"nord": "frost"}}); err != nil || !reflect.DeepEqual(*first.Appearance, want) {
		t.Errorf("the first accent gave %+v (%v)", first.Appearance, err)
	}
	look := domain.Appearance{Theme: "from-a-newer-client", Mode: "sepia", Font: "inter", Size: "large", Variations: map[string]string{"nord": "frost", "wave": "green"}}
	for name, test := range map[string]struct {
		edit domain.Appearance
		want func(*domain.Appearance)
	}{
		"theme":           {domain.Appearance{Theme: "nord"}, func(a *domain.Appearance) { a.Theme = "nord" }},
		"mode":            {domain.Appearance{Mode: "dark"}, func(a *domain.Appearance) { a.Mode = "dark" }},
		"font":            {domain.Appearance{Font: "theme"}, func(a *domain.Appearance) { a.Font = "theme" }},
		"size":            {domain.Appearance{Size: "huge"}, func(a *domain.Appearance) { a.Size = "huge" }},
		"accent":          {domain.Appearance{Variations: map[string]string{"nord": "aurora"}}, func(a *domain.Appearance) { a.Variations["nord"] = "aurora" }},
		"another accent":  {domain.Appearance{Variations: map[string]string{"later": "teal"}}, func(a *domain.Appearance) { a.Variations["later"] = "teal" }},
		"theme and mode":  {domain.Appearance{Theme: "nord", Mode: "light"}, func(a *domain.Appearance) { a.Theme, a.Mode = "nord", "light" }},
		"nothing at all":  {domain.Appearance{}, func(*domain.Appearance) {}},
		"the same choice": {domain.Appearance{Size: "large"}, func(*domain.Appearance) {}},
	} {
		shared, err := prefs.Apply(prefs.Default(), sharing(look))
		if err != nil {
			t.Fatal(err)
		}
		want := look
		want.Variations = maps.Clone(look.Variations)
		test.want(&want)
		revision := shared.Revision
		if !reflect.DeepEqual(want, look) {
			revision++
		}
		got, err := prefs.Apply(shared, editing(test.edit))
		if err != nil || got.Revision != revision || !reflect.DeepEqual(*got.Appearance, want) {
			t.Errorf("%s: got %+v at %d (%v), want %+v at %d", name, got.Appearance, got.Revision, err, want, revision)
		}
		if !reflect.DeepEqual(*shared.Appearance, look) {
			t.Errorf("%s: the edit changed the saved appearance in place to %+v", name, shared.Appearance)
		}
	}
}

func TestAnEditThatDoesNotFitIsRefusedWhole(t *testing.T) {
	full := make(map[string]string)
	for i := range 500 {
		full[strconv.Itoa(i)] = "red"
	}
	shared, err := prefs.Apply(prefs.Default(), sharing(domain.Appearance{Variations: full}))
	if err != nil {
		t.Fatal(err)
	}
	for name, edit := range map[string]domain.Appearance{
		"a long theme":     {Theme: strings.Repeat("a", 101), Size: "large"},
		"an empty accent":  {Theme: "nord", Variations: map[string]string{"1": ""}},
		"one accent extra": {Theme: "nord", Variations: map[string]string{"nord": "frost"}},
	} {
		if got, err := prefs.Apply(shared, editing(edit)); err == nil || differs(got, shared) {
			t.Errorf("%s was accepted: %+v", name, got.Appearance)
		}
	}
	if got, err := prefs.Apply(shared, editing(domain.Appearance{Variations: map[string]string{"1": "blue"}})); err != nil || got.Appearance.Variations["1"] != "blue" {
		t.Errorf("a full list refused a change of one accent: %v", err)
	}
}

func TestAnAppearanceThatCannotBeAChoiceIsRefused(t *testing.T) {
	long := strings.Repeat("a", 101)
	crowd := make(map[string]string)
	for i := range 501 {
		crowd[strconv.Itoa(i)] = "red"
	}
	for name, choices := range map[string]domain.Appearance{
		"a long theme":      {Theme: long},
		"a control in mode": {Mode: "da\nrk"},
		"an empty accent":   {Variations: map[string]string{"nord": ""}},
		"a nameless theme":  {Variations: map[string]string{"": "red"}},
		"a crowd":           {Variations: crowd},
	} {
		if got, err := prefs.Apply(prefs.Default(), sharing(choices)); err == nil || differs(got, prefs.Default()) {
			t.Errorf("%s was accepted: %+v", name, got)
		}
	}
}

func TestAStoredAppearanceKeepsItsReadableParts(t *testing.T) {
	for document, want := range map[string]*domain.Appearance{
		`{"revision":3}`:                     nil,
		`{"revision":3,"appearance":null}`:   nil,
		`{"revision":3,"appearance":"nord"}`: nil,
		`{"revision":3,"appearance":{}}`:     {},
		`{"revision":3,"appearance":{"theme":7,"font":"inter","spacing":"wide","variations":{"nord":"frost","wave":2}}}`: {
			Font: "inter", Variations: map[string]string{"nord": "frost"},
		},
	} {
		if got := prefs.Decode([]byte(document)); got.Revision != 3 || !reflect.DeepEqual(got.Appearance, want) {
			t.Errorf("%s gave %+v", document, got)
		}
	}
}
