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
	if _, err := store.QueueSojuMove(ctx, saved.ID, "source", movePlan()); err != nil {
		t.Fatal(err)
	}
	if _, err := store.QueueSojuMove(ctx, saved.ID, "source", movePlan()); !errors.Is(err, ErrMoveRunning) {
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
	if again, err := store.QueueSojuMove(ctx, saved.ID, "source", movePlan()); err != nil || again.State != domain.MoveWaiting || again.Reason != "" {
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

func TestLateMessagesAreOnlyTheOnesThatNeverArrived(t *testing.T) {
	r := openRooms(t)
	room, err := r.reader.Buffer(t.Context(), r.lounge)
	if err != nil {
		t.Fatal(err)
	}
	at := domain.UnixMilli(firstMoment.UnixMilli())
	said := func(after int64, nick, text, id string) Draft {
		return Draft{Buffer: r.lounge, Time: at + domain.UnixMilli(after), Kind: domain.KindMessage, Nick: nick, Text: text, MsgID: id}
	}
	mine := said(30_000, "silt", "typed", "")
	mine.Self, mine.Unconfirmed = true, true
	saved := r.say(t, said(1_250, "zeph", "ok", "a"), said(1_250, "zeph", "no id", ""), said(5_700, "zeph", "whole second", ""), mine)
	echo := said(31_500, "silt", "typed", "own")
	echo.Self = true
	missing, confirmed, err := r.reader.Late(t.Context(), room, []Draft{
		said(1_250, "zeph", "ok", "a"), said(1_250, "zeph", "ok", "b"), said(1_250, "zeph", "no id", "c"), said(1_250, "zeph", "no id", "d"),
		said(5_000, "zeph", "whole second", ""), said(5_000, "zeph", "whole second", ""), echo, said(40_000, "zeph", "new", ""),
	})
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, draft := range missing {
		ids = append(ids, draft.Text+" "+draft.MsgID)
	}
	if want := []string{"ok b", "no id d", "whole second ", "new "}; !slices.Equal(ids, want) {
		t.Errorf("missing are %q, want %q", ids, want)
	}
	if len(confirmed) != 1 || confirmed[0].Message != saved[3].ID || confirmed[0].Draft.MsgID != "own" {
		t.Fatalf("confirmed are %+v", confirmed)
	}
	if found, err := r.reader.Unconfirmed(t.Context(), echo); err != nil || found != saved[3].ID {
		t.Fatalf("the unconfirmed message is %d: %v", found, err)
	}
	message, err := r.store.Confirm(t.Context(), saved[3].ID, echo.Time, "own")
	if err != nil || message.Unconfirmed || message.MsgID != "own" || message.Time != saved[3].Time || message.Echoed.At != echo.Time {
		t.Fatalf("the confirmed message is %+v: %v", message, err)
	}
	unnumbered := echo
	unnumbered.MsgID = ""
	if again, _, err := r.reader.Late(t.Context(), room, []Draft{unnumbered}); err != nil || len(again) != 0 {
		t.Errorf("a confirmed message is missing the next time: %+v, %v", again, err)
	}
	if _, err := r.store.Confirm(t.Context(), saved[3].ID, echo.Time+5, "other"); !errors.Is(err, ErrNotFound) {
		t.Errorf("a confirmed message was confirmed again: %v", err)
	}
	if _, err := r.reader.Unconfirmed(t.Context(), echo); !errors.Is(err, ErrNotFound) {
		t.Errorf("a confirmed message still waits: %v", err)
	}
}

func TestARefusedMessageIsNoCopyOfTheSameWords(t *testing.T) {
	r := openRooms(t)
	room, err := r.reader.Buffer(t.Context(), r.lounge)
	if err != nil {
		t.Fatal(err)
	}
	mine := Draft{Buffer: r.lounge, Time: domain.UnixMilli(firstMoment.UnixMilli()), Kind: domain.KindMessage, Nick: "silt", Text: "typed", Self: true, Unconfirmed: true}
	refused := r.say(t, mine)[0]
	if err := r.store.Refuse(t.Context(), refused.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := r.reader.Unconfirmed(t.Context(), mine); !errors.Is(err, ErrNotFound) {
		t.Errorf("a refused message still waits: %v", err)
	}
	fromThePhone := mine
	fromThePhone.Unconfirmed = false
	missing, confirmed, err := r.reader.Late(t.Context(), room, []Draft{fromThePhone})
	if err != nil || len(missing) != 1 || len(confirmed) != 0 {
		t.Errorf("missing are %+v and confirmed %+v: %v", missing, confirmed, err)
	}
}
