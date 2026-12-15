package ircconn

import (
	"context"
	"crypto/rand"
	"strings"
	"time"

	"github.com/ergochat/irc-go/ircevent"
	"github.com/ergochat/irc-go/ircmsg"

	"github.com/s0up4200/blabbrr/internal/domain"
)

type BouncerChannels struct {
	Rooms    []BouncerChannel
	Complete bool
}

type BouncerChannel struct {
	Name     string
	State    string
	Detached bool
}

func discoverChannels(parent context.Context, conn *ircevent.Connection, name string) *BouncerChannels {
	var list BouncerChannels
	if name == "" || len(name) > 200 || strings.ContainsAny(name, "\r\n\x00") {
		return &list
	}
	ctx, cancel := context.WithTimeout(parent, 4*time.Second)
	defer cancel()

	token := rand.Text()
	lines := make(chan string, 64)
	defer conn.RemoveCallback(conn.AddCallback("PRIVMSG", func(m ircmsg.Message) {
		if len(m.Params) == 2 && strings.EqualFold(m.Nick(), "BouncerServ") && strings.EqualFold(m.Params[0], conn.CurrentNick()) {
			select {
			case lines <- m.Params[1]:
			case <-ctx.Done():
			}
		}
	}))
	defer conn.RemoveCallback(conn.AddCallback("PONG", func(m ircmsg.Message) {
		if len(m.Params) > 0 && m.Params[len(m.Params)-1] == token {
			select {
			case lines <- token:
			case <-ctx.Done():
			}
		}
	}))
	escaped := strings.NewReplacer("\\", "\\\\", "\"", "\\\"").Replace(name)
	request := "channel status -network \"" + escaped + "\""
	if conn.Send("PRIVMSG", "BouncerServ", request) != nil || conn.Send("PING", token) != nil {
		return &list
	}
	seen := make(map[string]int)
	empty, partial := false, false
	for {
		select {
		case <-ctx.Done():
			return &list
		case line := <-lines:
			switch line {
			case token:
				list.Complete = !partial && empty == (len(list.Rooms) == 0)
				return &list
			case "No channel configured.":
				empty = true
				continue
			}
			room, status, ok := strings.Cut(line, " [")
			if !ok || !domain.IsChannelName(room) || strings.ContainsAny(room, " \t,:\x00\x07\r\n") || !strings.HasSuffix(status, "]") {
				partial = true
				continue
			}
			state, detached := strings.CutSuffix(strings.TrimSuffix(status, "]"), ", detached")
			switch state {
			case "joined", "parted", "disconnected":
			default:
				partial = true
				continue
			}
			key := domain.Fold(room)
			if i, ok := seen[key]; ok {
				list.Rooms[i].State = "unknown"
				partial = true
				continue
			}
			if len(seen) >= 1024 {
				return &list
			}
			seen[key] = len(list.Rooms)
			list.Rooms = append(list.Rooms, BouncerChannel{Name: room, State: state, Detached: detached})
		}
	}
}
