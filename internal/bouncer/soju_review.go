package bouncer

import (
	"cmp"
	"context"
	"crypto/rand"
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/ircconn"
)

type SojuReview struct {
	Token    string       `json:"token"`
	Name     string       `json:"name"`
	Address  string       `json:"address"`
	TLS      bool         `json:"tls"`
	Nick     string       `json:"nick"`
	Username string       `json:"username"`
	Realname string       `json:"realname"`
	Complete bool         `json:"complete"`
	Targets  []SojuTarget `json:"targets"`
}

type SojuTarget struct {
	ID       domain.NetworkID `json:"id"`
	Name     string           `json:"name"`
	Channels []SojuRoom       `json:"channels"`
}

type SojuRoom struct {
	Name     string `json:"name"`
	State    string `json:"state"`
	Detached bool   `json:"detached"`
	Hidden   bool   `json:"hidden"`
	Join     bool   `json:"join"`
}

type moveReview struct {
	token, origin, address, username, name, destination string
	tls                                                 bool
	expires                                             time.Time
	targets                                             map[domain.NetworkID]uint64
}

func (b *Bouncer) ReviewSoju(ctx context.Context, login SojuLogin, id, name string) (SojuReview, error) {
	if id == "" || strings.TrimSpace(name) == "" {
		return SojuReview{}, fmt.Errorf("%w: choose a network in soju", ErrInvalid)
	}
	login.Address, login.Username = strings.TrimSpace(login.Address), strings.TrimSpace(login.Username)
	networks, err := listSoju(ctx, login, id)
	if err != nil {
		return SojuReview{}, err
	}
	var selected *ircconn.BouncerNetwork
	for i, n := range networks {
		if n.ID != id {
			continue
		}
		if selected != nil || n.Name != name {
			return SojuReview{}, errReviewAgain
		}
		selected = &networks[i]
	}
	if selected == nil || selected.Channels == nil {
		return SojuReview{}, errReviewAgain
	}
	pending := moveReview{token: rand.Text(), origin: sojuOrigin(login, id), address: login.Address, tls: login.TLS, username: login.Username, name: name,
		expires: time.Now().Add(30 * time.Minute), targets: make(map[domain.NetworkID]uint64)}
	return perform(ctx, b, func(context.Context) (SojuReview, error) {
		matches, err := b.moveTargets(pending)
		if err != nil {
			return SojuReview{}, err
		}
		review := SojuReview{Token: pending.token, Name: name, Address: directAddress(*selected), TLS: selected.TLS, Nick: selected.Nick,
			Username: selected.Username, Realname: selected.Realname, Complete: selected.Channels.Complete}
		if len(matches) == 0 {
			next := name
			for i := 1; b.runs(next); i++ {
				next = fmt.Sprintf("%s (direct %d)", name, i)
			}
			pending.targets[0] = 0
			review.Targets = []SojuTarget{{Name: next, Channels: moveRooms(selected.Channels, nil)}}
			pending.destination = next
		} else {
			for _, running := range matches {
				channels, err := b.reader.SavedChannels(ctx, running.id)
				if err != nil {
					return SojuReview{}, err
				}
				pending.targets[running.id] = running.edit
				review.Targets = append(review.Targets, SojuTarget{ID: running.id, Name: running.config.Name, Channels: moveRooms(selected.Channels, channels)})
			}
		}
		if len(b.moves) >= 16 {
			b.moves = slices.Delete(b.moves, 0, 1)
		}
		b.moves = append(b.moves, pending)
		return review, nil
	})
}

func directAddress(n ircconn.BouncerNetwork) string {
	if n.Host == "" {
		return ""
	}
	host := strings.TrimSuffix(strings.TrimPrefix(n.Host, "["), "]")
	port := n.Port
	if port == 0 {
		port = 6667
		if n.TLS {
			port = 6697
		}
	}
	return net.JoinHostPort(host, strconv.Itoa(port))
}

func moveRooms(discovered *ircconn.BouncerChannels, buffers []history.SavedChannel) []SojuRoom {
	rooms := make([]SojuRoom, 0, len(discovered.Rooms))
	byName := make(map[string]int, len(discovered.Rooms))
	for _, ch := range discovered.Rooms {
		byName[domain.Fold(ch.Name)] = len(rooms)
		rooms = append(rooms, SojuRoom{Name: ch.Name, State: ch.State, Detached: ch.Detached, Join: ch.State == "joined" && !ch.Detached})
	}
	for _, buf := range buffers {
		if i, ok := byName[domain.Fold(buf.Name)]; ok {
			rooms[i].Hidden = buf.Closed
			rooms[i].Join = rooms[i].Join && !buf.Closed
			continue
		}
		// A conversation hidden in blabbrr that the bouncer does not know is a leftover. Moving leaves it alone.
		if buf.Closed {
			continue
		}
		rooms = append(rooms, SojuRoom{Name: buf.Name, State: "history"})
	}
	return rooms
}

func (b *Bouncer) moveTargets(review moveReview) ([]*network, error) {
	var found []*network
	for _, n := range b.networks {
		c := n.config
		if c.FromSoju == review.origin {
			return nil, fmt.Errorf("%w: this network already uses a direct connection", ErrInvalid)
		}
		owner, name, ok := sojuBinding(c)
		if ok && strings.EqualFold(c.Address, review.address) && c.TLS == review.tls && owner == review.username && strings.EqualFold(name, review.name) {
			found = append(found, n)
		}
	}
	slices.SortFunc(found, func(a, b *network) int { return cmp.Compare(a.id, b.id) })
	return found, nil
}

var errReviewAgain = fmt.Errorf("%w: the network changed or the review expired. Check the soju network again", ErrInvalid)

func (b *Bouncer) reviewedMove(request DirectRequest) (moveReview, *network, error) {
	for _, review := range b.moves {
		if review.token != request.Token || !time.Now().Before(review.expires) {
			continue
		}
		edit, ok := review.targets[request.Target]
		if !ok {
			break
		}
		matches, err := b.moveTargets(review)
		if err != nil {
			return moveReview{}, nil, err
		}
		if request.Target == 0 {
			if len(matches) == 0 && !b.runs(review.destination) {
				return review, nil, nil
			}
			break
		}
		for _, n := range matches {
			if n.id == request.Target && edit == n.edit {
				return review, n, nil
			}
		}
		break
	}
	return moveReview{}, nil, errReviewAgain
}
