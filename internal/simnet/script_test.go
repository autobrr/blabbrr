package simnet

import (
	"regexp"
	"strings"
	"testing"

	"github.com/s0up4200/blabbrr/internal/replies"
)

func TestDemoChatIsEverydayTalkInEveryShape(t *testing.T) {
	codes := regexp.MustCompile(`\x03(\d{1,2}(,\d{1,2})?)?|[\x02\x0f]`)
	private := regexp.MustCompile(`(?i)torrent|tracker|leech|\bseed|\bpeers?\b|\bratio\b|\bupload|\bdownload|remux|blu-?ray|web-?dl|\d{3,4}p\b|x26[45]|release (name|group)|magnet|usenet|\bnzb|(son|rad)arr|qbit|hit and run|\bhnr\b|grabbed`)
	links := regexp.MustCompile(`https?://\S+`)
	local := regexp.MustCompile(`^https://[a-z]+\.test/`)
	relayed := regexp.MustCompile(`^\[(\w+)\] (.+)$`)
	corpus := NewCorpus(42)
	shapes := make(map[string]int)
	last, lastText := make(map[string]string), make(map[string]string)
	for range 1_000 {
		if nick, answer := corpus.Answer(); private.MatchString(answer) {
			t.Fatalf("%s answers you with %q", nick, answer)
		}
	}
	for range 20_000 {
		talk := corpus.Next("silt")
		plain := codes.ReplaceAllString(talk.Text, "")
		if found := private.FindString(plain); found != "" {
			t.Fatalf("%s says %q in %q", talk.Nick, found, plain)
		}
		if strings.Contains(plain, releaseMark) {
			t.Fatalf("%s names no release in %q", talk.Nick, plain)
		}
		linked := links.FindAllString(plain, -1)
		for _, link := range linked {
			if !local.MatchString(link) {
				t.Fatalf("%s links to %s, want a .test address", talk.Nick, link)
			}
		}
		if talk.Channel == AnnounceChannel {
			if len(linked) != 1 {
				t.Fatalf("the announcement %q has %d links, want one", plain, len(linked))
			}
			switch {
			case strings.HasPrefix(talk.Text, "\x0309,12"):
				shapes["announcement on a color"]++
			case strings.HasPrefix(talk.Text, "\x02\x0307"):
				shapes["announcement in bold and colors"]++
			}
			continue
		}
		nick, text := talk.Nick, talk.Text
		if nick == BridgeBot {
			shapes["bridge"]++
			parts := relayed.FindStringSubmatch(text)
			if parts == nil {
				t.Fatalf("the bridge says %q, want [nick] and the line", text)
			}
			nick, text = parts[1], parts[2]
		}
		if nick == last[talk.Channel] {
			t.Fatalf("%s speaks twice in a row in %s: %q", nick, talk.Channel, plain)
		}
		if reference, found := replies.Detect(text); found {
			if reference.QuotePrefix != "" {
				shapes["quote"]++
				rest, said := strings.CutPrefix(lastText[talk.Channel], reference.QuotePrefix)
				if reference.Nick != last[talk.Channel] || !said {
					t.Fatalf("%q quotes something other than %q from %s", text, lastText[talk.Channel], last[talk.Channel])
				}
				if rest != "" && !strings.HasPrefix(rest, " ") {
					t.Fatalf("%q cuts a word of %q", text, lastText[talk.Channel])
				}
			}
			switch reference.Nick {
			case "silt":
				shapes["mention"]++
			case last[talk.Channel]:
				shapes["reply"]++
				if talk.Nick == BridgeBot {
					shapes["reply through the bridge"]++
				}
			default:
				if strings.HasPrefix(text, reference.Nick+": ") {
					t.Fatalf("%q answers %s, but %s spoke last", text, reference.Nick, last[talk.Channel])
				}
			}
		}
		if len(plain) > 150 {
			shapes["long line"]++
		}
		last[talk.Channel], lastText[talk.Channel] = nick, text
	}
	for _, shape := range []string{
		"announcement in bold and colors", "announcement on a color", "bridge", "mention",
		"reply", "reply through the bridge", "quote", "long line",
	} {
		if shapes[shape] == 0 {
			t.Errorf("no %s in the demo chat", shape)
		}
	}
}

type demoChat struct {
	last map[string]string
}

func (c *demoChat) read(t *testing.T, talk Talk) (nick, line string) {
	t.Helper()
	nick, line = talk.Nick, talk.Text
	if nick == BridgeBot {
		var found bool
		nick, line, found = strings.Cut(strings.TrimPrefix(line, "["), "] ")
		if !found {
			t.Fatalf("the bridge says %q, want [nick] and the line", talk.Text)
		}
	}
	line = strings.TrimPrefix(replies.Body(line), c.last[talk.Channel]+": ")
	c.last[talk.Channel] = nick
	return nick, strings.ToLower(strings.TrimRight(line, ".!?"))
}

func TestDemoChatSaysEachLineOnceBeforeItRepeats(t *testing.T) {
	script := map[string]int{LoungeChannel: 0, HelpChannel: 0}
	for _, talk := range loungeTalks {
		script[LoungeChannel] += len(talk)
	}
	for _, talk := range helpTalks {
		script[HelpChannel] += len(talk)
	}
	corpus := NewCorpus(42)
	var talks []Talk
	mentions := 0
	for _, conversation := range corpus.Backlog("silt") {
		if conversation[0].Channel != AnnounceChannel {
			t.Fatalf("the conversation starts with %q, want an announcement", conversation[0].Text)
		}
		if strings.HasPrefix(conversation[1].Text, "silt: ") {
			mentions++
		}
		talks = append(talks, conversation[1:]...)
	}
	backlog, all := len(talks), script[LoungeChannel]+script[HelpChannel]
	if backlog < all/2 || mentions < len(asides)/2 {
		t.Fatalf("the backlog has %d lines and %d mentions, want most of %d lines and %d mentions", backlog, mentions, all, len(asides))
	}
	for range 20_000 {
		if talk := corpus.Next("silt"); talk.Channel != AnnounceChannel {
			talks = append(talks, talk)
		}
	}

	chat, speakers := demoChat{last: make(map[string]string)}, make(map[string]string)
	said, position := make(map[string]int), make(map[string]int)
	for index, talk := range talks {
		nick, line := chat.read(t, talk)
		position[talk.Channel]++
		if by, known := speakers[line]; known && by != nick {
			t.Fatalf("%s says %q, which is a line of %s", nick, line, by)
		}
		speakers[line] = nick
		before, repeated := said[line]
		if repeated && index < backlog+200 {
			t.Fatalf("%q returns %d lines into the live chat, want lines that the backlog does not have", line, index-backlog)
		}
		said[line] = position[talk.Channel]
		if !repeated || strings.HasPrefix(line, "silt: ") {
			continue
		}
		if since := position[talk.Channel] - before; since < script[talk.Channel]*3/4 {
			t.Fatalf("%q returns after %d lines of %s, want most of its %d lines in between", line, since, talk.Channel, script[talk.Channel])
		}
	}
	if want := all + len(asides); len(speakers) < want {
		t.Fatalf("got %d different lines, want all %d", len(speakers), want)
	}
}

func TestDemoBacklogWithoutANickMentionsNobody(t *testing.T) {
	for _, conversation := range NewCorpus(42).Backlog("") {
		if text := conversation[1].Text; strings.HasPrefix(text, ":") {
			t.Fatalf("%s says %q to nobody", conversation[1].Nick, text)
		}
	}
}
