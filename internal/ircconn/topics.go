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
	motdLineLimit = 200
	motdByteLimit = 16 << 10
)

type topics struct {
	known         map[string]domain.Topic
	awaiting      map[string]bool
	server        string
	motd          motdText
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

func (s *Session) onTopicReply(message ircmsg.Message) {
	if len(message.Params) < 3 {
		return
	}
	text, style := Styled(message.Params[2])
	s.setTopic(message.Params[1], domain.Topic{Text: text, Style: style})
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
	s.setTopic(message.Params[1], domain.Topic{})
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
		s.setTopic(channel, domain.Topic{})
	}
}

type motdText struct {
	lines []string
	size  int
}

func (s *Session) motdLocked(source string) *motdText {
	server := domain.Fold(source)
	if !s.registered || server == s.topics.server {
		return &s.topics.motd
	}
	for _, request := range s.awaited {
		if request.command == "MOTD" && request.target == server {
			if request.motd == nil {
				request.motd = &motdText{}
			}
			return request.motd
		}
	}
	return nil
}

func (s *Session) onMotdStart(message ircmsg.Message) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if reply := s.motdLocked(message.Source); reply != nil {
		*reply = motdText{}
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
	reply := s.motdLocked(message.Source)
	if reply == nil || len(reply.lines) >= motdLineLimit || reply.size+len(line) > motdByteLimit {
		return
	}
	reply.lines = append(reply.lines, line)
	reply.size += len(line) + 1
}

func (s *Session) finishMotdLocked(source string) ([]string, bool, bool) {
	reply := s.motdLocked(source)
	if reply == nil {
		return nil, false, false
	}
	lines := trimBlank(reply.lines)
	*reply = motdText{}
	local := reply == &s.topics.motd
	requested := s.takeMotdLocked(source)
	if local && !requested && s.takeMotdLocked("") {
		return lines, false, true
	}
	return lines, local, requested
}

func (s *Session) onMotdEnd(message ircmsg.Message) {
	s.mu.Lock()
	lines, local, requested := s.finishMotdLocked(message.Source)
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
	var command int
	switch message.Command {
	case "402":
		if len(message.Params) > 1 && message.Params[1] != "" {
			s.takeMotdLocked(message.Params[1])
		}
		return
	case "263", "421", "461":
		command = 1
	case "FAIL":
		command = 0
	default:
		return
	}
	if len(message.Params) > command && strings.EqualFold(message.Params[command], "MOTD") {
		s.takeMotdLocked("")
	}
}

func (s *Session) takeMotdLocked(target string) bool {
	if target == "" && s.topics.fallback != nil {
		close(s.topics.fallback)
		s.topics.fallback = nil
		return false
	}
	recent := time.Now().Add(-echoMemory)
	target = domain.Fold(target)
	i := slices.IndexFunc(s.awaited, func(entry *awaited) bool {
		if entry.command != "MOTD" || entry.sent.Before(recent) {
			return false
		}
		if target == "" {
			return entry.motd == nil
		}
		return entry.target == target
	})
	if i < 0 {
		return false
	}
	s.awaited = slices.Delete(s.awaited, i, i+1)
	return true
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
	_, local, requested := s.finishMotdLocked(message.Source)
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
