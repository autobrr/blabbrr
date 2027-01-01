package quassel

import (
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/s0up4200/blabbrr/internal/backlog"
	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/migrate"
)

const (
	plainPort  = 6667
	securePort = 6697
)

type network struct {
	config  domain.NetworkConfig
	rooms   []backlog.QuasselRoom
	notes   []string
	invalid string
}

func convert(saved backlog.QuasselNetwork) network {
	converted := network{rooms: saved.Rooms, config: domain.NetworkConfig{
		Name:     strings.TrimSpace(saved.Name),
		Nick:     strings.TrimSpace(saved.Nick),
		Disabled: !saved.Connected,
		Channels: []domain.ChannelConfig{},
	}}
	c := &converted.config
	if len(saved.Servers) == 0 || strings.TrimSpace(saved.Servers[0].Host) == "" {
		converted.invalid = "it has no server address"
		return converted
	}
	if c.Nick == "" || strings.ContainsAny(c.Nick, ",:*?!@") || !plain(c.Nick) {
		converted.invalid = "its identity has no usable nick"
		return converted
	}
	server := saved.Servers[0]
	c.Disabled = c.Disabled || slices.ContainsFunc(saved.Servers, usesProxy)
	c.Address, c.TLS, c.Secrets.ServerPassword = address(server), server.TLS, server.Password
	if c.Name == "" {
		c.Name = strings.TrimSpace(server.Host)
	}
	if ident := strings.TrimSpace(saved.Ident); len(ident) <= 128 && !strings.ContainsAny(ident, ":!@") && plain(ident) {
		c.Username = ident
	}
	if realname := strings.TrimSpace(saved.Realname); len(realname) <= 256 && !strings.ContainsAny(realname, "\r\n\x00") {
		c.Realname = realname
	}
	joined, perform := joins(saved.Perform)
	commands := migrate.OnConnect(perform)
	converted.signIn(saved, commands)
	for _, invite := range commands.Invites {
		c.AddPrivateInvite(invite, false)
	}
	for _, room := range saved.Rooms {
		if room.Joined && room.Kind == domain.BufferChannel {
			converted.join(room.Name, room.Key)
		}
	}
	for _, channel := range joined {
		converted.join(channel.name, channel.key)
	}
	converted.explain(saved, joined, commands.Left)
	return converted
}

func usesProxy(server backlog.QuasselServer) bool { return server.Proxy }

func address(server backlog.QuasselServer) string {
	port := server.Port
	if port <= 0 || port > 65535 {
		port = plainPort
		if server.TLS {
			port = securePort
		}
	}
	return net.JoinHostPort(strings.TrimSpace(server.Host), strconv.Itoa(port))
}

func plain(word string) bool {
	return !strings.ContainsFunc(word, func(letter rune) bool { return unicode.IsSpace(letter) || unicode.IsControl(letter) })
}

func (n *network) signIn(saved backlog.QuasselNetwork, commands migrate.Commands) {
	c := &n.config
	identifies := saved.IdentifyService != "" && saved.IdentifyPassword != ""
	nickServ := strings.EqualFold(saved.IdentifyService, "NickServ")
	switch {
	case saved.SASL && saved.SASLAccount != "" && saved.SASLPassword != "":
		c.Account, c.Secrets.AccountPassword = saved.SASLAccount, saved.SASLPassword
	case identifies && nickServ:
		c.Secrets.AccountPassword = saved.IdentifyPassword
	default:
		c.Account, c.Secrets.AccountPassword = commands.Account, commands.Password
	}
	if identifies && !nickServ && plain(saved.IdentifyService) {
		c.AddPrivateInvite(saved.IdentifyService+" IDENTIFY "+saved.IdentifyPassword, false)
	}
}

