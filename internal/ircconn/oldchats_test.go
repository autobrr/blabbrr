package ircconn_test

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/ircconn"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

func openOldChats(t *testing.T, archive *simnet.Archive, channels ...string) *ircconn.OldChats {
	t.Helper()
	return openOldChatsOn(t, simnet.Options{Upstreams: []simnet.Upstream{{Name: "sim", Host: "sim.test", Channels: channels, Archive: archive}}})
}

func openOldChatsOn(t *testing.T, options simnet.Options) *ircconn.OldChats {
	t.Helper()
	_, chats := oldChatsAndServer(t, options)
	return chats
}

func oldChatsAndServer(t *testing.T, options simnet.Options) (*simnet.Server, *ircconn.OldChats) {
	t.Helper()
	options.Accounts = map[string]string{"silt": "disposable"}
	server := startNetwork(t, options)
	chats, err := ircconn.OpenOldChats(t.Context(), ircconn.HistoryLogin{Address: server.Addr(), Account: "silt/sim@blabbrr-history", Password: "disposable", Nick: "silt", Network: "sim"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(chats.Close)
	return server, chats
}

func wholeChat(t *testing.T, chats *ircconn.OldChats, name string) (lines []ircconn.Line, pages int) {
	t.Helper()
	for through := ""; ; pages++ {
		page, err := chats.Page(t.Context(), name, through)
		if err != nil {
			t.Fatal(err)
		}
		if page.Skipped {
			t.Fatalf("%s skipped messages after %s", name, through)
		}
		lines = append(lines, page.Lines...)
		if len(page.Lines) == 0 && page.Through == through {
			return lines, pages
		}
		if pages > 500 {
			t.Fatalf("%s never ends, now at %s", name, page.Through)
		}
		through = page.Through
	}
}

func TestEveryOldMessageIsFetchedOnce(t *testing.T) {
	for chat := range 400 {
		random := rand.New(rand.NewPCG(7, uint64(chat)))
		textLogs := chat%2 == 0
		t.Run(fmt.Sprintf("%d text logs=%v", chat, textLogs), func(t *testing.T) {
			t.Parallel()
			at := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, -400-random.IntN(3000))
			pace := []int{5, 50, 5000}[chat/2%3]
			var stored []simnet.Archived
			var want []string
			for i := range random.IntN(4000) {
				switch random.IntN(40) {
				case 0:
					at = at.Truncate(24*time.Hour).AddDate(0, 0, 1+random.IntN(3))
				case 1:
					if random.IntN(20) == 0 {
						at = at.AddDate(0, 0, 80+random.IntN(400))
					}
				case 2, 3, 4, 5:
				default:
					at = at.Add(time.Duration(random.IntN(pace)) * time.Millisecond)
				}
				if at.After(time.Now()) {
					break
				}
				text := strconv.Itoa(i)
				if random.IntN(6) == 0 {
					text = "ok"
				}
				stored = append(stored, simnet.Archived{At: at, Nick: "zeph", Text: text, MsgID: "m" + strconv.Itoa(i)})
				want = append(want, text)
			}
			chats := openOldChats(t, &simnet.Archive{Chats: map[string][]simnet.Archived{"#room": stored}, TextLogs: textLogs})
			lines, pages := wholeChat(t, chats, "#room")
			got := make([]string, 0, len(lines))
			for i, line := range lines {
				got = append(got, line.Text)
				if i < len(stored) && !line.Time.Equal(kept(stored[i].At, textLogs)) {
					t.Fatalf("message %d has the time %v, want %v", i, line.Time, stored[i].At)
				}
			}
			if !slices.Equal(got, want) {
				at := 0
				for at < min(len(got), len(want)) && got[at] == want[at] {
					at++
				}
				t.Fatalf("fetched %d messages in %d pages, want %d. They part at %d", len(got), pages, len(want), at)
			}
		})
	}
}

func kept(at time.Time, textLogs bool) time.Time {
	if textLogs {
		return at.Truncate(time.Second)
	}
	return at.Truncate(time.Millisecond)
}

func TestABusyChatEnds(t *testing.T) {
	for _, textLogs := range []bool{false, true} {
		t.Run(strconv.FormatBool(textLogs), func(t *testing.T) {
			now := time.Now().UTC()
			archive := &simnet.Archive{TextLogs: textLogs, Chats: map[string][]simnet.Archived{"#room": {{At: now, Nick: "zeph", Text: "0"}}}}
			archive.Asked = func([]string) {
				for range 3 {
					said := len(archive.Chats["#room"])
					archive.Chats["#room"] = append(archive.Chats["#room"], simnet.Archived{At: now.Add(time.Duration(said) * 200 * time.Millisecond), Nick: "zeph", Text: strconv.Itoa(said)})
				}
			}
			lines, pages := wholeChat(t, openOldChats(t, archive), "#room")
			if pages > 10 {
				t.Fatalf("%d pages", pages)
			}
			for i, line := range lines {
				if line.Text != strconv.Itoa(i) {
					t.Fatalf("message %d is %q", i, line.Text)
				}
			}
		})
	}
}

func TestOldChatsAreAllListed(t *testing.T) {
	at := time.Now().UTC().Truncate(time.Second).AddDate(0, 0, -20)
	archive := &simnet.Archive{Chats: map[string][]simnet.Archived{"#quiet": {{At: at, Nick: "zeph", Text: "hi"}}}, Detached: []string{"#quiet"}, TextLogs: true}
	want := []string{"#quiet", "#busy"}
	for i := range 2500 {
		name := "nick" + strconv.Itoa(i)
		archive.Chats[name] = []simnet.Archived{{At: at.Add(time.Duration(i/7) * time.Second), Nick: name, Text: "hi"}}
		want = append(want, name)
	}
	chats, complete, err := openOldChats(t, archive, "#Quiet [joined, detached]", "#busy [joined]").List(t.Context())
	if err != nil || !complete {
		t.Fatalf("complete=%v: %v", complete, err)
	}
	got := make([]string, 0, len(chats))
	for _, chat := range chats {
		got = append(got, domain.Fold(chat.Name))
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("listed %d chats, want %d", len(got), len(want))
	}
}

func TestAnIncompleteListSaysSo(t *testing.T) {
	at := time.Now().UTC().Truncate(time.Second)
	archive := &simnet.Archive{Chats: make(map[string][]simnet.Archived), TextLogs: true}
	for i := range 1100 {
		name := "nick" + strconv.Itoa(i)
		archive.Chats[name] = []simnet.Archived{{At: at, Nick: name, Text: "hi"}}
	}
	chats, complete, err := openOldChats(t, archive, "No channel configured.").List(t.Context())
	if err != nil || complete || len(chats) != 1000 {
		t.Fatalf("listed %d chats, complete=%v: %v", len(chats), complete, err)
	}
}

func TestOldMessagesKnowWhoSaidThem(t *testing.T) {
	at := time.Now().UTC().AddDate(0, 0, -1)
	said := func(nick, command, text string) simnet.Archived {
		at = at.Add(time.Second)
		return simnet.Archived{At: at, Nick: nick, Command: command, Text: text}
	}
	chats := openOldChats(t, &simnet.Archive{Chats: map[string][]simnet.Archived{
		"zeph-a": {said(`Zeph\a`, "PRIVMSG", "hi"), said("oldnick", "PRIVMSG", "hello"), said(`Zeph\a`, "NOTICE", "psst"), said(`Zeph\a`, "PRIVMSG", "\x01VERSION\x01"), said("silt", "PRIVMSG", "\x01ACTION waves\x01")},
		"#room":  {said("Silt", "PRIVMSG", "mine"), said("zeph", "PRIVMSG", "theirs"), said("zeph", "TAGMSG", "x")},
	}})
	for name, want := range map[string]string{
		"zeph-a": `Zeph\a false message hi, oldnick true message hello, Zeph\a false notice psst, silt true action waves`,
		"#room":  "Silt true message mine, zeph false message theirs",
	} {
		lines, _ := wholeChat(t, chats, name)
		var got []string
		for _, line := range lines {
			got = append(got, fmt.Sprintf("%s %v %s %s", line.Nick, line.Self, line.Kind, line.Text))
		}
		if strings.Join(got, ", ") != want {
			t.Errorf("%s reads %q", name, got)
		}
	}
	if page, err := chats.Page(t.Context(), "zeph-a", ""); err != nil || page.Name != `Zeph\a` {
		t.Errorf("the chat is called %q: %v", page.Name, err)
	}
}

func TestOldChatsSayWhyTheyCannotBeRead(t *testing.T) {
	at := time.Now()
	server := startNetwork(t, simnet.Options{
		Accounts: map[string]string{"silt": "disposable"},
		Upstreams: []simnet.Upstream{
			{Name: "memory", Host: "sim.test"},
			{Name: "broken", Host: "sim.test", Archive: &simnet.Archive{Chats: map[string][]simnet.Archived{"#a": {{At: at, Nick: "zeph", Text: "hi"}}}, Refuses: func(request []string) string {
				if request[0] == "BETWEEN" {
					return "Failed to retrieve messages"
				}
				return ""
			}}},
		},
	})
	open := func(account, password string) (*ircconn.OldChats, error) {
		return ircconn.OpenOldChats(t.Context(), ircconn.HistoryLogin{Address: server.Addr(), Account: account, Password: password, Nick: "silt"})
	}
	if _, err := open("silt/broken@blabbrr-history", "wrong"); !errors.Is(err, ircconn.ErrLoginRefused) {
		t.Errorf("a wrong password gives %v", err)
	}
	memory, err := open("silt/memory@blabbrr-history", "disposable")
	if err == nil {
		_, _, err = memory.List(t.Context())
		memory.Close()
	}
	if !errors.Is(err, ircconn.ErrNoHistory) {
		t.Errorf("a memory store gives %v", err)
	}
	broken, err := open("silt/broken@blabbrr-history", "disposable")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = broken.Page(t.Context(), "#a", ""); !errors.Is(err, ircconn.ErrHistoryFailed) || !strings.Contains(err.Error(), "Failed to retrieve messages") {
		t.Errorf("a failed read gives %v", err)
	}
	server.Close()
	if _, err = broken.Page(t.Context(), "#a", ""); !errors.Is(err, ircconn.ErrHistoryLost) {
		t.Errorf("a lost connection gives %v", err)
	}
}

func TestAChatFullOfMidnightsIsFetchedWhole(t *testing.T) {
	midnight := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, -20)
	var stored []simnet.Archived
	for range 10 {
		for i := range 300 {
			at := midnight
			if i >= 200 {
				at = at.Add(time.Duration(i) * time.Minute)
			}
			stored = append(stored, simnet.Archived{At: at, Nick: "zeph", Text: strconv.Itoa(len(stored))})
		}
		midnight = midnight.AddDate(0, 0, 1)
	}
	lines, _ := wholeChat(t, openOldChats(t, &simnet.Archive{Chats: map[string][]simnet.Archived{"#room": stored}, TextLogs: true}), "#room")
	if len(lines) != len(stored) {
		t.Fatalf("fetched %d messages, want %d", len(lines), len(stored))
	}
	for i, line := range lines {
		if line.Text != strconv.Itoa(i) {
			t.Fatalf("message %d is %q", i, line.Text)
		}
	}
}

