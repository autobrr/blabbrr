package bouncer

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/ircconn"
)

const sojuClient = "blabbrr"

type SojuLogin struct {
	Address  string
	TLS      bool
	Username string
	Password string
}

type SojuNetwork struct {
	Name  string `json:"name"`
	Host  string `json:"host"`
	Nick  string `json:"nick"`
	State string `json:"state"`
	Added bool   `json:"added"`
}

func (b *Bouncer) SojuNetworks(ctx context.Context, login SojuLogin) ([]SojuNetwork, error) {
	found, err := listSoju(ctx, login)
	if err != nil {
		return nil, err
	}
	taken := b.sojuTaken()
	networks := make([]SojuNetwork, 0, len(found))
	for _, upstream := range found {
		networks = append(networks, SojuNetwork{
			Name:  upstream.Name,
			Host:  hostOf(upstream),
			Nick:  upstream.Nick,
			State: upstream.State,
			Added: taken.accounts[strings.ToLower(sojuAccount(login.Username, upstream.Name))],
		})
	}
	return networks, nil
}

func (b *Bouncer) ImportSoju(ctx context.Context, login SojuLogin, names []string) ([]domain.NetworkStatus, error) {
	if len(names) == 0 {
		return nil, fmt.Errorf("%w: pick at least one network to import", ErrInvalid)
	}
	found, err := listSoju(ctx, login)
	if err != nil {
		return nil, err
	}
	byName := make(map[string]ircconn.BouncerNetwork, len(found))
	for _, upstream := range found {
		byName[strings.ToLower(upstream.Name)] = upstream
	}
	taken := b.sojuTaken()
	configs := make([]domain.NetworkConfig, 0, len(names))
	for _, name := range names {
		upstream, known := byName[strings.ToLower(name)]
		if !known {
			return nil, fmt.Errorf("%w: soju has no network named %q", ErrInvalid, name)
		}
		if taken.accounts[strings.ToLower(sojuAccount(login.Username, upstream.Name))] {
			continue
		}
		configs = append(configs, sojuConfig(login, upstream, taken.names))
	}
	statuses := make([]domain.NetworkStatus, 0, len(configs))
	for _, config := range configs {
		status, err := b.AddNetwork(ctx, config)
		if err != nil {
			return statuses, err
		}
		statuses = append(statuses, status)
	}
	return statuses, nil
}

type sojuTaken struct {
	accounts map[string]bool
	names    map[string]bool
}

func (b *Bouncer) sojuTaken() sojuTaken {
	b.mu.RLock()
	defer b.mu.RUnlock()
	taken := sojuTaken{accounts: make(map[string]bool, len(b.networks)), names: make(map[string]bool, len(b.networks))}
	for _, running := range b.networks {
		bound, _, _ := strings.Cut(running.config.Account, "@")
		if strings.Contains(bound, "/") {
			taken.accounts[strings.ToLower(bound)] = true
		}
		taken.names[strings.ToLower(running.config.Name)] = true
	}
	return taken
}

func sojuConfig(login SojuLogin, upstream ircconn.BouncerNetwork, names map[string]bool) domain.NetworkConfig {
	name := upstream.Name
	if names[strings.ToLower(name)] {
		name += " (soju)"
	}
	names[strings.ToLower(name)] = true
	return domain.NetworkConfig{
		Name:     name,
		Address:  login.Address,
		TLS:      login.TLS,
		Nick:     cmp.Or(upstream.Nick, login.Username),
		Account:  sojuAccount(login.Username, upstream.Name) + "@" + sojuClient,
		Upstream: upstream.Host,
		Secrets:  domain.NetworkSecrets{AccountPassword: login.Password},
	}
}

func sojuAccount(username, network string) string {
	return username + "/" + network
}

func hostOf(upstream ircconn.BouncerNetwork) string {
	if upstream.Port == 0 {
		return upstream.Host
	}
	return net.JoinHostPort(upstream.Host, strconv.Itoa(upstream.Port))
}

func listSoju(ctx context.Context, login SojuLogin) ([]ircconn.BouncerNetwork, error) {
	login.Address, login.Username = strings.TrimSpace(login.Address), strings.TrimSpace(login.Username)
	if _, port, err := net.SplitHostPort(login.Address); err != nil || port == "" {
		return nil, fmt.Errorf("%w: write the server as an address and a port, like soju.example.org:6697", ErrInvalid)
	}
	if login.Username == "" || strings.ContainsAny(login.Username, "/@ ") {
		return nil, fmt.Errorf("%w: write the soju username alone, without a network or a client after it", ErrInvalid)
	}
	if login.Password == "" {
		return nil, fmt.Errorf("%w: soju needs the password of that user", ErrInvalid)
	}
	found, err := ircconn.ListBouncerNetworks(ctx, ircconn.BouncerLogin{Address: login.Address, TLS: login.TLS, Username: login.Username, Password: login.Password})
	if err == nil {
		return found, nil
	}
	if dial, failed := errors.AsType[*net.OpError](err); failed {
		return nil, fmt.Errorf("%w: blabbrr could not reach %s: %w", ErrInvalid, login.Address, dial.Err)
	}
	switch {
	case errors.Is(err, ircconn.ErrLoginRefused):
		return nil, fmt.Errorf("%w: soju did not accept that username and password", ErrInvalid)
	case errors.Is(err, ircconn.ErrNotABouncer):
		return nil, fmt.Errorf("%w: that server is not soju, or it does not share its list of networks", ErrInvalid)
	case errors.Is(err, ircconn.ErrNotTLS):
		return nil, fmt.Errorf("%w: that port does not use TLS. Turn TLS off, or use the TLS port of soju", ErrInvalid)
	case errors.Is(err, ircconn.ErrNoAnswer):
		return nil, fmt.Errorf("%w: soju did not answer in time. Check the port, and whether that port uses TLS", ErrInvalid)
	}
	return nil, err
}
