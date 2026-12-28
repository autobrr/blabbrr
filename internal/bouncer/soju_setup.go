package bouncer

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/ircconn"
)

const (
	sojuLookups    = 4
	sojuLookupWait = 20 * time.Second
)

type SojuOffer struct {
	Soju    string `json:"soju"`
	State   string `json:"state"`
	Direct  bool   `json:"direct,omitzero"`
	Through string `json:"through,omitzero"`
	MovePlan
	upstream ircconn.BouncerNetwork
}

type SojuChoice struct {
	Soju string `json:"soju"`
	MoveRequest
}

type sojuUse struct {
	direct    *network
	same      []*network
	elsewhere *network
}

func (b *Bouncer) useOf(login SojuLogin, upstream ircconn.BouncerNetwork) sojuUse {
	var use sojuUse
	b.mu.RLock()
	defer b.mu.RUnlock()
	for _, running := range b.networks {
		config := running.config
		_, _, soju := sojuBinding(config)
		account, _, _ := strings.Cut(config.Account, "@")
		username, _, _ := strings.Cut(account, "/")
		switch {
		case config.FromSoju == sojuOrigin(login, upstream.ID):
			use.direct = running
		case !strings.EqualFold(account, sojuAccount(login.Username, upstream.Name)):
		case soju && username == login.Username && strings.EqualFold(config.Address, login.Address):
			use.same = append(use.same, running)
		default:
			use.elsewhere = running
		}
	}
	slices.SortFunc(use.same, func(a, b *network) int { return cmp.Compare(a.id, b.id) })
	return use
}

func (l SojuLogin) trimmed() SojuLogin {
	l.Address, l.Username = strings.TrimSpace(l.Address), strings.TrimSpace(l.Username)
	return l
}

func (b *Bouncer) offersOf(login SojuLogin, upstream ircconn.BouncerNetwork) []SojuOffer {
	use := b.useOf(login, upstream)
	offer := func(id domain.NetworkID, name string) SojuOffer {
		return SojuOffer{Soju: upstream.ID, State: upstream.State, MovePlan: planFor(upstream, id, name), upstream: upstream}
	}
	added := func(running *network) SojuOffer { return offer(running.id, b.configOf(running).Name) }
	switch {
	case use.direct != nil:
		direct := added(use.direct)
		direct.Direct = true
		return []SojuOffer{direct}
	case len(use.same) > 0:
		offers := make([]SojuOffer, 0, len(use.same))
		for _, running := range use.same {
			offers = append(offers, added(running))
		}
		return offers
	case use.elsewhere != nil:
		elsewhere := added(use.elsewhere)
		elsewhere.Through = b.configOf(use.elsewhere).Address
		return []SojuOffer{elsewhere}
	}
	return []SojuOffer{offer(0, upstream.Name)}
}

func (b *Bouncer) PreviewSoju(ctx context.Context, login SojuLogin) ([]SojuOffer, error) {
	login = login.trimmed()
	found, err := listSoju(ctx, login, "")
	if err != nil {
		return nil, err
	}
	moves, err := b.reader.SojuMoves(ctx)
	if err != nil {
		return nil, err
	}
	offers := make([]SojuOffer, 0, len(found))
	for _, upstream := range found {
		offers = append(offers, b.offersOf(login, upstream)...)
	}
	asking, cancel := context.WithTimeoutCause(ctx, sojuLookupWait, ircconn.ErrNoAnswer)
	defer cancel()
	var lookups errgroup.Group
	defer func() { _ = lookups.Wait() }()
	lookups.SetLimit(sojuLookups)
	for i := range offers {
		offer := &offers[i]
		busy := slices.ContainsFunc(moves, func(move history.MoveRecord) bool { return move.Network == offer.Network && move.State.Active() })
		if offer.Direct || offer.Through != "" || busy {
			continue
		}
		saved, err := b.savedFor(ctx, offer)
		if err != nil {
			return nil, err
		}
		lookups.Go(func() error {
			if err := offer.askSoju(asking, login.boundTo(offer.upstream), saved); err != nil {
				b.log.Warn().Err(err).Str("network", offer.Name).Msg("could not look up a network in soju")
			}
			return nil
		})
	}
	return offers, errors.Join(lookups.Wait(), ctx.Err())
}

