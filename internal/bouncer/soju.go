package bouncer

import (
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/ircconn"
)

const sojuClient = "blabbrr"

type SojuLogin struct {
	pins          string
	allowOutdated bool
	Address       string
	TLS           bool
	Username      string
	Password      string
}

type SojuNetwork struct {
	ID     string `json:"id"`
	Direct bool   `json:"direct,omitzero"`
	Name   string `json:"name"`
	Host   string `json:"host"`
	Nick   string `json:"nick"`
	State  string `json:"state"`
	Added  bool   `json:"added"`

	Network domain.NetworkID `json:"network,omitzero"`
	History SojuHistory      `json:"history,omitzero"`
}

type SojuHistory string

const (
	SojuHistoryAvailable SojuHistory = "available"
	SojuHistoryOffline   SojuHistory = "offline"
	SojuHistoryMemory    SojuHistory = "memory"
)

const upgradeSoju = "Upgrade soju to 0.6.0 or newer before importing or moving networks. Existing connections will keep working."

var errSojuOutdated = fmt.Errorf("%w: %s", ErrInvalid, upgradeSoju)

func (b *Bouncer) requireLiveSoju(running *network) error {
	b.mu.RLock()
	session := running.session
	b.mu.RUnlock()
	if session != nil && session.OutdatedSoju() {
		return errSojuOutdated
	}
	return nil
}

func (b *Bouncer) SojuNetworks(ctx context.Context, login SojuLogin) ([]SojuNetwork, error) {
	found, err := listSoju(ctx, login, "")
	if err != nil {
		return nil, err
	}
	taken := b.sojuTaken()
	networks := make([]SojuNetwork, 0, len(found))
	for _, upstream := range found {
		moved := taken.moved[sojuOrigin(login, upstream.ID)]
		added := taken.accounts[strings.ToLower(sojuAccount(login.Username, upstream.Name))]
		var old SojuHistory
		if added != 0 && !moved {
			if old, err = b.sojuHistory(ctx, added); err != nil {
				return nil, err
			}
		}
		networks = append(networks, SojuNetwork{
			ID: upstream.ID, Direct: moved,
			Name:  upstream.Name,
			Host:  hostOf(upstream),
			Nick:  upstream.Nick,
			State: upstream.State,
			Added: moved || added != 0,

			Network: added,
			History: old,
		})
	}
	return networks, nil
}

func (b *Bouncer) sojuHistory(ctx context.Context, network domain.NetworkID) (SojuHistory, error) {
	switch _, err := b.reader.Backfill(ctx, network); {
	case errors.Is(err, history.ErrNothingReserved):
		return SojuHistoryOffline, nil
	case err != nil:
		return "", err
	}
	return SojuHistoryAvailable, nil
}

func (b *Bouncer) ImportSoju(ctx context.Context, login SojuLogin, names []string, old bool) ([]domain.NetworkStatus, error) {
	if len(names) == 0 {
		return nil, fmt.Errorf("%w: pick at least one network to import", ErrInvalid)
	}
	found, err := listSoju(ctx, login, "")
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
		if taken.moved[sojuOrigin(login, upstream.ID)] || taken.accounts[strings.ToLower(sojuAccount(login.Username, upstream.Name))] != 0 {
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
		if old {
			if _, err := b.BringOldMessages(ctx, status.ID); err != nil {
				return statuses, err
			}
		}
	}
	return statuses, nil
}

func sojuOrigin(login SojuLogin, network string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(login.Address))+"\x00"+strings.TrimSpace(login.Username)+"\x00"+network)))
}

type sojuTaken struct {
	moved    map[string]bool
	accounts map[string]domain.NetworkID
	names    map[string]bool
}

func (b *Bouncer) sojuTaken() sojuTaken {
	b.mu.RLock()
	defer b.mu.RUnlock()
	taken := sojuTaken{moved: make(map[string]bool), accounts: make(map[string]domain.NetworkID, len(b.networks)), names: make(map[string]bool, len(b.networks))}
	for _, running := range b.networks {
		if running.config.FromSoju != "" {
			taken.moved[running.config.FromSoju] = true
		}
		bound, _, _ := strings.Cut(running.config.Account, "@")
		if strings.Contains(bound, "/") {
			taken.accounts[strings.ToLower(bound)] = running.id
		}
		taken.names[strings.ToLower(running.config.Name)] = true
	}
	return taken
}

func sojuConfig(login SojuLogin, upstream ircconn.BouncerNetwork, names map[string]bool) domain.NetworkConfig {
	name := upstream.Name
	for i := 1; names[strings.ToLower(name)]; i++ {
		name = upstream.Name + " (soju)"
		if i > 1 {
			name = fmt.Sprintf("%s (soju %d)", upstream.Name, i)
		}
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

func listSoju(ctx context.Context, login SojuLogin, channelNetwork string) ([]ircconn.BouncerNetwork, error) {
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
	found, err := ircconn.ListBouncerNetworks(ctx, ircconn.BouncerLogin{Pins: strings.Fields(login.pins), ChannelNetwork: channelNetwork, Address: login.Address, TLS: login.TLS, Username: login.Username, Password: login.Password, AllowOutdated: login.allowOutdated})
	if err == nil {
		return found, nil
	}
	if dial, failed := errors.AsType[*net.OpError](err); failed {
		return nil, fmt.Errorf("%w: blabbrr could not reach %s: %w", ErrInvalid, login.Address, dial.Err)
	}
	switch {
	case errors.Is(err, ircconn.ErrSojuOutdated):
		return nil, errSojuOutdated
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
