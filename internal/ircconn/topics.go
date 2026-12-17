package ircconn

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ergochat/irc-go/ircmsg"

	"github.com/s0up4200/blabbrr/internal/domain"
)

const (
	motdLineLimit  = 200
	motdByteLimit  = 16 << 10
	motdReplyLimit = 32
)

type topics struct {
	known         map[string]domain.Topic
	awaiting      map[string]bool
	stale         map[string]bool
	server        string
	motd          motdText
	requests      []motdRequest
	remote        []motdText
	fallback      chan struct{}
	fallbackUntil time.Time
}

func (s *Session) setTopic(channel string, topic domain.Topic) {
	s.mu.Lock()
	if s.topics.known == nil {
		s.topics.known = make(map[string]domain.Topic)
	}
	s.topics.known[domain.Fold(channel)] = topic
	delete(s.topics.awaiting, domain.Fold(channel))
	delete(s.topics.stale, domain.Fold(channel))
	s.mu.Unlock()
	s.sink.Topic(channel, topic)
}

func (s *Session) awaitTopic(channel string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.topics.awaiting == nil {
		s.topics.awaiting = make(map[string]bool)
	}
	s.topics.awaiting[domain.Fold(channel)] = true
}

func (s *Session) forgetTopic(channel string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.topics.stale == nil {
		s.topics.stale = make(map[string]bool)
	}
	s.topics.stale[domain.Fold(channel)] = true
	delete(s.topics.awaiting, domain.Fold(channel))
	delete(s.ciphers.sent, domain.Fold(channel))
}

func (s *Session) onTopicReply(message ircmsg.Message) {
	if len(message.Params) < 3 {
		return
	}
	opened, sealed := s.topicText(message.Params[1], message.Params[2])
	text, style := Styled(opened)
	s.setTopic(message.Params[1], domain.Topic{Text: text, Style: style, Sealed: sealed})
}

func (s *Session) onTopicTime(message ircmsg.Message) {
	if len(message.Params) < 4 {
		return
	}
	channel := message.Params[1]
	s.mu.Lock()
	topic, known := s.topics.known[domain.Fold(channel)]
	s.mu.Unlock()
	if !known {
		return
	}
	topic.By, _, _ = strings.Cut(message.Params[2], "!")
	if seconds, err := strconv.ParseInt(message.Params[3], 10, 64); err == nil {
		topic.At = domain.UnixMilli(seconds * 1000)
	}
	s.setTopic(channel, topic)
}

func (s *Session) onNoTopic(message ircmsg.Message) {
	if len(message.Params) < 2 {
		return
	}
	s.noTopic(message.Params[1])
}

func (s *Session) noTopic(channel string) {
	s.topicText(channel, "")
	s.setTopic(channel, domain.Topic{})
}

func (s *Session) onNamesEnd(message ircmsg.Message) {
	if len(message.Params) < 2 {
		return
	}
	channel := message.Params[1]
	s.mu.Lock()
	awaiting := s.topics.awaiting[domain.Fold(channel)]
	s.mu.Unlock()
	if awaiting {
		s.noTopic(channel)
	}
}

type motdText struct {
	server string
	lines  []string
	size   int
}

type motdRequest struct {
	target       string
	requireMatch bool
}

func (t *topics) requestMotd(target string) {
	if len(t.requests) == motdReplyLimit {
		t.requests = slices.Delete(t.requests, 0, 1)
	}
	t.requests = append(t.requests, motdRequest{target: target})
}

func (t *topics) takeMotdRequest(server string) bool {
	match := -1
	for i, request := range t.requests {
		if request.target == server {
			match = i
			break
		}
		if match < 0 && maskMatches(request.target, server) {
			match = i
		}
	}
	if match < 0 {
		return false
	}
	t.requests = slices.Delete(t.requests, match, match+1)
	return true
}

func (t *topics) takeMotdAlias(allowMask bool) bool {
	for i, request := range t.requests {
		if request.requireMatch || !allowMask && strings.ContainsAny(request.target, "*?") {
			continue
		}
		t.requests[i].requireMatch = true
		return true
	}
	return false
}

func (s *Session) motdLocked(server string) *motdText {
	t := &s.topics
	if !s.registered || server == t.server {
		return &t.motd
	}
	for i := range t.remote {
		if t.remote[i].server == server {
			return &t.remote[i]
		}
	}
	if !t.takeMotdRequest(server) && !t.takeMotdAlias(true) {
		return nil
	}
	if len(t.remote) == motdReplyLimit {
		t.remote = slices.Delete(t.remote, 0, 1)
	}
	t.remote = append(t.remote, motdText{server: server})
	return &t.remote[len(t.remote)-1]
}

