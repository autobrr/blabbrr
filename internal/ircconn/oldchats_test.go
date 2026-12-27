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

	"github.com/s0up4200/blabbrr/internal/backlog/backlogtest"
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
	lines, pages, gaps := chatWithGaps(t, chats, name)
	if gaps > 0 {
		t.Fatalf("%s skipped messages %d times", name, gaps)
	}
	return lines, pages
}

func chatWithGaps(t *testing.T, chats *ircconn.OldChats, name string) (lines []ircconn.Line, pages, gaps int) {
	t.Helper()
	for through := ""; ; pages++ {
		page, err := chats.Page(t.Context(), name, through)
		if err != nil {
			t.Fatal(err)
		}
		if page.Skipped {
			gaps++
		}
		lines = append(lines, page.Lines...)
		if len(page.Lines) == 0 && page.Through == through {
			return lines, pages, gaps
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
	for i := range 2500 {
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

func textsFrom(lines []ircconn.Line) []string {
	texts := make([]string, 0, len(lines))
	for _, line := range lines {
		texts = append(texts, line.Text)
	}
	return texts
}

func sameTexts(t *testing.T, got, want []string) {
	t.Helper()
	if slices.Equal(got, want) {
		return
	}
	at := 0
	for at < min(len(got), len(want)) && got[at] == want[at] {
		at++
	}
	t.Errorf("fetched %d messages, want %d. They part at %d: %q, want %q", len(got), len(want), at, got[at:min(at+3, len(got))], want[at:min(at+3, len(want))])
}

func numbered(count int) []string { return looped(count, count) }

func looped(count, period int) []string {
	texts := make([]string, count)
	for i := range texts {
		texts[i] = strconv.Itoa(i % period)
	}
	return texts
}

func withThreeEvery(every int, text string, texts []string) []string {
	for i := every; i+3 < len(texts); i += every {
		copy(texts[i:], []string{text, text, text})
	}
	return texts
}

func TestACrowdedMomentKeepsWhatSojuHandsOut(t *testing.T) {
	second := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, -1).Add(9 * time.Hour)
	ends := func(texts []string) []string { return slices.Concat(texts[:900], texts[len(texts)-1000:]) }
	spam := slices.Concat(slices.Repeat([]string{"a"}, 500), slices.Repeat([]string{"b"}, 900))
	type crowd struct {
		name       string
		said, want []string
		ids, gap   bool
	}
	var crowds []crowd
	for _, count := range []int{899, 900, 901, 999, 1000, 1001, 1500, 1899, 1900} {
		said := numbered(count)
		crowds = append(crowds,
			crowd{name: fmt.Sprint(count, " different"), said: said, want: said, gap: count >= 1000},
			crowd{name: fmt.Sprint(count, " different with IDs"), said: said, want: said, ids: true, gap: count >= 1900})
	}
	for _, count := range []int{999, 1001, 1800} {
		said := withThreeEvery(150, "ok", numbered(count))
		crowds = append(crowds, crowd{name: fmt.Sprint(count, " with a few equal"), said: said, want: said, gap: count >= 1000})
	}
	crowds = append(crowds,
		crowd{name: "999 identical", said: looped(999, 1), want: looped(999, 1)},
		crowd{name: "1500 looped with IDs", said: looped(1500, 7), want: looped(1500, 7), ids: true},
		crowd{name: "2500 different", said: numbered(2500), want: ends(numbered(2500)), gap: true},
		crowd{name: "2500 different with IDs", said: numbered(2500), want: ends(numbered(2500)), ids: true, gap: true},
		crowd{name: "2500 looped out of step", said: looped(2500, 950), want: slices.Concat(numbered(950), numbered(600)[550:]), gap: true},
		crowd{name: "2850 looped that share none", said: looped(2850, 950), want: slices.Concat(numbered(950), numbered(950)[900:]), gap: true},
		crowd{name: "two texts", said: spam, want: spam, gap: true},
	)
	for _, period := range []int{1, 2, 600, 950, 990} {
		for _, again := range []int{0, 1, 2} {
			count := 1000 + again*period
			crowds = append(crowds, crowd{name: fmt.Sprintf("%d looped by %d", count, period), said: looped(count, period), want: looped(1000, period), gap: true})
		}
	}
	for store, moment := range map[string]struct {
		at       time.Time
		textLogs bool
	}{
		"text logs":                        {second, true},
		"a database":                       {second.Add(7 * time.Millisecond), false},
		"a database at a whole second":     {second, false},
		"text logs, late in the day":       {second.Add(15*time.Hour - time.Second), true},
		"a database, late in the day":      {second.Add(15*time.Hour - time.Millisecond), false},
		"a database, late in its second":   {second.Add(999 * time.Millisecond), false},
		"a database, a millisecond before": {second.Add(-time.Millisecond), false},
	} {
		for _, crowd := range crowds {
			if crowd.ids && moment.textLogs {
				continue
			}
			t.Run(store+" "+crowd.name, func(t *testing.T) {
				t.Parallel()
				before, step := []string{"before", "just before"}, time.Millisecond
				if moment.textLogs {
					step = time.Second
				}
				stored := []simnet.Archived{{At: moment.at.Add(-time.Hour), Nick: "zeph", Text: before[0]}, {At: moment.at.Add(-step), Nick: "zeph", Text: before[1]}}
				for i, text := range crowd.said {
					said := simnet.Archived{At: moment.at, Nick: "zeph", Text: text}
					if crowd.ids {
						said.MsgID = "m" + strconv.Itoa(i)
					}
					stored = append(stored, said)
				}
				stored = append(stored, simnet.Archived{At: moment.at.Add(step), Nick: "zeph", Text: "just after"}, simnet.Archived{At: moment.at.Add(time.Minute), Nick: "zeph", Text: "after"})
				lines, pages, gaps := chatWithGaps(t, openOldChats(t, &simnet.Archive{Chats: map[string][]simnet.Archived{"#room": stored}, TextLogs: moment.textLogs}), "#room")
				sameTexts(t, textsFrom(lines), slices.Concat(before, crowd.want, []string{"just after", "after"}))
				if (gaps == 1) != crowd.gap || gaps > 1 {
					t.Errorf("reported %d gaps, want one: %v", gaps, crowd.gap)
				}
				if pages > 60 {
					t.Errorf("read %d pages", pages)
				}
			})
		}
	}
}

func TestACrowdedMomentInAnyOrderIsKeptOnce(t *testing.T) {
	at := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, -1).Add(9*time.Hour + 123*time.Millisecond)
	ops := numbered(1890)
	ops[10], ops[1889] = "to the ops first", "to the ops first"
	for name, crowd := range map[string]struct {
		said   []string
		ids    bool
		turned int
		target map[int]string
	}{
		"as PostgreSQL turned it": {said: numbered(1001), turned: 220},
		"with IDs":                {said: numbered(1001), turned: 220, ids: true},
		"with a few equal":        {said: withThreeEvery(150, "ok", numbered(1001)), turned: 220},
		"meeting at one line":     {said: numbered(1001), turned: 899},
		"to the ops and to all":   {said: ops, target: map[int]string{10: "@#room"}},
	} {
		t.Run(name, func(t *testing.T) {
			var stored []simnet.Archived
			for i, text := range crowd.said {
				said := simnet.Archived{At: at, Nick: "zeph", Text: text, Target: crowd.target[i]}
				if crowd.ids {
					said.MsgID = "m" + strconv.Itoa(i)
				}
				stored = append(stored, said)
			}
			stored = append(stored, simnet.Archived{At: at.Add(time.Minute), Nick: "zeph", Text: "after"})
			lines, _, gaps := chatWithGaps(t, openOldChats(t, &simnet.Archive{Chats: map[string][]simnet.Archived{"#room": stored}, Turned: crowd.turned}), "#room")
			got, want := textsFrom(lines), append(slices.Clone(crowd.said), "after")
			for i, target := range crowd.target {
				want[i] = target + ": " + want[i]
			}
			if !slices.Equal(got[:min(900, len(got))], want[:900]) || got[len(got)-1] != "after" {
				t.Error("the messages lost their order")
			}
			slices.Sort(got)
			if slices.Sort(want); !slices.Equal(got, want) {
				t.Errorf("fetched %d messages, want each of the %d once", len(got), len(want))
			}
			if gaps != 1 {
				t.Errorf("reported %d gaps, want 1", gaps)
			}
		})
	}
}

func TestACrowdedMidnightReportsItsGap(t *testing.T) {
	midnight := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, -1)
	for count, want := range map[int]struct{ from, gaps int }{999: {0, 0}, 1000: {0, 1}, 1001: {1, 1}} {
		t.Run(strconv.Itoa(count), func(t *testing.T) {
			stored := []simnet.Archived{{At: midnight.Add(-time.Hour), Nick: "zeph", Text: "before"}}
			for _, text := range numbered(count) {
				stored = append(stored, simnet.Archived{At: midnight, Nick: "zeph", Text: text})
			}
			stored = append(stored, simnet.Archived{At: midnight.Add(time.Second), Nick: "zeph", Text: "after"})
			lines, _, gaps := chatWithGaps(t, openOldChats(t, &simnet.Archive{Chats: map[string][]simnet.Archived{"#room": stored}, TextLogs: true}), "#room")
			sameTexts(t, textsFrom(lines), slices.Concat([]string{"before"}, numbered(count)[want.from:], []string{"after"}))
			if gaps != want.gaps {
				t.Errorf("reported %d gaps, want %d", gaps, want.gaps)
			}
		})
	}
}

func TestACrowdedMomentOfRealSojuKeepsItsOrder(t *testing.T) {
	second := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, -1).Add(9 * time.Hour)
	for _, version := range []string{"v0.8.2", "v0.11.1"} {
		for _, store := range []string{"db", "fs"} {
			t.Run(version+" "+store, func(t *testing.T) {
				t.Parallel()
				moments := map[string]time.Time{"#second": second}
				if store == "db" {
					moments["#millisecond"] = second.Add(7 * time.Millisecond)
				}
				talk := backlogtest.SojuTalk{Chats: make(map[string][]backlogtest.SojuLine)}
				for chat, at := range moments {
					for _, text := range numbered(1001) {
						talk.Chats[chat] = append(talk.Chats[chat], backlogtest.SojuLine{At: at, Nick: "zeph", Text: text, Kind: domain.KindMessage})
					}
					step := time.Second
					if store == "db" {
						step = 500 * time.Millisecond
					}
					talk.Chats[chat] = append(talk.Chats[chat], backlogtest.SojuLine{At: at.Add(step), Nick: "zeph", Text: "after", Kind: domain.KindMessage})
				}
				upstream := startNetwork(t, simnet.Options{})
				soju := backlogtest.StartSoju(t, version, store, upstream.Addr(), talk)
				chats, err := ircconn.OpenOldChats(t.Context(), ircconn.HistoryLogin{Address: soju.Address, Account: "silt/sim@blabbrr-history", Password: "disposable", Nick: "silt", Network: "sim"})
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(chats.Close)
				for chat := range moments {
					lines, _, gaps := chatWithGaps(t, chats, chat)
					sameTexts(t, textsFrom(lines), append(numbered(1001), "after"))
					if gaps != 1 {
						t.Errorf("reported %d gaps in %s, want 1 because soju sent two full pages without IDs", gaps, chat)
					}
				}
			})
		}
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
	stored := make([]simnet.Archived, 1000)
	for i := range stored {
		stored[i] = simnet.Archived{At: at, Nick: "zeph", Text: strconv.Itoa(i)}
	}
	chats := openOldChats(t, &simnet.Archive{TextLogs: true, Chats: map[string][]simnet.Archived{"#room": stored}})
	lines := 0
	for through, ended := "", false; !ended; {
		page, err := chats.Page(t.Context(), "#room", through)
		if err != nil {
			t.Fatal(err)
		}
		lines += len(page.Lines)
		ended = len(page.Lines) == 0 && page.Through == through
		through = page.Through
	}
	if lines != 1000 {
		t.Fatalf("fetched %d of 1000 messages", lines)
	}
}
