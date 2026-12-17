package presets

import (
	_ "embed"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode"

	"github.com/s0up4200/blabbrr/internal/domain"
)

//go:generate go run ./gen -out presets.json

//go:embed presets.json
var embedded []byte

//go:embed chat.json
var embeddedChat []byte

var ErrInvalid = errors.New("presets: invalid setup")

const (
	FieldNick           = "nick"
	FieldAccount        = "auth.account"
	FieldPassword       = "auth.password"
	FieldInviteCommand  = "invite_command"
	FieldAnnounceInvite = "announce_invite"
	FieldOnceCommand    = "once_command"
	FieldServerPassword = "pass"
	FieldChannelKey     = "channels.password"
)

type Field struct {
	Name     string   `json:"name"`
	Label    string   `json:"label"`
	Help     string   `json:"help,omitempty"`
	Default  string   `json:"default,omitempty"`
	Secret   bool     `json:"secret,omitzero"`
	Required bool     `json:"required,omitzero"`
	Fill     []string `json:"fill,omitempty"`
}

type Preset struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Network  string   `json:"network"`
	Address  string   `json:"address"`
	TLS      bool     `json:"tls"`
	Website  string   `json:"website,omitempty"`
	Fields   []Field  `json:"fields"`
	Announce []string `json:"announce"`
	Bots     []string `json:"bots,omitempty"`
	Chat     []string `json:"chat,omitempty"`
	Checked  string   `json:"checked,omitempty"`
	KeyPage  string   `json:"keyPage,omitempty"`
}

type chatEntry struct {
	Channels []string          `json:"channels"`
	Invite   string            `json:"invite,omitempty"`
	Once     string            `json:"once,omitempty"`
	KeyPage  string            `json:"keyPage,omitempty"`
	Help     map[string]string `json:"help,omitempty"`
	Checked  string            `json:"checked"`
	By       string            `json:"by"`
}

type Catalog struct {
	Source  string   `json:"source"`
	Presets []Preset `json:"presets"`
	Custom  Preset   `json:"custom"`
}

const CustomID = "custom"

var custom = Preset{
	ID:      CustomID,
	Name:    "Another network",
	Network: "Any IRC server",
	TLS:     true,
	Fields: []Field{
		{Name: FieldNick, Label: "Nick", Required: true},
		{Name: FieldAccount, Label: "Account", Help: "Leave it empty when the network has no accounts."},
		{Name: FieldPassword, Label: "Account password", Secret: true},
		{Name: FieldServerPassword, Label: "Server password", Help: "Only a few networks ask for one.", Secret: true},
	},
	Announce: []string{},
}

type Setup struct {
	Name   string
	Values map[string]string
	// Secrets holds the values that the invite commands name as ${secret:name}.
	Secrets      map[string]string
	Channels     []string
	JoinAnnounce bool
}

var load = sync.OnceValues(func() (Catalog, error) {
	var catalog Catalog
	if err := json.Unmarshal(embedded, &catalog); err != nil {
		return Catalog{}, fmt.Errorf("decode embedded presets: %w", err)
	}
	var chat map[string]chatEntry
	if err := json.Unmarshal(embeddedChat, &chat); err != nil {
		return Catalog{}, fmt.Errorf("decode the chat channels of the trackers: %w", err)
	}
	for id, entry := range chat {
		index := slices.IndexFunc(catalog.Presets, func(p Preset) bool { return p.ID == id })
		if index < 0 {
			return Catalog{}, fmt.Errorf("the chat channels name the tracker %q, which is not in the tracker list", id)
		}
		catalog.Presets[index] = catalog.Presets[index].withChat(entry)
	}
	catalog.Custom = custom
	return catalog, nil
})

func (p Preset) withChat(entry chatEntry) Preset {
	p.Chat = entry.Channels
	p.Checked = entry.Checked
	p.KeyPage = entry.KeyPage
	announce := p.field(FieldInviteCommand)
	fields := slices.DeleteFunc(slices.Clone(p.Fields), func(f Field) bool { return f.Name == FieldInviteCommand })
	if entry.Invite != "" {
		fields = append(fields, Field{
			Name:     FieldInviteCommand,
			Label:    "Invite command",
			Help:     fmt.Sprintf("blabbrr sends this to %s after it signs in, so you get into %s.", firstWord(entry.Invite), strings.Join(entry.Channels, ", ")),
			Default:  entry.Invite,
			Secret:   true,
			Required: true,
			Fill:     Placeholders(entry.Invite),
		})
	}
	if entry.Once != "" {
		fields = append(fields, Field{
			Name:    FieldOnceCommand,
			Label:   "Link your nick to " + p.Name,
			Help:    fmt.Sprintf("First time only. blabbrr sends this to %s once, after NickServ signs you in, then forgets the key. Leave it empty if you did this before.", firstWord(entry.Once)),
			Default: entry.Once,
			Secret:  true,
			Fill:    Placeholders(entry.Once),
		})
	}
	if announce.Default != "" {
		announce.Name = FieldAnnounceInvite
		announce.Label = "Invite command for the announce channels"
		announce.Help = fmt.Sprintf("blabbrr sends this to %s only when you join the announce channels.", firstWord(announce.Default))
		announce.Required = false
		fields = append(fields, announce)
	}
	for index, field := range fields {
		if help, found := entry.Help[field.Name]; found {
			fields[index].Help = help
		}
	}
	p.Fields = fields
	return p
}

