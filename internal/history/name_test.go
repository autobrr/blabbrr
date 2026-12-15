package history

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
)

func TestHistoryKeepsCommonNamesAndNumericNamesDistinctAfterCompression(t *testing.T) {
	r := openRooms(t)
	ctx := t.Context()
	drafts := archiveFixture(t, r.lounge, 0, 500)
	for n := range drafts {
		if n%7 == 3 {
			drafts[n].Nick = "1"
		}
		if n%11 == 4 {
			drafts[n].Nick = "2"
		}
		if n%13 == 3 {
			drafts[n].Nick = "Bot"
		}
	}
	r.say(t, drafts...)
	source := filepath.Join(t.TempDir(), "source.db")
	if _, err := r.store.writer.ExecContext(ctx, "UPDATE message_log SET received=?", time.Now().AddDate(0, -1, 0).Unix()); err != nil {
		t.Fatal(err)
	}
	if _, err := r.store.writer.ExecContext(ctx, "VACUUM INTO ?", source); err != nil {
		t.Fatal(err)
	}
	for i := range 2 {
		target := filepath.Join(t.TempDir(), "copy.db")
		if _, err := CompactCopy(ctx, source, target, func() error { return nil }, CompactOptions{Days: 7, Recent: 20, All: true}); err != nil {
			t.Fatal(err)
		}
		s, err := Open(ctx, target)
		if err != nil {
			t.Fatal(err)
		}
		var common int
		if err := s.reader.QueryRowContext(ctx, "SELECT count(*) FROM message_log WHERE typeof(nick_folded)='blob'").Scan(&common); err != nil || common < 400 {
			t.Fatalf("compressed sender keys: %d %v", common, err)
		}
		restored := rooms{store: s, reader: s.Reader(), lounge: r.lounge, help: r.help}
		more := archiveFixture(t, r.lounge, 500+i*40, 40)
		more[0].Nick = "1"
		r.say(t, more...)
		restored.say(t, more...)
		for _, q := range []string{"from:Bot", "from:1", "from:2", "from:1 from:ivy", "RareComet from:Bot", "from:bot in:#lounge", "RareComet", "is:link"} {
			req := SearchRequest{Text: q, Limit: 15}
			want := archiveHits(t, r, req)
			got := archiveHits(t, restored, req)
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("pass %d, search %q: %d hits, wanted %d", i, q, len(got), len(want))
			}
		}
		check, err := s.Reader().Unflagged(ctx, 2000)
		expected, err2 := r.reader.Unflagged(ctx, 2000)
		if err != nil || err2 != nil || !reflect.DeepEqual(check, expected) {
			t.Fatalf("unflagged names changed: %d %d %v %v", len(check), len(expected), err, err2)
		}
		reply := line(r.lounge, 900, "sasha", "1: hi")
		reply.Reply.Nick = "1"
		restored.say(t, reply)
		r.say(t, reply)
		head, err := s.Reader().Head(ctx)
		if err != nil {
			t.Fatal(err)
		}
		message, err := s.Reader().Message(ctx, head)
		if err != nil || message.Reply == nil || message.Reply.Nick != "1" || message.Reply.To != domain.MessageID(501+i*41) {
			t.Fatalf("reply to numeric nickname: %+v %v", message.Reply, err)
		}
		if err := s.Close(context.WithoutCancel(ctx)); err != nil {
			t.Fatal(err)
		}
		if err := Verify(ctx, target); err != nil {
			t.Fatal(err)
		}
		source = target
	}
}

