package bouncer

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/backlog/backlogtest"
	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

func refusesOldSoju(t *testing.T, b *Bouncer, login SojuLogin, fresh string, choices ...SojuChoice) {
	t.Helper()
	ctx := t.Context()
	before, err := b.store.Networks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	direct := choices[len(choices)-1].MoveRequest
	for name, ask := range map[string]func() error{
		"the list of networks":            func() error { _, err := b.SojuNetworks(ctx, login); return err },
		"the preview":                     func() error { _, err := b.PreviewSoju(ctx, login); return err },
		"the review":                      func() error { _, err := b.ReviewSoju(ctx, login, choices[0].Soju, fresh); return err },
		"an import":                       func() error { _, err := b.ImportSoju(ctx, login, []string{fresh}, false); return err },
		"an import with old messages":     func() error { _, err := b.ImportSoju(ctx, login, []string{fresh}, true); return err },
		"several moves":                   func() error { _, err := b.MoveFromSoju(ctx, login, choices); return err },
		"the plan of an existing one":     func() error { _, err := b.PlanMove(ctx, direct.Network); return err },
		"the move of an existing one":     func() error { _, err := b.StartMove(ctx, direct); return err },
		"old messages of an existing one": func() error { _, err := b.BringOldMessages(ctx, direct.Network); return err },
	} {
		if err := ask(); !errors.Is(err, ErrInvalid) || err.Error() != errSojuOutdated.Error() {
			t.Errorf("%s answered %v", name, err)
		}
	}
	after, err := b.store.Networks(ctx)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Errorf("the networks %+v became %+v: %v", before, after, err)
	}
	if moves, err := b.reader.SojuMoves(ctx); err != nil || len(moves) != 0 {
		t.Errorf("the moves %+v are saved: %v", moves, err)
	}
	if jobs, err := b.reader.SojuJobs(ctx); err != nil || len(jobs) != 0 {
		t.Errorf("the jobs %+v are saved: %v", jobs, err)
	}
}

func TestAnOldSojuKeepsItsNetworksAndIsRefusedForImportsAndMoves(t *testing.T) {
	for name, archive := range map[string]*simnet.Archive{"with messages": {}, "in memory": nil} {
		t.Run(name, func(t *testing.T) {
			irc := listen(t, simnet.Options{})
			fresh, added := behindSoju(t, "Fresh", irc, "#lounge [joined]"), behindSoju(t, "Added", irc, "#lounge [joined]")
			fresh.Archive, added.Archive = archive, archive
			c, soju, login := startSetup(t, fresh, added)
			imported, err := c.bouncer.ImportSoju(t.Context(), login, []string{"Added"}, false)
			if err != nil {
				t.Fatal(err)
			}
			network := imported[0].ID
			waitForPhase(t, c.bouncer, network, domain.PhaseReady)
			soju.SetOutdated(true)
			holds(t, "the network to come back on the old soju", func() bool {
				session, err := c.bouncer.sessionOf(network)
				return err == nil && session.OutdatedSoju()
			})
			direct := MoveRequest{Address: irc.Addr(), Nick: "silt"}
			moved := direct
			moved.Network = network
			refusesOldSoju(t, c.bouncer, login, "Fresh", SojuChoice{Soju: "1", MoveRequest: direct}, SojuChoice{Soju: "2", MoveRequest: moved})
			if soju.Paused("Fresh") || soju.Paused("Added") {
				t.Error("a refusal paused a network")
			}
			waitForPhase(t, c.bouncer, network, domain.PhaseReady)
			soju.SetOutdated(false)
			if more, err := c.bouncer.ImportSoju(t.Context(), login, []string{"Fresh"}, false); err != nil || len(more) != 1 {
				t.Errorf("after the upgrade an import added %+v: %v", more, err)
			}
		})
	}
}

func editStore(t *testing.T, path string, edit func(ctx context.Context, store *history.Store) error) {
	t.Helper()
	store, err := history.Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(edit(t.Context(), store), store.Close(t.Context())); err != nil {
		t.Fatal(err)
	}
}

type savedMove struct {
	name         string
	state        domain.SojuMoveState
	paused, ends bool
}