func firstWord(command string) string {
	for word := range strings.FieldsSeq(command) {
		return word
	}
	return ""
}

func All() (Catalog, error) {
	return load()
}

func Find(id string) (Preset, error) {
	catalog, err := load()
	if err != nil {
		return Preset{}, err
	}
	if id == CustomID {
		return catalog.Custom, nil
	}
	index := slices.IndexFunc(catalog.Presets, func(p Preset) bool { return p.ID == id })
	if index < 0 {
		return Preset{}, fmt.Errorf("%w: no preset %q", ErrInvalid, id)
	}
	return catalog.Presets[index], nil
}

func (p Preset) Plan(setup Setup) (domain.NetworkConfig, error) {
	values := make(map[string]string, len(setup.Values))
	for name, value := range setup.Values {
		values[name] = strings.TrimSpace(value)
	}
	for _, field := range p.Fields {
		if field.Required && values[field.Name] == "" {
			return domain.NetworkConfig{}, fmt.Errorf("%w: %s is required", ErrInvalid, field.Label)
		}
	}
	if values[FieldNick] == "" {
		return domain.NetworkConfig{}, fmt.Errorf("%w: a nick is required", ErrInvalid)
	}
	host, err := serverHost(p.Address)
	if err != nil {
		return domain.NetworkConfig{}, err
	}
	name := p.Name
	if p.ID == CustomID {
		name = host
		if strings.TrimSpace(setup.Name) != "" {
			typed, ok := domain.CleanNetworkName(setup.Name)
			if !ok {
				return domain.NetworkConfig{}, fmt.Errorf("%w: keep the network's name on one line, within 64 characters", ErrInvalid)
			}
			name = typed
		}
	}
	config := domain.NetworkConfig{
		Name:    name,
		Address: strings.TrimSpace(p.Address),
		TLS:     p.TLS,
		Nick:    values[FieldNick],
		Account: values[FieldAccount],
		Secrets: domain.NetworkSecrets{
			ServerPassword:  values[FieldServerPassword],
			AccountPassword: values[FieldPassword],
			ChannelKeys:     map[string]string{},
		},
	}
	for _, name := range setup.Channels {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		if !domain.IsChannelName(name) {
			return domain.NetworkConfig{}, fmt.Errorf("%w: %q is not a channel name", ErrInvalid, name)
		}
		config.Channels = appendChannel(config.Channels, domain.ChannelConfig{Name: name})
	}
	if setup.JoinAnnounce {
		for _, name := range p.Announce {
			config.Channels = appendChannel(config.Channels, domain.ChannelConfig{Name: name, Muted: true})
		}
	}
	if key := values[FieldChannelKey]; key != "" {
		for _, channel := range config.Channels {
			config.Secrets.ChannelKeys[channel.Name] = key
		}
	}
	commands, err := p.inviteCommands(values[FieldInviteCommand], config.Channels)
	if err != nil {
		return domain.NetworkConfig{}, err
	}
	if announce := p.field(FieldAnnounceInvite); setup.JoinAnnounce && announce.Default != "" {
		command := values[FieldAnnounceInvite]
		if command == "" {
			return domain.NetworkConfig{}, fmt.Errorf("%w: the announce channels need their invite command", ErrInvalid)
		}
		if err := unfilled(announce.Default, command); err != nil {
			return domain.NetworkConfig{}, err
		}
		commands = append(commands, command)
	}
	for name, value := range setup.Secrets {
		if !domain.ValidSecretName(name) || strings.ContainsAny(value, "\r\n\x00") {
			return domain.NetworkConfig{}, fmt.Errorf("%w: check the values of the invite command", ErrInvalid)
		}
		config.Secrets.Put(domain.InviteSecretField(name), strings.TrimSpace(value))
	}
	for _, command := range commands {
		if err := addInvite(&config, command, false); err != nil {
			return domain.NetworkConfig{}, err
		}
	}
	if once := values[FieldOnceCommand]; once != "" {
		if err := unfilled(p.field(FieldOnceCommand).Default, once); err != nil {
			return domain.NetworkConfig{}, err
		}
		if err := addInvite(&config, once, true); err != nil {
			return domain.NetworkConfig{}, err
		}
	}
	config.PruneInvites()
	return config, nil
}

func addInvite(config *domain.NetworkConfig, command string, once bool) error {
	if err := domain.CheckInvite(command); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	for _, name := range domain.SecretReferences(command) {
		if config.Secrets.InviteSecrets[name] == "" {
			return fmt.Errorf("%w: the invite command needs a value for %s", ErrInvalid, name)
		}
	}
	config.AddInvite(command, once)
	return nil
}

