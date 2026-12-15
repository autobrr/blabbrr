package history

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
)

const (
	scanWindow     = 4096
	roomLinkWindow = 96
	maxScanWindows = 8
	searchBudget   = 85 * time.Millisecond
)

func (s search) scanThrough(ctx context.Context, db queryer, before domain.MessageID) (domain.MessageID, error) {
	size := scanWindow
	var oldest domain.MessageID
	var filters []string
	var args []any
	room := s.scope
	if room == 0 && len(s.query.In) == 1 {
		err := db.QueryRowContext(ctx, `SELECT CASE count(*) WHEN 1 THEN min(id) ELSE 0 END FROM buffers WHERE folded=?`, s.query.In[0]).Scan(&room)
		if err != nil {
			return 0, fmt.Errorf("read search scope: %w", err)
		}
	}
	restrictRoom := func() {
		if room != 0 {
			filters = append(filters, "m.buffer_id=?")
			args = append(args, room)
		}
	}
	switch {
	case s.query.Bookmarked:
		filters = append(filters, fmt.Sprintf("m.flags & %d != 0", flagBookmark))
	case s.query.Mentions:
		restrictRoom()
		filters = append(filters, fmt.Sprintf("m.flags & %d != 0", flagHighlight))
	case len(s.query.From) == 1:
		restrictRoom()
		filters = append(filters, "m.nick_folded=?")
		args = append(args, s.query.From[0])
	case s.query.HasLink && room != 0:
		restrictRoom()
		size = min(size, roomLinkWindow)
	case s.query.HasLink:
		filters = append(filters, fmt.Sprintf("m.flags & %d != 0", flagLink))
	default:
		restrictRoom()
	}
	filters = append(filters, "m.id<?")
	args = append(args, before, size)
	err := db.QueryRowContext(ctx, `SELECT coalesce((SELECT m.id FROM messages m WHERE `+strings.Join(filters, " AND ")+` ORDER BY m.id DESC LIMIT 1 OFFSET ?),0)`, args...).Scan(&oldest)
	if err != nil {
		return 0, fmt.Errorf("seek search window: %w", err)
	}
	return oldest, nil
}

func (q Query) indexedCandidates() string {
	const maxTerms = 12
	var trigrams []string
	for _, term := range q.needles() {
		for _, fragment := range indexedFragments(term) {
			runes := []rune(fragment)
			for i := 0; i+3 <= len(runes); i++ {
				trigram := string(runes[i : i+3])
				escaped := `"` + strings.ReplaceAll(trigram, `"`, `""`) + `"`
				if slices.Contains(trigrams, escaped) {
					continue
				}
				trigrams = append(trigrams, escaped)
				if len(trigrams) == maxTerms {
					return strings.Join(trigrams, " AND ")
				}
			}
		}
	}
	return strings.Join(trigrams, " AND ")
}

func (s search) indexedThrough(ctx context.Context, db queryer, before domain.MessageID, size int) (domain.MessageID, error) {
	var floor domain.MessageID
	err := db.QueryRowContext(ctx, `SELECT coalesce((SELECT f.rowid FROM messages_fts f WHERE messages_fts MATCH ? AND f.rowid<? ORDER BY f.rowid DESC LIMIT 1 OFFSET ?),0)`, s.query.indexedCandidates(), before, size).Scan(&floor)
	if err != nil {
		return 0, fmt.Errorf("seek search index window: %w", err)
	}
	return floor, nil
}