func (s *Session) onMotdStart(message ircmsg.Message) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if reply := s.motdLocked(domain.Fold(message.Source)); reply != nil {
		*reply = motdText{server: reply.server}
	}
}

func (s *Session) onMotdLine(message ircmsg.Message) {
	if len(message.Params) < 2 {
		return
	}
	line := message.Params[len(message.Params)-1]
	if rest, cut := strings.CutPrefix(line, "- "); cut {
		line = rest
	} else {
		line = strings.TrimPrefix(line, "-")
	}
	line = strings.TrimRight(line, " \t")
	s.mu.Lock()
	defer s.mu.Unlock()
	reply := s.motdLocked(domain.Fold(message.Source))
	if reply == nil || len(reply.lines) >= motdLineLimit || reply.size+len(line) > motdByteLimit {
		return
	}
	reply.lines = append(reply.lines, line)
	reply.size += len(line) + 1
}

func (s *Session) finishMotdLocked(source string, missing bool) (lines []string, local, requested bool) {
	server := domain.Fold(source)
	reply := s.motdLocked(server)
	if reply == nil {
		return nil, false, false
	}
	lines = trimBlank(reply.lines)
	t := &s.topics
	if reply != &t.motd {
		t.remote = slices.DeleteFunc(t.remote, func(reply motdText) bool { return reply.server == server })
		return lines, false, true
	}
	*reply = motdText{}
	if t.fallback != nil {
		close(t.fallback)
		t.fallback = nil
		return lines, true, len(t.requests) != 0
	}
	if t.takeMotdRequest(server) {
		return lines, true, true
	}
	alias := t.takeMotdAlias(missing)
	return lines, !alias, alias
}

func (s *Session) onMotdEnd(message ircmsg.Message) {
	s.mu.Lock()
	lines, local, requested := s.finishMotdLocked(message.Source, false)
	s.mu.Unlock()
	text, style := styledLines(lines)
	if local {
		s.sink.Topic("", domain.Topic{Text: text, Style: style, By: message.Source, At: domain.UnixMilli(time.Now().UnixMilli())})
	}
	if requested && text != "" {
		s.sink.Line(Line{Time: time.Now(), Kind: domain.KindNotice, Nick: message.Source, Text: text, Style: style, Quiet: true})
	}
}

func (s *Session) refuseMotdLocked(message ircmsg.Message) {
	t := &s.topics
	var command int
	switch message.Command {
	case "402":
		if len(message.Params) > 1 && message.Params[1] != "" {
			target := domain.Fold(message.Params[1])
			for i, request := range t.requests {
				if request.target == target && !request.requireMatch {
					t.requests[i].requireMatch = true
					break
				}
			}
		}
		return
	case "263", "421", "461":
		command = 1
	case "FAIL":
		command = 0
	default:
		return
	}
	if len(message.Params) <= command || !strings.EqualFold(message.Params[command], "MOTD") {
		return
	}
	switch {
	case t.fallback != nil:
		close(t.fallback)
		t.fallback = nil
	case len(t.requests) == 1:
		t.requests = nil
	default:
		for i := range t.requests {
			t.requests[i].requireMatch = true
		}
	}
}

func (s *Session) onNoMotd(message ircmsg.Message) {
	s.mu.Lock()
	if !s.registered {
		if s.topics.fallback == nil && s.conn.Send("MOTD") == nil {
			s.topics.fallback = make(chan struct{})
			s.topics.fallbackUntil = time.Now().Add(echoMemory)
		}
		s.mu.Unlock()
		return
	}
	_, local, requested := s.finishMotdLocked(message.Source, true)
	s.mu.Unlock()
	if local {
		s.sink.Topic("", domain.Topic{})
	}
	if requested {
		s.sink.Line(Line{Time: time.Now(), Kind: domain.KindError, Nick: message.Source, Text: "The server has no message of the day.", Quiet: true})
	}
}

func trimBlank(lines []string) []string {
	for len(lines) > 0 && lines[0] == "" {
		lines = lines[1:]
	}
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

func styledLines(lines []string) (string, []domain.Span) {
	texts := make([]string, 0, len(lines))
	spans := make([]domain.Span, 0, len(lines))
	styledAny := false
	for index, line := range lines {
		text, style := Styled(line)
		texts = append(texts, text)
		if index > 0 {
			spans = append(spans, domain.Span{Text: "\n"})
		}
		switch {
		case style != nil:
			styledAny = true
			spans = append(spans, style...)
		case text != "":
			spans = append(spans, domain.Span{Text: text})
		}
	}
	if !styledAny {
		return strings.Join(texts, "\n"), nil
	}
	return strings.Join(texts, "\n"), spans
}
