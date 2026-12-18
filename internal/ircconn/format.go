package ircconn

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/s0up4200/blabbrr/internal/domain"
)

var palette = [99]string{
	"#ffffff", "#000000", "#00007f", "#009300", "#ff0000", "#7f0000", "#9c009c", "#fc7f00",
	"#ffff00", "#00fc00", "#009393", "#00ffff", "#0000fc", "#ff00ff", "#7f7f7f", "#d2d2d2",
	"#470000", "#472100", "#474700", "#324700", "#004700", "#00472c", "#004747", "#002747", "#000047", "#2e0047", "#470047", "#47002a",
	"#740000", "#743a00", "#747400", "#517400", "#007400", "#007449", "#007474", "#004074", "#000074", "#4b0074", "#740074", "#740045",
	"#b50000", "#b56300", "#b5b500", "#7db500", "#00b500", "#00b571", "#00b5b5", "#0063b5", "#0000b5", "#7500b5", "#b500b5", "#b5006b",
	"#ff0000", "#ff8c00", "#ffff00", "#b2ff00", "#00ff00", "#00ffa0", "#00ffff", "#008cff", "#0000ff", "#a500ff", "#ff00ff", "#ff0098",
	"#ff5959", "#ffb459", "#ffff71", "#cfff60", "#6fff6f", "#65ffc9", "#6dffff", "#59b4ff", "#5959ff", "#c459ff", "#ff66ff", "#ff59bc",
	"#ff9c9c", "#ffd39c", "#ffff9c", "#e2ff9c", "#9cff9c", "#9cffdb", "#9cffff", "#9cd3ff", "#9c9cff", "#dc9cff", "#ff9cff", "#ff94d3",
	"#000000", "#131313", "#282828", "#363636", "#4d4d4d", "#656565", "#818181", "#9f9f9f", "#bcbcbc", "#e2e2e2", "#ffffff",
}

type look struct {
	fg, bg                                         string
	bold, italic, underline, strike, mono, reverse bool
}

const (
	codeBold      = 0x02
	codeColour    = 0x03
	codeHexColour = 0x04
	codeReset     = 0x0f
	codeMono      = 0x11
	codeReverse   = 0x16
	codeItalic    = 0x1d
	codeStrike    = 0x1e
	codeUnderline = 0x1f
)

func Styled(raw string) (string, []domain.Span) {
	raw = decoded(raw)
	var text strings.Builder
	text.Grow(len(raw))
	var spans []domain.Span
	var now look
	styledAny := false
	emit := func(content string) {
		if content == "" {
			return
		}
		text.WriteString(content)
		span := domain.Span{Text: content, Fg: now.fg, Bg: now.bg, Bold: now.bold, Italic: now.italic, Underline: now.underline, Strike: now.strike, Mono: now.mono, Reverse: now.reverse}
		styledAny = styledAny || now != look{}
		if last := len(spans) - 1; last >= 0 && sameLook(spans[last], span) {
			spans[last].Text += content
			return
		}
		spans = append(spans, span)
	}
	start := 0
	for at := 0; at < len(raw); {
		code := raw[at]
		switch code {
		case codeBold, codeColour, codeHexColour, codeReset, codeMono, codeReverse, codeItalic, codeStrike, codeUnderline:
		default:
			at++
			continue
		}
		emit(raw[start:at])
		at++
		switch code {
		case codeBold:
			now.bold = !now.bold
		case codeItalic:
			now.italic = !now.italic
		case codeUnderline:
			now.underline = !now.underline
		case codeStrike:
			now.strike = !now.strike
		case codeMono:
			now.mono = !now.mono
		case codeReverse:
			now.reverse = !now.reverse
		case codeReset:
			now = look{}
		case codeColour:
			at += now.colours(raw[at:], 2, paletteColour)
		case codeHexColour:
			at += now.colours(raw[at:], 6, hexColour)
		}
		start = at
	}
	emit(raw[start:])
	if !styledAny {
		return text.String(), nil
	}
	return text.String(), spans
}

func Plain(raw string) string {
	text, _ := Styled(raw)
	return text
}

