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
	searchStretch  = 500 * time.Millisecond
)

// SearchBack searches on through older history until a message matches, so a
// search that finds nothing recent does not need a request for each stretch of
// it. After half a second it returns where to go on from.
func (r *Reader) SearchBack(ctx context.Context, request SearchRequest) (SearchResult, error) {
	end := time.Now().Add(searchStretch)
	for {
		result, err := r.Search(ctx, request)
		if err != nil || len(result.Hits) > 0 || result.Next == 0 || time.Now().After(end) {
			return result, err
		}
		request.Before = result.Next
	}
}

func (s search) scanThrough(ctx context.Context, db queryer, before domain.MessageID, size int) (domain.MessageID, error) {
	var oldest domain.MessageID
	var filters []string
	var args []any
	room := s.scope
	tableName := "message_log"
	restrictRoom := func() {
		if room != 0 {
			filters = append(filters, "m.buffer_id=?")
			args = append(args, room)
		}
	}
	switch {
	case s.hotOnly:
		restrictRoom()
		if s.plainIndex {
			tableName = "messages_plain"
		} else {
			filters = append(filters, "m.block_id IS NULL")
		}
	case s.query.Bookmarked:
		filters = append(filters, fmt.Sprintf("m.flags & %d != 0", flagBookmark))
	case s.query.Mentions:
		restrictRoom()
		filters = append(filters, fmt.Sprintf("m.flags & %d != 0", flagHighlight))
	case len(s.query.From) == 1:
		restrictRoom()
		filters = append(filters, "m.nick_folded="+nameParameter)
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
	err := db.QueryRowContext(ctx, `SELECT coalesce((SELECT m.id FROM `+tableName+` m WHERE `+strings.Join(filters, " AND ")+` ORDER BY m.id DESC LIMIT 1 OFFSET ?),0)`, args...).Scan(&oldest)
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

func (s search) indexedWindow(ctx context.Context, db queryer, before domain.MessageID, size int) (searchPlan, domain.MessageID, error) {
	if s.hotOnly {
		latest, err := s.scanThrough(ctx, db, before, 0)
		if err != nil || latest < s.segment.first {
			return planScan, latest, err
		}
	}
	var floor domain.MessageID
	err := db.QueryRowContext(ctx, `SELECT coalesce((SELECT f.rowid FROM `+s.segment.name()+` f WHERE `+s.segment.name()+` MATCH ? AND f.rowid<? ORDER BY f.rowid DESC LIMIT 1 OFFSET ?),0)`, s.query.indexedCandidates(), before, size).Scan(&floor)
	if err != nil {
		return planTextIndex, 0, fmt.Errorf("seek search index window: %w", err)
	}
	return planTextIndex, max(floor, s.segment.first-1), nil
}
