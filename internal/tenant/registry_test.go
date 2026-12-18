package tenant

import (
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/s0up4200/blabbrr/internal/bouncer"
	"github.com/s0up4200/blabbrr/internal/control"
	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
)

// fakeTenants opens tenants that only record their lifecycle.
type fakeTenants struct {
	opened  atomic.Int32
	running sync.Map
	closed  sync.Map
	fail    func(user string) error
}

func (f *fakeTenants) open(_ context.Context, user, dir string) (*Runtime, error) {
	f.opened.Add(1)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	return &Runtime{
		User: user, Dir: dir,
		Run: func(ctx context.Context) error {
			f.running.Store(user, true)
			defer f.running.Delete(user)
			if f.fail != nil {
				if err := f.fail(user); err != nil {
					return err
				}
			}
			<-ctx.Done()
			return nil
		},
		Close: func(context.Context) error { f.closed.Store(user, true); return nil },
	}, nil
}

func eventually(t *testing.T, what string, check func() bool) {
	t.Helper()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for !check() {
		select {
		case <-deadline.C:
			t.Fatalf("timed out waiting until %s", what)
		case <-tick.C:
		}
	}
}

func TestTheRegistryOpensEachUserOnceAndStopsThemAll(t *testing.T) {
	ctx := t.Context()
	data := t.TempDir()
	fake := &fakeTenants{}
	registry := NewRegistry(ctx, data, fake.open, zerolog.Nop())

	var wg sync.WaitGroup
	runtimes := make([]*Runtime, 8)
	for i := range runtimes {
		wg.Go(func() {
			runtime, err := registry.Create(ctx, "ada")
			if err != nil {
				t.Error(err)
			}
			runtimes[i] = runtime
		})
	}
	wg.Wait()
	if fake.opened.Load() != 1 || slices.ContainsFunc(runtimes, func(r *Runtime) bool { return r != runtimes[0] }) {
		t.Fatalf("eight requests for ada opened %d tenants, want one shared tenant", fake.opened.Load())
	}
	if err := registry.Load(ctx, []string{"bryn", "ada"}); err != nil {
		t.Fatal(err)
	}
	if got, ok := registry.Get("bryn"); !ok || got.Dir != Dir(data, "bryn") {
		t.Fatalf("bryn is %+v %v, want her folder under users/", got, ok)
	}
	if _, ok := registry.Get("cade"); ok {
		t.Fatal("a user who was never opened has a tenant")
	}
	var users []string
	registry.Each(func(r *Runtime) bool { users = append(users, r.User); return true })
	if !slices.Equal(users, []string{"ada", "bryn"}) {
		t.Fatalf("the running tenants are %v", users)
	}
	for _, unsafe := range []string{"", ".", "..", "a/b", "../ada"} {
		if _, err := registry.Create(ctx, unsafe); !errors.Is(err, ErrUnknown) {
			t.Errorf("the user id %q gave %v, want ErrUnknown", unsafe, err)
		}
	}
	eventually(t, "both tenants run", func() bool {
		_, ada := fake.running.Load("ada")
		_, bryn := fake.running.Load("bryn")
		return ada && bryn
	})

	if err := registry.Delete(ctx, "bryn"); err != nil {
		t.Fatal(err)
	}
	if _, closed := fake.closed.Load("bryn"); !closed {
		t.Fatal("deleting bryn left her tenant open")
	}
	if _, err := os.Stat(Dir(data, "bryn")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("deleting bryn left her folder: %v", err)
	}
	if _, ok := registry.Get("bryn"); ok {
		t.Fatal("a deleted user still has a tenant")
	}

	if err := registry.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	if _, closed := fake.closed.Load("ada"); !closed {
		t.Fatal("shutdown left ada's tenant open")
	}
	if _, running := fake.running.Load("ada"); running {
		t.Fatal("shutdown returned before ada's tenant stopped")
	}
	if _, err := registry.Create(ctx, "ada"); err == nil {
		t.Fatal("a stopped registry opened a tenant")
	}
}

