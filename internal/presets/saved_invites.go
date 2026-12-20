package presets

import (
	"slices"
	"strings"
	"unicode"

	"github.com/s0up4200/blabbrr/internal/domain"
)

type inviteMatch struct {
	template string
	name     string
	value    string
}

var inviteKeyNames = map[string]string{
	"IRCKEY": "irc_key", "INVITEKEY": "invite_key", "PASSKEY": "passkey", "PID": "pid",
}

func matchInvite(config domain.NetworkConfig, channels map[string]bool, pattern, command string) (inviteMatch, bool) {
	words := strings.Split(pattern, " ")
	given := strings.Split(command, " ")
	if len(words) != len(given) || strings.Contains(command, "${secret:") {
		return inviteMatch{}, false
	}
	var match inviteMatch
	for i, word := range words {
		value := given[i]
		if value == "" || strings.ContainsFunc(value, unicode.IsSpace) {
			return inviteMatch{}, false
		}
		switch {
		case word == "USERNAME" || word == "SITEUSERNAME":
			if value != config.Nick && value != config.Account {
				return inviteMatch{}, false
			}
			words[i] = value
		case inviteKeyNames[word] != "":
			if match.name != "" || isPlaceholder(value) {
				return inviteMatch{}, false
			}
			match.name, match.value = inviteKeyNames[word], value
			words[i] = domain.SecretReference(match.name)
		case word == value:
		case strings.HasPrefix(word, "#"):
			for channel := range strings.SplitSeq(value, ",") {
				if !channels[channel] {
					return inviteMatch{}, false
				}
			}
			words[i] = value
		case i == 1 && len(word) == len(value) && strings.EqualFold(word, value):
			words[i] = value
		default:
			return inviteMatch{}, false
		}
	}
	if match.name == "" {
		return inviteMatch{}, false
	}
	reference := domain.SecretReference(match.name)
	for _, word := range words {
		if word != reference && strings.Contains(word, match.value) {
			return inviteMatch{}, false
		}
	}
	match.template = strings.Join(words, " ")
	return match, domain.CheckInvite(match.template) == nil
}

func InviteEditor(config domain.NetworkConfig) domain.NetworkConfig {
	if len(config.Secrets.Commands) == 0 {
		return config
	}
	patterns := InviteTemplates(config.Name, config.Address)
	if len(patterns) == 0 {
		return config
	}
	channels := make(map[string]bool)
	for _, pattern := range patterns {
		for word := range strings.SplitSeq(pattern, " ") {
			if strings.HasPrefix(word, "#") {
				channels[word] = true
				channels[strings.ToLower(word)] = true
			}
		}
	}
	for _, ch := range config.Channels {
		if strings.HasPrefix(ch.Name, "#") {
			channels[ch.Name] = true
		}
	}
	matches := make([]inviteMatch, len(config.Invites))
	values := make(map[string]string)
	for i, row := range config.Invites {
		if row.Template != "" {
			for _, name := range domain.SecretReferences(row.Template) {
				values[name] = ""
			}
			continue
		}
		if row.Once || !config.Sendable(row) {
			continue
		}
		var found inviteMatch
		for _, pattern := range patterns {
			match, ok := matchInvite(config, channels, pattern, config.Secrets.Commands[row.ID])
			if !ok {
				continue
			}
			if found.name != "" && found != match {
				found = inviteMatch{}
				break
			}
			found = match
		}
		if found.name == "" || config.Secrets.State(domain.InviteSecretField(found.name)) != domain.SecretNone {
			continue
		}
		if previous, ok := values[found.name]; ok && previous != found.value {
			values[found.name] = ""
		} else {
			values[found.name] = found.value
		}
		matches[i] = found
	}
	view := config
	view.Invites = slices.Clone(config.Invites)
	for i, row := range view.Invites {
		match := matches[i]
		if values[match.name] == "" {
			continue
		}
		view.Invites[i].Template = match.template
		view.Secrets.Replace(domain.InviteSecretField(match.name), match.value)
		view.InviteRevision += "." + row.ID + "." + match.name
	}
	if view.InviteRevision == config.InviteRevision {
		return config
	}
	view.PruneInvites()
	for _, once := range []bool{false, true} {
		before, problems := config.InviteBatch(once)
		after, remaining := view.InviteBatch(once)
		if !slices.Equal(before, after) || !slices.Equal(problems, remaining) {
			return config
		}
	}
	return view
}
