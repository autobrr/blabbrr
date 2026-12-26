package history

import (
	"testing"

	"github.com/s0up4200/blabbrr/internal/domain"
)

func TestACopyToTheOpsStandsForItsOwnLine(t *testing.T) {
	r := openRooms(t)
	saved := r.say(t, said(r.lounge, 1000, "ivy", "@#lounge: ok"))
	copies := func() *Copies {
		found, err := r.reader.SojuCopies(t.Context(), CopySearch{Rooms: []domain.BufferID{r.lounge}, From: saved[0].Time, To: saved[0].Time, Whole: true})
		if err != nil {
			t.Fatal(err)
		}
		return found
	}
	logged := said(0, 1000, "ivy", "ok")
	kept := logged
	kept.Origin.User = "ivy@host"
	held := said(0, 1000, "ivy", "@+#Lounge: ok")
	held.Origin.Aside = "@+#Lounge"
	if _, found := copies().Take(kept); found {
		t.Error("a public message stands for one to the ops")
	}
	both := copies()
	both.Hold(held)
	for i, want := range []Copy{{ID: saved[0].ID, Held: -1}, {Held: 0}} {
		if got, found := both.Take(logged); !found || got != want {
			t.Errorf("line %d of the text log gives %+v, %v", i, got, found)
		}
	}
	if _, found := both.Take(logged); found {
		t.Error("two messages stand for three")
	}
	if older := copies().Older([]Draft{said(0, 1000, "ivy", "old"), logged}, saved[0].Time, 0); older != 1 {
		t.Errorf("live chat starts at line %d", older)
	}
}
