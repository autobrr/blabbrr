package domain

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// NetworkSecrets holds the credentials of one network in the clear, in
// memory. The store encrypts each one on its own.
type NetworkSecrets struct {
	ServerPassword  string
	AccountPassword string
	ChannelKeys     map[string]string
	// Commands holds the whole text of each invite command that has no template, by InviteCommand.ID.
	Commands map[string]string
	// InviteSecrets holds the values that the invite templates of this network name.
	InviteSecrets map[string]string
	// Unreadable lists the saved values that the encryption keys could not open.
	// They stay stored until the owner replaces or removes them.
	Unreadable []SecretField
}

// ErrSecretUnreadable reports a saved value that the encryption keys do not open.
var ErrSecretUnreadable = errors.New("a saved value cannot be read with the encryption keys")

// SecretField names one credential of a network.
type SecretField string

const (
	SecretServerPassword  SecretField = "serverPassword"
	SecretAccountPassword SecretField = "accountPassword"
	channelKeyFields                  = "channelKey/"
	commandFields                     = "command/"
	inviteSecretFields                = "inviteSecret/"
)

func ChannelKeyField(channel string) SecretField { return SecretField(channelKeyFields + channel) }
func CommandField(id string) SecretField         { return SecretField(commandFields + id) }
func InviteSecretField(name string) SecretField  { return SecretField(inviteSecretFields + name) }

// Describe names the field for the owner.
func (f SecretField) Describe() string {
	text := string(f)
	switch {
	case f == SecretServerPassword:
		return "the server password"
	case f == SecretAccountPassword:
		return "the account password"
	case strings.HasPrefix(text, channelKeyFields):
		return "the key of " + strings.TrimPrefix(text, channelKeyFields)
	case strings.HasPrefix(text, commandFields):
		return "an invite command"
	case strings.HasPrefix(text, inviteSecretFields):
		return "the invite value " + strings.TrimPrefix(text, inviteSecretFields)
	}
	return text
}

// Fields lists every value that is set, by the field it belongs to.
func (s NetworkSecrets) Fields() map[SecretField]string {
	fields := make(map[SecretField]string)
	put := func(field SecretField, value string) {
		if value != "" {
			fields[field] = value
		}
	}
	put(SecretServerPassword, s.ServerPassword)
	put(SecretAccountPassword, s.AccountPassword)
	for channel, key := range s.ChannelKeys {
		put(ChannelKeyField(channel), key)
	}
	for id, command := range s.Commands {
		put(CommandField(id), command)
	}
	for name, value := range s.InviteSecrets {
		put(InviteSecretField(name), value)
	}
	return fields
}

// Put sets one value by its field. An empty value removes it.
func (s *NetworkSecrets) Put(field SecretField, value string) {
	text := string(field)
	set := func(values *map[string]string, name string) {
		copied := maps.Clone(*values)
		if value == "" {
			delete(copied, name)
		} else {
			if copied == nil {
				copied = make(map[string]string)
			}
			copied[name] = value
		}
		*values = copied
	}
	switch {
	case field == SecretServerPassword:
		s.ServerPassword = value
	case field == SecretAccountPassword:
		s.AccountPassword = value
	case strings.HasPrefix(text, channelKeyFields):
		set(&s.ChannelKeys, strings.TrimPrefix(text, channelKeyFields))
	case strings.HasPrefix(text, commandFields):
		set(&s.Commands, strings.TrimPrefix(text, commandFields))
	case strings.HasPrefix(text, inviteSecretFields):
		set(&s.InviteSecrets, strings.TrimPrefix(text, inviteSecretFields))
	}
}

// Replace sets a value the owner entered or removed, so a saved value that
// could not be read no longer stands in its place.
func (s *NetworkSecrets) Replace(field SecretField, value string) {
	s.Put(field, value)
	s.Unreadable = slices.DeleteFunc(slices.Clone(s.Unreadable), func(each SecretField) bool { return each == field })
}

func (s NetworkSecrets) Readable(field SecretField) bool {
	return !slices.Contains(s.Unreadable, field)
}

// Equal compares the values and the unreadable fields, whatever the order or the emptiness of the maps.
func (s NetworkSecrets) Equal(other NetworkSecrets) bool {
	mine, theirs := slices.Sorted(slices.Values(s.Unreadable)), slices.Sorted(slices.Values(other.Unreadable))
	return maps.Equal(s.Fields(), other.Fields()) && slices.Equal(mine, theirs)
}

// SecretState tells a client about a saved value without the value.
type SecretState string

const (
	SecretNone       SecretState = "none"
	SecretSaved      SecretState = "saved"
	SecretUnreadable SecretState = "unreadable"
)

func (s NetworkSecrets) State(field SecretField) SecretState {
	switch {
	case !s.Readable(field):
		return SecretUnreadable
	case s.Fields()[field] != "":
		return SecretSaved
	}
	return SecretNone
}

// InviteCommand is one message to a bot after sign-in. A template names the
// bot, then the message, with each secret value as ${secret:name}. A command
// without a template is secret as a whole and lives in NetworkSecrets.Commands.
type InviteCommand struct {
	ID       string `json:"id"`
	Template string `json:"template,omitempty"`
	Once     bool   `json:"once,omitzero"`
}

var (
	secretReference = regexp.MustCompile(`\$\{secret:([^}]*)\}`)
	secretName      = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)
)

func ValidSecretName(name string) bool { return secretName.MatchString(name) }

// SecretReference writes the reference to a named invite secret.
func SecretReference(name string) string { return "${secret:" + name + "}" }