func serverHost(address string) (string, error) {
	host, port, err := net.SplitHostPort(strings.TrimSpace(address))
	if err == nil && host != "" {
		if number, err := strconv.ParseUint(port, 10, 16); err == nil && number > 0 {
			return host, nil
		}
	}
	return "", fmt.Errorf("%w: the server needs a host and a port, such as irc.example.net:6697", ErrInvalid)
}

func (p Preset) inviteCommands(command string, channels []domain.ChannelConfig) ([]string, error) {
	if command == "" {
		return nil, nil
	}
	if err := unfilled(p.field(FieldInviteCommand).Default, command); err != nil {
		return nil, err
	}
	announceToken := ""
	for token := range strings.FieldsSeq(command) {
		if slices.ContainsFunc(p.Announce, func(name string) bool { return strings.EqualFold(name, token) }) {
			announceToken = token
		}
	}
	if announceToken == "" || len(channels) == 0 {
		return []string{command}, nil
	}
	commands := make([]string, 0, len(channels))
	for _, channel := range channels {
		fields := strings.Fields(command)
		for index, token := range fields {
			if token == announceToken {
				fields[index] = channel.Name
			}
		}
		commands = append(commands, strings.Join(fields, " "))
	}
	return commands, nil
}

func unfilled(template, command string) error {
	for placeholder := range strings.FieldsSeq(template) {
		if isPlaceholder(placeholder) && slices.Contains(strings.Fields(command), placeholder) {
			return fmt.Errorf("%w: replace %s in the invite command with your own value", ErrInvalid, placeholder)
		}
	}
	return nil
}

func (p Preset) field(name string) Field {
	index := slices.IndexFunc(p.Fields, func(f Field) bool { return f.Name == name })
	if index < 0 {
		return Field{}
	}
	return p.Fields[index]
}

func Placeholders(template string) []string {
	var found []string
	for token := range strings.FieldsSeq(template) {
		if isPlaceholder(token) && !slices.Contains(found, token) {
			found = append(found, token)
		}
	}
	return found
}

func isPlaceholder(token string) bool {
	if len(token) < 3 {
		return false
	}
	for _, char := range token {
		if char < 'A' || char > 'Z' {
			return false
		}
	}
	return slices.Contains([]string{"USERNAME", "IRCKEY", "INVITEKEY", "PASSKEY", "PID", "SITEUSERNAME"}, token)
}

func appendChannel(channels []domain.ChannelConfig, channel domain.ChannelConfig) []domain.ChannelConfig {
	if slices.ContainsFunc(channels, func(c domain.ChannelConfig) bool { return domain.Fold(c.Name) == domain.Fold(channel.Name) }) {
		return channels
	}
	return append(channels, channel)
}

func InviteTemplates(name, server string) []string {
	host := bareHost(server)
	catalog, err := load()
	if err != nil || host == "" {
		return nil
	}
	matches := []Preset{}
	for _, p := range catalog.Presets {
		if bareHost(p.Address) == host {
			matches = append(matches, p)
		}
	}
	if len(matches) > 1 {
		called := folded(name)
		matches = slices.DeleteFunc(matches, func(p Preset) bool { return called == "" || (called != folded(p.ID) && called != folded(p.Name)) })
	}
	if len(matches) != 1 {
		return nil
	}
	var invites []string
	for _, f := range matches[0].Fields {
		if (f.Name == FieldInviteCommand || f.Name == FieldAnnounceInvite) && f.Default != "" {
			invites = append(invites, f.Default)
		}
	}
	return invites
}

func Website(name, server string) string {
	host := bareHost(server)
	catalog, err := load()
	if err != nil || host == "" {
		return host
	}
	var here []Preset
	for _, preset := range catalog.Presets {
		if bareHost(preset.Address) == host {
			here = append(here, preset)
		}
	}
	called := folded(name)
	for _, preset := range here {
		if called != "" && preset.Website != "" && (called == folded(preset.ID) || called == folded(preset.Name)) {
			return preset.Website
		}
	}
	var sites []string
	for _, preset := range here {
		if called != "" && strings.HasPrefix(folded(preset.Network), called) {
			return host
		}
		if preset.Website != "" && !slices.Contains(sites, preset.Website) {
			sites = append(sites, preset.Website)
		}
	}
	switch {
	case len(here) == 0:
		return host
	case len(sites) == 1:
		return sites[0]
	default:
		return ""
	}
}

func bareHost(address string) string {
	address = strings.TrimSpace(address)
	if host, _, err := net.SplitHostPort(address); err == nil {
		address = host
	}
	return strings.ToLower(strings.Trim(address, ".[]"))
}

func folded(name string) string {
	return strings.Map(func(char rune) rune {
		if unicode.IsLetter(char) || unicode.IsDigit(char) {
			return unicode.ToLower(char)
		}
		return -1
	}, name)
}
