package history

import (
	"slices"
	"testing"

	"github.com/s0up4200/blabbrr/internal/domain"
)

func TestAnImportLimitsTheSpansOfAChat(t *testing.T) {
	ctx := t.Context()
	r := openRooms(t)
	var drafts []Draft
	for minute := range 30 {
		drafts = append(drafts, line(r.lounge, minute, "wren", "hi"))
	}
	drafts = append(drafts, line(r.help, 30, "wren", "hi"), line(r.help, 31, "wren", "hi"))
	said := r.say(t, drafts...)
	if _, err := r.store.writer.ExecContext(ctx, `CREATE TABLE import_moves(old_id INTEGER PRIMARY KEY,new_id INTEGER NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	var want []MessageSpan
	for i := 0; i < len(said); i += 2 {
		if _, err := r.store.writer.ExecContext(ctx, `INSERT INTO import_moves VALUES(?,?)`, i+1, said[i].ID); err != nil {
			t.Fatal(err)
		}
		want = append(want, MessageSpan{After: said[i].ID - 1, Through: said[i].ID})
	}
	want = slices.Replace(want, 0, len(want)-spansPerChat, MessageSpan{After: want[0].After, Through: want[len(want)-spansPerChat-1].Through})
	tx, err := r.store.writer.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer rollback(tx)
	got, err := movedSpans(ctx, tx, MessageSpan{Through: domain.MessageID(len(said))}, 0)
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("the import leaves %v (%v), want %v", got, err, want)
	}
}
