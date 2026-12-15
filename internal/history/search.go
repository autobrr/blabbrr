package history

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/s0up4200/blabbrr/internal/domain"
)

const (
	indexedFragmentRunes = 3
	maxSearchLimit       = 200
	candidateWindow      = 64
	timeWindow           = 8192
)

const textIndexFirst = ` FROM messages_fts f CROSS JOIN messages m ON m.id = f.rowid` + replyJoin

type SearchRequest struct {
	Text   string
	Scope  domain.BufferID
	Before domain.MessageID
	Limit  int
}

type SearchResult struct {
	Query Query            `json:"query"`
	Hits  []domain.Message `json:"hits"`
	Next  domain.MessageID `json:"next,omitzero"`
	Empty bool             `json:"empty"`
}

var likeWildcards = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

type searchPlan int

const (
	planScan searchPlan = iota
	planTextIndex
	planTimeIndex
)

type search struct {
	query Query
	scope domain.BufferID
	after domain.MessageID
	limit int
}

func (r *Reader) Search(ctx context.Context, request SearchRequest) (SearchResult, error) {
	query := ParseQuery(request.Text, time.Now())
	result := SearchResult{Query: query, Hits: []domain.Message{}}
	if !query.Selective() {
		result.Empty = true
		return result, nil
	}
	wanted := search{query: query, scope: request.Scope, limit: min(max(request.Limit, 1), maxSearchLimit)}
	before := request.Before
	if before <= 0 {
		head, err := r.Head(ctx)
		if err != nil {
			return SearchResult{}, err
		}
		before = head + 1
	}
	plan, err := r.choosePlan(ctx, wanted, before)
	if err != nil {
		return SearchResult{}, fmt.Errorf("search: %w", err)
	}
	end := time.Now().Add(searchBudget)
	for round := 0; ; round++ {
		switch plan {
		case planTimeIndex:
			wanted.after = 0
		case planScan:
			wanted.after, err = wanted.scanThrough(ctx, r.db, before)
		case planTextIndex:
			size := scanWindow
			if round == 0 {
				size = max(wanted.limit*2, 128)
			}
			wanted.after, err = wanted.indexedThrough(ctx, r.db, before, size)
		}
		if err != nil {
			return SearchResult{}, err
		}
		statement, args := wanted.statement(plan, before)
		batch, err := queryMessages(ctx, r.db, statement, args...)
		if err != nil {
			return SearchResult{}, fmt.Errorf("search: %w", err)
		}
		remaining := wanted.limit - len(result.Hits)
		if len(batch) > remaining {
			result.Hits = append(result.Hits, batch[:remaining]...)
			result.Next = result.Hits[wanted.limit-1].ID
			return result, nil
		}
		result.Hits = append(result.Hits, batch...)
		if wanted.after == 0 {
			return result, nil
		}
		before = wanted.after + 1
		if len(result.Hits) == wanted.limit || round+1 >= maxScanWindows || time.Now().After(end) {
			result.Next = before
			return result, nil
		}
	}
}

func (r *Reader) choosePlan(ctx context.Context, wanted search, before domain.MessageID) (searchPlan, error) {
	dates, dateArgs := wanted.query.timeConditions()
	if len(dates) != 0 {
		var wide bool
		err := r.db.QueryRowContext(ctx,
			`SELECT EXISTS (SELECT 1 FROM messages m WHERE `+strings.Join(dates, ` AND `)+` LIMIT 1 OFFSET ?)`,
			append(dateArgs, timeWindow)...).Scan(&wide)
		if err != nil {
			return 0, fmt.Errorf("probe the time range: %w", err)
		}
		if !wide {
			return planTimeIndex, nil
		}
	}
	indexed := wanted.query.indexedCandidates()
	if indexed == "" {
		return planScan, nil
	}
	filters, args := wanted.indexConditions()
	if len(filters) == 0 {
		return planTextIndex, nil
	}
	var candidates int
	var lowest domain.MessageID
	err := r.db.QueryRowContext(ctx,
		`SELECT count(*), coalesce(min(rowid), 0) FROM (
			SELECT f.rowid FROM messages_fts f WHERE messages_fts MATCH ? AND f.rowid < ? ORDER BY f.rowid DESC LIMIT ?)`,
		indexed, before, r.window).Scan(&candidates, &lowest)
	if err != nil {
		return 0, fmt.Errorf("probe the text index: %w", err)
	}
	if candidates < r.window {
		return planTextIndex, nil
	}
	var filtered int
	err = r.db.QueryRowContext(ctx,
		`SELECT count(*) FROM (SELECT 1 FROM messages m WHERE `+strings.Join(filters, ` AND `)+` AND m.id >= ? AND m.id < ? LIMIT ?)`,
		append(args, lowest, before, r.window)...).Scan(&filtered)
	if err != nil {
		return 0, fmt.Errorf("probe the message filters: %w", err)
	}
	if filtered < r.window {
		return planScan, nil
	}
	return planTextIndex, nil
}

