package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"iter"
	"math"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"time"

	"github.com/rs/zerolog"
	"github.com/spf13/cobra"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/ircconn"
	"github.com/s0up4200/blabbrr/internal/mentions"
	"github.com/s0up4200/blabbrr/internal/previews"
	"github.com/s0up4200/blabbrr/internal/publicweb"
	"github.com/s0up4200/blabbrr/internal/replies"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

const (
	demoNetworkName = "Simnet"
	demoAccountPass = "correct horse"
	demoInviteKey   = "demo-irc-key"
	demoSeed        = 42
	seedBatch       = 5000
	seedSpan        = 400 * 24 * time.Hour
	chatSpan        = 300 * 24 * time.Hour
	chatPace        = 30 * time.Second
)

func demoCommand(load func() settings) *cobra.Command {
	var (
		nick      string
		seed      int
		seedOnly  bool
		talkEvery time.Duration
		still     bool
		repeat    bool
		simListen string
	)
	command := &cobra.Command{
		Use:   "demo",
		Short: "Run against a simulated IRC network with seeded history",
		RunE: func(command *cobra.Command, _ []string) error {
			config := load()
			if config.DataDir == "data" {
				config.DataDir = "demo-data-PROTOTYPE-wipe-me"
			}
			if seedOnly {
				return createDemoHistory(command.Context(), config.DataDir, simListen, nick, seed, repeat)
			}
			var server *simnet.Server
			var corpus *simnet.Corpus
			return run(command.Context(), config, hooks{
				refusedJoinWait: 500 * time.Millisecond,
				beforeStart: func(ctx context.Context, store *history.Store, log zerolog.Logger) (err error) {
					server, corpus, err = prepareDemo(ctx, store, log, simListen, nick, seed, repeat)
					return err
				},
				alongside: func(ctx context.Context) {
					simnet.RunChatter(ctx, server, corpus, simnet.ChatterOptions{UserNick: nick, HoldNick: 8 * time.Second, TalkEvery: talkEvery, Still: still})
				},
				previews: previews.New(publicweb.Unguarded(&http.Client{Transport: demoWeb()}, "blabbrr-demo")),
			})
		},
	}
	command.Flags().StringVar(&nick, "nick", "silt", "your nick on the simulated network")
	command.Flags().BoolVar(&seedOnly, "seed-only", false, "write a fresh history to a new data directory without starting the simulator")
	command.Flags().IntVar(&seed, "seed", 250_000, "messages of history to generate on the first run")
	command.Flags().BoolVar(&repeat, "repeat-chat", false, "repeat the chat until it fills the history, for tests that scroll far back")
	command.Flags().DurationVar(&talkEvery, "talk-every", 1500*time.Millisecond, "pause between simulated lines")
	command.Flags().BoolVar(&still, "still", false, "keep the simulated members silent, so the only new lines are your own")
	command.Flags().StringVar(&simListen, "sim-listen", "127.0.0.1:16697", "address of the simulated IRC network; a second demo needs its own, with its own --listen and --data-dir")
	return command
}

