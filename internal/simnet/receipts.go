package simnet

import (
	"strconv"
	"strings"

	"github.com/ergochat/irc-go/ircmsg"
)

const receiptPrefix = "soju-msgid-"

type receipt struct{ nick, text string }

type receipts struct {
	asked     map[string]receipt
	confirmed []receipt
}

func (r *receipts) ask(line string) (token string, asks bool) {
	message, err := ircmsg.ParseLine(line)
	if err != nil || message.Command != "PRIVMSG" && message.Command != "NOTICE" || message.HasTag("batch") || message.Source == serverName {
		return "", false
	}
	if r.asked == nil {
		r.asked = make(map[string]receipt)
	}
	token = receiptPrefix + strconv.Itoa(len(r.asked)+1)
	r.asked[token] = receipt{message.Nick(), message.Params[1]}
	return token, true
}

func (r *receipts) answer(token string) {
	if strings.HasPrefix(token, receiptPrefix) {
		r.confirmed = append(r.confirmed, r.asked[token])
	}
}

func (s *Server) Confirmed() []string {
	return s.confirmations(func(r receipt) string { return r.text })
}

// Received lists the confirmed messages, each after the nick of its sender.
func (s *Server) Received() []string {
	return s.confirmations(func(r receipt) string { return r.nick + " " + r.text })
}

func (s *Server) confirmations(show func(receipt) string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	shown := make([]string, 0, len(s.receipts.confirmed))
	for _, confirmed := range s.receipts.confirmed {
		shown = append(shown, show(confirmed))
	}
	return shown
}