func (n *network) join(name, key string) {
	if !domain.IsChannelName(name) || strings.Contains(name, ",") || !plain(name) {
		return
	}
	folded := domain.Fold(name)
	if i := slices.IndexFunc(n.config.Channels, func(channel domain.ChannelConfig) bool { return domain.Fold(channel.Name) == folded }); i >= 0 {
		if known := n.config.Channels[i].Name; strings.EqualFold(known, name) && n.config.Secrets.ChannelKeys[known] == "" {
			n.config.Secrets.Put(domain.ChannelKeyField(known), key)
		}
		return
	}
	n.config.Channels = append(n.config.Channels, domain.ChannelConfig{Name: name})
	n.config.Secrets.Put(domain.ChannelKeyField(name), key)
}

func (n *network) explain(saved backlog.QuasselNetwork, joined []joinedChannel, left []string) {
	server := saved.Servers[0]
	note := func(text string) { n.notes = append(n.notes, text) }
	if saved.Certificate && (server.TLS || saved.SASL) {
		text := "Quassel presented a client certificate, which blabbrr does not support."
		if n.config.Secrets.AccountPassword == "" {
			text += " Add an account password in the network's settings."
		}
		note(text)
	}
	if server.TLS && !server.VerifyCert {
		note("Quassel accepted any TLS certificate here. blabbrr checks the certificate, so the connection fails if it is self-signed or expired.")
	}
	if slices.ContainsFunc(saved.Servers, usesProxy) {
		note("Quassel connected through a proxy, which blabbrr does not support. This network stays disconnected, because blabbrr would connect directly and show your IP address.")
	}
	if len(saved.Servers) > 1 {
		others := make([]string, 0, len(saved.Servers)-1)
		for _, other := range saved.Servers[1:] {
			others = append(others, address(other))
		}
		note(fmt.Sprintf("blabbrr uses one server per network, %s. Left out: %s.", n.config.Address, strings.Join(others, ", ")))
	}
	if slices.ContainsFunc(saved.Rooms, func(room backlog.QuasselRoom) bool { return room.Encrypted }) {
		note("Quassel encrypted some conversations with a Blowfish key. blabbrr cannot read or send those messages.")
	}
	for _, names := range sharedNames(saved.Rooms, joined) {
		note(fmt.Sprintf("blabbrr treats %s as the same name, so their messages are in one conversation.", strings.Join(names, " and ")))
	}
	if len(left) > 0 {
		note(fmt.Sprintf("These commands no longer run after connecting: %s. Edit the network to add the ones that On connect supports.", strings.Join(left, ", ")))
	}
}

func sharedNames(rooms []backlog.QuasselRoom, joined []joinedChannel) [][]string {
	var names []string
	for _, room := range rooms {
		if room.Kind != "" {
			names = append(names, room.Name)
		}
	}
	for _, channel := range joined {
		names = append(names, channel.name)
	}
	seen := make(map[string]bool, len(names))
	groups := make(map[string][]string, len(names))
	var order []string
	for _, name := range names {
		lower, folded := strings.ToLower(name), domain.Fold(name)
		if folded == "" || seen[lower] || !plain(name) {
			continue
		}
		seen[lower] = true
		if groups[folded] = append(groups[folded], name); len(groups[folded]) == 2 {
			order = append(order, folded)
		}
	}
	shared := make([][]string, 0, len(order))
	for _, folded := range order {
		shared = append(shared, groups[folded])
	}
	return shared
}

type joinedChannel struct{ name, key string }

func joins(perform []string) (channels []joinedChannel, rest []string) {
	for _, line := range perform {
		words := strings.Fields(line)
		if len(words) < 2 || !strings.EqualFold(words[0], "/join") && !strings.EqualFold(words[0], "/j") {
			rest = append(rest, line)
			continue
		}
		var keys []string
		if len(words) > 2 {
			keys = strings.Split(words[2], ",")
		}
		for i, name := range strings.Split(words[1], ",") {
			channel := joinedChannel{name: name}
			if name != "" && !domain.IsChannelName(name) {
				channel.name = "#" + name
			}
			if i < len(keys) {
				channel.key = keys[i]
			}
			channels = append(channels, channel)
		}
	}
	return channels, rest
}
