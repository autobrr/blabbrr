package history

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
)

func bracketed(text string) (string, int, bool) {
	end := strings.Index(text, "] ")
	if !strings.HasPrefix(text, "[") || end < 2 {
		return "", 0, false
	}
	return text[1:end], end + 2, true
}

func relayedLine(buffer domain.BufferID, minute int, text string) Draft {
	draft := line(buffer, minute, "Bridge", text)
	draft.Speaker, draft.Cut, _ = bracketed(text)
	return draft
}

type seen struct {
	nick string
	via  string
	text string
}

func seenIn(messages []domain.Message) []seen {
	out := make([]seen, len(messages))
	for index, message := range messages {
		out[index] = seen{message.Nick, message.Via, message.Text}
	}
	return out
}

func TestARelayedLineReadsAsItsSpeakerAndIsFoundByThem(t *testing.T) {
	opened := openRooms(t)
	ctx := t.Context()
	draft := relayedLine(opened.lounge, 0, "[ivy] hello there")
	draft.Style = []domain.Span{{Text: "[ivy] ", Fg: "#ff0000"}, {Text: "hello ", Bold: true}, {Text: "there"}}
	draft.Role = domain.RoleVoice
	stored := opened.say(t, draft)[0]
	want := []domain.Span{{Text: "hello ", Bold: true}, {Text: "there"}}
	if stored.Nick != "ivy" || stored.Via != "Bridge" || stored.Text != "hello there" || !slices.Equal(stored.Style, want) || stored.Role != "" {
		t.Fatalf("the relayed line was stored as %+v, want ivy saying hello there via Bridge with the name's colour gone", stored)
	}
	page, err := opened.reader.Page(ctx, opened.lounge, Latest(), 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Messages) != 1 || page.Messages[0].Nick != "ivy" || page.Messages[0].Via != "Bridge" || !slices.Equal(page.Messages[0].Style, want) {
		t.Fatalf("the relayed line reads back as %+v", page.Messages)
	}
	for search, hits := range map[string]int{"from:ivy": 1, "from:IVY hello": 1, "from:Bridge": 0} {
		found, err := opened.reader.Search(ctx, SearchRequest{Text: search, Limit: 10})
		if err != nil {
			t.Fatal(err)
		}
		if len(found.Hits) != hits {
			t.Errorf("%q found %d lines, want %d", search, len(found.Hits), hits)
		}
	}
	answer := line(opened.lounge, 1, "oak", "ivy: welcome")
	answer.Reply = ReplyTarget{Nick: "ivy", Within: time.Hour}
	answered := opened.say(t, answer)[0]
	if answered.Reply == nil || answered.Reply.To != stored.ID || answered.Reply.Nick != "ivy" || answered.Reply.Snippet != "hello there" {
		t.Errorf("an answer to ivy links to %+v, want the relayed line with ivy's words", answered.Reply)
	}
	echo := relayedLine(opened.lounge, 2, "[ivy] ivy: note to self")
	echo.Reply = ReplyTarget{Nick: "ivy", Within: time.Hour}
	if self := opened.say(t, echo)[0]; self.Reply != nil {
		t.Errorf("ivy talking to herself through the bridge links to %+v, want no link", self.Reply)
	}
}

func TestALineWithoutWordsAfterTheNameStaysWithTheRelay(t *testing.T) {
	opened := openRooms(t)
	draft := line(opened.lounge, 0, "Bridge", "[ivy] ")
	draft.Speaker, draft.Cut = "ivy", 6
	if stored := opened.say(t, draft)[0]; stored.Nick != "Bridge" || stored.Via != "" || stored.Text != "[ivy] " {
		t.Errorf("an empty relayed line was stored as %+v, want it left as Bridge's own", stored)
	}
}

