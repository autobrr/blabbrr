package history

import (
	"cmp"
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
	metadataWindow       = 256
	sparseFactor         = 10
)

type SearchRequest struct {
	Text   string
	Scope  domain.BufferID
	Before domain.MessageID
	Limit  int
	// Zone is where a day in the query starts and ends. It defaults to the
	// time zone of the server.
	Zone *time.Location
}

type SearchResult struct {
	Query Query            `json:"query"`
	Hits  []domain.Message `json:"hits"`
	Next  domain.MessageID `json:"next,omitzero"`
	Empty bool             `json:"empty"`
}

type searchPlan int

const (
	planScan searchPlan = iota
	planTextIndex
	planTimeIndex
)

type search struct {
	segment    searchRange
	query      Query
	scope      domain.BufferID
	after      domain.MessageID
	limit      int
	hotOnly    bool
	plainIndex bool
}

func (r *Reader) Search(ctx context.Context, request SearchRequest) (SearchResult, error) {
	query := ParseQuery(request.Text, time.Now().In(cmp.Or(request.Zone, time.Local)))
	result := SearchResult{Query: query.reported(), Hits: []domain.Message{}}
	if !query.Selective() {
		result.Empty = true
		return result, nil
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return SearchResult{}, fmt.Errorf("open search snapshot: %w", err)
	}
	defer rollback(tx)
	wanted := search{query: query, scope: request.Scope, limit: min(max(request.Limit, 1), maxSearchLimit)}
	before := min(newestPossibleID, request.Before)
	if before <= 0 {
		head, err := appendHead(ctx, tx)
		if err != nil {
			return SearchResult{}, err
		}
		before = head + 1
	}
	if before <= 1 {
		return result, nil
	}

	if query.indexedCandidates() != "" {
		wanted.segment, err = rangeBefore(ctx, tx, before)
		if err != nil {
			return SearchResult{}, err
		}
	}
	if len(query.In) > 0 {
		names := make([]any, len(query.In))
		for index, name := range query.In {
			names[index] = name
		}
		var rooms int
		var only domain.BufferID
		err := tx.QueryRowContext(ctx, `SELECT count(*), coalesce(min(id), 0) FROM buffers WHERE folded IN (`+placeholders(len(names))+`)`, names...).Scan(&rooms, &only)
		switch {
		case err != nil:
			return SearchResult{}, fmt.Errorf("read search scope: %w", err)
		case rooms == 0:
			return result, nil
		case rooms == 1 && wanted.scope == 0:
			wanted.scope = only
		}
	}
	plan, err := r.choosePlan(ctx, tx, wanted, before)
	if err != nil {
		return SearchResult{}, fmt.Errorf("search: %w", err)
	}
	separate := plan == planTextIndex || plan == planScan && (len(query.needles()) > 0 || len(query.Excluded) > 0 || len(query.ExcludedWords) > 0)
	if separate {
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM history_blocks)").Scan(&separate); err != nil {
			return SearchResult{}, fmt.Errorf("check compressed history: %w", err)
		}
	}
	windowSize := scanWindow
	if separate && (query.Mentions || query.Bookmarked || len(query.From) == 1 || query.HasLink) {
		floor, err := wanted.scanThrough(ctx, tx, before, r.window)
		if err != nil {
			return SearchResult{}, err
		}
		sparse := floor == 0 || before-floor > domain.MessageID(r.window*sparseFactor)
		if sparse || len(query.needles()) == 0 {
			windowSize = metadataWindow
			plan = planScan
			separate = false
		}
	}
	wanted.hotOnly = separate
	if separate {
		indexes, err := compressionStatus(ctx, tx)
		if err != nil {
			return SearchResult{}, err
		}
		wanted.plainIndex = indexes.usePlainIndex()
	}
	end := time.Now().Add(searchBudget)
	for round := 0; ; round++ {
		windowPlan := plan
		switch plan {
		case planTimeIndex:
			wanted.after = 0
		case planScan:
			if query.HasLink && wanted.scope != 0 && !separate {
				before, err = seekRoomLinks(ctx, tx, wanted.scope, before)
				if err != nil {
					return SearchResult{}, err
				}
				if before <= 1 {
					return result, nil
				}
			}
			wanted.after, err = wanted.scanThrough(ctx, tx, before, windowSize)
		case planTextIndex:
			if before <= wanted.segment.first {
				wanted.segment, err = rangeBefore(ctx, tx, before)
				if err != nil {
					return SearchResult{}, err
				}
			}
			size := scanWindow
			if round == 0 {
				size = max(wanted.limit*2, 128)
			}
			windowPlan, wanted.after, err = wanted.indexedWindow(ctx, tx, before, size)
		}
		if err != nil {
			return SearchResult{}, err
		}
		batch, err := wanted.readWindow(ctx, tx, windowPlan, before, end)
		if err != nil {
			return SearchResult{}, err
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

func (s *search) readWindow(ctx context.Context, db queryer, plan searchPlan, before domain.MessageID, end time.Time) ([]domain.Message, error) {
	var archive blockWindow
	if s.hotOnly {
		var err error
		archive, err = s.blocks(ctx, db, before, end)
		if err != nil || archive.page != nil {
			return archive.page, err
		}
	}
	statement, args := s.statement(plan, before)
	batch, err := queryMessages(ctx, db, statement, args...)
	if err != nil {
		return nil, fmt.Errorf("search: %w", err)
	}
	return s.withArchived(ctx, db, before, archive, batch)
}

func (r *Reader) choosePlan(ctx context.Context, db queryer, wanted search, before domain.MessageID) (searchPlan, error) {
	dates, dateArgs := wanted.query.timeConditions()
	if len(dates) != 0 {
		var wide bool
		err := db.QueryRowContext(ctx,
			`SELECT EXISTS (SELECT 1 FROM message_log m WHERE `+strings.Join(dates, ` AND `)+` LIMIT 1 OFFSET ?)`,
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
	err := db.QueryRowContext(ctx,
		`SELECT count(*), coalesce(min(rowid), 0) FROM (
			SELECT f.rowid FROM `+wanted.segment.name()+` f WHERE `+wanted.segment.name()+` MATCH ? AND f.rowid < ? ORDER BY f.rowid DESC LIMIT ?)`,
		indexed, before, r.window).Scan(&candidates, &lowest)
	if err != nil {
		return 0, fmt.Errorf("probe the text index: %w", err)
	}
	if candidates < r.window {
		return planTextIndex, nil
	}
	var filtered int
	err = db.QueryRowContext(ctx,
		`SELECT count(*) FROM (SELECT 1 FROM message_log m WHERE `+strings.Join(filters, ` AND `)+` AND m.id >= ? AND m.id < ? LIMIT ?)`,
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
	text := messageText
	if s.hotOnly {
		text = "m.text"
	}
	filters, filterArgs := s.filterConditions(text)
	where, args := plainConditions(s.query.needles(), text)
	if s.hotOnly {
		where = append(where, "m.block_id IS NULL")
	}
	where, args = append(where, filters...), append(args, filterArgs...)
	switch plan {
	case planScan, planTimeIndex:
		if s.hotOnly && s.plainIndex && before-s.after > 2*scanWindow {
			where = append(where, "p.id>? AND p.id<?")
			args = append(args, s.after, before)
			if s.scope != 0 {
				where = append(where, "p.buffer_id=?")
				args = append(args, s.scope)
			}
			return messageSelect + " FROM messages_plain p CROSS JOIN message_log m ON m.id=p.id" + replyJoin + " WHERE " + strings.Join(where, " AND ") + " ORDER BY p.id DESC LIMIT ?", append(args, s.limit+1)
		}
		if s.after != 0 {
			where, args = append(where, `m.id > ?`), append(args, s.after)
		}
		if plan == planTimeIndex {
			dates, dateArgs := s.query.timeConditions()
			ids := `SELECT m.id FROM message_log m INDEXED BY messages_time WHERE ` + strings.Join(dates, ` AND `)
			where = append(where, `m.id IN (`+ids+`)`)
			args = append(args, dateArgs...)
		}
		where, args = append(where, `m.id < ?`), append(args, before, s.limit+1)
		page := ` WHERE ` + strings.Join(where, ` AND `) + ` ORDER BY m.id DESC LIMIT ?`
		return messageSelect + messageFrom + page, args
	case planTextIndex:
		where, args = append(where, s.segment.name()+` MATCH ?`), append(args, s.query.indexedCandidates())
		if s.after != 0 {
			where, args = append(where, `f.rowid > ?`), append(args, s.after)
		}
		where, args = append(where, `f.rowid < ?`), append(args, before, s.limit+1)
		textIndexFirst := ` FROM ` + s.segment.name() + ` f CROSS JOIN message_log m ON m.id = f.rowid` + replyJoin
		return messageSelect + textIndexFirst + ` WHERE ` + strings.Join(where, ` AND `) + ` ORDER BY f.rowid DESC LIMIT ?`, args
	}
	return "", nil
}

func plainConditions(terms []string, text string) (where []string, args []any) {
	for _, term := range terms {
		condition, arg := containsCondition(term, text)
		where, args = append(where, condition), append(args, arg)
	}
	return where, args
}

// SQLite's LIKE only ignores the case of ASCII letters.
func containsCondition(term, text string) (condition string, arg any) {
	if strings.ContainsAny(term, "%_") || strings.ContainsFunc(term, func(char rune) bool { return char >= utf8.RuneSelf }) {
		return literalFunction + `(` + text + `, ?)`, strings.ToLower(term)
	}
	return text + ` LIKE ?`, "%" + term + "%"
}

func (s search) filterConditions(text string) (where []string, args []any) {
	query := s.query
	for _, words := range query.Words {
		where = append(where, wordsFunction+`(`+text+`, ?)`)
		args = append(args, words)
	}
	for _, words := range query.ExcludedWords {
		where = append(where, `NOT `+wordsFunction+`(`+text+`, ?)`)
		args = append(args, words)
	}
	for _, term := range query.Excluded {
		condition, arg := containsCondition(term, text)
		where, args = append(where, `NOT `+condition), append(args, arg)
	}
	filters, filterArgs := s.indexConditions()
	dates, dateArgs := query.timeConditions()
	where = append(where, filters...)
	args = append(args, filterArgs...)
	where = append(where, dates...)
	args = append(args, dateArgs...)
	return append(where, liveRooms, `m.flags & ? != 0`), append(args, flagConversational)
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
	switch {
	case len(query.From) == 1 && s.scope != 0 && !query.Mentions && !query.Bookmarked:
		// With = SQLite seeks this nick in the room's index. With IN it reads
		// the whole room. Mentions and bookmarks have smaller indexes.
		where = append(where, `m.nick_folded = `+nameParameter)
		args = append(args, query.From[0])
	case len(query.From) > 0:
		where = append(where, `m.nick_folded IN (`+strings.TrimSuffix(strings.Repeat(nameParameter+", ", len(query.From)), ", ")+`)`)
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
		where = append(where, fmt.Sprintf("m.flags & %d != 0", flagHighlight), "NOT "+leftOut)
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
	folded := strings.ContainsAny(term, "%_")
	delimiter := func(char rune) bool {
		return char == '%' || char == '_' ||
			folded && (char >= utf8.RuneSelf || strings.ContainsRune("iIkK", char))
	}
	for fragment := range strings.FieldsFuncSeq(term, delimiter) {
		if utf8.RuneCountInString(fragment) >= indexedFragmentRunes {
			fragments = append(fragments, fragment)
		}
	}
	return fragments
}

func placeholders(count int) string {
	return strings.TrimSuffix(strings.Repeat("?, ", count), ", ")
}
