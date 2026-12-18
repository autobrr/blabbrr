// Package tenant runs each blabbrr user's chat apart from every other user's:
// their own history database, bouncer, event hub, push notifier, uploads and
// storage budget, rooted at data/users/<user-id>/.
package tenant

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"github.com/rs/zerolog"

	"github.com/s0up4200/blabbrr/internal/bouncer"
	"github.com/s0up4200/blabbrr/internal/capacity"
	"github.com/s0up4200/blabbrr/internal/control"
	"github.com/s0up4200/blabbrr/internal/guard"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/push"
	"github.com/s0up4200/blabbrr/internal/uploads"
)

const (
	// UsersDir holds one folder per user inside the data folder.
	UsersDir = "users"
	// DatabaseName is each user's history database.
	DatabaseName = "blabbrr.db"
)

// ErrUnknown reports a user without a loaded tenant.
var ErrUnknown = errors.New("tenant: no such user")

// Dir is the folder of one user's tenant.
func Dir(dataDir, user string) string { return filepath.Join(dataDir, UsersDir, user) }

// Database is the history database of one user's tenant.
func Database(dataDir, user string) string { return filepath.Join(Dir(dataDir, user), DatabaseName) }

// Runtime is one user's running chat.
type Runtime struct {
	User         string
	Dir          string
	Store        *history.Store
	Chat         *bouncer.Bouncer
	Notifier     *push.Notifier
	Destinations *bouncer.UploadDestinations
	Uploads      *uploads.Store
	Storage      *capacity.Budget
	// Run keeps the tenant's connections and maintenance going until ctx ends.
	Run func(ctx context.Context) error
	// Close releases the tenant's files after Run returned.
	Close func(ctx context.Context) error
}

// History reads the tenant's chat history.
func (r *Runtime) History() *history.Reader { return r.Store.Reader() }

// Opener opens the tenant of user in dir without starting it.
type Opener func(ctx context.Context, user, dir string) (*Runtime, error)

type entry struct {
	runtime *Runtime
	ready   chan struct{}
	err     error
	cancel  context.CancelFunc
	done    chan struct{}
}

// Registry holds the running tenants. It opens a tenant the first time its
// user needs it and stops every tenant on Shutdown.
type Registry struct {
	dataDir string
	open    Opener
	log     zerolog.Logger
	base    context.Context
	failed  chan error

	mu      guard.Mutex
	closed  bool
	tenants map[string]*entry
}

// NewRegistry makes a registry whose tenants run until base ends or Shutdown.
func NewRegistry(base context.Context, dataDir string, open Opener, log zerolog.Logger) *Registry {
	return &Registry{dataDir: dataDir, open: open, log: log, base: context.WithoutCancel(base), failed: make(chan error, 1), tenants: make(map[string]*entry)}
}

// Load opens and starts the tenants of users.
func (r *Registry) Load(ctx context.Context, users []string) error {
	for _, user := range users {
		if _, err := r.Create(ctx, user); err != nil {
			return fmt.Errorf("start the chat of user %s: %w", user, err)
		}
	}
	return nil
}

// Get returns a running tenant.
func (r *Registry) Get(user string) (*Runtime, bool) {
	r.mu.Lock()
	e, found := r.tenants[user]
	r.mu.Unlock()
	if !found {
		return nil, false
	}
	select {
	case <-e.ready:
		return e.runtime, e.err == nil
	default:
		return nil, false
	}
}