func (s savedMove) save(ctx context.Context, store *history.Store, request history.SojuMoveRequest) error {
	if _, err := store.QueueSojuMoves(ctx, request); err != nil {
		return err
	}
	for _, state := range []domain.SojuMoveState{domain.MoveChecking, domain.MovePausing, domain.MoveFetching, domain.MoveConnecting, domain.MoveReturning} {
		if s.state == domain.MoveWaiting {
			return nil
		}
		if _, err := store.ChangeSojuMove(ctx, request.Network, nil, func(move *history.MoveRecord) {
			move.State, move.Owed, move.Paused = state, state.Holds(), state.Holds() && state != domain.MovePausing
			if state == domain.MoveReturning {
				move.Reason = "The IRC server went away."
			}
		}); err != nil || state == s.state {
			return err
		}
	}
	return nil
}

func TestASavedMoveOffAnOldSojuStopsBeforeThePauseAndEndsAfterIt(t *testing.T) {
	for _, saved := range []savedMove{
		{name: "waiting", state: domain.MoveWaiting},
		{name: "checking", state: domain.MoveChecking},
		{name: "about to pause", state: domain.MovePausing},
		{name: "paused without an answer", state: domain.MovePausing, paused: true, ends: true},
		{name: "fetching", state: domain.MoveFetching, paused: true, ends: true},
		{name: "connecting", state: domain.MoveConnecting, paused: true, ends: true},
		{name: "returning", state: domain.MoveReturning, paused: true},
	} {
		t.Run(saved.name, func(t *testing.T) {
			t.Parallel()
			irc := listen(t, simnet.Options{})
			soju := listen(t, simnet.Options{Accounts: map[string]string{"silt": "hunter2"}, Upstreams: []simnet.Upstream{behindSoju(t, "sim", irc, "#lounge [joined]")}})
			login := SojuLogin{Address: soju.Addr(), Username: "silt", Password: "hunter2"}
			path := filepath.Join(t.TempDir(), "chat.db")
			reader := startReader(t, path)
			imported, err := reader.chat.ImportSoju(t.Context(), login, []string{"sim"}, false)
			if err != nil {
				t.Fatal(err)
			}
			network := imported[0].ID
			reader.hearsLive(t, network)
			reader.stop()
			move := MoveRequest{Network: network, Address: irc.Addr(), Nick: "silt", Channels: []MoveChannel{{Name: "#lounge"}}}
			plan, err := move.plan()
			if err != nil {
				t.Fatal(err)
			}
			plan.Config.FromSoju = sojuOrigin(login, "1")
			editStore(t, path, func(ctx context.Context, store *history.Store) error {
				networks, err := store.Networks(ctx)
				if err != nil {
					return err
				}
				at := slices.IndexFunc(networks, func(each domain.Network) bool { return each.ID == network })
				request, err := moveOf(networks[at].Config, plan)
				if err != nil {
					return err
				}
				request.Network = network
				return saved.save(ctx, store, request)
			})
			if saved.paused {
				soju.Pause("sim")
			}
			soju.SetOutdated(true)

			reader = startReader(t, path)
			ended := waitForMove(t, reader.chat, network, func(move domain.SojuMove) {
				if !saved.state.Holds() && move.State.Holds() {
					t.Errorf("the move held back messages while it was %s", move.State)
				}
			})
			settings, err := reader.chat.NetworkSettings(t.Context(), network)
			if err != nil {
				t.Fatal(err)
			}
			if saved.ends {
				if ended.State != domain.MoveMoved || settings.Address != irc.Addr() || !soju.Paused("sim") {
					t.Errorf("the move ended as %+v on %s", ended, settings.Address)
				}
				return
			}
			reason := map[bool]string{true: "The IRC server went away.", false: upgradeSoju}[saved.state == domain.MoveReturning]
			if ended.State != domain.MoveFailed || ended.Reason != reason || ended.Paused || settings.Address != soju.Addr() || soju.Paused("sim") {
				t.Errorf("the move ended as %+v on %s, and soju has the network paused: %v", ended, settings.Address, soju.Paused("sim"))
			}
			reader.hearsLive(t, network)
			if _, err := reader.chat.StartMove(t.Context(), move); !errors.Is(err, errSojuOutdated) {
				t.Errorf("trying again answered %v", err)
			}
			soju.SetOutdated(false)
			holds(t, "the move to start after the upgrade", func() bool {
				_, err := reader.chat.StartMove(t.Context(), move)
				return err == nil
			})
			if again := waitForMove(t, reader.chat, network, nil); again.State != domain.MoveMoved {
				t.Errorf("after the upgrade the move ended as %+v", again)
			}
		})
	}
}

