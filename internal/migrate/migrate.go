package migrate

import (
	"slices"
	"strconv"
	"strings"
)

func NumberName(taken map[string]bool, name string) string {
	numbered := name
	for count := 2; taken[strings.ToLower(numbered)]; count++ {
		numbered = name + " (" + strconv.Itoa(count) + ")"
	}
	taken[strings.ToLower(numbered)] = true
	return numbered
}

type Commands struct {
	Account  string
	Password string
	Invites  []string
	Left     []string
}

var serviceVerbs = map[string]string{"ns": "NickServ", "nickserv": "NickServ", "cs": "ChanServ", "chanserv": "ChanServ"}

func OnConnect(commands []string) Commands {
	var ran Commands
	for _, command := range commands {
		command = strings.TrimSpace(command)
		if command == "" {
			continue
		}
		target, text, sends := privateMessage(command)
		switch {
		case !sends:
			verb := "a line without a command"
			if strings.HasPrefix(command, "/") {
				verb, _, _ = strings.Cut(command, " ")
			}
			if !slices.Contains(ran.Left, verb) {
				ran.Left = append(ran.Left, verb)
			}
		case strings.EqualFold(target, "NickServ") && identifies(text):
			if words := strings.Fields(text)[1:]; ran.Password == "" && len(words) == 1 {
				ran.Password = words[0]
			} else if ran.Password == "" && len(words) == 2 {
				ran.Account, ran.Password = words[0], words[1]
			}
		default:
			ran.Invites = append(ran.Invites, target+" "+text)
		}
	}
	return ran
}

func privateMessage(command string) (target, text string, sends bool) {
	typed, isCommand := strings.CutPrefix(command, "/")
	if !isCommand || strings.ContainsAny(command, "\r\n") {
		return "", "", false
	}
	verb, rest, _ := strings.Cut(typed, " ")
	verb, rest = strings.ToLower(verb), strings.TrimSpace(rest)
	if verb == "quote" || verb == "raw" {
		verb, rest, _ = strings.Cut(rest, " ")
		verb, rest = strings.ToLower(verb), strings.TrimSpace(rest)
		if verb == "privmsg" {
			target, text, _ = strings.Cut(rest, " ")
			text = strings.TrimPrefix(strings.TrimSpace(text), ":")
			return target, text, target != "" && text != ""
		}
	}
	if service, known := serviceVerbs[verb]; known {
		return service, rest, rest != ""
	}
	if verb != "msg" && verb != "query" {
		return "", "", false
	}
	target, text, _ = strings.Cut(rest, " ")
	text = strings.TrimSpace(text)
	return target, text, target != "" && text != ""
}

func identifies(text string) bool {
	words := strings.Fields(text)
	return len(words) >= 2 && len(words) <= 3 && strings.EqualFold(words[0], "identify")
}
