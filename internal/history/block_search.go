package history

import (
	"bytes"
	"cmp"
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/s0up4200/blabbrr/internal/domain"
)

const (
	minimumBlockWindow = 16384
	summaryBudget      = 2048
	decodeBudget       = 128
	candidateBudget    = 1024
)

type blockWindow struct {
	ids  []domain.MessageID
	page []domain.Message
}

func (s *search) blocks(ctx context.Context, db queryer, before domain.MessageID, end time.Time) (blockWindow, error) {
	var latest domain.MessageID
	if err := db.QueryRowContext(ctx, `SELECT coalesce(max(last_id),0) FROM history_blocks WHERE last_id>? AND last_id<?`, s.after, min(newestPossibleID, before+blockSpan)).Scan(&latest); err != nil {
		return blockWindow{}, fmt.Errorf("read compressed history boundary: %w", err)
	}
	if latest == 0 {
		return blockWindow{}, nil
	}
	stripe := ((min(latest, before-1) - 1) / blockSpan) * blockSpan
	s.after = max(s.after, stripe)
	terms := s.query.needles()
	terms = slices.DeleteFunc(terms, func(term string) bool { return strings.IndexByte(term, 0) >= 0 || !utf8.ValidString(term) })
	for i, term := range terms {
		terms[i] = strings.ToLower(term)
	}
	where := []string{"last_id>?", "last_id<=?", "first_id<?"}
	args := []any{s.after, stripe + blockSpan, before}
	if len(terms) > 0 {
		var filter, catalog []byte
		err := db.QueryRowContext(ctx, "SELECT summary FROM history_block_filters WHERE stripe=?", stripe/blockSpan).Scan(&filter)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return blockWindow{}, fmt.Errorf("read history group filter: %w", err)
		}
		if !packedGroupMayMatch(filter, terms) {
			return blockWindow{}, nil
		}
		if err == nil {
			err = db.QueryRowContext(ctx, "SELECT catalog FROM history_block_filters WHERE stripe=?", stripe/blockSpan).Scan(&catalog)
			if err != nil {
				return blockWindow{}, fmt.Errorf("read compressed search directory: %w", err)
			}
		}
		candidates, err := candidateBlocks(ctx, db, int64(stripe/blockSpan), catalog, terms, s.query.Words)
		if err != nil {
			return blockWindow{}, err
		}
		if candidates != nil {
			if len(candidates) == 0 {
				return blockWindow{}, nil
			}
			values, err := json.Marshal(candidates)
			if err != nil {
				return blockWindow{}, fmt.Errorf("encode block candidates: %w", err)
			}
			where = append(where, "id IN (SELECT value FROM json_each(?))")
			args = append(args, string(values))
		}
	}
	if s.scope != 0 {
		where = append(where, "buffer_id=?")
		args = append(args, s.scope)
	}
	if len(s.query.In) > 0 {
		where = append(where, "buffer_id IN (SELECT id FROM buffers WHERE folded IN ("+placeholders(len(s.query.In))+"))")
		for _, room := range s.query.In {
			args = append(args, room)
		}
	}
	if s.query.After != 0 {
		where = append(where, "max_ts>=?")
		args = append(args, s.query.After)
	}
	if s.query.Before != 0 {
		where = append(where, "min_ts<?")
		args = append(args, s.query.Before)
	}
	rows, err := db.QueryContext(ctx, "SELECT id,last_id,summary FROM history_blocks WHERE "+strings.Join(where, " AND ")+" ORDER BY last_id DESC", args...)
	if err != nil {
		return blockWindow{}, fmt.Errorf("read history summaries: %w", err)
	}
	defer rows.Close()
	var window blockWindow
	seen, decoded, checked := 0, 0, 0
	probed := false
	for rows.Next() {
		var id int64
		var last domain.MessageID
		var summary []byte
		if err := rows.Scan(&id, &last, &summary); err != nil {
			return blockWindow{}, fmt.Errorf("read block summary: %w", err)
		}
		if last <= s.after {
			break
		}
		if last < before-minimumBlockWindow && (seen >= summaryBudget || decoded >= decodeBudget ||
			len(window.ids) >= candidateBudget || seen > 0 && seen%16 == 0 && time.Now().After(end)) {
			s.after = max(s.after, last)
			break
		}
		seen++
		if !filterMayMatch(summary, terms, s.query.Words) {
			continue
		}
		var data []byte
		if err := db.QueryRowContext(ctx, "SELECT data FROM history_blocks WHERE id=?", id).Scan(&data); err != nil {
			return blockWindow{}, fmt.Errorf("read compressed text: %w", err)
		}
		err := walkBlock(data, func(_ int, message domain.MessageID, text, _ []byte) {
			if message <= s.after || message >= before {
				return
			}
			checked++
			if s.query.likelyMatch(text, terms) {
				window.ids = append(window.ids, message)
			}
		})
		if err != nil {
			return blockWindow{}, fmt.Errorf("read compressed block %d: %w", id, err)
		}
		decoded++
		if !probed && len(window.ids) >= min(s.limit, 8) && len(window.ids)*8 >= checked && last >= before-s.probeSize() {
			probed = true
			page, err := s.densePage(ctx, db, before)
			if err != nil {
				return blockWindow{}, err
			}
			if len(page) > s.limit {
				return blockWindow{page: page}, nil
			}
		}
		if len(window.ids) > 2*candidateBudget {
			s.after = max(s.after, before-1-2*candidateBudget)
		}
	}
	if err := rows.Err(); err != nil {
		return blockWindow{}, fmt.Errorf("collect history summaries: %w", err)
	}
	return window, nil
}