func TestTooManyMessagesInOneSecondAreReported(t *testing.T) {
	at := time.Now().UTC().Truncate(time.Second).AddDate(0, 0, -1)
	var stored []simnet.Archived
	for i := range 1500 {
		stored = append(stored, simnet.Archived{At: at, Nick: "zeph", Text: strconv.Itoa(i)})
	}
	stored = append(stored, simnet.Archived{At: at.Add(time.Minute), Nick: "zeph", Text: "after"})
	chats := openOldChats(t, &simnet.Archive{Chats: map[string][]simnet.Archived{"#room": stored}, TextLogs: true})
	skipped, last := 0, ""
	for through, done := "", false; !done; {
		page, err := chats.Page(t.Context(), "#room", through)
		if err != nil {
			t.Fatal(err)
		}
		if page.Skipped {
			skipped++
		}
		if len(page.Lines) > 0 {
			last = page.Lines[len(page.Lines)-1].Text
		}
		done, through = len(page.Lines) == 0 && page.Through == through, page.Through
	}
	if skipped != 1 || last != "after" {
		t.Fatalf("reported %d times and ended with %q", skipped, last)
	}
}

func TestDetachedChannelsDoNotHideTheChatsAfterThem(t *testing.T) {
	at := time.Now().UTC().Truncate(time.Second).AddDate(0, 0, -1)
	archive := &simnet.Archive{Chats: map[string][]simnet.Archived{"#away": {{At: at, Nick: "zeph", Text: "hi"}}}, Detached: []string{"#away"}, TextLogs: true}
	for i := range 1010 {
		name := "nick" + strconv.Itoa(i)
		archive.Chats[name] = []simnet.Archived{{At: at, Nick: name, Text: "hi"}}
	}
	archive.Chats["later"] = []simnet.Archived{{At: at.Add(time.Hour), Nick: "later", Text: "hi"}}
	chats, complete, err := openOldChats(t, archive, "#away [joined, detached]").List(t.Context())
	if err != nil || complete || !slices.ContainsFunc(chats, func(chat ircconn.OldChat) bool { return chat.Name == "later" }) {
		t.Fatalf("listed %d chats without the last one, complete=%v: %v", len(chats), complete, err)
	}
}