func TestASavedFetchFromAnOldSojuSaysToUpgradeAndGoesOnAfterwards(t *testing.T) {
	soju, login, names := startSojuWith(t, &simnet.Archive{Chats: map[string][]simnet.Archived{"oak": oldLines(3, "oak", time.Now().Add(-48*time.Hour), "hello %d")}})
	path := filepath.Join(t.TempDir(), "chat.db")
	reader := startReader(t, path)
	imported, err := reader.chat.ImportSoju(t.Context(), login, names, false)
	if err != nil {
		t.Fatal(err)
	}
	network := imported[0].ID
	reader.hearsLive(t, network)
	reader.stop()
	editStore(t, path, func(ctx context.Context, store *history.Store) error {
		_, err := store.QueueSojuJob(ctx, network)
		return err
	})
	soju.SetOutdated(true)
	reader = startReader(t, path)
	ends := func() (job domain.SojuJob) {
		holds(t, "the fetch to end", func() bool {
			job, err = reader.chat.reader.SojuJob(t.Context(), network)
			return err == nil && !job.Active()
		})
		return job
	}
	if job := ends(); job.State != domain.SojuFailed || job.Reason != upgradeSoju || job.Fetched != 0 {
		t.Errorf("the fetch ended as %+v", job)
	}
	soju.SetOutdated(false)
	holds(t, "the fetch to start after the upgrade", func() bool {
		_, err := reader.chat.BringOldMessages(t.Context(), network)
		return err == nil
	})
	if job := ends(); job.State != domain.SojuDone || job.Added != 3 {
		t.Errorf("after the upgrade the fetch ended as %+v", job)
	}
}

func TestARealSojuBeforeTheMinimumIsRefusedAndKeepsLiveChat(t *testing.T) {
	for _, store := range []string{"fs", "memory"} {
		t.Run(store, func(t *testing.T) {
			t.Parallel()
			rig := startRig(t, "v0.5.2", store, simnet.Options{}, backlogtest.SojuTalk{})
			reader := startReader(t, filepath.Join(t.TempDir(), "chat.db"))
			added, err := reader.chat.AddNetwork(t.Context(), domain.NetworkConfig{
				Name: "sim", Address: rig.wire.address, Nick: "silt", Account: "silt/sim@blabbrr", Upstream: "irc.example.test",
				Secrets: domain.NetworkSecrets{AccountPassword: "disposable"},
			})
			if err != nil {
				t.Fatal(err)
			}
			network := added.ID
			reader.hearsLive(t, network)
			waitForMembers(t, rig.server, "#lounge", "silt")
			rig.server.Say("zeph", "#lounge", "before the refusals")
			waitForLine(t, reader.chat, network, "#lounge", "before the refusals")
			login := SojuLogin{Address: rig.wire.address, Username: "silt", Password: "disposable"}
			direct := MoveRequest{Network: network, Address: rig.server.Addr(), Nick: "silt", Username: directUser, Channels: []MoveChannel{{Name: "#lounge"}}}
			var asked atomic.Bool
			rig.wire.watch(func(out bool, text string) bool {
				if out && strings.Contains(text, "LISTNETWORKS") {
					asked.Store(true)
				}
				return true
			})
			refusesOldSoju(t, reader.chat, login, "sim", SojuChoice{Soju: "1", MoveRequest: direct})
			if asked.Load() {
				t.Error("a refusal came after soju was asked for its networks")
			}
			if rig.paused(t) {
				t.Error("a refusal paused the network")
			}
			rig.wire.drop(false)
			if store == "fs" {
				rig.server.Say("zeph", "#lounge", "while blabbrr was away")
				waitForLine(t, reader.chat, network, "#lounge", "while blabbrr was away")
			}
			reader.hearsLive(t, network)
			rig.server.Say("zeph", "#lounge", "the end")
			waitForLine(t, reader.chat, network, "#lounge", "the end")
		})
	}
}
