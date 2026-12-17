package ircconn

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode"

	"github.com/ergochat/irc-go/ircmsg"

	"github.com/s0up4200/blabbrr/internal/domain"
)

type ConnectCommands []ircmsg.Message

var userModes = regexp.MustCompile(`^([+-][A-Za-z]+)+$`)

func connectName(name string) bool {
	return name != "" && !domain.IsChannelName(name) && !strings.ContainsAny(name, ",:$*?!@/") && !strings.ContainsFunc(name, unicode.IsSpace)
}

func PrepareOnConnect(c domain.NetworkConfig) (ConnectCommands, error) {
	var commands []ircmsg.Message
	oper := false
	for i, row := range c.OnConnect.Rows {
		text := row.Template
		if text == "" {
			text = c.Secrets.Connect[row.SecretName()]
			if text == "" && !c.OnConnect.Enabled {
				continue
			}
			if !strings.HasPrefix(strings.ToLower(text), "/msg ") {
				return nil, fmt.Errorf("check On connect step %d needs its saved message. Enter it again", i+1)
			}
		}
		message, err := connectCommand(c, text, oper)
		if err != nil {
			return nil, fmt.Errorf("check On connect step %d: %w", i+1, err)
		}
		if _, err := message.LineBytesStrict(true, 512); err != nil {
			return nil, fmt.Errorf("check On connect step %d must fit on one IRC line", i+1)
		}
		oper = oper || message.Command == "OPER"
		commands = append(commands, message)
	}
	return commands, nil
}

func connectCommand(c domain.NetworkConfig, text string, oper bool) (ircmsg.Message, error) {
	var empty ircmsg.Message
	if strings.ContainsAny(text, "\x00\r\n") || len(text) > 510 {
		return empty, errors.New("keep each command on one IRC line")
	}
	verb, args, _ := strings.Cut(text, " ")
	target, body, pair := strings.Cut(args, " ")
	switch strings.ToLower(verb) {
	case "/mode":
		if !userModes.MatchString(args) {
			return empty, errors.New("set a mode on your current nick, like /mode +R")
		}
		return ircmsg.MakeMessage(nil, "", "MODE", c.Nick, args), nil
	case "/msg":
		if !connectName(target) || domain.CheckInvite(args) != nil {
			return empty, errors.New("enter a bot nick and a message with valid key references")
		}
		var expanded strings.Builder
		for {
			part, rest, found := strings.Cut(body, "${secret:")
			expanded.WriteString(part)
			if !found {
				break
			}
			name, tail, _ := strings.Cut(rest, "}")
			if name == domain.OperatorKey {
				return empty, errors.New("only /oper can use the operator password")
			}
			value := c.Secrets.Connect[name]
			if c.OnConnect.Enabled && value == "" {
				return empty, errors.New("enter the missing or unreadable bot key")
			}
			if len(value) > 510-expanded.Len() {
				return empty, errors.New("the message is too long")
			}
			expanded.WriteString(value)
			body = tail
		}
		if c.OnConnect.Enabled && strings.TrimSpace(expanded.String()) == "" {
			return empty, errors.New("enter a bot message")
		}
		return ircmsg.MakeMessage(nil, "", "PRIVMSG", target, expanded.String()), nil
	case "/oper":
		if oper || !connectName(target) || body != domain.SecretReference(domain.OperatorKey) {
			return empty, errors.New("use /oper once with your operator name and ${secret:oper_password}")
		}
		password := c.Secrets.Connect[domain.OperatorKey]
		if c.OnConnect.Enabled && !c.OnConnect.SaveOperator || c.OnConnect.SaveOperator && password == "" && (c.OnConnect.Enabled || c.Secrets.Readable(domain.ConnectField(domain.OperatorKey))) {
			return empty, errors.New("allow password reuse and enter the IRC operator password")
		}
		return ircmsg.MakeMessage(nil, "", "OPER", target, password), nil
	case "/sajoin":
		if !oper {
			return empty, errors.New("put /oper before /sajoin")
		}
		channel := args
		if pair {
			channel = body
		}
		if pair && !connectName(target) || len(channel) < 2 || !domain.IsChannelName(channel) || strings.ContainsAny(channel, ",:$\a") || strings.ContainsFunc(channel, unicode.IsSpace) {
			return empty, errors.New("use /sajoin #channel or /sajoin nick #channel")
		}
		return ircmsg.MakeMessage(nil, "", "SAJOIN", strings.Split(args, " ")...), nil
	default:
		return empty, errors.New("use /mode, /msg, /oper or /sajoin")
	}
}
