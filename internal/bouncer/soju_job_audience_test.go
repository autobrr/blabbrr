package bouncer

import (
	"slices"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

func TestOldMessagesToTheOpsStayWithTheOps(t *testing.T) {
	long := time.Now().Add(-90 * 24 * time.Hour).Truncate(time.Second)
	archive := &simnet.Archive{Chats: map[string][]simnet.Archived{"#lounge": {
		{At: long, Nick: "zeph", Target: "#Lounge", Text: "in public", MsgID: "a"},
		{At: long.Add(time.Minute), Nick: "zeph", Target: "@#Lounge", Text: "silt: only \x02ops\x02", MsgID: "b"},
		{At: long.Add(time.Minute), Nick: "zeph", Target: "#Lounge", Text: "silt: only \x02ops\x02", MsgID: "c"},
		{At: long.Add(time.Hour), Nick: "silt", Target: "@+#Lounge", Command: "NOTICE", Text: "mine", MsgID: "d"},
	}}}
	_, login, names := startSojuWith(t, archive)
	started := startChat(t)
	if _, err := started.bouncer.SetMentionWords(t.Context(), []string{"lounge"}); err != nil {
		t.Fatal(err)
	}
	network := started.importOld(t, login, names...)[0]
	started.waitForJob(t, network, domain.SojuDone)
	room := wholeRoom(t, started.bouncer, started.room(t, network, "#Lounge").ID)
	want := []string{"in public", "@#Lounge: silt: only ops", "silt: only ops", "@+#Lounge: mine"}
	if got := textsOf(room); !slices.Equal(got, want) {
		t.Fatalf("the old messages read %q, want %q", got, want)
	}
	if !room[1].Highlight || room[3].Highlight || !room[3].Self || !slices.Equal(room[1].Style, []domain.Span{{Text: "@#Lounge: "}, {Text: "silt: only "}, {Text: "ops", Bold: true}}) {
		t.Errorf("the messages to the ops arrived as %+v and %+v", room[1], room[3])
	}
	page, err := started.bouncer.History(t.Context(), network, HistoryQuery{Kind: HistoryLatest, Target: "#Lounge", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	for i, aside := range []string{"", "@#Lounge", "", "@+#Lounge"} {
		if page.Messages[i].Origin.Aside != aside {
			t.Errorf("IRC clients hear that %q went to %q, want %q", page.Messages[i].Text, page.Messages[i].Origin.Aside, aside)
		}
	}
}