func TestArchiveVerificationRejectsBrokenNameReferences(t *testing.T) {
	for _, tc := range []struct{ name, mutation string }{
		{"lost", "DELETE FROM history_names WHERE id=(SELECT min(id) FROM history_names)"},
		{"counter", "UPDATE history_names SET uses=uses+1 WHERE id=(SELECT min(id) FROM history_names)"},
		{"unused", "INSERT INTO history_names(name) VALUES ('unknown alias')"},
		{"reference", "UPDATE message_log SET nick=CAST(123000 AS BLOB) WHERE id=123"},
		{"type", "UPDATE message_log SET nick=CAST('010' AS BLOB) WHERE id=1"},
		{"spelling", "UPDATE message_log SET nick_folded=(SELECT name FROM history_names WHERE id=CAST(nick_folded AS INTEGER)) WHERE id=100"},
		{"untracked", "DROP TRIGGER count_known_sender"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := openRooms(t)
			ctx := t.Context()
			r.say(t, archiveFixture(t, r.lounge, 0, 128)...)
			sealForTest(t, r, r.lounge, 128)
			if err := shareLabels(ctx, r.store.writer); err != nil {
				t.Fatal(err)
			}
			if err := verifyIndexes(ctx, r.store.writer); err != nil {
				t.Fatal(err)
			}
			if _, err := r.store.writer.ExecContext(ctx, tc.mutation); err != nil {
				t.Fatal(err)
			}
			if err := verifyIndexes(ctx, r.store.writer); err == nil {
				t.Fatal("corrupt label dictionary passed verification")
			}
		})
	}
}

func TestRelabelAndExpireHistoryWithKnownSenders(t *testing.T) {
	ctx := t.Context()
	r := openRooms(t)
	lines := make([]Draft, 0, 160)
	for i := range 160 {
		d := line(r.lounge, i, "Bridge", "[ivy] another long broadcast with repeating information about this demonstration")
		if i%4 == 0 {
			d.Nick = "ivy"
		}
		if i >= 120 {
			d.Nick = "chat"
			d.Text = "simple words about the weather for the afternoon"
		}
		lines = append(lines, d)
	}
	r.say(t, lines...)
	sealForTest(t, r, r.lounge, 160)
	if err := shareLabels(ctx, r.store.writer); err != nil {
		t.Fatal(err)
	}
	for i := range 3 {
		relay := Relay{Buffer: r.lounge, Nick: "Bridge", Chosen: true}
		var unwrap Unwrap
		expected := 30
		if i%2 == 0 {
			relay.Shape = "bracketed"
			unwrap = bracketed
			expected = 120
		}
		revised, err := r.store.SaveRelay(ctx, relay, unwrap)
		if err != nil || len(revised) == 0 {
			t.Fatalf("relabel %d: %v %+v", i, err, revised)
		}
		if got := archiveHits(t, r, SearchRequest{Text: "from:ivy", Limit: 50}); len(got) != expected {
			t.Fatalf("relabel %d got %d ivy hits want %d", i, len(got), expected)
		}
		if err := verifyIndexes(ctx, r.store.writer); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	if err := r.store.SetRetention(ctx, RetentionChange{Buffer: r.lounge, Rule: &Retention{Count: 40}}, 0, now); err != nil {
		t.Fatal(err)
	}
	jobs, err := r.reader.Due(ctx, now)
	if err != nil || len(jobs) != 1 {
		t.Fatalf("expiry: %d %v", len(jobs), err)
	}
	for range 16 {
		batch, ok, err := jobs[0].Next(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			break
		}
		if _, _, err := r.store.PruneStep(ctx, batch, now); err != nil {
			t.Fatal(err)
		}
		if err := verifyIndexes(ctx, r.store.writer); err != nil {
			t.Fatal(err)
		}
	}
	var orphans int
	if err := r.store.writer.QueryRowContext(ctx, "SELECT COUNT(*) FROM history_names WHERE name IN ('Bridge','bridge','ivy')").Scan(&orphans); err != nil || orphans != 0 {
		t.Fatalf("%d expired senders remained: %v", orphans, err)
	}
	r.say(t, line(r.lounge, 190, "ivy", "back again"))
	if hits := archiveHits(t, r, SearchRequest{Text: "from:ivy", Limit: 50}); len(hits) != 1 || hits[0].Nick != "ivy" {
		t.Fatalf("returning nickname: %+v", hits)
	}
	if err := verifyIndexes(ctx, r.store.writer); err != nil {
		t.Fatal(err)
	}
}
