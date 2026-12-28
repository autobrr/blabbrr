package history

import (
	"slices"
	"testing"
)

func TestOldMessagesMeetLiveOnesToTheOps(t *testing.T) {
	ops := func(ms int, text string) Draft { return said(0, ms, "ivy", "@#lounge: "+text) }
	public := func(ms int, text string) Draft { return said(0, ms, "ivy", text) }
	from := func(user string, talk ...Draft) []Draft {
		talk = slices.Clone(talk)
		for i := range talk {
			talk[i].Origin.User = user
		}
		return talk
	}
	unanswered := func(draft Draft) Draft {
		draft.Self, draft.Unconfirmed = true, true
		return draft
	}
	for name, test := range map[string]struct {
		live, fetched []Draft
		want          []string
	}{
		"text logs name no audience": {
			live:    []Draft{ops(1000, "ok"), public(1000, "ok"), ops(2000, "b")},
			fetched: from("", public(0, "old"), public(1000, "ok"), public(1000, "ok"), public(2000, "b")),
			want:    []string{"old", "@#lounge: ok", "ok", "@#lounge: b"},
		},
		"a public line that live chat missed": {
			live:    []Draft{ops(1000, "ok"), ops(2000, "b")},
			fetched: from("", public(1000, "ok"), public(1000, "ok"), public(2000, "b")),
			want:    []string{"ok", "@#lounge: ok", "@#lounge: b"},
		},
		"a public message without an answer": {
			live:    []Draft{public(1000, "a"), unanswered(public(3400, "ok"))},
			fetched: from("", public(1000, "a"), public(3000, "ok")),
			want:    []string{"ok", "a", "ok"},
		},
		"a message to the ops without an answer": {
			live:    []Draft{public(1000, "a"), unanswered(ops(3400, "ok"))},
			fetched: from("", public(1000, "a"), public(3000, "ok")),
			want:    []string{"ok", "a", "@#lounge: ok"},
		},
		"the database knows that it was public": {
			live:    []Draft{ops(1000, "ok")},
			fetched: from("ivy@host", public(1000, "ok")),
			want:    []string{"ok", "@#lounge: ok"},
		},
		"the database knows that it was for the ops": {
			live:    []Draft{public(1001, "ok"), ops(1001, "ok"), ops(2002, "b")},
			fetched: from("ivy@host", ops(1, "old"), public(1001, "ok"), ops(1001, "ok"), ops(2002, "b")),
			want:    []string{"@#lounge: old", "ok", "@#lounge: ok", "@#lounge: b"},
		},
		"the label of another channel is part of the text": {
			live:    []Draft{public(1000, "@#other: ok")},
			fetched: from("", public(1000, "ok")),
			want:    []string{"ok", "@#other: ok"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			b := openReserved(t)
			lounge := b.open(t, b.network, "#lounge")
			b.say(t, numbered(lounge, slices.Clone(test.live)...)...)
			b.stage(t, lounge, "", "end", test.fetched...)
			b.settle(t)
			b.place(t)
			if got := b.texts(t, lounge); !slices.Equal(got, test.want) {
				t.Errorf("the room reads %q, want %q", got, test.want)
			}
		})
	}
}
