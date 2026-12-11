package relays

import "testing"

func TestALineReadsAsRelayedOnlyWhenItStartsWithANameInItsShape(t *testing.T) {
	cases := []struct {
		shape   Shape
		text    string
		speaker string
		body    string
	}{
		{Bracketed, "[dove] o/", "dove", "o/"},
		{Bracketed, "[dove]   spaced out", "dove", "spaced out"},
		{Bracketed, "[Ma_rk-2] hi", "Ma_rk-2", "hi"},
		{Bracketed, "[258729] Some.Album [1992]", "", ""},
		{Bracketed, "[ 2026 ] [ Episode ]", "", ""},
		{Bracketed, "[Thread 81333] Torrent Group", "", ""},
		{Bracketed, "[Movies/HD] Some.Movie.2024", "", ""},
		{Bracketed, "[dove]", "", ""},
		{Bracketed, "[dove] ", "", ""},
		{Bracketed, "[dove]no space", "", ""},
		{Bracketed, "[abcdefghijklmnopqrstuvwxyzabcdefg] long", "", ""},
		{Bracketed, "<dove> hi", "", ""},
		{Angled, "<@dove> hi", "dove", "hi"},
		{Angled, "<d\u200bove> hi", "dove", "hi"},
		{Parenthesised, "(dove) hi", "dove", "hi"},
		{TaggedColon, "[SB] Whisk: thanks :)", "Whisk", "thanks :)"},
		{TaggedColon, "[SB] two words: no", "", ""},
		{TaggedColon, "[Thread 81333] Grp: no", "", ""},
		{TaggedAngled, "[discord] <alice> hey", "alice", "hey"},
		{TaggedAngled, "[discord] alice: hey", "", ""},
	}
	for _, c := range cases {
		line, ok := c.shape.Read(c.text)
		if ok != (c.speaker != "") {
			t.Errorf("%s read %q as %+v, %v", c.shape, c.text, line, ok)
			continue
		}
		if ok && (line.Speaker != c.speaker || c.text[line.Cut:] != c.body) {
			t.Errorf("%s read %q as %q saying %q, want %q saying %q", c.shape, c.text, line.Speaker, c.text[line.Cut:], c.speaker, c.body)
		}
	}
}

func TestANickIsJudgedARelayWhenItSpeaksForSeveralPeople(t *testing.T) {
	cases := []struct {
		what  string
		texts []string
		want  Shape
	}{
		{"a shoutbox bridge", []string{"[ivy] hi", "[oak] o/", "[ivy] how are you", "[elm] fine", "[oak] same"}, Bracketed},
		{"a bridge that tags its source", []string{"[SB] ivy: hi", "[SB] oak: o/", "[SB] ivy: hm", "[SB] elm: ok", "[SB] oak: yes"}, TaggedColon},
		{"a shoutbox where people answer each other", []string{"[ivy] oak: hi", "[oak] ivy: yo", "[elm] ivy: k", "[ivy] elm: ok", "[oak] elm: sure"}, Bracketed},
		{"a shoutbox where a few people answer many", []string{"[ivy] ash: hi", "[oak] fir: yo", "[ivy] yew: k", "[elm] bay: ok", "[oak] box: sure"}, Bracketed},
		{"a bridge of several chats", []string{"[discord] <ivy> hi", "[matrix] <oak> o/", "[slack] <elm> hey", "[discord] <ivy> sup", "[matrix] <oak> ok"}, TaggedAngled},
		{"a stray plain line among relayed ones", []string{"[ivy] hi", "[oak] o/", "[elm] hey", "[ivy] sup", "welcome to the chat"}, Bracketed},
		{"a helper bot that tags some answers", []string{"[tell] ivy: hi", "[YouTube] A video | 3m", "[seen] oak was here", "Lapland: -11C", "shrug", "the definition is", "ok"}, None},
		{"a bot that speaks for only two", []string{"[ivy] hi", "[oak] o/", "[ivy] hey", "[oak] sup", "[ivy] ok"}, None},
		{"too few lines to tell", []string{"[ivy] hi", "[oak] o/", "[elm] hey", "[ash] sup"}, None},
		{"an announce bot", []string{"[ 2026 ] [ Episode ]", "[ Title: S03E11 ]", "[ https://example.org ]", "[ 2026 ] [ Episode ]", "[ Title: S03E12 ]"}, None},
	}
	for _, c := range cases {
		shape, ok := Judge(c.texts)
		if shape != c.want || ok != (c.want != None) {
			t.Errorf("%s: judged %q, %v, want %q", c.what, shape, ok, c.want)
		}
	}
}

func TestTheLikeliestShapeNeedsOnlyOneReadableLine(t *testing.T) {
	if shape, ok := Likeliest([]string{"hello", "[ivy] hi"}); shape != Bracketed || !ok {
		t.Errorf("one bracketed line gave %q, %v, want bracketed", shape, ok)
	}
	if shape, ok := Likeliest([]string{"[SB] ivy: hi", "[SB] oak: yo"}); shape != TaggedColon || !ok {
		t.Errorf("two tagged lines gave %q, %v, want tagged-colon", shape, ok)
	}
	if shape, ok := Likeliest([]string{"[ivy] oak: did you see it"}); shape != Bracketed || !ok {
		t.Errorf("one line where ivy answers oak gave %q, %v, want bracketed, so ivy speaks", shape, ok)
	}
	if shape, ok := Likeliest([]string{"[ivy] ash: hi", "[oak] fir: yo", "[ivy] yew: k"}); shape != Bracketed || !ok {
		t.Errorf("two people answering three others gave %q, %v, want bracketed", shape, ok)
	}
	if shape, ok := Likeliest([]string{"[discord] <ivy> hi"}); shape != TaggedAngled || !ok {
		t.Errorf("one tagged line with a name in angle brackets gave %q, %v, want tagged-angled", shape, ok)
	}
	if shape, ok := Likeliest([]string{"hello", "no names here"}); shape != None || ok {
		t.Errorf("plain lines gave %q, %v, want none", shape, ok)
	}
}

func TestOnlyTheNamedShapesAreKnown(t *testing.T) {
	for _, shape := range shapes {
		if known, ok := Known(string(shape)); !ok || known != shape {
			t.Errorf("%q is not known back", shape)
		}
	}
	for _, unknown := range []string{"", "square"} {
		if _, ok := Known(unknown); ok {
			t.Errorf("%q is known, want unknown", unknown)
		}
	}
}