func TestAChannelThatDetachesDuringTheListHidesNothing(t *testing.T) {
	at := time.Now().UTC().Truncate(time.Second).AddDate(0, 0, -1)
	archive := &simnet.Archive{Chats: map[string][]simnet.Archived{"#away": {{At: at, Nick: "zeph", Text: "hi"}}, "later": {{At: at.Add(time.Hour), Nick: "later", Text: "hi"}}}}
	for i := range 1005 {
		name := "nick" + strconv.Itoa(i)
		archive.Chats[name] = []simnet.Archived{{At: at.Add(time.Duration(i) * time.Second), Nick: name, Text: "hi"}}
	}
	archive.Asked = func([]string) { archive.Detached = []string{"#away"} }
	chats, complete, err := openOldChats(t, archive, "#away [joined]").List(t.Context())
	if err != nil || !complete || len(chats) != len(archive.Chats) {
		t.Fatalf("listed %d of %d chats, complete=%v: %v", len(chats), len(archive.Chats), complete, err)
	}
}

func TestAListedChannelThatDetachesHidesNothing(t *testing.T) {
	at := time.Now().UTC().Truncate(time.Second).AddDate(0, 0, -1)
	archive := &simnet.Archive{Chats: map[string][]simnet.Archived{"#away": {{At: at.Add(999 * time.Second), Nick: "zeph", Text: "hi"}}}}
	for i := range 1999 {
		name := "nick" + strconv.Itoa(i)
		archive.Chats[name] = []simnet.Archived{{At: at.Add(time.Duration(i) * time.Second), Nick: name, Text: "hi"}}
	}
	asked := 0
	archive.Asked = func([]string) {
		if asked++; asked == 2 {
			archive.Detached = []string{"#away"}
		}
	}
	chats, complete, err := openOldChats(t, archive, "#away [joined]").List(t.Context())
	if err != nil || !complete || len(chats) != len(archive.Chats) {
		t.Fatalf("listed %d of %d chats, complete=%v: %v", len(chats), len(archive.Chats), complete, err)
	}
}

