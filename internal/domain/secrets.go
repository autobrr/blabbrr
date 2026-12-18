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
	Connect       map[string]string
	// Unreadable lists the saved values that the encryption keys could not open.
	// They stay stored until the owner replaces or removes them.
	Unreadable []SecretField
}

// ErrSecretUnreadable reports a saved value that the encryption keys do not open.
var ErrSecretUnreadable = errors.New("a saved value cannot be read with the encryption keys")

// SecretField names one credential of a network.
type SecretField string

const (
	OperatorKey                       = "oper_password"
	SecretServerPassword  SecretField = "serverPassword"
	SecretAccountPassword SecretField = "accountPassword"
	channelKeyFields                  = "channelKey/"
	connectFields                     = "connect/"
	commandFields                     = "command/"
	inviteSecretFields                = "inviteSecret/"
)

func ConnectField(name string) SecretField       { return SecretField(connectFields + name) }
func ChannelKeyField(channel string) SecretField { return SecretField(channelKeyFields + channel) }
func CommandField(id string) SecretField         { return SecretField(commandFields + id) }
func InviteSecretField(name string) SecretField  { return SecretField(inviteSecretFields + name) }

// Describe names the field for the owner.
func (f SecretField) Describe() string {
	text := string(f)
	switch {
	case strings.HasPrefix(text, connectFields):
		return "an On connect credential"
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
	for name, value := range s.Connect {
		put(ConnectField(name), value)
	}
	return fields
}

func (s *NetworkSecrets) group(field SecretField) (*map[string]string, string) {
	if name, ok := strings.CutPrefix(string(field), connectFields); ok {
		return &s.Connect, name
	}
	if name, ok := strings.CutPrefix(string(field), channelKeyFields); ok {
		return &s.ChannelKeys, name
	}
	if id, ok := strings.CutPrefix(string(field), commandFields); ok {
		return &s.Commands, id
	}
	if name, ok := strings.CutPrefix(string(field), inviteSecretFields); ok {
		return &s.InviteSecrets, name
	}
	return nil, ""
}

// Put fills a new, unshared network. Use Replace to edit a saved network.
func (s *NetworkSecrets) Put(field SecretField, value string) {
	switch field {
	case SecretServerPassword:
		s.ServerPassword = value
	case SecretAccountPassword:
		s.AccountPassword = value
	default:
		values, name := s.group(field)
		if values == nil {
			return
		}
		if value == "" {
			delete(*values, name)
			return
		}
		if *values == nil {
			*values = make(map[string]string)
		}
		(*values)[name] = value
	}
}

// Replace sets a value the owner entered or removed, so a saved value that
// could not be read no longer stands in its place.
func (s *NetworkSecrets) Replace(field SecretField, value string) {
	if values, _ := s.group(field); values != nil {
		*values = maps.Clone(*values)
	}
	s.Put(field, value)
	s.Unreadable = slices.DeleteFunc(slices.Clone(s.Unreadable), func(each SecretField) bool { return each == field })
}

// ForgetChannelKey also clears aliases saved under older channel spellings.
func (s *NetworkSecrets) ForgetChannelKey(channel string) {
	folded := Fold(channel)
	s.ChannelKeys = maps.Clone(s.ChannelKeys)
	maps.DeleteFunc(s.ChannelKeys, func(name, _ string) bool { return Fold(name) == folded })
	s.Unreadable = slices.DeleteFunc(slices.Clone(s.Unreadable), func(field SecretField) bool {
		name, found := strings.CutPrefix(string(field), channelKeyFields)
		return found && Fold(name) == folded
	})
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
	if !s.Readable(field) {
		return SecretUnreadable
	}
	var value string
	switch field {
	case SecretServerPassword:
		value = s.ServerPassword
	case SecretAccountPassword:
		value = s.AccountPassword
	default:
		if values, name := s.group(field); values != nil {
			value = (*values)[name]
		}
	}
	if value != "" {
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

const secretPrefix = "${secret:"

var secretName = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)

func ValidSecretName(name string) bool { return secretName.MatchString(name) }

// SecretReference writes the reference to a named invite secret.
func SecretReference(name string) string { return secretPrefix + name + "}" }

// SecretReferences lists the secrets that a template names, each once, in order.
func SecretReferences(template string) []string {
	var names []string
	seen := make(map[string]bool)
	for {
		_, rest, found := strings.Cut(template, secretPrefix)
		if !found {
			return names
		}
		name, tail, closed := strings.Cut(rest, "}")
		if !closed {
			return names
		}
		if !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
		template = tail
	}
}

const slashInviteProblem = "slash commands can't run here. Enter the bot's nick and message without /msg"

// CheckInvite reports what is wrong with a command a person entered, whether a template or a whole command.
func CheckInvite(command string) error {
	bot, text, found := strings.Cut(strings.TrimSpace(command), " ")
	if strings.HasPrefix(bot, "/") {
		return errors.New(slashInviteProblem)
	}
	if !found || strings.TrimSpace(text) == "" || strings.ContainsAny(command, "\r\n\x00") {
		return errors.New("an invite command is the bot's nick, a space and the message")
	}
	if IsChannelName(bot) || strings.ContainsAny(bot, ",$:*?!@\t") {
		return errors.New("an invite command starts with the nick of the bot")
	}
	for {
		_, rest, found := strings.Cut(text, secretPrefix)
		if !found {
			return nil
		}
		name, tail, closed := strings.Cut(rest, "}")
		if !closed || !ValidSecretName(name) {
			return fmt.Errorf("name a secret with lowercase letters, digits and underscores, such as %s", SecretReference("irc_key"))
		}
		text = tail
	}
}

// AddInvite files a command the way it must be stored: as a template when it
// names its secrets, or whole and secret when it does not, because blabbrr
// cannot tell which of its words are keys.
func (c *NetworkConfig) AddInvite(command string, once bool) InviteCommand {
	command = strings.TrimSpace(command)
	if !strings.Contains(command, secretPrefix) {
		return c.AddPrivateInvite(command, once)
	}
	return c.addInvite(command, once)
}

func (c *NetworkConfig) AddPrivateInvite(command string, once bool) InviteCommand {
	invite := c.addInvite("", once)
	c.Secrets.Put(CommandField(invite.ID), command)
	return invite
}

func (c *NetworkConfig) addInvite(template string, once bool) InviteCommand {
	c.LastInviteID++
	invite := InviteCommand{ID: "c" + strconv.FormatUint(c.LastInviteID, 10), Once: once, Template: template}
	c.Invites = append(c.Invites, invite)
	return invite
}

const maxInviteLength = 490

// InviteLines fills in the secrets of every invite command of one kind, in
// order, each as the bot's nick, a space and the message. A command with a
// missing or unreadable value is left out whole, and named in the problems,
// so that no partial message reaches a bot.
func (c NetworkConfig) InviteLines(once bool) (lines, problems []string) {
	batch, problems := c.InviteBatch(once)
	for _, row := range batch {
		lines = append(lines, row.Command)
	}
	return lines, problems
}

type PreparedInvite struct {
	ID      string
	Command string
}

// InviteBatch keeps the saved ID of each line that can actually go out.
func (c NetworkConfig) InviteBatch(once bool) (lines []PreparedInvite, problems []string) {
	for i, invite := range c.Invites {
		if invite.Once != once {
			continue
		}
		command, problem := c.inviteLine(invite)
		if problem != "" {
			problems = append(problems, "Invite command "+strconv.Itoa(i+1)+" was not sent: "+problem+". Open Edit network to fix it.")
			continue
		}
		lines = append(lines, PreparedInvite{ID: invite.ID, Command: command})
	}
	return lines, problems
}

func (c NetworkConfig) inviteLine(invite InviteCommand) (command, problem string) {
	command, problem = c.resolve(invite)
	if problem != "" {
		return "", problem
	}
	command = strings.TrimSpace(command)
	if strings.HasPrefix(command, "/") {
		return "", slashInviteProblem
	}
	if _, text, found := strings.Cut(command, " "); !found || strings.TrimSpace(text) == "" {
		return "", "it needs the bot's nick, a space and the message"
	}
	if strings.ContainsAny(command, "\r\n\x00") || len(command) > maxInviteLength {
		return "", "it does not fit in one IRC message"
	}
	return command, ""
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
	var line strings.Builder
	text := invite.Template
	for {
		part, rest, found := strings.Cut(text, secretPrefix)
		if len(part) > maxInviteLength-line.Len() {
			return "", "it does not fit in one IRC message"
		}
		line.WriteString(part)
		if !found {
			return line.String(), ""
		}
		name, tail, closed := strings.Cut(rest, "}")
		if !closed || !ValidSecretName(name) {
			return "", "it has an invalid key reference"
		}
		value := c.Secrets.InviteSecrets[name]
		switch {
		case !c.Secrets.Readable(InviteSecretField(name)):
			return "", "the saved value of " + name + " cannot be read with the current encryption key"
		case value == "":
			return "", "the value of " + name + " is missing"
		case len(value) > maxInviteLength-line.Len():
			return "", "it does not fit in one IRC message"
		}
		line.WriteString(value)
		text = tail
	}
}

// Sendable reports whether InviteLines includes this command.
func (c NetworkConfig) Sendable(invite InviteCommand) bool {
	_, problem := c.inviteLine(invite)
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
	c.Secrets.InviteSecrets = maps.Clone(c.Secrets.InviteSecrets)
	maps.DeleteFunc(c.Secrets.InviteSecrets, func(name, _ string) bool { return !used[name] })
	c.Secrets.Commands = maps.Clone(c.Secrets.Commands)
	maps.DeleteFunc(c.Secrets.Commands, func(id, _ string) bool { return !whole[id] })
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
