package simnet

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/s0up4200/blabbrr/internal/domain"
)

// Paused reports whether BouncerServ was told to disconnect a network.
func (s *Server) Paused(upstream string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.paused[strings.ToLower(upstream)]
}

// Pause disconnects a network, as somebody does in another client.
func (s *Server) Pause(upstream string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.paused[strings.ToLower(upstream)] = true
}

// Resume connects a paused network again, as somebody does in another client.
func (s *Server) Resume(upstream string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.paused[strings.ToLower(upstream)] = false
}

// nobodyHearsLocked reports whether the network that keeps live chat is
// paused. What others say then never reaches soju.
func (s *Server) nobodyHearsLocked() bool {
	return slices.ContainsFunc(s.options.Upstreams, func(u Upstream) bool {
		return u.Archive != nil && u.Archive.Live && s.paused[strings.ToLower(u.Name)]
	})
}

func (s *Server) boundLocked(c *client) (Upstream, bool) {
	_, bound, _ := strings.Cut(c.account, "/")
	bound, _, _ = strings.Cut(bound, "@")
	at := slices.IndexFunc(s.options.Upstreams, func(u Upstream) bool { return strings.EqualFold(u.Name, bound) })
	if at < 0 {
		return Upstream{}, false
	}
	return s.options.Upstreams[at], true
}

func (s *Server) serviceLocked(c *client, command string) {
	for _, line := range s.serviceAnswerLocked(c, command) {
		s.sendLocked(c, "BouncerServ", "PRIVMSG", c.nick, line)
	}
}

func channelStatus(upstream Upstream) []string {
	lines := slices.Clone(upstream.Channels)
	for i, line := range lines {
		name, _, _ := strings.Cut(line, " ")
		if upstream.Archive != nil && slices.Contains(upstream.Archive.Detached, domain.Fold(name)) && !strings.Contains(line, "detached") {
			lines[i] = strings.TrimSuffix(line, "]") + ", detached]"
		}
	}
	return lines
}

func (s *Server) serviceAnswerLocked(c *client, command string) []string {
	for _, upstream := range s.options.Upstreams {
		if command == "channel status -network "+strconv.Quote(upstream.Name) {
			if upstream.HidesChannels != nil && upstream.HidesChannels() {
				return nil
			}
			lines := channelStatus(upstream)
			if upstream.ChattersOverChannels != nil && upstream.ChattersOverChannels() {
				lines = append(lines[:max(0, len(lines)-1)], "message in #away: <fern> over here")
			}
			return lines
		}
	}
	bound, ok := s.boundLocked(c)
	if !ok {
		return nil
	}
	name := strings.ToLower(bound.Name)
	switch command {
	case "network status":
		state := "[connected, current]: " + strconv.Itoa(len(bound.Channels)) + " channels"
		if s.paused[name] {
			state = "[disabled, current]"
		}
		return []string{fmt.Sprintf("%s (%s:%d) %s", bound.Name, bound.Host, bound.Port, state)}
	case "network update -enabled false", "network update -enabled true":
		pause := strings.HasSuffix(command, "false")
		if refusal := map[bool]string{true: bound.RefusesPause, false: bound.RefusesResume}[pause]; refusal != "" {
			return []string{"error: " + refusal}
		}
		s.paused[name] = pause
		return []string{"updated network " + strconv.Quote(bound.Name)}
	case "sasl status":
		if bound.Account != "" {
			return []string{"SASL PLAIN enabled with username " + strconv.Quote(bound.Account)}
		}
		return []string{"SASL is disabled"}
	}
	return []string{"error: command not found"}
}

// cachedModesLocked answers the way soju does, from what it remembers of a channel.
func (s *Server) cachedModesLocked(c *client, params []string) bool {
	upstream, bound := s.boundLocked(c)
	if !bound || len(params) != 1 || upstream.Modes[params[0]] == "" {
		return false
	}
	s.numericLocked(c, "324", append([]string{params[0]}, strings.Fields(upstream.Modes[params[0]])...)...)
	return true
}
