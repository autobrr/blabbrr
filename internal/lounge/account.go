package lounge

import (
	"cmp"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/migrate"
)

var (
	ErrNoHome  = errors.New("lounge: the folder has no The Lounge users")
	ErrNoUser  = errors.New("lounge: The Lounge has no such user")
	ErrAskUser = errors.New("lounge: The Lounge has several users")
)

const (
	saslPlain    = "plain"
	saslExternal = "external"
	queryType    = "query"
	plainPort    = 6667
	securePort   = 6697
)

type savedUser struct {
	Networks []savedNetwork `json:"networks"`
}

type savedNetwork struct {
	UUID               string         `json:"uuid"`
	Name               string         `json:"name"`
	Host               string         `json:"host"`
	Port               int            `json:"port"`
	TLS                bool           `json:"tls"`
	RejectUnauthorized *bool          `json:"rejectUnauthorized"`
	UserDisconnected   bool           `json:"userDisconnected"`
	Password           string         `json:"password"`
	Nick               string         `json:"nick"`
	Username           string         `json:"username"`
	SASL               string         `json:"sasl"`
	SASLAccount        string         `json:"saslAccount"`
	SASLPassword       string         `json:"saslPassword"`
	Commands           []string       `json:"commands"`
	ProxyEnabled       bool           `json:"proxyEnabled"`
	Channels           []savedChannel `json:"channels"`
}

type savedChannel struct {
	Name  string `json:"name"`
	Key   string `json:"key"`
	Muted bool   `json:"muted"`
	Type  string `json:"type"`
}

type network struct {
	uuid    string
	config  domain.NetworkConfig
	queries []savedChannel
	notes   []string
	invalid string
}

func usersIn(root *os.Root, home string) ([]string, error) {
	entries, err := fs.ReadDir(root.FS(), "users")
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("%w: %s", ErrNoHome, home)
	}
	if err != nil {
		return nil, fmt.Errorf("list The Lounge users: %w", err)
	}
	var users []string
	for _, entry := range entries {
		if name, isUser := strings.CutSuffix(entry.Name(), ".json"); isUser && !entry.IsDir() && name != "" {
			users = append(users, name)
		}
	}
	if len(users) == 0 {
		return nil, fmt.Errorf("%w: %s", ErrNoHome, home)
	}
	slices.Sort(users)
	return users, nil
}

type account struct {
	user     string
	networks []network
	log      string
}

func load(home, wanted string) (account, error) {
	root, err := os.OpenRoot(home)
	if errors.Is(err, fs.ErrNotExist) {
		return account{}, fmt.Errorf("%w: %s", ErrNoHome, home)
	}
	if err != nil {
		return account{}, fmt.Errorf("open The Lounge folder: %w", err)
	}
	defer root.Close()
	users, err := usersIn(root, home)
	if err != nil {
		return account{}, err
	}
	switch {
	case wanted != "" && !slices.Contains(users, wanted):
		return account{}, fmt.Errorf("%w: %q (it has %s)", ErrNoUser, wanted, strings.Join(users, ", "))
	case wanted == "" && len(users) > 1:
		return account{}, fmt.Errorf("%w: %s", ErrAskUser, strings.Join(users, ", "))
	}
	loaded := account{user: cmp.Or(wanted, users[0])}
	blob, err := root.ReadFile(path.Join("users", loaded.user+".json"))
	if err != nil {
		return account{}, fmt.Errorf("read The Lounge user %q: %w", loaded.user, err)
	}
	if loaded.networks, err = networksOf(blob); err != nil {
		return account{}, fmt.Errorf("read The Lounge user %q: %w", loaded.user, err)
	}
	log := path.Join("logs", loaded.user+".sqlite3")
	switch _, err := root.Stat(log); {
	case err == nil:
		loaded.log = filepath.Join(home, filepath.FromSlash(log))
	case !errors.Is(err, fs.ErrNotExist):
		return account{}, fmt.Errorf("find The Lounge history: %w", err)
	}
	return loaded, nil
}