func TestSavingARelayRelabelsItsEarlierLinesAndUndoingItGivesThemBack(t *testing.T) {
	opened := openRooms(t)
	ctx := t.Context()
	opened.say(t,
		line(opened.lounge, 0, "Bridge", "[ivy] one"),
		line(opened.lounge, 1, "Bridge", "[oak] two"),
		line(opened.lounge, 2, "Bridge", "welcome all"),
		line(opened.lounge, 3, "carol", "[ivy] carol is no bridge"),
		line(opened.help, 4, "Bridge", "[ivy] another channel"),
	)
	recent, err := opened.store.Recent(ctx, opened.lounge, "BRIDGE", 10)
	if err != nil || !slices.Equal(recent, []string{"welcome all", "[oak] two", "[ivy] one"}) {
		t.Fatalf("the recent lines of Bridge are %q (%v)", recent, err)
	}
	revised, err := opened.store.SaveRelay(ctx, Relay{Buffer: opened.lounge, Nick: "Bridge", Shape: "bracketed"}, bracketed)
	if err != nil {
		t.Fatal(err)
	}
	if got := seenIn(revised); !slices.Equal(got, []seen{{"ivy", "Bridge", "one"}, {"oak", "Bridge", "two"}}) {
		t.Fatalf("the relay revised %+v, want ivy's and oak's lines", got)
	}
	read := func(buffer domain.BufferID) []seen {
		page, err := opened.reader.Page(ctx, buffer, Latest(), 10)
		if err != nil {
			t.Fatal(err)
		}
		return seenIn(page.Messages)
	}
	lounge := []seen{{"ivy", "Bridge", "one"}, {"oak", "Bridge", "two"}, {"Bridge", "", "welcome all"}, {"carol", "", "[ivy] carol is no bridge"}}
	if got := read(opened.lounge); !slices.Equal(got, lounge) {
		t.Errorf("after the relay #lounge reads %+v, want %+v", got, lounge)
	}
	if got := read(opened.help); !slices.Equal(got, []seen{{"Bridge", "", "[ivy] another channel"}}) {
		t.Errorf("a relay in #lounge changed #help: %+v", got)
	}
	if recent, err := opened.store.Recent(ctx, opened.lounge, "Bridge", 10); err != nil || !slices.Equal(recent, []string{"welcome all"}) {
		t.Errorf("after the relay the unread lines of Bridge are %q (%v), want only its own", recent, err)
	}
	relays, err := opened.store.Relays(ctx)
	if err != nil || !slices.Equal(relays, []Relay{{Buffer: opened.lounge, Nick: "bridge", Shape: "bracketed"}}) {
		t.Errorf("the saved relays are %+v (%v)", relays, err)
	}

	revised, err = opened.store.SaveRelay(ctx, Relay{Buffer: opened.lounge, Nick: "Bridge", Chosen: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := seenIn(revised); !slices.Equal(got, []seen{{"Bridge", "", "[ivy] one"}, {"Bridge", "", "[oak] two"}}) {
		t.Errorf("undoing the relay revised %+v, want both lines back with Bridge", got)
	}
	if got := read(opened.lounge); !slices.Equal(got[:2], []seen{{"Bridge", "", "[ivy] one"}, {"Bridge", "", "[oak] two"}}) {
		t.Errorf("after undoing the relay #lounge reads %+v", got)
	}
	relays, err = opened.store.Relays(ctx)
	if err != nil || !slices.Equal(relays, []Relay{{Buffer: opened.lounge, Nick: "bridge", Chosen: true}}) {
		t.Errorf("after undoing, the saved relays are %+v (%v), want Bridge marked as no relay", relays, err)
	}
	if _, err := opened.store.SaveRelay(ctx, Relay{Buffer: opened.lounge, Nick: "Bridge", Shape: "bracketed"}, nil); err == nil {
		t.Error("a relay with no way to read its lines was saved")
	}
}

func TestARelayRevisesOnlyItsNewestLines(t *testing.T) {
	opened := openRooms(t)
	drafts := make([]Draft, 0, revisedShown+20)
	for minute := range revisedShown + 20 {
		drafts = append(drafts, line(opened.lounge, minute, "Bridge", "[ivy] line"))
	}
	stored := opened.say(t, drafts...)
	revised, err := opened.store.SaveRelay(t.Context(), Relay{Buffer: opened.lounge, Nick: "Bridge", Shape: "bracketed"}, bracketed)
	if err != nil {
		t.Fatal(err)
	}
	if len(revised) != revisedShown || revised[0].ID != stored[20].ID || revised[len(revised)-1].ID != stored[len(stored)-1].ID {
		t.Errorf("the relay revised %d lines from %d, want the newest %d", len(revised), revised[0].ID, revisedShown)
	}
}

func TestUndoRelayRestoresEverySpellingOfOnlyThatBridge(t *testing.T) {
	opened := openRooms(t)
	var drafts []Draft
	for i, nick := range []string{"BRIDGE[1]", "Bridge", "bridge{1}", "BRIDGE[1]"} {
		draft := relayedLine(opened.lounge, i, "[ivy] chat")
		draft.Nick = nick
		drafts = append(drafts, draft)
	}
	opened.say(t, drafts...)
	revised, err := opened.store.SaveRelay(t.Context(), Relay{Buffer: opened.lounge, Nick: "bridge[1]", Chosen: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := seenIn(revised); !slices.Equal(got, []seen{{"BRIDGE[1]", "", "[ivy] chat"}, {"bridge{1}", "", "[ivy] chat"}, {"BRIDGE[1]", "", "[ivy] chat"}}) {
		t.Fatalf("restored the wrong lines: %+v", got)
	}
	hits, err := opened.reader.Search(t.Context(), SearchRequest{Text: "from:ivy", Limit: 10})
	if err != nil || len(hits.Hits) != 1 || hits.Hits[0].Via != "Bridge" {
		t.Fatalf("other bridge lost its speaker: %+v (%v)", hits, err)
	}
}
