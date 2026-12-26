package ircconn

import (
	"context"
	"strings"
	"time"

	"github.com/ergochat/irc-go/ircevent"

	"github.com/s0up4200/blabbrr/internal/domain"
)

type BouncerChannels struct {
	Rooms    []BouncerChannel
	Complete bool
	err      error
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

	escaped := strings.NewReplacer("\\", "\\\\", "\"", "\\\"").Replace(name)
	lines, err := askService(ctx, conn, nil, "channel status -network \""+escaped+"\"")
	seen := make(map[string]int)
	empty, partial := false, false
	for _, line := range lines {
		if line == "No channel configured." {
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
	if err == nil && len(lines) == 0 {
		err = ErrNoAnswer
	}
	list.err = err
	list.Complete = err == nil && !partial && empty == (len(list.Rooms) == 0)
	return &list
}
