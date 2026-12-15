package history

import (
	"bytes"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/s0up4200/blabbrr/internal/domain"
)

func TestHistoryStoresStyledMessageTextOnce(t *testing.T) {
	r := openRooms(t)
	ctx := t.Context()
	body := strings.Repeat("ø", 80)
	draft := line(r.lounge, 0, "Announcer", body+" — 新作")
	draft.Style = []domain.Span{
		{Text: body, Bold: true, Italic: true, Mono: true, Fg: "#00ffcc", Bg: "#004400"},
		{Text: " — ", Reverse: true, Strike: true, Underline: true},
		{Text: "新作", Bg: "#0000ff"},
	}
	message := r.say(t, draft)[0]
	var style []byte
	if err := r.store.writer.QueryRowContext(ctx, "SELECT style FROM message_log WHERE id = ?", message.ID).Scan(&style); err != nil {
		t.Fatal(err)
	}
	if len(style) == 0 || len(style) > 24 || bytes.Contains(style, []byte(body)) {
		t.Fatalf("style uses %d bytes for three spans and three colours, want at most 24", len(style))
	}
	got, err := r.reader.Message(ctx, message.ID)
	if err != nil || got.Text != draft.Text || !slices.Equal(got.Style, draft.Style) {
		t.Fatalf("round trip got %+v (%v), want %+v", got, err, draft)
	}
}

func TestOldAndUnusualStylesKeepTheirOriginalValues(t *testing.T) {
	r := openRooms(t)
	ctx := t.Context()
	legacy := r.say(t, line(r.lounge, 0, "ivy", "old"))[0]
	if _, err := r.store.writer.ExecContext(ctx, `UPDATE message_log SET style = '[{"text":"old","bold":true}]' WHERE id = ?`, legacy.ID); err != nil {
		t.Fatal(err)
	}
	assertSpan := func(id domain.MessageID, span domain.Span) {
		t.Helper()
		got, err := r.reader.Message(ctx, id)
		if err != nil || !slices.Equal(got.Style, []domain.Span{span}) {
			t.Fatalf("got %+v (%v), want %+v", got, err, span)
		}
	}
	assertSpan(legacy.ID, domain.Span{Text: "old", Bold: true})
	for i, span := range []domain.Span{
		{Text: "body", Fg: "#Ab12C3"}, {Text: "body", Bg: "orange"},
		{Text: "bo", Bold: true}, {Text: "copy", Mono: true},
	} {
		draft := line(r.lounge, i+1, "ivy", "body")
		draft.Style = []domain.Span{span}
		assertSpan(r.say(t, draft)[0].ID, span)
	}
}

func TestBrokenStylesLeaveReadablePlainText(t *testing.T) {
	r := openRooms(t)
	ctx := t.Context()
	msg := r.say(t, line(r.lounge, 0, "ivy", "ø"))[0]
	for _, damaged := range [][]byte{
		{1}, {1, 0x80}, {1, 1, 2}, {1, 2, 1, 1, 1, 1}, {1, 1, 3, 1}, {1, 1, 2, 64, 0}, {1, 1, 2, 1, 1}, {2, 1, 2, 1}, []byte("[{}"),
	} {
		if _, err := r.store.writer.ExecContext(ctx, "UPDATE message_log SET style = ? WHERE id = ?", damaged, msg.ID); err != nil {
			t.Fatal(err)
		}
		got, err := r.reader.Message(ctx, msg.ID)
		if err != nil || got.Text != msg.Text || got.Style != nil {
			t.Fatalf("style %x gave %+v (%v), want plain text", damaged, got, err)
		}
	}
}

func FuzzMessageStyle(f *testing.F) {
	f.Add("🇳🇴", "new", byte(0xff))
	f.Add("first", "日本語", byte(0x20))
	f.Add(" ", "z", byte(0x40))
	f.Fuzz(func(t *testing.T, first, last string, flags byte) {
		if !utf8.ValidString(first) || !utf8.ValidString(last) {
			return
		}
		span := domain.Span{
			Text: first, Bold: flags&styleBold != 0, Italic: flags&styleItalic != 0,
			Underline: flags&styleUnderline != 0, Strike: flags&styleStrike != 0,
			Mono: flags&styleMono != 0, Reverse: flags&styleReverse != 0,
		}
		if flags&styleFg != 0 {
			span.Fg = "#0033ee"
		}
		if flags&styleBg != 0 {
			span.Bg = "#ff00ab"
		}
		spans := []domain.Span{span, {Text: last}}
		raw, err := messageStyle(first+last, spans)
		if err != nil {
			t.Fatal(err)
		}
		block, ok := raw.([]byte)
		if !ok {
			t.Fatalf("expected compact formatting, got %T", raw)
		}
		if got := readMessageStyle(first+last, block); !slices.Equal(got, spans) {
			t.Fatalf("got %+v, want %+v", got, spans)
		}
	})
}

func FuzzStoredStyle(f *testing.F) {
	f.Add("aø", []byte{1, 2, 1, 0, 2, 1})
	f.Add("foo", []byte{1, 1, 3, 0xc0, 1})
	f.Add("test", []byte{1, 0xff, 0xff, 0xff, 0x7f})
	f.Fuzz(func(t *testing.T, body string, data []byte) {
		if len(data) == 0 || data[0] != styleVersion {
			return
		}
		spans := readMessageStyle(body, data)
		if len(spans) == 0 {
			return
		}
		for _, span := range spans {
			var ok bool
			body, ok = strings.CutPrefix(body, span.Text)
			if !ok || !utf8.ValidString(span.Text) {
				t.Fatal("invalid text boundary")
			}
		}
		if body != "" {
			t.Fatal("accepted a partial style")
		}
	})
}
