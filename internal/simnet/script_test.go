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
		if answer := corpus.Answer(); private.MatchString(answer) {
			t.Fatalf("a member answers you with %q", answer)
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
