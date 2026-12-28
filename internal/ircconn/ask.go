package ircconn

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ergochat/irc-go/ircmsg"

	"github.com/s0up4200/blabbrr/internal/domain"
)

var ErrUnanswered = errors.New("ircconn: the server did not answer in time")

const (
	listMemory      = 2 * time.Minute
	maxWhoisReplies = 64
	maxMaskLength   = 200
)

type Reply struct {
	Code   string
	Params []string
}

type Whois struct {
	Nick    string
	Server  string
	Replies []Reply
}

type Listed struct {
	Name   string
	People int
	Topic  string
}

type Listing struct {
	Server   string
	Channels []Listed
	Total    int
	Complete bool
}

type inquiry struct {
	// whois is the folded nick a WHOIS asks about.
	whois    string
	take     func(ircmsg.Message) bool
	finished chan struct{}
	offline  bool
}

func (s *Session) inquire(ctx context.Context, wait time.Duration, take func(ircmsg.Message) bool, send func() error) error {
	return s.inquireWith(ctx, wait, &inquiry{take: take}, send)
}

func (s *Session) inquireWith(ctx context.Context, wait time.Duration, pending *inquiry, send func() error) error {
	if !s.online() {
		return ErrOffline
	}
	pending.finished = make(chan struct{})
	s.mu.Lock()
	s.inquiries = append(s.inquiries, pending)
	s.mu.Unlock()
	defer s.endInquiry(pending)
	if err := s.limiter.Wait(ctx); err != nil {
		return fmt.Errorf("wait for send slot: %w", err)
	}
	if err := send(); err != nil {
		return fmt.Errorf("%w: %w", ErrOffline, err)
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-pending.finished:
	case <-timer.C:
		return ErrUnanswered
	case <-ctx.Done():
		return ctx.Err()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if pending.offline {
		return ErrOffline
	}
	return nil
}

func (s *Session) endInquiry(pending *inquiry) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.inquiries = slices.DeleteFunc(s.inquiries, func(each *inquiry) bool { return each == pending })
}

func (s *Session) answerInquiriesLocked(message ircmsg.Message) bool {
	before := len(s.inquiries)
	s.inquiries = slices.DeleteFunc(s.inquiries, func(pending *inquiry) bool {
		if !pending.take(message) {
			return false
		}
		close(pending.finished)
		return true
	})
	if message.Command == "323" {
		s.listed = time.Time{}
	}
	return len(s.inquiries) < before
}

func (s *Session) dropInquiriesLocked() {
	for _, pending := range s.inquiries {
		pending.offline = true
		close(pending.finished)
	}
	s.inquiries = nil
	s.listed = time.Time{}
}

func numeric(message ircmsg.Message) bool {
	if len(message.Command) != 3 {
		return false
	}
	_, err := strconv.Atoi(message.Command)
	return err == nil
}

type whoisAnswer struct {
	found   Whois
	missing string
}

func (a *whoisAnswer) take(message ircmsg.Message) bool {
	if !numeric(message) || len(message.Params) < 2 || domain.Fold(message.Params[1]) != domain.Fold(a.found.Nick) {
		return false
	}
	code, _ := strconv.Atoi(message.Command)
	switch {
	case code == 318:
		return true
	case code == 401 || code == 402 || code == 406:
		a.missing = strings.TrimSpace(message.Params[len(message.Params)-1])
		return true
	case code >= 400 && code < 600, len(a.found.Replies) >= maxWhoisReplies:
		return false
	}
	a.found.Nick, a.found.Server = message.Params[1], message.Source
	a.found.Replies = append(a.found.Replies, Reply{Code: message.Command, Params: slices.Clone(message.Params[2:])})
	return false
}

func (s *Session) Whois(ctx context.Context, nick string) (Whois, error) {
	answer := whoisAnswer{found: Whois{Nick: nick}}
	err := s.inquireWith(ctx, s.timing.AnswerWait, &inquiry{whois: domain.Fold(nick), take: answer.take}, func() error { return s.conn.Send("WHOIS", nick) })
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case err != nil:
		return Whois{}, err
	case len(answer.found.Replies) == 0:
		return Whois{}, RefusedError{Target: nick, Reason: cmp.Or(answer.missing, "No such nick")}
	}
	return answer.found, nil
}

