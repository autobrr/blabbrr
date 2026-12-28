package history

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/s0up4200/blabbrr/internal/domain"
)

func movePlan() MovePlan {
	return MovePlan{Losing: []string{"#left"}, Config: domain.NetworkConfig{
		Name: "sim", Address: "irc.sim.test:6697", TLS: true, Nick: "silt", Account: "silt", Channels: []domain.ChannelConfig{{Name: "#locked"}},
		Secrets: domain.NetworkSecrets{AccountPassword: "disposable-account", ServerPassword: "disposable-server", ChannelKeys: map[string]string{"#locked": "disposable-key"}},
	}}
}

func TestAMoveOffSojuKeepsItsLoginEncryptedAndOnlyWhileItNeedsIt(t *testing.T) {
	ctx, path := t.Context(), filepath.Join(t.TempDir(), "snug.db")
	store := openStore(t, path, Options{})
	saved, err := store.SaveNetwork(ctx, domain.NetworkConfig{Name: "sim", Address: "soju.test:6697", Nick: "silt"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.QueueSojuMoves(ctx, SojuMoveRequest{Network: saved.ID, Source: "source", Plan: movePlan()}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.QueueSojuMoves(ctx, SojuMoveRequest{Network: saved.ID, Source: "source", Plan: movePlan()}); !errors.Is(err, ErrMoveRunning) {
		t.Errorf("a second move was queued: %v", err)
	}
	closeStore(t, store)
	for _, file := range []string{path, path + "-wal"} {
		if text, err := os.ReadFile(file); err == nil && bytes.Contains(text, []byte("disposable-")) {
			t.Errorf("%s holds a readable login", filepath.Base(file))
		}
	}
	before, err := CheckKeys(ctx, path, "")
	if err != nil || len(before.Keys) != 1 || before.Keys[0].Values != 3 {
		t.Fatalf("the check reads %+v: %v", before, err)
	}
	if rotated, err := RotateKeys(ctx, path, ""); err != nil || rotated.Resealed != 3 || len(rotated.Unreadable) != 0 {
		t.Fatalf("the rotation reports %+v: %v", rotated, err)
	}

	store = openStore(t, path, Options{})
	plan, err := store.SojuMovePlan(ctx, saved.ID)
	if want := movePlan(); err != nil || plan.Config.Secrets.AccountPassword != want.Config.Secrets.AccountPassword || plan.Config.Secrets.ServerPassword != want.Config.Secrets.ServerPassword ||
		plan.Config.Secrets.ChannelKeys["#locked"] != "disposable-key" || !slices.Equal(plan.Losing, want.Losing) || plan.Config.Address != want.Config.Address {
		t.Fatalf("the plan reads %+v: %v", plan, err)
	}
	to := func(state domain.SojuMoveState) error {
		_, err := store.ChangeSojuMove(ctx, saved.ID, nil, func(move *MoveRecord) { move.State = state })
		return err
	}
	for _, state := range []domain.SojuMoveState{domain.MoveFetching, domain.MoveMoved, domain.MoveReturning} {
		if err := to(state); !errors.Is(err, ErrMoveChanged) {
			t.Errorf("a waiting move went straight to %s: %v", state, err)
		}
	}
	for _, state := range []domain.SojuMoveState{domain.MoveChecking, domain.MovePausing, domain.MoveReturning} {
		if err := to(state); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.SojuMovePlan(ctx, saved.ID); !errors.Is(err, ErrMoveChanged) {
		t.Errorf("the login is still here on the way back: %v", err)
	}
	if err := to(domain.MoveConnecting); !errors.Is(err, ErrMoveChanged) {
		t.Errorf("a move on its way back connected: %v", err)
	}
	if err := to(domain.MoveFailed); err != nil {
		t.Fatal(err)
	}
	if again, err := store.QueueSojuMoves(ctx, SojuMoveRequest{Network: saved.ID, Source: "source", Plan: movePlan()}); err != nil || len(again) != 1 || again[0].Move.State != domain.MoveWaiting || again[0].Move.Reason != "" {
		t.Errorf("trying again answered %+v: %v", again, err)
	}
	if err := store.DeleteNetwork(ctx, saved.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Reader().SojuMove(ctx, saved.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("the move outlived its network: %v", err)
	}
	closeStore(t, store)
}

func TestOnlyItsAnswerConfirmsAMessage(t *testing.T) {
	r := openRooms(t)
	at := domain.UnixMilli(firstMoment.UnixMilli())
	said := func(after int64, nick, text, id string) Draft {
		return Draft{Buffer: r.lounge, Time: at + domain.UnixMilli(after), Kind: domain.KindMessage, Nick: nick, Text: text, MsgID: id}
	}
	mine := said(30_000, "silt", "typed", "")
	mine.Self, mine.Unconfirmed = true, true
	saved := r.say(t, said(1_250, "zeph", "ok", "a"), said(1_250, "zeph", "no id", ""), said(5_700, "zeph", "whole second", ""), mine)
	echo := said(31_500, "silt", "typed", "own")
	echo.Self = true
	if heard, err := r.reader.LastHeard(t.Context(), r.lounge); err != nil || heard != saved[2].Time {
		t.Errorf("someone else spoke last at %d: %v", heard, err)
	}
	if found, err := r.reader.Unconfirmed(t.Context(), echo); err != nil || found != saved[3].ID {
		t.Fatalf("the unconfirmed message is %d: %v", found, err)
	}
	message, err := r.store.Confirm(t.Context(), saved[3].ID, echo.Time, "own")
	if err != nil || message.Unconfirmed || message.MsgID != "own" || message.Time != saved[3].Time || message.Echoed.At != echo.Time {
		t.Fatalf("the confirmed message is %+v: %v", message, err)
	}
	if _, err := r.store.Confirm(t.Context(), saved[3].ID, echo.Time+5, "other"); !errors.Is(err, ErrNotFound) {
		t.Errorf("a confirmed message was confirmed again: %v", err)
	}
	if _, err := r.reader.Unconfirmed(t.Context(), echo); !errors.Is(err, ErrNotFound) {
		t.Errorf("a confirmed message still waits: %v", err)
	}
}

func TestARefusedMessageWaitsForNoAnswer(t *testing.T) {
	r := openRooms(t)
	mine := Draft{Buffer: r.lounge, Time: domain.UnixMilli(firstMoment.UnixMilli()), Kind: domain.KindMessage, Nick: "silt", Text: "typed", Self: true, Unconfirmed: true}
	refused := r.say(t, mine)[0]
	if err := r.store.Refuse(t.Context(), refused.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := r.reader.Unconfirmed(t.Context(), mine); !errors.Is(err, ErrNotFound) {
		t.Errorf("a refused message still waits: %v", err)
	}
}

func TestAMoveFollowsEveryChannelThatYouLeaveTogetherOrNone(t *testing.T) {
	r := openRooms(t)
	ctx := t.Context()
	saved := network(t, r.store, "testnet")
	if _, err := r.store.QueueSojuMoves(ctx, SojuMoveRequest{Network: saved.ID, Source: "source", Plan: movePlan()}); err != nil {
		t.Fatal(err)
	}
	if err := r.store.JoinedBeforeMove(ctx, saved.ID, "#new"); err != nil {
		t.Fatal(err)
	}
	last, _, err := r.store.EnsureBuffer(ctx, saved.ID, "#last", domain.BufferChannel, false)
	if err != nil {
		t.Fatal(err)
	}
	followed := func() []ChannelChange {
		t.Helper()
		plan, err := r.store.SojuMovePlan(ctx, saved.ID)
		if err != nil {
			t.Fatal(err)
		}
		return plan.Since
	}
	leaving := []string{"#lounge", "#deleted", "#last"}
	if _, err := r.store.writer.ExecContext(ctx, `CREATE TRIGGER stop_last BEFORE UPDATE OF closed ON buffers
		WHEN NEW.name = '#last' BEGIN SELECT RAISE(ABORT, 'disk error fixture'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := r.store.LeaveChannels(ctx, saved, leaving, ""); err == nil {
		t.Fatal("leaving succeeded despite the failed write")
	}
	if got := followed(); !slices.Equal(got, []ChannelChange{{Name: "#new"}}) {
		t.Fatalf("a failed leave changed the move to %+v", got)
	}
	if room, err := r.reader.Buffer(ctx, r.lounge); err != nil || room.Closed {
		t.Fatalf("a failed leave closed the first channel: %v", err)
	}
	if _, err := r.store.writer.ExecContext(ctx, "DROP TRIGGER stop_last"); err != nil {
		t.Fatal(err)
	}
	closed, err := r.store.LeaveChannels(ctx, saved, leaving, "")
	if err != nil || len(closed) != 2 || closed[0].ID != r.lounge || closed[1].ID != last.ID {
		t.Fatalf("leaving closed %+v: %v", closed, err)
	}
	if got := followed(); !slices.Equal(got, []ChannelChange{{Name: "#new"}, {Name: "#lounge", Left: true}, {Name: "#deleted", Left: true}, {Name: "#last", Left: true}}) {
		t.Fatalf("the move follows %+v", got)
	}
}

func TestNewNetworksTheirOldMessagesAndMovesAreSavedTogetherOrNotAtAll(t *testing.T) {
	ctx, store := t.Context(), openStore(t, filepath.Join(t.TempDir(), "snug.db"), Options{})
	t.Cleanup(func() { closeStore(t, store) })
	busy, err := store.SaveNetwork(ctx, domain.NetworkConfig{Name: "busy", Address: "soju.test:6697", Nick: "silt"})
	if err != nil {
		t.Fatal(err)
	}
	fresh := SojuMoveRequest{Add: domain.NetworkConfig{Name: "fresh", Address: "soju.test:6697", Nick: "silt"}, Source: "source", Plan: movePlan()}
	fresh.Plan.OldMessages = true
	taken := SojuMoveRequest{Network: busy.ID, Source: "source", Plan: movePlan()}
	if _, err := store.QueueSojuMoves(ctx, taken); err != nil {
		t.Fatal(err)
	}
	counts := func() [3]int {
		t.Helper()
		networks, first := store.Networks(ctx)
		moves, second := store.Reader().SojuMoves(ctx)
		jobs, third := store.Reader().SojuJobs(ctx)
		if err := errors.Join(first, second, third); err != nil {
			t.Fatal(err)
		}
		return [3]int{len(networks), len(moves), len(jobs)}
	}
	if _, err := store.QueueSojuMoves(ctx, fresh, taken); !errors.Is(err, ErrMoveRunning) {
		t.Errorf("a running move was queued again: %v", err)
	}
	if got := counts(); got != [3]int{1, 1, 0} {
		t.Errorf("a refused request left %v networks, moves and jobs", got)
	}
	queued, err := store.QueueSojuMoves(ctx, fresh)
	if err != nil || queued[0].Added == nil || queued[0].Move.Network != queued[0].Added.ID || queued[0].History == nil || queued[0].History.State != domain.SojuWaiting {
		t.Fatalf("the request answered %+v: %v", queued, err)
	}
	if got := counts(); got != [3]int{2, 2, 1} {
		t.Errorf("the request saved %v networks, moves and jobs", got)
	}
}

func TestAWaitingMessageIsStoredAndTakenOffTheListInOneStep(t *testing.T) {
	ctx := t.Context()
	store := openStore(t, filepath.Join(t.TempDir(), "snug.db"), Options{})
	saved, err := store.SaveNetwork(ctx, domain.NetworkConfig{Name: "sim", Address: "soju.test:6697", Nick: "silt"})
	if err != nil {
		t.Fatal(err)
	}
	room, _, err := store.EnsureBuffer(ctx, saved.ID, "#lounge", domain.BufferChannel, false)
	if err != nil {
		t.Fatal(err)
	}
	waits := func(want int) []WaitingLine {
		t.Helper()
		lines, err := store.Reader().WaitingLines(ctx, saved.ID, 10)
		if err != nil || len(lines) != want {
			t.Fatalf("%d messages wait, want %d: %v", len(lines), want, err)
		}
		return lines
	}
	for _, line := range []string{"one", "two", "three"} {
		if err := store.KeepWaitingLine(ctx, saved.ID, WaitingLine{Nick: "silt", Line: line}); err != nil {
			t.Fatal(err)
		}
	}
	lines := waits(3)
	draft := func(buffer domain.BufferID, line WaitingLine) Draft {
		return Draft{Buffer: buffer, Time: 1, Kind: domain.KindMessage, Nick: "zeph", Text: line.Line, Waiting: line.ID}
	}
	if _, err := store.Append(ctx, draft(room.ID, lines[0]), draft(room.ID+100, lines[1])); !errors.Is(err, ErrAppendRolledBack) {
		t.Fatalf("a message was stored in a room that does not exist: %v", err)
	}
	waits(3)
	if page, err := store.Reader().Page(ctx, room.ID, Latest(), 10); err != nil || len(page.Messages) > 0 {
		t.Errorf("a failed step left %+v: %v", page.Messages, err)
	}
	if _, err := store.Append(ctx, draft(room.ID, lines[0]), draft(room.ID, lines[1])); err != nil {
		t.Fatal(err)
	}
	if left := waits(1); left[0].Line != "three" || left[0].Nick != "silt" {
		t.Errorf("%+v still waits", left)
	}
	if err := store.DeleteNetwork(ctx, saved.ID); err != nil {
		t.Fatal(err)
	}
	waits(0)
}
