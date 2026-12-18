package bouncer

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/ircconn"
)

const (
	maxFeedChannels  = 64
	maxFeedLines     = 1024
	MaxAnnounceDelay = 2 * time.Second
)

var (
	ErrAutobrrLogin   = errors.New("autobrr: invalid network password")
	ErrFeedBusy       = errors.New("autobrr: the network already has a subscriber")
	errMembershipLost = errors.New("autobrr: upstream membership lost")
	errFullFeed       = errors.New("autobrr: queue full")
	errLateFeed       = errors.New("autobrr: announcement too old")
	errLongFeed       = errors.New("autobrr: announcement too long")
	errLostWrite      = errors.New("autobrr: history write failed")
)

func IssueAutobrrGrant(ctx context.Context, store *history.Store, name string, channels []string) (string, error) {
	if len(channels) == 0 || len(channels) > maxFeedChannels {
		return "", fmt.Errorf("choose between 1 and %d channels", maxFeedChannels)
	}
	networks, err := store.Networks(ctx)
	if err != nil {
		return "", err
	}
	for _, network := range networks {
		config := network.Config
		if config.Name != name {
			continue
		}
		if _, _, soju := sojuBinding(config); soju || config.Upstream != "" {
			return "", errors.New("autobrr needs a direct IRC connection")
		}
		seen := make(map[string]bool, len(channels))
		for _, channel := range channels {
			key := domain.Fold(channel)
			if !validFeedChannel(channel) || seen[key] || !slices.ContainsFunc(config.Channels, func(c domain.ChannelConfig) bool { return c.Name == channel }) {
				return "", fmt.Errorf("choose each channel once, using the name saved in %q", name)
			}
			seen[key] = true
		}
		password := rand.Text() + rand.Text()
		grant := history.AutobrrGrant{Network: network.ID, Channels: channels}
		if err := store.GrantAutobrr(ctx, grant, sha256.Sum256([]byte(password)), config); err != nil {
			return "", err
		}
		return password, nil
	}
	return "", fmt.Errorf("no network named %q", name)
}

func validFeedChannel(name string) bool {
	if len(name) < 2 || len(name) > 100 || !domain.IsChannelName(name) {
		return false
	}
	for _, c := range name {
		if c < '!' || c > '~' || c == ',' || c == ':' {
			return false
		}
	}
	return true
}

type feedRules struct {
	mapping string
	types   string
}

func (r feedRules) key(channel string) string {
	if !validFeedChannel(channel) || !strings.ContainsRune(r.types, rune(channel[0])) {
		return ""
	}
	switch r.mapping {
	case "ascii", "strict-rfc1459", "rfc1459":
		return ircconn.Support{CaseMapping: r.mapping}.Fold(channel)
	default:
		return ""
	}
}

type liveNetwork struct {
	rules  feedRules
	joined map[string]bool
	feed   *Feed
}

func (live *liveNetwork) reset() {
	if live.feed != nil {
		live.feed.cancel(errMembershipLost)
	}
	*live = liveNetwork{}
}

func (live *liveNetwork) support(s ircconn.Support) {
	rules := feedRules{mapping: cmp.Or(s.CaseMapping, "rfc1459"), types: cmp.Or(s.ChanTypes, "#&")}
	if live.rules == rules {
		return
	}
	live.reset()
	if len(rules.types) > 4 || strings.Trim(rules.types, "#&+!") != "" {
		return
	}
	live.rules = rules
	live.joined = make(map[string]bool)
}

func (live *liveNetwork) membership(line *ircconn.Line) {
	if line.Joined != nil {
		live.support(*line.Joined)
		if key := live.rules.key(line.Target); key != "" {
			live.joined[key] = true
		}
	}
	if line.Left {
		live.leave(line.Target)
	}
}

func (live *liveNetwork) leave(name string) {
	key := live.rules.key(name)
	delete(live.joined, key)
	if live.feed != nil {
		if _, ok := live.feed.channels[key]; ok {
			live.feed.cancel(errMembershipLost)
			live.feed = nil
		}
	}
}

type Announcement struct {
	Received time.Time
	Nick     string
	Target   string
	Text     string
}

type Feed struct {
	b        *Bouncer
	ctx      context.Context
	cancel   context.CancelCauseFunc
	network  domain.NetworkID
	verifier [32]byte
	rules    feedRules
	channels map[string]time.Time
	lines    chan Announcement
}

