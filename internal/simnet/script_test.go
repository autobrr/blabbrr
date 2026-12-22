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
	corpus := NewCorpus(42)
	shapes := make(map[string]int)
	last := make(map[string]string)
	for range 20_000 {
		talk := corpus.Next("silt")
		plain := codes.ReplaceAllString(talk.Text, "")
		if found := private.FindString(plain); found != "" {
			t.Fatalf("%s says %q in %q", talk.Nick, found, plain)
		}
		if strings.Contains(plain, releaseMark) {
			t.Fatalf("%s names no release in %q", talk.Nick, plain)
		}
		for _, link := range links.FindAllString(plain, -1) {
			if !local.MatchString(link) {
				t.Fatalf("%s links to %s, want a .test address", talk.Nick, link)
			}
			shapes["link in "+talk.Channel]++
		}
		if talk.Channel == AnnounceChannel {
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
			nick, text, _ = strings.Cut(strings.TrimPrefix(text, "["), "] ")
		}
		if nick == last[talk.Channel] {
			t.Fatalf("%s speaks twice in a row in %s: %q", nick, talk.Channel, plain)
		}
		if reference, found := replies.Detect(text); found {
			switch reference.Nick {
			case "silt":
				shapes["mention"]++
			case last[talk.Channel]:
				shapes["reply"]++
				if talk.Nick == BridgeBot {
					shapes["reply through the bridge"]++
				}
				if reference.QuotePrefix != "" {
					shapes["quote"]++
				}
			}
		}
		if len(plain) > 150 {
			shapes["long line"]++
		}
		last[talk.Channel] = nick
	}
	for _, shape := range []string{
		"announcement in bold and colors", "announcement on a color", "link in " + AnnounceChannel, "bridge", "mention",
		"reply", "reply through the bridge", "quote", "long line",
	} {
		if shapes[shape] == 0 {
			t.Errorf("no %s in the demo chat", shape)
		}
	}
}
