package replies

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestDetectReadsThePlainAddressForms(t *testing.T) {
	cases := []struct {
		text string
		nick string
		ok   bool
	}{
		{"zeph: try the new filter", "zeph", true},
		{"zeph, try the new filter", "zeph", true},
		{"@zeph try the new filter", "zeph", true},
		{"@zeph: try the new filter", "zeph", true},
		{"https://example.invalid/page", "", false},
		{"zeph try the new filter", "", false},
		{"zeph:", "", false},
		{"zeph:no space", "", false},
		{": hello", "", false},
		{"", "", false},
		{"@", "", false},
	}
	for _, c := range cases {
		reference, ok := Detect(c.text)
		if ok != c.ok || reference.Nick != c.nick {
			t.Errorf("Detect(%q) = %q, %v; want %q, %v", c.text, reference.Nick, ok, c.nick, c.ok)
		}
	}
}

func TestNearReplyCarriesNoQuote(t *testing.T) {
	got := Compose(Target{Nick: "zeph", Text: "does the filter support regex?"}, false, "yes")
	if got != "zeph: yes" {
		t.Fatalf("got %q", got)
	}
}

func TestFarReplyQuotesTheStartOfTheTarget(t *testing.T) {
	target := Target{Nick: "zeph", Text: "does the filter support regex in the release name field or only in the match releases box?"}
	got := Compose(target, true, "yes, both")
	want := `zeph: re "does the filter support regex in the release..." - yes, both`
	if got != want {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
	if Body(got) != "yes, both" {
		t.Fatalf("Body = %q", Body(got))
	}
}

func TestComposeKeepsATextThatAlreadyAddressesTheTarget(t *testing.T) {
	got := Compose(Target{Nick: "zeph", Text: "hi"}, true, "ZEPH: hello")
	if got != "ZEPH: hello" {
		t.Fatalf("got %q", got)
	}
}

func TestDistanceIsFarByCountOrByAge(t *testing.T) {
	if (Distance{Messages: FarMessages - 1, Age: farAge - 1}).Far() {
		t.Fatal("a reply just inside both limits must stay near")
	}
	if !(Distance{Messages: FarMessages}).Far() {
		t.Fatal("a reply at the message limit must be far")
	}
	if !(Distance{Age: farAge}).Far() {
		t.Fatal("a reply at the age limit must be far")
	}
}

func FuzzQuotedReplyPointsBackAtItsTarget(f *testing.F) {
	f.Add("zeph", "does the filter support regex?", "yes")
	f.Add("silt[m]", `he said "no" - twice`, "ok")
	f.Add("a", "wait...", "")
	f.Add("nick`", strings.Repeat("word ", 40), "long")
	f.Fuzz(func(t *testing.T, nick, targetText, body string) {
		if !validNick(nick) || !utf8.ValidString(targetText) || strings.ContainsAny(targetText, "\r\n") {
			t.Skip()
		}
		wire := Prefix(Target{Nick: nick, Text: targetText}, true) + body
		reference, ok := Detect(wire)
		if body == "" || strings.TrimLeft(body, " ") != body {
			return
		}
		if !ok {
			t.Fatalf("Detect lost the reply in %q", wire)
		}
		if reference.Nick != nick {
			t.Fatalf("nick %q became %q", nick, reference.Nick)
		}
		if !strings.HasPrefix(targetText, reference.QuotePrefix) {
			t.Fatalf("quote %q is no prefix of %q", reference.QuotePrefix, targetText)
		}
	})
}
