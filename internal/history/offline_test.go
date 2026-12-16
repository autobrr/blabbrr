package history

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/s0up4200/blabbrr/internal/domain"
)

func TestOfflineAddsOnlyTheNewConversationsToSearch(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "import.db")
	failed := errors.New("interrupted import")
	for _, name := range []string{"first", "interrupted", "second"} {
		err := Offline(ctx, path, "", nil, func(ctx context.Context, batch *Batch) error {
			net, err := batch.AddNetwork(ctx, domain.NetworkConfig{Name: name})
			if err != nil {
				return err
			}
			room, err := batch.AddBuffer(ctx, BufferDraft{Network: net, Name: "#lounge", Kind: domain.BufferChannel})
			if err != nil {
				return err
			}
			original := line(room, 1, "ivy", "imported "+name)
			original.MsgID = "source"
			reply := line(room, 2, "oak", "imported reply")
			reply.Reply.MsgID = original.MsgID
			join := line(room, 3, "oak", "imported join")
			join.Kind = domain.KindJoin
			for i, draft := range []Draft{original, reply, join} {
				if err := batch.Append(ctx, draft); err != nil {
					return err
				}
				if i == 0 {
					if err := batch.Flush(ctx); err != nil {
						return err
					}
					var indexed int
					if err := batch.tx.QueryRowContext(ctx, "SELECT count(*) FROM messages_fts WHERE messages_fts MATCH 'imp' AND rowid=(SELECT max(id) FROM message_log)").Scan(&indexed); err != nil {
						return err
					}
					if indexed != 1 {
						t.Fatal("the current entry was not indexed at the space check")
					}
				}
			}
			if name == "interrupted" {
				return failed
			}
			return nil
		})
		if name == "interrupted" && !errors.Is(err, failed) || name != "interrupted" && err != nil {
			t.Fatalf("import %s: %v", name, err)
		}
	}
	store, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := store.Close(ctx); err != nil {
			t.Error(err)
		}
	}()
	result, err := store.Reader().Search(ctx, SearchRequest{Text: "imported", Limit: 10})
	if err != nil || len(result.Hits) != 4 {
		t.Fatalf("found %+v (%v), want both conversations", result.Hits, err)
	}
	for i, name := range []string{"second", "first"} {
		reply, original := result.Hits[2*i], result.Hits[2*i+1]
		if original.Text != "imported "+name || reply.Reply == nil || reply.Reply.To != original.ID {
			t.Errorf("wrong imported conversation: %+v %+v", original, reply)
		}
	}
}