// SecretReferences lists the secrets that a template names, each once, in order.
func SecretReferences(template string) []string {
	var names []string
	for _, match := range secretReference.FindAllStringSubmatch(template, -1) {
		if !slices.Contains(names, match[1]) {
			names = append(names, match[1])
		}
	}
	return names
}

// CheckInvite reports what is wrong with a command a person entered, whether a template or a whole command.
func CheckInvite(command string) error {
	bot, text, found := strings.Cut(strings.TrimSpace(command), " ")
	if !found || strings.TrimSpace(text) == "" || strings.ContainsAny(command, "\r\n\x00") {
		return errors.New("an invite command is the bot's nick, a space and the message")
	}
	if IsChannelName(bot) || strings.ContainsAny(bot, ",$:*?!@\t") {
		return errors.New("an invite command starts with the nick of the bot")
	}
	for _, name := range SecretReferences(text) {
		if !ValidSecretName(name) {
			return fmt.Errorf("name a secret with lowercase letters, digits and underscores, such as %s", SecretReference("irc_key"))
		}
	}
	return nil
}

// AddInvite files a command the way it must be stored: as a template when it
// names its secrets, or whole and secret when it does not, because blabbrr
// cannot tell which of its words are keys.
func (c *NetworkConfig) AddInvite(command string, once bool) InviteCommand {
	command = strings.TrimSpace(command)
	if len(SecretReferences(command)) == 0 {
		return c.AddPrivateInvite(command, once)
	}
	invite := InviteCommand{ID: c.nextInviteID(), Once: once, Template: command}
	c.Invites = append(slices.Clone(c.Invites), invite)
	return invite
}

func (c *NetworkConfig) AddPrivateInvite(command string, once bool) InviteCommand {
	invite := InviteCommand{ID: c.nextInviteID(), Once: once}
	c.Secrets.Replace(CommandField(invite.ID), command)
	c.Invites = append(slices.Clone(c.Invites), invite)
	return invite
}

func (c NetworkConfig) nextInviteID() string {
	highest := 0
	for _, each := range c.Invites {
		if number, err := strconv.Atoi(strings.TrimPrefix(each.ID, "c")); err == nil {
			highest = max(highest, number)
		}
	}
	return "c" + strconv.Itoa(highest+1)
}

const maxInviteLength = 490

// InviteLines fills in the secrets of every invite command of one kind, in
// order, each as the bot's nick, a space and the message. A command with a
// missing or unreadable value is left out whole, and named in the problems,
// so that no partial message reaches a bot.
func (c NetworkConfig) InviteLines(once bool) (lines, problems []string) {
	position := 0
	for _, invite := range c.Invites {
		position++
		if invite.Once != once {
			continue
		}
		command, problem := c.resolve(invite)
		if problem == "" {
			command = strings.TrimSpace(command)
			bot, text, found := strings.Cut(command, " ")
			switch {
			case !found || bot == "" || strings.TrimSpace(text) == "":
				problem = "it needs the bot's nick, a space and the message"
			case strings.ContainsAny(command, "\r\n\x00") || len(command) > maxInviteLength:
				problem = "it does not fit in one IRC message"
			default:
				lines = append(lines, command)
				continue
			}
		}
		problems = append(problems, "Invite command "+strconv.Itoa(position)+" was not sent: "+problem+". Open Edit network to fix it.")
	}
	return lines, problems
}

func (c NetworkConfig) resolve(invite InviteCommand) (command, problem string) {
	if invite.Template == "" {
		field := CommandField(invite.ID)
		switch {
		case !c.Secrets.Readable(field):
			return "", "its saved text cannot be read with the current encryption key"
		case c.Secrets.Commands[invite.ID] == "":
			return "", "its saved text is missing"
		}
		return c.Secrets.Commands[invite.ID], ""
	}
	command = secretReference.ReplaceAllStringFunc(invite.Template, func(reference string) string {
		name := secretReference.FindStringSubmatch(reference)[1]
		value := c.Secrets.InviteSecrets[name]
		switch {
		case problem != "":
		case !c.Secrets.Readable(InviteSecretField(name)):
			problem = "the saved value of " + name + " cannot be read with the current encryption key"
		case value == "":
			problem = "the value of " + name + " is missing"
		}
		return value
	})
	if problem != "" {
		return "", problem
	}
	return command, ""
}

// Sendable reports whether every value an invite command needs is there to read.
func (c NetworkConfig) Sendable(invite InviteCommand) bool {
	_, problem := c.resolve(invite)
	return problem == ""
}

// PruneInvites drops the secrets that no command uses any more.
func (c *NetworkConfig) PruneInvites() {
	used, whole := map[string]bool{}, map[string]bool{}
	for _, invite := range c.Invites {
		if invite.Template == "" {
			whole[invite.ID] = true
		}
		for _, name := range SecretReferences(invite.Template) {
			used[name] = true
		}
	}
	for name := range c.Secrets.InviteSecrets {
		if !used[name] {
			c.Secrets.Replace(InviteSecretField(name), "")
		}
	}
	for id := range c.Secrets.Commands {
		if !whole[id] {
			c.Secrets.Replace(CommandField(id), "")
		}
	}
	c.Secrets.Unreadable = slices.DeleteFunc(slices.Clone(c.Secrets.Unreadable), func(field SecretField) bool {
		text := string(field)
		if name, found := strings.CutPrefix(text, inviteSecretFields); found {
			return !used[name]
		}
		if id, found := strings.CutPrefix(text, commandFields); found {
			return !whole[id]
		}
		return false
	})
}