func (s *Session) List(ctx context.Context, pattern string, keep int) (Listing, error) {
	s.mu.Lock()
	busy := !s.listed.IsZero() && time.Since(s.listed) < listMemory
	if !busy {
		s.listed = time.Now()
	}
	s.mu.Unlock()
	if busy {
		return Listing{}, RefusedError{Target: "LIST", Reason: "The server is still sending the last channel list. Try again in a moment."}
	}
	listing := Listing{}
	refusal := ""
	asked := false
	trim := func() {
		slices.SortStableFunc(listing.Channels, func(a, b Listed) int { return b.People - a.People })
		listing.Channels = listing.Channels[:min(keep, len(listing.Channels))]
	}
	err := s.inquire(ctx, s.timing.AnswerWait+s.timing.AnswerWait/2, func(message ircmsg.Message) bool {
		switch message.Command {
		case "322":
			if len(message.Params) < 3 {
				return false
			}
			people, _ := strconv.Atoi(message.Params[2])
			topic := ""
			if len(message.Params) > 3 {
				topic = Plain(message.Params[3])
			}
			listing.Server = message.Source
			listing.Total++
			listing.Channels = append(listing.Channels, Listed{Name: message.Params[1], People: people, Topic: topic})
			if len(listing.Channels) >= 2*keep+64 {
				trim()
			}
			return false
		case "323":
			listing.Server, listing.Complete = message.Source, true
			return true
		case "263":
			if len(message.Params) >= 2 && strings.EqualFold(message.Params[1], "LIST") {
				refusal = message.Params[len(message.Params)-1]
				return true
			}
		}
		return false
	}, func() error {
		asked = true
		if pattern == "" {
			return s.conn.Send("LIST")
		}
		return s.conn.Send("LIST", pattern)
	})
	s.mu.Lock()
	defer s.mu.Unlock()
	if !asked || refusal != "" {
		s.listed = time.Time{}
	}
	trim()
	switch {
	case refusal != "":
		return Listing{}, RefusedError{Target: "LIST", Reason: strings.TrimSpace(refusal)}
	case err != nil && (listing.Total == 0 || errors.Is(err, ErrOffline)):
		return Listing{}, err
	}
	return listing, nil
}

func awayRefusal(answer ircmsg.Message) (string, bool) {
	params, named := answer.Params, ""
	switch {
	case len(params) == 0:
		return "", false
	case answer.Command == "429":
		named = "AWAY"
	case answer.Command == "FAIL":
		named = params[0]
	case (answer.Command == "263" || answer.Command == "421") && len(params) > 1:
		named = params[1]
	}
	if !strings.EqualFold(named, "AWAY") {
		return "", false
	}
	return cmp.Or(strings.TrimSpace(params[len(params)-1]), "The server refused the away message"), true
}

func (s *Session) Away(ctx context.Context, message string) error {
	s.mu.Lock()
	busy := s.awaying
	s.awaying = true
	s.mu.Unlock()
	if busy {
		return RefusedError{Target: "AWAY", Reason: "Another away change is still under way"}
	}
	refusal := ""
	err := s.inquire(ctx, s.timing.AnswerWait, func(answer ircmsg.Message) bool {
		if answer.Command == "306" || answer.Command == "305" {
			return true
		}
		reason, refused := awayRefusal(answer)
		refusal = reason
		return refused
	}, func() error {
		if message == "" {
			return s.conn.Send("AWAY")
		}
		return s.conn.Send("AWAY", message)
	})
	s.mu.Lock()
	defer s.mu.Unlock()
	s.awaying = false
	switch {
	case refusal != "":
		return RefusedError{Target: "AWAY", Reason: refusal}
	case err == nil || errors.Is(err, ErrUnanswered):
		s.away = message
	}
	return err
}

var nickRefusals = map[string]bool{"431": true, "432": true, "433": true, "435": true, "436": true, "437": true, "438": true, "447": true, "484": true}

var refusalsNamingTheNick = map[string]bool{"432": true, "433": true, "436": true, "437": true}

type nickAnswer struct {
	asked   string
	before  string
	taken   string
	refusal string
}