func TestAlikeChannelNamesHideNothing(t *testing.T) {
	at := time.Now().UTC().Truncate(time.Second).AddDate(0, 0, -1).Add(7 * time.Millisecond)
	for name, test := range map[string]struct {
		saved, detached, rooms, want []string
		casemap                      string
		textLogs                     bool
	}{
		"a database, one was left":   {saved: []string{"#a-b", "#a/b"}, detached: []string{"#a/b"}, rooms: []string{"#a/b [joined, detached]"}, want: []string{"#a-b", "#a/b"}},
		"a database, both are known": {saved: []string{"#a-b", "#a/b"}, detached: []string{"#a/b"}, rooms: []string{"#a/b [joined, detached]", "#A-B [joined]"}, want: []string{"#a-b", "#a/b"}},
		"brackets that differ":       {saved: []string{"#a{b}", "#a[b]"}, detached: []string{"#a[b]"}, rooms: []string{"#a[b] [joined, detached]"}, want: []string{"#a[b]", "#a{b}"}, casemap: "ascii"},
		"brackets that are the same": {saved: []string{"#a{b}"}, rooms: []string{"#a[b] [joined]"}, want: []string{"#a{b}"}},
		"text logs share a file":     {saved: []string{"#a-b"}, rooms: []string{"#a/b [joined, detached]", "#a-b [joined]"}, want: []string{"#a-b"}, textLogs: true},
		"text logs hide the file":    {saved: []string{"#a-b"}, detached: []string{"#a-b"}, rooms: []string{"#a-b [joined, detached]", "#a/b [joined]"}, want: []string{"#a-b"}, textLogs: true},
		"a backslash in text logs":   {saved: []string{"#a-b", "#a|b"}, detached: []string{"#a|b"}, rooms: []string{`#a\b [joined, detached]`}, want: []string{"#a-b", `#a\b`}, textLogs: true},
		"a tilde that differs":       {saved: []string{"#a^b", "#a~b"}, detached: []string{"#a~b"}, rooms: []string{"#a~b [joined, detached]"}, want: []string{"#a^b", "#a~b"}, casemap: "rfc1459-strict"},
		"letters outside ASCII":      {saved: []string{"#øl", "#Øl"}, detached: []string{"#Øl"}, rooms: []string{"#Øl [joined, detached]"}, want: []string{"#øl", "#Øl"}},
	} {
		t.Run(name, func(t *testing.T) {
			archive := &simnet.Archive{Chats: map[string][]simnet.Archived{"later": {{At: at.Add(time.Hour), Nick: "later", Text: "hi"}}}, Detached: test.detached, TextLogs: test.textLogs}
			want := append([]string{"later"}, test.want...)
			for _, chat := range test.saved {
				archive.Chats[chat] = []simnet.Archived{{At: at, Nick: "zeph", Text: "hi"}}
			}
			for i := range 1000 - len(test.saved) {
				name := "nick" + strconv.Itoa(i)
				want = append(want, name)
				archive.Chats[name] = []simnet.Archived{{At: at.Add(time.Duration(i) * time.Second), Nick: name, Text: "hi"}}
			}
			listed, complete, err := openOldChatsOn(t, simnet.Options{CaseMapping: test.casemap, Upstreams: []simnet.Upstream{{Name: "sim", Host: "sim.test", Channels: test.rooms, Archive: archive}}}).List(t.Context())
			got := make([]string, 0, len(listed))
			for _, chat := range listed {
				got = append(got, chat.Name)
			}
			slices.Sort(got)
			slices.Sort(want)
			if err != nil || !complete || !slices.Equal(got, want) {
				t.Fatalf("listed %d of %d chats, among them %q, complete=%v: %v", len(got), len(want), got[:3], complete, err)
			}
		})
	}
}