func (l *look) colours(rest string, width int, read func(string) (string, bool)) int {
	fg, used := leading(rest, width, read)
	if used == 0 {
		l.fg, l.bg = "", ""
		return 0
	}
	l.fg = fg
	if len(rest) > used && rest[used] == ',' {
		if bg, more := leading(rest[used+1:], width, read); more > 0 {
			l.bg = bg
			used += 1 + more
		}
	}
	return used
}

func leading(rest string, width int, read func(string) (string, bool)) (string, int) {
	for size := min(width, len(rest)); size > 0; size-- {
		if colour, ok := read(rest[:size]); ok {
			return colour, size
		}
		if width == 6 {
			break
		}
	}
	return "", 0
}

func paletteColour(digits string) (string, bool) {
	value := 0
	for _, digit := range []byte(digits) {
		if digit < '0' || digit > '9' {
			return "", false
		}
		value = value*10 + int(digit-'0')
	}
	if value >= len(palette) {
		return "", true
	}
	return palette[value], true
}

func hexColour(digits string) (string, bool) {
	if len(digits) != 6 {
		return "", false
	}
	for _, digit := range []byte(digits) {
		if !strings.ContainsRune("0123456789abcdefABCDEF", rune(digit)) {
			return "", false
		}
	}
	return "#" + strings.ToLower(digits), true
}

func sameLook(a, b domain.Span) bool {
	a.Text, b.Text = "", ""
	return a == b
}

// Formatted turns plain text and the spans Styled read from it back into IRC
// formatting codes, so a downstream IRC client sees the colours and emphasis
// the sender used. Text without spans comes back as it is.
func Formatted(text string, spans []domain.Span) string {
	if len(spans) == 0 {
		return text
	}
	var out strings.Builder
	out.Grow(len(text) + 8*len(spans))
	var now look
	for _, span := range spans {
		next := look{fg: span.Fg, bg: span.Bg, bold: span.Bold, italic: span.Italic, underline: span.Underline, strike: span.Strike, mono: span.Mono, reverse: span.Reverse}
		if now.fg != next.fg || now.bg != next.bg {
			if next.fg == "" && next.bg == "" {
				// Only a reset clears a colour without a code that the
				// next digit could extend.
				out.WriteByte(codeReset)
				now = look{}
			} else {
				writeColour(&out, next.fg, next.bg)
				if span.Text != "" && strings.IndexByte("0123456789,", span.Text[0]) >= 0 {
					// Keep a leading digit or comma out of the colour code.
					out.WriteString(string([]byte{codeBold, codeBold}))
				}
			}
		}
		for _, toggle := range []struct {
			was, is bool
			code    byte
		}{
			{now.bold, next.bold, codeBold}, {now.italic, next.italic, codeItalic}, {now.underline, next.underline, codeUnderline},
			{now.strike, next.strike, codeStrike}, {now.mono, next.mono, codeMono}, {now.reverse, next.reverse, codeReverse},
		} {
			if toggle.was != toggle.is {
				out.WriteByte(toggle.code)
			}
		}
		now = next
		out.WriteString(span.Text)
	}
	if now != (look{}) {
		out.WriteByte(codeReset)
	}
	return out.String()
}

func writeColour(out *strings.Builder, fg, bg string) {
	fgCode, fgPalette := colourCode(fg)
	bgCode, bgPalette := colourCode(bg)
	if fgPalette && bgPalette {
		out.WriteByte(codeColour)
		out.WriteString(fgCode)
		if bg != "" {
			out.WriteString("," + bgCode)
		}
		return
	}
	out.WriteByte(codeHexColour)
	out.WriteString(strings.TrimPrefix(cmp.Or(fg, "#ffffff"), "#"))
	if bg != "" && !bgPalette {
		out.WriteString("," + strings.TrimPrefix(bg, "#"))
	}
}

// colourCode returns the two-digit palette code of a colour, if it has one.
// Code 99 is the default colour.
func colourCode(colour string) (string, bool) {
	if colour == "" {
		return "99", true
	}
	if index := slices.Index(palette[:], colour); index >= 0 {
		return fmt.Sprintf("%02d", index), true
	}
	return "", false
}