func (a *nickAnswer) take(message ircmsg.Message) bool {
	switch {
	case message.Command == "NICK":
		if len(message.Params) == 0 || message.Params[0] == "" || domain.Fold(message.Nick()) != domain.Fold(a.before) || !strings.HasPrefix(domain.Fold(a.asked), domain.Fold(message.Params[0])) {
			return false
		}
		a.taken = message.Params[0]
		return true
	case nickRefusals[message.Command] && len(message.Params) > 0:
		if refusalsNamingTheNick[message.Command] && len(message.Params) > 2 && !strings.HasPrefix(domain.Fold(a.asked), domain.Fold(message.Params[1])) {
			return false
		}
		a.refusal = cmp.Or(strings.TrimSpace(message.Params[len(message.Params)-1]), "The server refused the nick")
		return true
	}
	return false
}

func (s *Session) Rename(ctx context.Context, nick string) (string, error) {
	if !s.online() {
		return "", ErrOffline
	}
	s.mu.Lock()
	busy := s.renaming
	s.renaming = true
	s.mu.Unlock()
	if busy {
		return "", RefusedError{Target: nick, Reason: "Another nick change is still under way"}
	}
	defer func() {
		s.mu.Lock()
		s.renaming = false
		s.mu.Unlock()
	}()
	before, wanted := s.conn.CurrentNick(), s.conn.PreferredNick()
	if nick == before {
		s.keepNick()
		s.conn.SetNick(nick)
		return nick, nil
	}
	answer := nickAnswer{asked: nick, before: before}
	err := s.inquire(ctx, s.timing.AnswerWait, answer.take, func() error {
		s.conn.SetNick(nick)
		return nil
	})
	s.mu.Lock()
	refused, got := answer.refusal, answer.taken
	s.mu.Unlock()
	switch {
	case refused != "":
		s.conn.SetNick(wanted)
		return "", RefusedError{Target: nick, Reason: refused}
	case err != nil:
		s.conn.SetNick(wanted)
		return "", err
	case got != nick:
		s.conn.SetNick(got)
	}
	return got, nil
}

func NormalMask(text string) (string, bool) {
	text = strings.TrimSpace(text)
	if text == "" || strings.ContainsAny(text, " ,\r\n") || strings.Trim(text, "*?!@") == "" {
		return "", false
	}
	nick, rest, hasUser := strings.Cut(text, "!")
	user, host, hasHost := strings.Cut(rest, "@")
	if !hasUser {
		nick, user, host = text, "*", "*"
		if before, after, split := strings.Cut(text, "@"); split {
			nick, user, host = "*", before, after
		}
	} else if !hasHost {
		host = "*"
	}
	for _, part := range []*string{&nick, &user, &host} {
		if *part == "" {
			*part = "*"
		}
	}
	if mask := nick + "!" + user + "@" + host; len(mask) <= maxMaskLength {
		return mask, true
	}
	return "", false
}

func (s *Session) SetIgnored(masks []string) {
	folded := make([]string, 0, len(masks))
	for _, mask := range masks {
		folded = append(folded, domain.Fold(mask))
	}
	s.mu.Lock()
	s.ignored = folded
	s.mu.Unlock()
}

func (s *Session) Ignores(line Line) bool {
	source := line.Nick
	if line.User != "" {
		source += "!" + line.User
	}
	return !line.Self && s.ignores(source)
}

func (s *Session) ignores(source string) bool {
	nick, rest, person := strings.Cut(source, "!")
	if !person && strings.Contains(source, ".") {
		return false
	}
	user, host, _ := strings.Cut(rest, "@")
	who := domain.Fold(nick + "!" + user + "@" + host)
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.ContainsFunc(s.ignored, func(mask string) bool { return maskMatches(mask, who) })
}

func maskMatches(mask, text string) bool {
	star, retry := -1, 0
	at := 0
	for index := 0; index < len(text); {
		switch {
		case at < len(mask) && mask[at] == '*':
			star, retry = at, index
			at++
		case at < len(mask) && (mask[at] == '?' || mask[at] == text[index]):
			at++
			index++
		case star >= 0:
			retry++
			at, index = star+1, retry
		default:
			return false
		}
	}
	return strings.Trim(mask[at:], "*") == ""
}