// Create starts the tenant of user, or returns the one already running.
func (r *Registry) Create(ctx context.Context, user string) (*Runtime, error) {
	if user == "" || filepath.Base(user) != user || user == "." || user == ".." {
		return nil, fmt.Errorf("%w: %q", ErrUnknown, user)
	}
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return nil, errors.New("tenant: the server is stopping")
	}
	e, found := r.tenants[user]
	if !found {
		e = &entry{ready: make(chan struct{})}
		r.tenants[user] = e
	}
	r.mu.Unlock()
	if found {
		select {
		case <-e.ready:
			return e.runtime, e.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	runtime, err := r.open(ctx, user, Dir(r.dataDir, user))
	r.mu.Lock()
	defer r.mu.Unlock()
	if err != nil {
		e.err = err
		delete(r.tenants, user)
		close(e.ready)
		return nil, err
	}
	runCtx, cancel := context.WithCancel(r.base)
	e.runtime, e.cancel, e.done = runtime, cancel, make(chan struct{})
	close(e.ready)
	go func() {
		defer close(e.done)
		if err := runtime.Run(runCtx); err != nil && runCtx.Err() == nil {
			r.log.Error().Err(err).Str("user", user).Msg("a user's chat stopped")
			select {
			case r.failed <- fmt.Errorf("user %s: %w", user, err):
			default:
			}
		}
	}()
	return runtime, nil
}

// Each calls visit with every running tenant until visit returns false.
func (r *Registry) Each(visit func(*Runtime) bool) {
	for _, runtime := range r.running() {
		if !visit(runtime) {
			return
		}
	}
}

func (r *Registry) running() []*Runtime {
	r.mu.Lock()
	defer r.mu.Unlock()
	users := make([]string, 0, len(r.tenants))
	for user := range r.tenants {
		users = append(users, user)
	}
	slices.Sort(users)
	var runtimes []*Runtime
	for _, user := range users {
		e := r.tenants[user]
		select {
		case <-e.ready:
			if e.err == nil {
				runtimes = append(runtimes, e.runtime)
			}
		default:
		}
	}
	return runtimes
}

func (r *Registry) stop(ctx context.Context, e *entry) error {
	select {
	case <-e.ready:
	case <-ctx.Done():
		return ctx.Err()
	}
	if e.err != nil {
		return nil
	}
	e.cancel()
	select {
	case <-e.done:
	case <-ctx.Done():
		return ctx.Err()
	}
	return e.runtime.Close(ctx)
}

// Delete stops the tenant of user and removes its folder.
func (r *Registry) Delete(ctx context.Context, user string) error {
	r.mu.Lock()
	e, found := r.tenants[user]
	delete(r.tenants, user)
	r.mu.Unlock()
	if found {
		if err := r.stop(ctx, e); err != nil {
			return err
		}
	}
	dir := Dir(r.dataDir, user)
	if filepath.Base(dir) != user || user == "" {
		return fmt.Errorf("%w: %q", ErrUnknown, user)
	}
	return os.RemoveAll(dir)
}

// RemoveDeleted removes the folders of deleted users that the control store
// still lists as pending, such as after a crash between the deletion and the
// removal or a removal that failed. A folder that stays behind is retried on
// the next call. No new user ever takes a deleted user's id, so a folder left
// behind is never opened again.
func RemoveDeleted(ctx context.Context, dataDir string, store control.ControlStore) error {
	pending, err := store.PendingDeletions(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, user := range pending {
		if user == "" || filepath.Base(user) != user || user == "." || user == ".." {
			errs = append(errs, fmt.Errorf("%w: %q", ErrUnknown, user))
			continue
		}
		if err := os.RemoveAll(Dir(dataDir, user)); err != nil {
			errs = append(errs, fmt.Errorf("remove the folder of deleted user %s: %w", user, err))
			continue
		}
		if err := store.FinishDeletion(ctx, user); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// Wait blocks until ctx ends or a tenant stops with an error.
func (r *Registry) Wait(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return nil
	case err := <-r.failed:
		return err
	}
}

// Shutdown stops every tenant and closes its files.
func (r *Registry) Shutdown(ctx context.Context) error {
	r.mu.Lock()
	r.closed = true
	entries := make([]*entry, 0, len(r.tenants))
	for _, e := range r.tenants {
		entries = append(entries, e)
	}
	r.tenants = make(map[string]*entry)
	r.mu.Unlock()
	errs := make([]error, len(entries))
	var stopping sync.WaitGroup
	for i, e := range entries {
		stopping.Go(func() { errs[i] = r.stop(ctx, e) })
	}
	stopping.Wait()
	return errors.Join(errs...)
}

// Feeds opens autobrr feeds for the autobrr listener from whichever tenant
// issued the password. Blocked reports a user whose grants may predate their
// current password; their feeds stay closed until it reports false.
type Feeds struct {
	Registry *Registry
	Blocked  func(ctx context.Context, user string) (bool, error)
}

func (f Feeds) OpenFeed(ctx context.Context, password string) (*bouncer.Feed, error) {
	err := bouncer.ErrAutobrrLogin
	var feed *bouncer.Feed
	var owner string
	f.Registry.Each(func(runtime *Runtime) bool {
		feed, err = runtime.Chat.OpenFeed(ctx, password)
		owner = runtime.User
		return errors.Is(err, bouncer.ErrAutobrrLogin)
	})
	if errors.Is(err, bouncer.ErrAutobrrLogin) {
		return nil, err
	}
	blocked, blockErr := f.Blocked(ctx, owner)
	if !blocked && blockErr == nil {
		return feed, err
	}
	if feed != nil {
		feed.Close()
	}
	if blockErr != nil {
		f.Registry.log.Warn().Err(blockErr).Str("user", owner).Msg("refused autobrr until the grants from before a password change are revoked")
	}
	return nil, bouncer.ErrAutobrrLogin
}

// SessionEnded drops the push devices that the user's tenant bound to a
// session that ended.
func (r *Registry) SessionEnded(ctx context.Context, ended control.EndedSession) {
	runtime, ok := r.Get(ended.User)
	if !ok {
		return
	}
	if err := runtime.Notifier.ForgetSession(ctx, ended.ID); err != nil {
		r.log.Warn().Err(err).Str("user", ended.User).Msg("could not drop the notification devices of an ended sign-in")
	}
}

// PasswordChanged revokes the autobrr access of a user whose password
// changed. When that fails it closes the user's open feeds, so none outlives
// the old password while the revocation waits for a retry.
func (r *Registry) PasswordChanged(ctx context.Context, user string) error {
	runtime, ok := r.Get(user)
	if !ok {
		return fmt.Errorf("%w: the chat of %s is not running", ErrUnknown, user)
	}
	err := runtime.Store.RevokeAllAutobrr(ctx)
	if err == nil {
		return nil
	}
	r.log.Warn().Err(err).Str("user", user).Msg("could not revoke autobrr access after a password change, it stays refused until a retry works")
	if ended := runtime.Chat.EndFeeds(ctx); ended != nil {
		r.log.Warn().Err(ended).Str("user", user).Msg("could not close the autobrr feeds after a password change")
	}
	return err
}