func (b *Bouncer) savedFor(ctx context.Context, offer *SojuOffer) (saved []history.SavedChannel, err error) {
	if offer.Network == 0 {
		offer.History = SojuHistoryAvailable
		return nil, nil
	}
	if offer.History, err = b.sojuHistory(ctx, offer.Network); err != nil {
		return nil, err
	}
	return b.reader.SavedChannels(ctx, offer.Network)
}

func (l SojuLogin) boundTo(upstream ircconn.BouncerNetwork) ircconn.HistoryLogin {
	return ircconn.HistoryLogin{
		Address: l.Address, TLS: l.TLS, Password: l.Password, Nick: upstream.Nick, Network: upstream.Name,
		Account: sojuAccount(l.Username, upstream.Name) + "@" + sojuMoveClient,
	}
}

func ofNetwork(name string, err error) error {
	if reason, invalid := strings.CutPrefix(err.Error(), ErrInvalid.Error()+": "); invalid && errors.Is(err, ErrInvalid) {
		return fmt.Errorf("%w: %s: %s", ErrInvalid, name, reason)
	}
	return err
}

func (b *Bouncer) MoveFromSoju(ctx context.Context, login SojuLogin, choices []SojuChoice) ([]domain.SojuMove, error) {
	if len(choices) == 0 {
		return nil, fmt.Errorf("%w: pick at least one network to move", ErrInvalid)
	}
	login = login.trimmed()
	found, err := listSoju(ctx, login, "")
	if err != nil {
		return nil, err
	}
	upstreams := make([]ircconn.BouncerNetwork, 0, len(choices))
	plans := make([]history.MovePlan, 0, len(choices))
	for i, choice := range choices {
		at := slices.IndexFunc(found, func(upstream ircconn.BouncerNetwork) bool { return upstream.ID == choice.Soju })
		if at < 0 || slices.ContainsFunc(choices[:i], func(earlier SojuChoice) bool {
			return earlier.Soju == choice.Soju && earlier.Network == choice.Network
		}) {
			return nil, errFindAgain
		}
		plan, err := choice.plan()
		if err != nil {
			return nil, ofNetwork(found[at].Name, err)
		}
		upstreams, plans = append(upstreams, found[at]), append(plans, plan)
	}
	moves, err := b.moveStep(ctx, func(ctx context.Context) ([]domain.SojuMove, error) {
		names := b.sojuTaken().names
		requests := make([]history.SojuMoveRequest, 0, len(choices))
		for i, choice := range choices {
			upstream := upstreams[i]
			current := b.offersOf(login, upstream)
			at := slices.IndexFunc(current, func(offer SojuOffer) bool {
				return offer.Network == choice.Network && !offer.Direct && offer.Through == ""
			})
			if at < 0 {
				return nil, ofNetwork(upstream.Name, errFindAgain)
			}
			var config, add domain.NetworkConfig
			if running, err := b.running(choice.Network); err == nil {
				config = b.configOf(running)
			} else {
				add = sojuConfig(login, upstream, names)
				config = add
			}
			request, err := moveOf(config, plans[i])
			if err != nil {
				return nil, ofNetwork(upstream.Name, err)
			}
			request.Network, request.Add = choice.Network, add
			requests = append(requests, request)
		}
		return b.queueMoves(ctx, requests...)
	})
	if err != nil {
		return nil, err
	}
	b.wakeSoju()
	return moves, nil
}

var errFindAgain = fmt.Errorf("%w: soju or blabbrr changed meanwhile. Find the networks again", ErrInvalid)