func networksOf(blob []byte) ([]network, error) {
	var saved savedUser
	if err := json.Unmarshal(blob, &saved); err != nil {
		return nil, err
	}
	networks := make([]network, 0, len(saved.Networks))
	taken := make(map[string]bool, len(saved.Networks))
	for _, each := range saved.Networks {
		converted := convert(each)
		converted.config.Name = migrate.NumberName(taken, converted.config.Name)
		networks = append(networks, converted)
	}
	return networks, nil
}

func convert(saved savedNetwork) network {
	host, nick := strings.TrimSpace(saved.Host), strings.TrimSpace(saved.Nick)
	name := strings.TrimSpace(saved.Name)
	if name == "" {
		name = host
	}
	converted := network{uuid: saved.UUID, config: domain.NetworkConfig{
		Name:     name,
		TLS:      saved.TLS,
		Nick:     nick,
		Disabled: saved.UserDisconnected,
		Channels: []domain.ChannelConfig{},
		Secrets:  domain.NetworkSecrets{ServerPassword: saved.Password},
	}}
	switch {
	case host == "":
		converted.invalid = "it has no server address"
		return converted
	case nick == "" || strings.ContainsAny(nick, " ,*?!@"):
		converted.invalid = "it has no usable nick"
		return converted
	}
	port := saved.Port
	if port <= 0 {
		port = plainPort
		if saved.TLS {
			port = securePort
		}
	}
	converted.config.Address = net.JoinHostPort(host, strconv.Itoa(port))

	signsIn := saved.SASL == saslPlain && saved.SASLAccount != "" && saved.SASLPassword != ""
	if signsIn {
		converted.config.Account = saved.SASLAccount
		converted.config.Secrets.AccountPassword = saved.SASLPassword
	}
	ran := migrate.OnConnect(saved.Commands)
	if !signsIn && ran.Password != "" {
		converted.config.Account = ran.Account
		converted.config.Secrets.AccountPassword = ran.Password
	}
	for _, invite := range ran.Invites {
		converted.config.AddPrivateInvite(invite, false)
	}

	for _, channel := range saved.Channels {
		name := strings.TrimSpace(channel.Name)
		switch {
		case name == "":
		case channel.Type == queryType || !domain.IsChannelName(name):
			channel.Name = name
			converted.queries = append(converted.queries, channel)
		case slices.ContainsFunc(converted.config.Channels, func(joined domain.ChannelConfig) bool { return domain.Fold(joined.Name) == domain.Fold(name) }):
		default:
			converted.config.Channels = append(converted.config.Channels, domain.ChannelConfig{Name: name, Muted: channel.Muted})
			converted.config.Secrets.Put(domain.ChannelKeyField(name), channel.Key)
		}
	}

	if saved.SASL == saslExternal {
		converted.notes = append(converted.notes, "The Lounge signed in with a client certificate, which blabbrr does not support. Add an account password in the network's settings.")
	}
	if saved.TLS && saved.RejectUnauthorized != nil && !*saved.RejectUnauthorized {
		converted.notes = append(converted.notes, "The Lounge accepted any TLS certificate here. blabbrr checks the certificate, so the connection fails if it is self-signed or expired.")
	}
	if saved.ProxyEnabled {
		converted.notes = append(converted.notes, "The Lounge connected through a proxy. blabbrr connects directly.")
	}
	if saved.Password != "" && saved.Username != "" && !strings.EqualFold(saved.Username, nick) {
		converted.notes = append(converted.notes, fmt.Sprintf("The Lounge signed in with the username %q. blabbrr sends the nick as the username, so a bouncer may refuse the login.", saved.Username))
	}
	if len(ran.Left) > 0 {
		converted.notes = append(converted.notes, fmt.Sprintf("These commands no longer run after connecting: %s. blabbrr only repeats messages to a nick, such as an invite bot.", strings.Join(ran.Left, ", ")))
	}
	return converted
}