func (s search) statement(plan searchPlan, before domain.MessageID) (string, []any) {
	filters, filterArgs := s.filterConditions()
	needles := s.query.needles()
	switch plan {
	case planScan, planTimeIndex:
		where, args := plainConditions(needles)
		where, args = append(where, filters...), append(args, filterArgs...)
		if s.after != 0 {
			where, args = append(where, `m.id > ?`), append(args, s.after)
		}
		if plan == planTimeIndex {
			dates, dateArgs := s.query.timeConditions()
			ids := `SELECT m.id FROM messages m INDEXED BY messages_time WHERE ` + strings.Join(dates, ` AND `)
			where = append(where, `m.id IN (`+ids+`)`)
			args = append(args, dateArgs...)
		}
		where, args = append(where, `m.id < ?`), append(args, before, s.limit+1)
		page := ` WHERE ` + strings.Join(where, ` AND `) + ` ORDER BY m.id DESC LIMIT ?`
		return messageSelect + messageFrom + page, args
	case planTextIndex:
		where, args := plainConditions(needles)
		where, args = append(where, filters...), append(args, filterArgs...)
		where, args = append(where, `messages_fts MATCH ?`), append(args, s.query.indexedCandidates())
		if s.after != 0 {
			where, args = append(where, `f.rowid > ?`), append(args, s.after)
		}
		where, args = append(where, `f.rowid < ?`), append(args, before, s.limit+1)
		return messageSelect + textIndexFirst + ` WHERE ` + strings.Join(where, ` AND `) + ` ORDER BY f.rowid DESC LIMIT ?`, args
	}
	return "", nil
}

func plainConditions(terms []string) (where []string, args []any) {
	for _, term := range terms {
		if strings.ContainsAny(term, "%_") {
			where = append(where, literalFunction+`(m.text, ?)`)
			args = append(args, strings.ToLower(term))
			continue
		}
		where = append(where, `m.text LIKE ? ESCAPE '\'`)
		args = append(args, containsLiterally(term))
	}
	return where, args
}

func containsLiterally(term string) string {
	return "%" + likeWildcards.Replace(term) + "%"
}

func (s search) filterConditions() (where []string, args []any) {
	query := s.query
	for _, words := range query.Words {
		where = append(where, wordsFunction+`(m.text, ?)`)
		args = append(args, words)
	}
	for _, term := range query.Excluded {
		where = append(where, `m.text NOT LIKE ? ESCAPE '\'`)
		args = append(args, containsLiterally(term))
	}
	filters, filterArgs := s.indexConditions()
	dates, dateArgs := query.timeConditions()
	where = append(where, filters...)
	args = append(args, filterArgs...)
	where = append(where, dates...)
	args = append(args, dateArgs...)
	return append(where, `m.flags & ? != 0`), append(args, flagConversational)
}

func (s search) indexConditions() (where []string, args []any) {
	query := s.query
	if s.scope != 0 {
		where = append(where, `m.buffer_id = ?`)
		args = append(args, s.scope)
	}
	if len(query.In) > 0 {
		where = append(where, `m.buffer_id IN (SELECT id FROM buffers WHERE folded IN (`+placeholders(len(query.In))+`))`)
		for _, name := range query.In {
			args = append(args, name)
		}
	}
	if len(query.From) > 0 {
		where = append(where, `m.nick_folded IN (`+placeholders(len(query.From))+`)`)
		for _, nick := range query.From {
			args = append(args, nick)
		}
	}
	if query.Bookmarked {
		where = append(where, fmt.Sprintf("m.flags & %d != 0", flagBookmark))
	}
	if query.HasLink {
		where = append(where, fmt.Sprintf("m.flags & %d != 0", flagLink))
	}
	if query.Mentions {
		where = append(where, fmt.Sprintf("m.flags & %d != 0", flagHighlight))
	}
	return where, args
}

func (query Query) timeConditions() (where []string, args []any) {
	if query.After != 0 {
		where = append(where, `m.ts >= ?`)
		args = append(args, query.After)
	}
	if query.Before != 0 {
		where = append(where, `m.ts < ?`)
		args = append(args, query.Before)
	}
	return where, args
}

func indexedFragments(term string) []string {
	var fragments []string
	for fragment := range strings.FieldsFuncSeq(term, func(char rune) bool { return char == '%' || char == '_' }) {
		if utf8.RuneCountInString(fragment) >= indexedFragmentRunes {
			fragments = append(fragments, fragment)
		}
	}
	return fragments
}

func placeholders(count int) string {
	return strings.TrimSuffix(strings.Repeat("?, ", count), ", ")
}
