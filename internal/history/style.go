package history

import (
	"encoding/binary"
	"encoding/hex"
	"encoding/json/v2"
	"strings"
	"unicode/utf8"

	"github.com/s0up4200/blabbrr/internal/domain"
)

const styleVersion = 1

const (
	styleBold byte = 1 << iota
	styleItalic
	styleUnderline
	styleStrike
	styleMono
	styleReverse
	styleFg
	styleBg
)

func messageStyle(text string, spans []domain.Span) (any, error) {
	if len(spans) == 0 {
		return nil, nil
	}
	data := make([]byte, 1, 2+len(spans)*4)
	data[0] = styleVersion
	data = binary.AppendUvarint(data, uint64(len(spans)))
	for _, s := range spans {
		var match bool
		text, match = strings.CutPrefix(text, s.Text)
		if !match || !utf8.ValidString(s.Text) {
			return encodeStyle(spans)
		}
		data = binary.AppendUvarint(data, uint64(len(s.Text)))
		var flags byte
		for i, on := range [...]bool{s.Bold, s.Italic, s.Underline, s.Strike, s.Mono, s.Reverse, s.Fg != "", s.Bg != ""} {
			if on {
				flags |= 1 << i
			}
		}
		data = append(data, flags)
		for _, colour := range [...]string{s.Fg, s.Bg} {
			if colour == "" {
				continue
			}
			if len(colour) != 7 || colour[0] != '#' || strings.ContainsAny(colour, "ABCDEF") {
				return encodeStyle(spans)
			}
			var err error
			data, err = hex.AppendDecode(data, []byte(colour[1:]))
			if err != nil {
				return encodeStyle(spans)
			}
		}
	}
	if text != "" {
		return encodeStyle(spans)
	}
	return data, nil
}

func readMessageStyle(text string, data []byte) []domain.Span {
	if len(data) == 0 {
		return nil
	}
	if data[0] != styleVersion {
		var spans []domain.Span
		if json.Unmarshal(data, &spans) != nil {
			return nil
		}
		return spans
	}
	count, n := binary.Uvarint(data[1:])
	if n <= 0 || count == 0 || count > uint64((len(data)-1-n)/2) {
		return nil
	}
	data = data[1+n:]
	spans := make([]domain.Span, count)
	for i := range spans {
		size, n := binary.Uvarint(data)
		if n <= 0 || n >= len(data) || size > uint64(len(text)) || !utf8.ValidString(text[:size]) {
			return nil
		}
		flags := data[n]
		data = data[n+1:]
		s := domain.Span{
			Text:      text[:size],
			Bold:      flags&styleBold != 0,
			Italic:    flags&styleItalic != 0,
			Underline: flags&styleUnderline != 0,
			Strike:    flags&styleStrike != 0,
			Mono:      flags&styleMono != 0,
			Reverse:   flags&styleReverse != 0,
		}
		text = text[size:]
		if flags&styleFg != 0 {
			if len(data) < 3 {
				return nil
			}
			s.Fg = "#" + hex.EncodeToString(data[:3])
			data = data[3:]
		}
		if flags&styleBg != 0 {
			if len(data) < 3 {
				return nil
			}
			s.Bg = "#" + hex.EncodeToString(data[:3])
			data = data[3:]
		}
		spans[i] = s
	}
	if len(data) != 0 || text != "" {
		return nil
	}
	return spans
}
