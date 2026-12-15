package logs

import (
	"context"
	"database/sql"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"strings"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/ircconn"
)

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

const MessageID = "CASE WHEN length(CAST(msgid AS BLOB))<=512 THEN msgid ELSE '' END"

func HasMessageID(ctx context.Context, db interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}) (bool, error) {
	var present bool
	if err := db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM pragma_table_info('messages') WHERE name='msgid' COLLATE NOCASE)").Scan(&present); err != nil {
		return false, fmt.Errorf("check The Lounge message fields: %w", err)
	}
	return present, nil
}

func Decode(kind, blob, msgid string) (draft history.Draft, known, readable bool) {
	var logged loggedMessage
	if err := json.Unmarshal([]byte(blob), &logged, jsontext.AllowInvalidUTF8(true)); err != nil {
		return history.Draft{}, false, false
	}
	if msgid == "" {
		msgid = logged.MsgID
	}
	draft = history.Draft{Nick: logged.From.Nick, Role: roles[logged.From.Mode], Self: logged.Self, MsgID: msgid}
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