func prepareDemo(ctx context.Context, store *history.Store, log zerolog.Logger, address, nick string, seed int, repeat bool) (*simnet.Server, *simnet.Corpus, error) {
	saved, err := store.Networks(ctx)
	if err != nil {
		return nil, nil, err
	}
	if len(saved) > 0 && saved[0].Config.Address != address {
		return nil, nil, fmt.Errorf("the demo data in this folder is for a simulated network at %s: pass --sim-listen %s or another --data-dir", saved[0].Config.Address, saved[0].Config.Address)
	}
	direct, err := simnet.Listen(ctx, "127.0.0.1:0", simnet.Options{
		Channels: []simnet.ChannelOptions{{Name: "#beacon"}, {Name: "#berth", Key: "ticket"}},
	})
	if err != nil {
		return nil, nil, err
	}
	endpoint, err := netip.ParseAddrPort(direct.Addr())
	if err != nil {
		return nil, nil, err
	}
	cert, err := simnet.Certificate(time.Now().Add(24 * time.Hour))
	if err != nil {
		return nil, nil, err
	}
	harbor, err := simnet.Listen(ctx, "127.0.0.1:0", simnet.Options{
		TLS:      &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{cert}},
		Channels: []simnet.ChannelOptions{{Name: "#dock"}},
	})
	if err != nil {
		return nil, nil, err
	}
	secure, err := netip.ParseAddrPort(harbor.Addr())
	if err != nil {
		return nil, nil, err
	}
	server, err := simnet.Listen(ctx, address, simnet.Options{
		Accounts:  map[string]string{nick: demoAccountPass},
		Operators: map[string]string{"simop": "simnet operator fixture"},
		InviteBot: simnet.InviteBot,
		InviteKey: demoInviteKey,
		Channels: []simnet.ChannelOptions{
			{
				Name: simnet.LoungeChannel, Topic: "General chat. Be kind. \x02No spoilers\x02 without a warning. Rules: https://simnet.test/rules", TopicBy: "mira",
				InviteOnly: true, TopicLocked: true, Access: map[string]string{nick: "o"},
			},
			{Name: simnet.HelpChannel, Topic: "Ask here, wait for an answer.", TopicBy: "ops", TopicLocked: true, Access: map[string]string{nick: "v"}},
			{Name: simnet.AnnounceChannel, Topic: "New releases from open source projects.", TopicBy: "ops"},
		},
		Motd: []string{
			"\x02Welcome to Simnet\x02, the network blabbrr's demo runs on.",
			"",
			"\x0303Rules\x03",
			"  1. Be kind. Everyone here was new once.",
			"  2. Ask in #help, then give people a while to answer.",
			"  3. No spoilers in #lounge.",
			"",
			"New open source releases are announced in #announce. Mute it if it gets loud.",
			"Rules in full: https://simnet.test/rules",
		},
		MotdOnAsk: true,
		Upstreams: []simnet.Upstream{
			{Name: "Lantern", Host: endpoint.Addr().String(), Port: int(endpoint.Port()), Nick: nick, State: "connected", Channels: []string{"#beacon [joined]", "#berth [parted, detached]"}, Archive: simnet.OldChats(nick)},
			{Name: "Harbor", TLS: true, Host: secure.Addr().String(), Port: int(secure.Port()), Nick: nick + "H", State: "disconnected", Channels: []string{"#dock [disconnected]"}},
		},
	})
	if err != nil {
		return nil, nil, fmt.Errorf("%w (is another demo running? give this one its own --sim-listen, --listen and --data-dir)", err)
	}
	simnet.SeatLurkers(server, simnet.HelpChannel)
	if len(saved) > 0 {
		return server, simnet.NewCorpus(uint64(time.Now().UnixNano())), nil
	}
	started := time.Now()
	corpus := simnet.NewCorpus(demoSeed)
	if err := seedDemo(ctx, store, corpus, address, nick, seed, repeat); err != nil {
		return nil, nil, err
	}
	log.Info().Int("messages", seed).Dur("took", time.Since(started)).Msg("demo history seeded")
	return server, corpus, nil
}

func createDemoHistory(ctx context.Context, dir, address, nick string, seed int, repeat bool) error {
	if err := os.Mkdir(dir, 0o700); err != nil {
		return fmt.Errorf("create new demo directory: %w", err)
	}
	store, err := history.Open(ctx, filepath.Join(dir, databaseName))
	if err != nil {
		return err
	}
	return errors.Join(seedDemo(ctx, store, simnet.NewCorpus(demoSeed), address, nick, seed, repeat), store.Close(context.WithoutCancel(ctx)))
}