func (s search) probeSize() domain.MessageID {
	return domain.MessageID(min(480, 12*s.limit))
}

func (s search) densePage(ctx context.Context, db queryer, before domain.MessageID) ([]domain.Message, error) {
	if before-s.after <= domain.MessageID(s.limit+1) || s.query.Before != 0 || s.query.After != 0 {
		return nil, nil
	}
	if len(s.query.From) != 0 || s.query.Mentions || s.query.HasLink || s.query.Bookmarked {
		return nil, nil
	}
	s.after = max(s.after, before-1-s.probeSize())
	s.hotOnly = false
	stmt, args := s.statement(planScan, before)
	return queryMessages(ctx, db, stmt, args...)
}

func (s search) withArchived(ctx context.Context, db queryer, before domain.MessageID, window blockWindow, hits []domain.Message) ([]domain.Message, error) {
	if len(window.ids) == 0 {
		return hits, nil
	}
	where, args := plainConditions(s.query.needles(), messageText)
	filters, filterArgs := s.filterConditions(messageText)
	where = append(where, filters...)
	args = append(args, filterArgs...)
	where = append(where, "m.id>?", "m.id<?")
	args = append(args, s.after, before)
	values, err := json.Marshal(window.ids)
	if err != nil {
		return nil, fmt.Errorf("encode search candidates: %w", err)
	}
	where = append(where, "m.id IN (SELECT value FROM json_each(?))")
	args = append(args, string(values))
	sql := messageSelect + messageFrom + " WHERE " + strings.Join(where, " AND ") + " ORDER BY m.id DESC LIMIT ?"
	archived, err := queryMessages(ctx, db, sql, append(args, s.limit+1)...)
	if err != nil {
		return nil, fmt.Errorf("search compressed messages: %w", err)
	}
	if len(archived) == 0 {
		return hits, nil
	}
	hits = append(hits, archived...)
	slices.SortFunc(hits, func(a, b domain.Message) int { return cmp.Compare(b.ID, a.ID) })
	return hits, nil
}

func lowerASCIIInPlace(text []byte) bool {
	ascii := true
	for i, c := range text {
		switch {
		case c >= utf8.RuneSelf:
			ascii = false
		case c >= 'A' && c <= 'Z':
			text[i] += 'a' - 'A'
		}
	}
	return ascii
}

func (q Query) likelyMatch(text []byte, terms []string) bool {
	if len(terms) == 0 && len(q.Words) == 0 && len(q.Excluded) == 0 && len(q.ExcludedWords) == 0 {
		return true
	}
	folded := text
	if !lowerASCIIInPlace(text) && len(terms) > 0 {
		folded = bytes.ToLower(text)
	}
	for _, term := range terms {
		if !bytes.Contains(folded, []byte(term)) {
			return false
		}
	}
	for _, term := range q.Words {
		if !hasWords(string(text), term) {
			return false
		}
	}
	for _, words := range q.ExcludedWords {
		if hasWords(string(text), words) {
			return false
		}
	}
	if len(q.Excluded) != 0 && bytes.IndexByte(text, 0) < 0 {
		for _, term := range q.Excluded {
			if strings.IndexByte(term, 0) >= 0 || !utf8.ValidString(term) {
				continue
			}
			needle := []byte(term)
			lowerASCIIInPlace(needle)
			if bytes.Contains(text, needle) {
				return false
			}
		}
	}
	return true
}
