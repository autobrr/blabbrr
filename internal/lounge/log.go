package lounge

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"sync"

	_ "modernc.org/sqlite"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/lounge/logs"
)

type logSummary struct {
	Rows, Unsupported, Unassigned, Unreadable int
	Networks                                  map[string]int
}

type loggedLine struct {
	network string
	channel string
	draft   history.Draft
}

func readLog(ctx context.Context, path string, each func(loggedLine) error) (logSummary, error) {
	ctx, cancel := context.WithCancel(ctx)
	lines := make(chan loggedLine, 64)
	var reader sync.WaitGroup
	var summary logSummary
	var readErr error
	reader.Go(func() {
		defer close(lines)
		summary, readErr = scanLog(ctx, path, lines)
	})
	defer reader.Wait()
	defer cancel()
	for line := range lines {
		if err := each(line); err != nil {
			return logSummary{}, err
		}
	}
	return summary, readErr
}

func scanLog(ctx context.Context, path string, lines chan<- loggedLine) (summary logSummary, err error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return summary, fmt.Errorf("resolve %s: %w", path, err)
	}
	location := url.URL{Scheme: "file", Path: filepath.ToSlash(absolute), RawQuery: "mode=ro"}
	db, err := sql.Open("sqlite", location.String())
	if err != nil {
		return summary, fmt.Errorf("open The Lounge history: %w", err)
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	hasID, err := logs.HasMessageID(ctx, db)
	if err != nil {
		return summary, err
	}
	summary.Networks = make(map[string]int)
	const fields = "SELECT coalesce(network,''),coalesce(channel,''),CASE WHEN typeof(time)='integer' THEN time END,coalesce(type,''),coalesce(msg,''),"
	const order = " FROM messages ORDER BY time,rowid"
	query := fields + "''" + order
	if hasID {
		query = fields + logs.MessageID + order
	}
	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		return summary, fmt.Errorf("read The Lounge history: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			line        loggedLine
			at          sql.NullInt64
			kind        string
			blob, msgid string
		)
		if err := rows.Scan(&line.network, &line.channel, &at, &kind, &blob, &msgid); err != nil {
			return summary, fmt.Errorf("read The Lounge history: %w", err)
		}
		summary.Rows++
		if line.network == "" {
			summary.Unassigned++
			continue
		}
		summary.Networks[line.network]++
		draft, known, readable := logs.Decode(kind, blob, msgid)
		switch {
		case !readable || !at.Valid:
			summary.Unreadable++
			continue
		case !known || line.channel == "":
			summary.Unsupported++
			continue
		}
		draft.Time = domain.UnixMilli(at.Int64)
		line.draft = draft
		select {
		case lines <- line:
		case <-ctx.Done():
			return summary, ctx.Err()
		}
	}
	if err := rows.Err(); err != nil {
		return summary, fmt.Errorf("read The Lounge history: %w", err)
	}
	return summary, nil
}
