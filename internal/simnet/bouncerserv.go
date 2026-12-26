package simnet

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// Paused reports whether BouncerServ was told to disconnect a network.
func (s *Server) Paused(upstream string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.paused[strings.ToLower(upstream)]
}

// Resume connects a paused network again, as somebody does in another client.
func (s *Server) Resume(upstream string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.paused[strings.ToLower(upstream)] = false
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

func (s *Server) serviceAnswerLocked(c *client, command string) []string {
	for _, upstream := range s.options.Upstreams {
		if command == "channel status -network "+strconv.Quote(upstream.Name) {
			return upstream.Channels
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
