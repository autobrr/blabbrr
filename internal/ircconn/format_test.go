package ircconn

import (
	"slices"
	"testing"

	"github.com/s0up4200/blabbrr/internal/domain"
)

func TestStyledKeepsThePlainTextAndTheLookApart(t *testing.T) {
	cases := []struct {
		name  string
		raw   string
		text  string
		style []domain.Span
	}{
		{"plain text has no style", "just words", "just words", nil},
		{"codes that change nothing leave no style", "\x0f\x0399ok\x03", "ok", nil},
		{
			"an announce line keeps its colours",
			"\x0307NOW BROADCASTING!\x03 [ \x0309Elsbeth.S04E08\x03 ] [ \x0305 2026 \x03]",
			"NOW BROADCASTING! [ Elsbeth.S04E08 ] [  2026 ]",
			[]domain.Span{
				{Text: "NOW BROADCASTING!", Fg: "#fc7f00"},
				{Text: " [ "},
				{Text: "Elsbeth.S04E08", Fg: "#00fc00"},
				{Text: " ] [ "},
				{Text: " 2026 ", Fg: "#7f0000"},
				{Text: "]"},
			},
		},
		{"text in an old encoding turns into the same characters", "caf\xe9 \x93hi\x94\xa0ok", "café “hi”\u00a0ok", nil},
		{"text that is already UTF-8 stays as it is", "café “hi” ✓", "café “hi” ✓", nil},
		{"a byte that means nothing in any encoding becomes a replacement mark", "a\x81b", "a\ufffdb", nil},
		{"styled text in an old encoding keeps its look", "\x02caf\xe9\x02!", "café!", []domain.Span{{Text: "café", Bold: true}, {Text: "!"}}},
		{"a background comes with its colour", "\x0304,01alert", "alert", []domain.Span{{Text: "alert", Fg: "#ff0000", Bg: "#000000"}}},
		{"the extended colours map to the spec", "\x0352a\x0398b", "ab", []domain.Span{{Text: "a", Fg: "#ff0000"}, {Text: "b", Fg: "#ffffff"}}},
		{"pieces with the same look join up", "\x02a\x02\x02b\x02c", "abc", []domain.Span{{Text: "ab", Bold: true}, {Text: "c"}}},
		{
			"a hex colour from a shoutbox bridge is a colour, not text",
			"\x02\x04b8e994mithrandir\x04\x02 : \x04999999,000000\"quoted\"\x04 end",
			"mithrandir : \"quoted\" end",
			[]domain.Span{{Text: "mithrandir", Fg: "#b8e994", Bold: true}, {Text: " : "}, {Text: "\"quoted\"", Fg: "#999999", Bg: "#000000"}, {Text: " end"}},
		},
		{"a hex code that is too short is left as text", "\x04abcxyz", "abcxyz", nil},
		{"a comma with no colour after it stays in the text", "\x0304,word", ",word", []domain.Span{{Text: ",word", Fg: "#ff0000"}}},
		{"one digit is a colour too", "\x034a\x03b", "ab", []domain.Span{{Text: "a", Fg: "#ff0000"}, {Text: "b"}}},
		{"a reset ends every look", "\x02\x0304a\x0fb", "ab", []domain.Span{{Text: "a", Fg: "#ff0000", Bold: true}, {Text: "b"}}},
		{
			"every kind of emphasis comes through",
			"\x16r\x16\x1di\x1d\x1fu\x1f\x1es\x1e\x11m\x11",
			"riusm",
			[]domain.Span{{Text: "r", Reverse: true}, {Text: "i", Italic: true}, {Text: "u", Underline: true}, {Text: "s", Strike: true}, {Text: "m", Mono: true}},
		},
	}
	for _, check := range cases {
		text, style := Styled(check.raw)
		if text != check.text || !slices.Equal(style, check.style) {
			t.Errorf("%s: want %q %+v, got %q %+v", check.name, check.text, check.style, text, style)
		}
	}
}

func TestFormattedGivesBackTheLookThatStyledRead(t *testing.T) {
	for _, raw := range []string{
		"just words",
		"\x0307NOW BROADCASTING!\x03 [ \x0309Elsbeth.S04E08\x03 ] [ \x0305 2026 \x03]",
		"\x02bold\x02 and \x1ditalic \x1funder\x0f plain",
		"\x0304,12red on blue\x03,5 then a comma",
		"\x04ff8800orange\x0f and \x0312blue\x03 1 2 3",
		"\x0304red\x16reversed\x0f",
	} {
		text, style := Styled(raw)
		formatted := Formatted(text, style)
		again, restyled := Styled(formatted)
		if again != text || !slices.EqualFunc(restyled, style, func(a, b domain.Span) bool { return a == b }) {
			t.Errorf("%q came back as %q: %q %+v, want %q %+v", raw, formatted, again, restyled, text, style)
		}
	}
}
