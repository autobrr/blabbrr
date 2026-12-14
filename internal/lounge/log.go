package lounge

import (
	"context"
	"database/sql"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
	"sync"

	_ "modernc.org/sqlite"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/ircconn"
)

type loggedLine struct {
	network string
	channel string
	draft   history.Draft
}

type loggedMessage struct {
	From      loggedUser `json:"from"`
	Target    loggedUser `json:"target"`
	Text      string     `json:"text"`
	NewNick   string     `json:"new_nick"`
	Self      bool       `json:"self"`
	Highlight bool       `json:"highlight"`
	MsgID     string     `json:"msgid"`
}

type loggedUser struct {
	Nick string `json:"nick"`
	Mode string `json:"mode"`
}

var roles = map[string]domain.Role{
	"~": domain.RoleOwner, "&": domain.RoleAdmin, "@": domain.RoleOp, "%": domain.RoleHalfop, "+": domain.RoleVoice,
}

func readLog(ctx context.Context, path string, each func(loggedLine) error) (int, error) {
	ctx, cancel := context.WithCancel(ctx)
	lines := make(chan loggedLine, 64)
	var reader sync.WaitGroup
	var unread int
	var readErr error
	reader.Go(func() {
		defer close(lines)
		unread, readErr = scanLog(ctx, path, lines)
	})
	defer reader.Wait()
	defer cancel()
	for line := range lines {
		if err := each(line); err != nil {
			return 0, err
		}
	}
	return unread, readErr
}

func scanLog(ctx context.Context, path string, lines chan<- loggedLine) (unread int, err error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return 0, fmt.Errorf("resolve %s: %w", path, err)
	}
	location := url.URL{Scheme: "file", Path: filepath.ToSlash(absolute), RawQuery: "mode=ro"}
	db, err := sql.Open("sqlite", location.String())
	if err != nil {
		return 0, fmt.Errorf("open The Lounge history: %w", err)
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	rows, err := db.QueryContext(ctx,
		`SELECT coalesce(network, ''), coalesce(channel, ''), coalesce(time, 0), coalesce(type, ''), coalesce(msg, '')
		 FROM messages ORDER BY time, rowid`)
	if err != nil {
		return 0, fmt.Errorf("read The Lounge history: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			line loggedLine
			at   int64
			kind string
			blob string
		)
		if err := rows.Scan(&line.network, &line.channel, &at, &kind, &blob); err != nil {
			return unread, fmt.Errorf("read The Lounge history: %w", err)
		}
		draft, known, readable := draftOf(kind, blob)
		switch {
		case !readable:
			unread++
			continue
		case !known || line.network == "" || line.channel == "":
			continue
		}
		draft.Time = domain.UnixMilli(at)
		line.draft = draft
		select {
		case lines <- line:
		case <-ctx.Done():
			return unread, ctx.Err()
		}
	}
	if err := rows.Err(); err != nil {
		return unread, fmt.Errorf("read The Lounge history: %w", err)
	}
	return unread, nil
}

func draftOf(kind, blob string) (draft history.Draft, known, readable bool) {
	var logged loggedMessage
	if err := json.Unmarshal([]byte(blob), &logged, jsontext.AllowInvalidUTF8(true)); err != nil {
		return history.Draft{}, false, false
	}
	draft = history.Draft{Nick: logged.From.Nick, Role: roles[logged.From.Mode], Self: logged.Self, MsgID: logged.MsgID}
	switch kind {
	case "message":
		draft.Kind = domain.KindMessage
		draft.Text, draft.Style = ircconn.Styled(logged.Text)
	case "action":
		draft.Kind = domain.KindAction
		draft.Text, draft.Style = ircconn.Styled(logged.Text)
	case "notice":
		draft.Kind = domain.KindNotice
		draft.Text, draft.Style = ircconn.Styled(logged.Text)
	case "topic":
		draft.Kind = domain.KindTopic
		draft.Text, draft.Style = ircconn.Styled(logged.Text)
	case "join":
		draft.Kind = domain.KindJoin
	case "part":
		draft.Kind, draft.Text = domain.KindPart, ircconn.Plain(logged.Text)
	case "quit":
		draft.Kind, draft.Text = domain.KindQuit, ircconn.Plain(logged.Text)
	case "kick":
		draft.Kind = domain.KindKick
		draft.Text = strings.TrimSpace(logged.Target.Nick + " " + ircconn.Plain(logged.Text))
	case "nick":
		draft.Kind, draft.Text = domain.KindNick, logged.NewNick
	case "mode":
		draft.Kind, draft.Text = domain.KindMode, strings.TrimSpace(logged.Text)
	default:
		return history.Draft{}, false, true
	}
	draft.Highlight = logged.Highlight && !logged.Self && draft.Kind.Conversational()
	return draft, true, true
}
