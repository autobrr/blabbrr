package domain

import (
	"testing"
)

func TestHistoryActivitySelection(t *testing.T) {
	none, err := ParseEvents(nil)
	if err != nil || none != 0 {
		t.Fatal("no exclusions by default")
	}
	some, err := ParseEvents([]string{"join, quit", "NICK", "nick"})
	if err != nil || !some.Includes(KindJoin) || !some.Includes(KindNick) || !some.Includes(KindQuit) || some.Includes(KindKick) {
		t.Fatal(some, err)
	}
	all, err := ParseEvents([]string{"activity"})
	if err != nil || all != AllEvents {
		t.Fatal(all, err)
	}
	for _, kind := range []MessageKind{KindPart, KindKick, KindTopic, KindMode} {
		if !all.Includes(kind) {
			t.Errorf("missing event %q", kind)
		}
	}
	for _, kind := range []MessageKind{KindAction, KindMessage, KindNotice, KindError, "", "join,", "join,away"} {
		if all.Includes(kind) {
			t.Errorf("unexpected event %q", kind)
		}
		if _, err := ParseEvents([]string{string(kind)}); err == nil {
			t.Errorf("accepted %q", kind)
		}
	}
}
