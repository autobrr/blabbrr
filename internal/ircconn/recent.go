package ircconn

import (
	"cmp"
	"context"
	"encoding/json/v2"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/ergochat/irc-go/ircmsg"

	"github.com/s0up4200/blabbrr/internal/domain"
)

// Edge is where soju's messages ended when it was read. Seen counts the
// messages of each chat from that very time.
type Edge struct {
	At   domain.UnixMilli
	Seen map[string]int
}

// Since is the place to ask for everything from a time onwards.
func Since(at domain.UnixMilli) (string, error) {
	encoded, err := json.Marshal(historyPlace{At: at})
	if err != nil {
		return "", fmt.Errorf("record where to continue a chat: %w", err)
	}
	return string(encoded), nil
}

func (o *OldChats) Edge(ctx context.Context) (Edge, error) {
	now := time.Now()
	ahead := domain.UnixMilli(now.Add(futureAfter).UnixMilli())
	chats, err := o.newestFirst(ctx, ahead)
	if err != nil {
		return Edge{}, err
	}
	// Text logs list the time that a file was written, on the clock of soju.
	drift := domain.UnixMilli(fileDrift)
	if slices.ContainsFunc(chats, func(chat OldChat) bool { return chat.Latest%1000 != 0 }) {
		drift = 0
	}
	edge := Edge{Seen: make(map[string]int)}
	tails := make(map[string][]oldLine)
	for {
		newest := edge.At
		if at := slices.IndexFunc(chats, func(chat OldChat) bool { return chat.Latest <= ahead }); newest == 0 && at >= 0 {
			newest = chats[at].Latest
		}
		older := slices.IndexFunc(chats, func(chat OldChat) bool { return chat.Latest < newest-drift })
		if older < 0 {
			older = len(chats)
		}
		asked := chats[:min(older, probesAtOnce)]
		if len(asked) == 0 {
			break
		}
		chats = chats[len(asked):]
		requests := make([][]string, 0, len(asked))
		for _, chat := range asked {
			requests = append(requests, betweenRequest(chat.Name, ahead, historyStart-1, recentTail))
		}
		batches, err := o.ask(ctx, requests...)
		if err != nil {
			return Edge{}, err
		}
		for i, batch := range batches {
			tail, err := readOldLines(batch)
			if err != nil {
				return Edge{}, err
			}
			tails[asked[i].Name] = tail
			for _, line := range tail {
				edge.At = max(edge.At, line.at)
			}
		}
	}
	if edge.At == 0 {
		// The reader of the text logs gives up after 100 days without a file.
		return Edge{At: domain.UnixMilli(now.Add(-quietStretch).UnixMilli())}, nil
	}
	for name, tail := range tails {
		older := func(line oldLine) bool { return line.at != edge.At }
		if len(tail) >= recentTail && !slices.ContainsFunc(tail, older) {
			var err error
			if tail, err = o.between(ctx, name, ahead, edge.At-1, historyPage); err != nil {
				return Edge{}, err
			}
		}
		for _, line := range tail {
			if _, readable := o.line(name, line); readable && !older(line) {
				edge.Seen[name]++
			}
		}
	}
	return edge, nil
}

func (o *OldChats) newestFirst(ctx context.Context, ahead domain.UnixMilli) ([]OldChat, error) {
	latest := make(map[string]domain.UnixMilli)
	list := o.ChatsSince(historyStart)
	for !list.Last && list.since <= ahead {
		chats, err := list.More(ctx)
		if err != nil {
			return nil, err
		}
		for _, chat := range chats {
			latest[chat.Name] = chat.Latest
		}
	}
	if list.partial {
		chats, err := o.targets(ctx, historyEnd, historyStart-1)
		if err != nil {
			return nil, err
		}
		for _, chat := range chats {
			latest[chat.Name] = chat.Latest
		}
	}
	chats := make([]OldChat, 0, len(latest))
	for name, at := range latest {
		chats = append(chats, OldChat{Name: name, Latest: at})
	}
	slices.SortFunc(chats, func(a, b OldChat) int { return cmp.Compare(b.Latest, a.Latest) })
	return chats, nil
}

// Trusted is the time of a message, or now when its time is far ahead.
func Trusted(at domain.UnixMilli, now time.Time) domain.UnixMilli {
	if at > domain.UnixMilli(now.Add(futureAfter).UnixMilli()) {
		return domain.UnixMilli(now.UnixMilli())
	}
	return at
}

func (o *OldChats) learnBlocked() {
	o.conn.AddCallback("METADATA", func(message ircmsg.Message) {
		if len(message.Params) < 4 || !strings.EqualFold(message.Params[1], blockedKey) {
			return
		}
		o.asking.Lock()
		o.blocked[domain.Fold(message.Params[0])] = message.Params[3] == "1"
		o.asking.Unlock()
	})
	answered := func(message ircmsg.Message) {
		if message.Command == "FAIL" && (len(message.Params) == 0 || message.Params[0] != "METADATA") {
			return
		}
		select {
		case o.listed <- struct{}{}:
		default:
		}
	}
	o.conn.AddCallback(metadataEnd, answered)
	o.conn.AddCallback("FAIL", answered)
}

// Blocked returns the folded names of the people who are blocked in soju. It
// saves what they write and sends none of it to live chat.
func (o *OldChats) Blocked(ctx context.Context) (map[string]bool, error) {
	if _, offered := o.conn.AcknowledgedCaps()[metadataCap]; !offered {
		return nil, nil
	}
	if err := o.conn.Send("METADATA", "*", "SUB", blockedKey); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrHistoryLost, err)
	}
	timer := time.NewTimer(historyWait)
	defer timer.Stop()
	select {
	case <-o.listed:
		o.asking.Lock()
		defer o.asking.Unlock()
		return maps.Clone(o.blocked), nil
	case <-o.lost:
		return nil, ErrHistoryLost
	case <-timer.C:
		return nil, fmt.Errorf("%w: no answer", ErrHistoryLost)
	case <-ctx.Done():
		return nil, context.Cause(ctx)
	}
}

// Missed turns a line of an old chat into the one that live chat would have
// had. It reports false for a line that live chat hides.
func (s *Session) Missed(line Line) (Line, bool) {
	if line.User == "" {
		if known := s.roster.Who(line.Nick); known.Host != "" {
			line.User = known.User + "@" + known.Host
		}
	}
	if s.Ignores(line) || line.Self && s.commands(line) {
		return Line{}, false
	}
	switch {
	case domain.IsChannelName(line.Target):
		line.Role = s.roster.Role(line.Target, line.Nick)
	case line.Kind == domain.KindNotice && !line.Self:
		line.Target = ""
	}
	return line, true
}

// commands reports whether a line is one that blabbrr sends when it signs in.
func (s *Session) commands(line Line) bool {
	to, said := domain.Fold(cmp.Or(line.Aside, line.Target)), line.Said()
	sends := func(targets, text string) bool {
		return wordsOf(text) == said && slices.ContainsFunc(strings.Split(targets, ","), func(target string) bool { return domain.Fold(target) == to })
	}
	for _, command := range s.config.InviteCommands {
		if bot, text, _ := strings.Cut(strings.TrimSpace(command), " "); sends(bot, text) {
			return true
		}
	}
	for _, once := range s.config.OnceCommands {
		if bot, text, _ := strings.Cut(once.Command, " "); sends(bot, text) {
			return true
		}
	}
	for _, message := range s.config.OnConnect {
		if len(message.Params) > 1 && message.Command == "PRIVMSG" && sends(message.Params[0], message.Params[1]) {
			return true
		}
	}
	return false
}