func TestTheListEndsWhileSomeoneKeepsTalking(t *testing.T) {
	at := time.Now().UTC().Truncate(time.Second).AddDate(0, 0, -1)
	archive := &simnet.Archive{Chats: map[string][]simnet.Archived{"#busy": {{At: at, Nick: "zeph", Text: "hi"}}, "oak": {{At: at, Nick: "oak", Text: "hi"}}}}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	asked := 0
	archive.Asked = func([]string) {
		at = at.Add(time.Second)
		archive.Chats["#busy"] = append(archive.Chats["#busy"], simnet.Archived{At: at, Nick: "zeph", Text: "hi"})
		if asked++; asked == 20 {
			cancel()
		}
	}
	chats, complete, err := openOldChats(t, archive, "something else").List(ctx)
	if err != nil || complete || len(chats) != 2 {
		t.Fatalf("listed %d chats after %d requests, complete=%v: %v", len(chats), asked, complete, err)
	}
}

func TestAWholePageFromOneSecondIsFetched(t *testing.T) {
	at := time.Now().UTC().Truncate(time.Second).AddDate(0, 0, -1)
	for name, test := range map[string]struct {
		count   int
		text    func(int) string
		skipped bool
	}{
		"a full page":                     {1000, strconv.Itoa, false},
		"one more":                        {1001, strconv.Itoa, true},
		"a full page with two equal ones": {1000, func(i int) string { return strconv.Itoa(i % 899) }, false},
	} {
		t.Run(name, func(t *testing.T) {
			stored := make([]simnet.Archived, test.count)
			for i := range stored {
				stored[i] = simnet.Archived{At: at, Nick: "zeph", Text: test.text(i)}
			}
			chats := openOldChats(t, &simnet.Archive{TextLogs: true, Chats: map[string][]simnet.Archived{"#room": stored}})
			lines, skipped := 0, false
			for through, ended := "", false; !ended; {
				page, err := chats.Page(t.Context(), "#room", through)
				if err != nil {
					t.Fatal(err)
				}
				lines, skipped = lines+len(page.Lines), skipped || page.Skipped
				ended = len(page.Lines) == 0 && page.Through == through
				through = page.Through
			}
			if lines != 1000 || skipped != test.skipped {
				t.Errorf("fetched %d of %d messages, skipped: %v", lines, test.count, skipped)
			}
		})
	}
}