func (b *Bouncer) OpenFeed(ctx context.Context, password string) (*Feed, error) {
	if !b.options.Autobrr || password == "" {
		return nil, ErrAutobrrLogin
	}
	verifier := sha256.Sum256([]byte(password))
	return perform(ctx, b, func(context.Context) (*Feed, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		grant, err := b.store.AutobrrGrant(ctx, verifier)
		if errors.Is(err, history.ErrNotFound) {
			return nil, ErrAutobrrLogin
		}
		if err != nil {
			return nil, err
		}
		running, err := b.running(grant.Network)
		if err != nil || running.status.Phase != domain.PhaseReady || len(grant.Channels) == 0 {
			return nil, ErrOffline
		}
		live := &running.live
		if live.feed != nil && live.feed.ctx.Err() == nil {
			return nil, ErrFeedBusy
		}
		channels := make(map[string]time.Time, len(grant.Channels))
		for _, name := range grant.Channels {
			key := live.rules.key(name)
			if !live.joined[key] || !slices.ContainsFunc(running.config.Channels, func(c domain.ChannelConfig) bool { return c.Name == name }) {
				return nil, ErrOffline
			}
			channels[key] = time.Time{}
		}
		session, cancel := context.WithCancelCause(ctx)
		live.feed = &Feed{b: b, ctx: session, cancel: cancel, network: grant.Network, verifier: verifier, rules: live.rules, channels: channels, lines: make(chan Announcement, maxFeedLines)}
		return live.feed, nil
	})
}

// EndFeeds closes every open autobrr feed, for when its grant may outlive the
// password that issued it.
func (b *Bouncer) EndFeeds(ctx context.Context) error {
	_, err := perform(ctx, b, func(context.Context) (struct{}, error) {
		b.mu.RLock()
		defer b.mu.RUnlock()
		for _, running := range b.networks {
			if feed := running.live.feed; feed != nil {
				feed.cancel(ErrAutobrrLogin)
				running.live.feed = nil
			}
		}
		return struct{}{}, nil
	})
	return err
}

func (f *Feed) Support() (string, string)     { return f.rules.mapping, f.rules.types }
func (f *Feed) Messages() <-chan Announcement { return f.lines }
func (f *Feed) Done() <-chan struct{}         { return f.ctx.Done() }
func (f *Feed) Err() error                    { return context.Cause(f.ctx) }

func (f *Feed) Close() {
	f.cancel(context.Canceled)
	ctx, cancel := context.WithTimeout(context.WithoutCancel(f.ctx), MaxAnnounceDelay)
	defer cancel()
	_ = f.b.enqueue(ctx, func(context.Context) {
		if running, err := f.b.running(f.network); err == nil && running.live.feed == f {
			running.live.feed = nil
		}
	})
}

func (f *Feed) Check(ctx context.Context) error {
	ok, err := f.b.store.AutobrrActive(ctx, f.verifier)
	if err != nil {
		return err
	}
	if !ok {
		return ErrAutobrrLogin
	}
	return f.Err()
}

func (f *Feed) Join(ctx context.Context, channel string) error {
	_, err := perform(ctx, f.b, func(context.Context) (struct{}, error) {
		if err := f.Err(); err != nil {
			return struct{}{}, err
		}
		key := f.rules.key(channel)
		since, granted := f.channels[key]
		if !granted {
			return struct{}{}, ErrRefused
		}
		if since.IsZero() {
			f.channels[key] = time.Now()
		}
		return struct{}{}, nil
	})
	return err
}

type delivery struct {
	feed *Feed
	line Announcement
}

func (live *liveNetwork) prepare(line *ircconn.Line) delivery {
	f := live.feed
	if f == nil || line.LiveText == "" || f.ctx.Err() != nil {
		return delivery{}
	}
	since := f.channels[f.rules.key(line.Target)]
	if since.IsZero() || line.Received.Before(since) {
		return delivery{}
	}
	return delivery{feed: f, line: Announcement{Received: line.Received, Nick: line.Nick, Target: line.Target, Text: line.LiveText}}
}

func (d delivery) finish(err error) {
	if d.feed == nil || d.feed.ctx.Err() != nil {
		return
	}
	if err != nil {
		d.feed.cancel(errLostWrite)
		return
	}
	if len(d.line.Nick)+len(d.line.Target)+len(d.line.Text) > 512 {
		d.feed.cancel(errLongFeed)
		return
	}
	if time.Since(d.line.Received) > MaxAnnounceDelay {
		d.feed.cancel(errLateFeed)
		return
	}
	select {
	case d.feed.lines <- d.line:
	default:
		d.feed.cancel(errFullFeed)
	}
}