func seedDemo(ctx context.Context, store *history.Store, corpus *simnet.Corpus, address, nick string, seed int, repeat bool) error {
	if seed < 1 {
		return errors.New("demo history needs at least one message")
	}
	channels := []domain.ChannelConfig{
		{Name: simnet.LoungeChannel},
		{Name: simnet.HelpChannel},
		{Name: simnet.AnnounceChannel, Muted: true},
	}
	config := domain.NetworkConfig{
		Name:     demoNetworkName,
		Address:  address,
		Nick:     nick,
		Account:  nick,
		Channels: channels,
		Secrets: domain.NetworkSecrets{
			AccountPassword: demoAccountPass,
			InviteSecrets:   map[string]string{"irc_key": demoInviteKey},
		},
	}
	config.AddInvite(fmt.Sprintf("%s enter %s %s %s", simnet.InviteBot, simnet.LoungeChannel, nick, domain.SecretReference("irc_key")), false)
	network, err := store.SaveNetwork(ctx, config)
	if err != nil {
		return err
	}
	byName := make(map[string]domain.BufferID, len(channels))
	for _, channel := range channels {
		buffer, _, err := store.EnsureBuffer(ctx, network.ID, channel.Name, domain.BufferChannel, channel.Muted)
		if err != nil {
			return err
		}
		byName[channel.Name] = buffer.ID
	}
	return seedHistory(ctx, store, corpus, byName, nick, seed, repeat)
}

type seededTalk struct {
	at   time.Time
	talk simnet.Talk
}

func demoTimeline(corpus *simnet.Corpus, nick string, total int, repeat bool, now time.Time) iter.Seq[seededTalk] {
	return func(yield func(seededTalk) bool) {
		evenly := func(count int, span time.Duration, next func() simnet.Talk) bool {
			at := now.Add(-seedSpan)
			for range count {
				at = at.Add(span / time.Duration(count))
				if !yield(seededTalk{at, next()}) {
					return false
				}
			}
			return true
		}
		var script [][]simnet.Talk
		older := total
		if !repeat {
			script = corpus.Backlog(nick)
			for _, conversation := range script {
				older -= len(conversation)
			}
		}
		if repeat || older < 0 {
			evenly(total, seedSpan, func() simnet.Talk { return corpus.Next(nick) })
			return
		}
		if !evenly(older, seedSpan-chatSpan, corpus.Announcement) {
			return
		}
		for index, conversation := range script {
			left := float64(len(script)-index) / float64(len(script))
			at := now.Add(-time.Duration(left * left * float64(chatSpan)))
			for _, talk := range conversation {
				if !yield(seededTalk{at, talk}) {
					return
				}
				at = at.Add(chatPace)
			}
		}
	}
}

func seedHistory(ctx context.Context, store *history.Store, corpus *simnet.Corpus, byName map[string]domain.BufferID, nick string, total int, repeat bool) error {
	var nickOnly mentions.Rule
	drafts := make([]history.Draft, 0, seedBatch)
	for seeded := range demoTimeline(corpus, nick, total, repeat, time.Now()) {
		talk := seeded.talk
		text, style := ircconn.Styled(talk.Text)
		_, mentioned := nickOnly.Find(text, nick)
		draft := history.Draft{
			Buffer:    byName[talk.Channel],
			Time:      domain.UnixMilli(seeded.at.UnixMilli()),
			Kind:      domain.KindMessage,
			Nick:      talk.Nick,
			Text:      text,
			Style:     style,
			Highlight: mentioned,
		}
		if reference, found := replies.Detect(text); found && talk.Channel != simnet.AnnounceChannel {
			draft.Reply = history.ReplyTarget{
				Nick:        reference.Nick,
				QuotePrefix: reference.QuotePrefix,
				Within:      6 * time.Hour,
				Lead:        len(text) - len(replies.Body(text)),
			}
		}
		drafts = append(drafts, draft)
		if len(drafts) == seedBatch {
			if _, err := store.Append(ctx, drafts...); err != nil {
				return err
			}
			drafts = drafts[:0]
		}
	}
	if len(drafts) > 0 {
		if _, err := store.Append(ctx, drafts...); err != nil {
			return err
		}
	}
	for _, buffer := range byName {
		if _, err := store.SetRead(ctx, buffer, domain.ReadChange{UpTo: math.MaxInt64}); err != nil {
			return err
		}
	}
	return nil
}
