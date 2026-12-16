package ircconn

import (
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
	known     map[string]domain.Topic
	awaiting  map[string]bool
	motd      []string
	motdSize  int
	asked     bool
	requested int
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

func (s *Session) onMotdStart(ircmsg.Message) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.topics.motd, s.topics.motdSize = nil, 0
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
	if len(s.topics.motd) >= motdLineLimit || s.topics.motdSize+len(line) > motdByteLimit {
		return
	}
	s.topics.motd = append(s.topics.motd, line)
	s.topics.motdSize += len(line) + 1
}

func (s *Session) onMotdEnd(message ircmsg.Message) {
	s.mu.Lock()
	lines := trimBlank(s.topics.motd)
	s.topics.motd, s.topics.motdSize = nil, 0
	requested := s.topics.requested > 0
	if requested {
		s.topics.requested--
	}
	s.mu.Unlock()
	text, style := styledLines(lines)
	s.sink.Topic("", domain.Topic{Text: text, Style: style, By: message.Source, At: domain.UnixMilli(time.Now().UnixMilli())})
	if requested && text != "" {
		s.sink.Line(Line{Time: time.Now(), Kind: domain.KindNotice, Nick: message.Source, Text: text, Style: style, Quiet: true})
	}
}

func (s *Session) onNoMotd(message ircmsg.Message) {
	s.mu.Lock()
	if s.topics.requested > 0 {
		s.topics.requested--
		s.mu.Unlock()
		s.sink.Line(Line{Time: time.Now(), Kind: domain.KindError, Nick: message.Source, Text: "The server has no message of the day.", Quiet: true})
		return
	}
	asked := s.topics.asked
	s.topics.asked = true
	s.mu.Unlock()
	if !asked {
		_ = s.conn.Send("MOTD")
		return
	}
	s.sink.Topic("", domain.Topic{})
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