func TestATenantThatStopsWithAnErrorStopsTheServer(t *testing.T) {
	broken := errors.New("disk gone")
	fake := &fakeTenants{fail: func(user string) error {
		if user == "bryn" {
			return broken
		}
		return nil
	}}
	registry := NewRegistry(t.Context(), t.TempDir(), fake.open, zerolog.Nop())
	t.Cleanup(func() { _ = registry.Shutdown(context.WithoutCancel(t.Context())) })
	if err := registry.Load(t.Context(), []string{"ada", "bryn"}); err != nil {
		t.Fatal(err)
	}
	wait, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := registry.Wait(wait); !errors.Is(err, broken) {
		t.Fatalf("waiting gave %v, want bryn's error", err)
	}
}

func TestEndedSessionsAndPasswordChangesReachOnlyTheirUsersTenant(t *testing.T) {
	ctx := t.Context()
	data := t.TempDir()
	config := Config{Log: zerolog.Nop(), Bouncer: bouncer.Options{Autobrr: true}, Session: func(context.Context, string, string) (bool, error) { return true, nil }}
	registry := NewRegistry(ctx, data, config.Open, zerolog.Nop())
	t.Cleanup(func() {
		if err := registry.Shutdown(context.WithoutCancel(ctx)); err != nil {
			t.Error(err)
		}
	})
	stores := map[string]*history.Store{}
	grants := map[string]string{}
	for _, user := range []string{"ada", "bryn"} {
		runtime, err := registry.Create(ctx, user)
		if err != nil {
			t.Fatal(err)
		}
		stores[user] = runtime.Store
		if _, err := runtime.Chat.AddNetwork(ctx, domain.NetworkConfig{Name: "local", Address: "127.0.0.1:1", Nick: user, Disabled: true, Channels: []domain.ChannelConfig{{Name: "#a"}}}); err != nil {
			t.Fatal(err)
		}
		if grants[user], err = bouncer.IssueAutobrrGrant(ctx, runtime.Store, "local", []string{"#a"}); err != nil {
			t.Fatal(err)
		}
		for _, session := range []string{"phone", "laptop"} {
			device := domain.PushDevice{SessionID: session, Endpoint: "https://push.test/" + user + "/" + session, P256dh: "key", Auth: "secret"}
			if err := runtime.Store.SavePushDevice(ctx, device, 1, 16); err != nil {
				t.Fatal(err)
			}
		}
	}
	registry.SessionEnded(ctx, control.EndedSession{ID: "phone", User: "ada"})
	devices := func(user string) []string {
		t.Helper()
		saved, err := stores[user].PushDevices(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var sessions []string
		for _, device := range saved {
			sessions = append(sessions, device.SessionID)
		}
		slices.Sort(sessions)
		return sessions
	}
	if got := devices("ada"); !slices.Equal(got, []string{"laptop"}) {
		t.Fatalf("ada's devices after her phone signed out: %v, want only the laptop", got)
	}
	if got := devices("bryn"); !slices.Equal(got, []string{"laptop", "phone"}) {
		t.Fatalf("bryn's devices after ada's phone signed out: %v, want both", got)
	}

	feeds := Feeds{Registry: registry, Blocked: func(_ context.Context, user string) (bool, error) { return user == "ada", nil }}
	for user, want := range map[string]error{"ada": bouncer.ErrAutobrrLogin, "bryn": bouncer.ErrOffline} {
		if _, err := feeds.OpenFeed(ctx, grants[user]); !errors.Is(err, want) {
			t.Errorf("%s's grant opened with %v, want %v", user, err, want)
		}
	}
	if err := registry.PasswordChanged(ctx, "bryn"); err != nil {
		t.Fatal(err)
	}
	for user, want := range map[string]bool{"ada": true, "bryn": false} {
		if active, err := stores[user].AutobrrActive(ctx, sha256.Sum256([]byte(grants[user]))); err != nil || active != want {
			t.Errorf("%s's autobrr grant after bryn's password changed: active=%v %v, want %v", user, active, err, want)
		}
	}
	if err := registry.PasswordChanged(ctx, "cade"); !errors.Is(err, ErrUnknown) {
		t.Fatalf("a password change for a user without a running chat gave %v, want it left pending", err)
	}
	if _, err := os.Stat(filepath.Join(Dir(data, "ada"), DatabaseName)); err != nil {
		t.Fatal(err)
	}
}

func TestADeletedUsersFolderIsRemovedOnTheNextStartAndNeverReused(t *testing.T) {
	ctx := t.Context()
	data := t.TempDir()
	store := openControl(t, data)
	first, err := store.ClaimMeta(ctx, control.FirstUserMeta, control.NewID())
	if err != nil {
		t.Fatal(err)
	}
	owner, err := store.AddUser(ctx, control.NewUser{User: control.User{ID: control.NewID(), Username: "ivy", PasswordHash: "hash", Stamp: "stamp", Role: control.Admin}, First: true})
	if err != nil || owner.ID != first {
		t.Fatalf("the first user is %+v %v, want the reserved id %s", owner, err, first)
	}
	secret := filepath.Join(Dir(data, owner.ID), "uploads", "private.txt")
	if err := os.MkdirAll(filepath.Dir(secret), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(secret, []byte("ivy's file"), 0o600); err != nil {
		t.Fatal(err)
	}
	// The deletion commits and the process stops before the folder goes.
	if _, err := store.DeleteUser(ctx, owner.ID); err != nil {
		t.Fatal(err)
	}
	next, err := store.ClaimMeta(ctx, control.FirstUserMeta, control.NewID())
	if err != nil || next == owner.ID {
		t.Fatalf("the next pending tenant is %q %v, want a new id instead of the deleted user's", next, err)
	}
	if err := RemoveDeleted(ctx, data, store); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(Dir(data, owner.ID)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the deleted user's folder is still there: %v", err)
	}
	if pending, err := store.PendingDeletions(ctx); err != nil || len(pending) != 0 {
		t.Fatalf("pending deletions after the removal: %v %v", pending, err)
	}
}

func TestAFolderThatCannotBeRemovedStaysPending(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs folder permissions that stop the removal")
	}
	ctx := t.Context()
	data := t.TempDir()
	store := openControl(t, data)
	if err := store.CreateUser(ctx, control.User{ID: "gone", Username: "ivy", PasswordHash: "hash", Stamp: "stamp", Role: control.Member}); err != nil {
		t.Fatal(err)
	}
	locked := filepath.Join(Dir(data, "gone"), "uploads")
	if err := os.MkdirAll(locked, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(locked, "private.txt"), []byte("ivy's file"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(locked, 0o500); err != nil { //nolint:gosec // G302: a folder needs its execute bit
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o700) }) //nolint:gosec // G302: a folder needs its execute bit
	if _, err := store.DeleteUser(ctx, "gone"); err != nil {
		t.Fatal(err)
	}
	if err := RemoveDeleted(ctx, data, store); err == nil {
		t.Fatal("removing a locked folder reported success")
	}
	if pending, err := store.PendingDeletions(ctx); err != nil || !slices.Equal(pending, []string{"gone"}) {
		t.Fatalf("pending deletions after a failed removal: %v %v, want the folder kept pending", pending, err)
	}
	if err := os.Chmod(locked, 0o700); err != nil { //nolint:gosec // G302: a folder needs its execute bit
		t.Fatal(err)
	}
	if err := RemoveDeleted(ctx, data, store); err != nil {
		t.Fatal(err)
	}
	if pending, err := store.PendingDeletions(ctx); err != nil || len(pending) != 0 {
		t.Fatalf("pending deletions after the retry: %v %v", pending, err)
	}
}
