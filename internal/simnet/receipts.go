package simnet

import (
	"slices"
	"strconv"
	"strings"

	"github.com/ergochat/irc-go/ircmsg"
)

const receiptPrefix = "soju-msgid-"

type receipts struct {
	asked     map[string]string
	confirmed []string
}

func (r *receipts) ask(line string) (token string, asks bool) {
	message, err := ircmsg.ParseLine(line)
	if err != nil || message.Command != "PRIVMSG" && message.Command != "NOTICE" || message.HasTag("batch") || message.Source == serverName {
		return "", false
	}
	if r.asked == nil {
		r.asked = make(map[string]string)
	}
	token = receiptPrefix + strconv.Itoa(len(r.asked)+1)
	r.asked[token] = message.Params[1]
	return token, true
}

func (r *receipts) answer(token string) {
	if strings.HasPrefix(token, receiptPrefix) {
		r.confirmed = append(r.confirmed, r.asked[token])
	}
}

func (s *Server) Confirmed() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.receipts.confirmed)
}
