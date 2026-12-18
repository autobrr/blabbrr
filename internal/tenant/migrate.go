package tenant

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/s0up4200/blabbrr/internal/auth"
	"github.com/s0up4200/blabbrr/internal/control"
	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
)

const (
	// LegacyTenantMeta names the tenant that the single-user database moved
	// to. Its presence also tells startup not to make a bootstrap owner that
	// the first provider identity could claim.
	LegacyTenantMeta = control.LegacyTenantMeta
	// LegacyStateMeta tracks the migration: moving while files move, done after.
	LegacyStateMeta = "legacy_migration"

	movingState = "moving"
	doneState   = "done"
)

// Rebind binds the data of a login saved before several users to user and
// returns the password stamp it carries. The HTTP layer owns that format.
type Rebind func(data []byte, user string) (rebound []byte, stamp string, err error)

// ErrBothLayouts reports a data folder with a single-user database next to a
// finished migration.
var ErrBothLayouts = errors.New("tenant: found data/blabbrr.db after it moved to a user folder")

// Migration reports what MigrateLegacy did.
type Migration struct {
	// User is the tenant that holds the old database, empty when there was none.
	User     string
	Username string
	Sessions int
}

// MigrateLegacy moves a single-user data folder into the multi-user layout:
// the account, its sessions and its provider identities go to the control
// store, and blabbrr.db, its key file and its uploads go to
// data/users/<id>/. A run that stops part way finishes on the next start.
func MigrateLegacy(ctx context.Context, dataDir string, options history.Options, store control.ControlStore, rebind Rebind) (Migration, error) {
	legacy := filepath.Join(dataDir, DatabaseName)
	state, err := meta(ctx, store, LegacyStateMeta)
	if err != nil {
		return Migration{}, err
	}
	exists, err := present(legacy)
	if err != nil {
		return Migration{}, err
	}
	switch state {
	case doneState:
		if exists {
			return Migration{}, ErrBothLayouts
		}
		return Migration{}, nil
	case "":
		if !exists {
			return Migration{}, nil
		}
		users, err := store.Users(ctx)
		if err != nil {
			return Migration{}, err
		}
		if len(users) > 0 {
			return Migration{}, fmt.Errorf("%w, and auth.db already has users. Move one of them out of the data folder", ErrBothLayouts)
		}
		migration, err := copyAccount(ctx, legacy, options, store, rebind)
		if err != nil {
			return Migration{}, err
		}
		// The import is synced, and syncing the data folder keeps the
		// control database next to it, before any file leaves.
		if err := syncDir(dataDir); err != nil {
			return Migration{}, err
		}
		return migration, moveFiles(ctx, dataDir, migration.User, options, store)
	case movingState:
		user, err := meta(ctx, store, LegacyTenantMeta)
		if err != nil || user == "" {
			return Migration{}, errors.Join(err, errors.New("tenant: the migration lost track of its user folder"))
		}
		return Migration{User: user}, moveFiles(ctx, dataDir, user, options, store)
	default:
		return Migration{}, fmt.Errorf("tenant: unknown migration state %q", state)
	}
}

func meta(ctx context.Context, store control.ControlStore, name string) (string, error) {
	value, err := store.Meta(ctx, name)
	if errors.Is(err, control.ErrNotFound) {
		return "", nil
	}
	return value, err
}

func present(path string) (bool, error) {
	_, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

func copyAccount(ctx context.Context, legacy string, options history.Options, store control.ControlStore, rebind Rebind) (_ Migration, err error) {
	db, err := history.OpenWith(ctx, legacy, options)
	if err != nil {
		return Migration{}, fmt.Errorf("open the single-user database: %w", err)
	}
	account, err := db.LegacyAccount(ctx)
	if closeErr := db.Close(context.WithoutCancel(ctx)); err == nil {
		err = closeErr
	}
	if err != nil {
		return Migration{}, err
	}
	id := control.NewID()
	if first, err := meta(ctx, store, auth.FirstUserMeta); err != nil {
		return Migration{}, err
	} else if first != "" {
		id = first
	}
	batch := control.Import{Meta: map[string]string{auth.FirstUserMeta: id, LegacyTenantMeta: id, LegacyStateMeta: movingState}}
	migration := Migration{User: id}
	if account.Found {
		migration.Username = account.Account.Username
		batch.Users = append(batch.Users, control.User{
			ID: id, Username: account.Account.Username, PasswordHash: account.Account.PasswordHash,
			Stamp: account.Account.Stamp, Role: control.Admin, Created: time.Now(),
		})
		for _, session := range account.Sessions {
			moved, ok := moveSession(session, id, rebind)
			if !ok {
				continue
			}
			batch.Sessions = append(batch.Sessions, moved)
			if moved.Method == domain.OIDC && moved.Identity.Issuer != "" && moved.Identity.Subject != "" {
				batch.Identities = append(batch.Identities, control.Identity{Issuer: moved.Identity.Issuer, Subject: moved.Identity.Subject, User: id})
			}
		}
		migration.Sessions = len(batch.Sessions)
	}
	return migration, store.Import(ctx, batch)
}

// moveSession binds a saved session to its user. Sessions saved before sign-in
// stamps existed keep their stamp only in the session data.
func moveSession(session history.LegacySession, user string, rebind Rebind) (control.NewSession, bool) {
	data, stamp, err := rebind(session.Data, user)
	if session.Stamp != "" {
		stamp = session.Stamp
	}
	if err != nil || stamp == "" || session.Token == "" {
		return control.NewSession{}, false
	}
	method := session.Method
	if method != domain.OIDC {
		method = domain.Password
	}
	// The control store finds a session by the id derived from its token,
	// which is also the id its push devices were saved under.
	return control.NewSession{
		Token: session.Token, ID: auth.SessionID(session.Token), User: user, Stamp: stamp, Method: method,
		Identity: session.Identity, Data: data, Expiry: session.Expiry,
	}, true
}

func moveFiles(ctx context.Context, dataDir, user string, options history.Options, store control.ControlStore) error {
	dir := Dir(dataDir, user)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create the user folder: %w", err)
	}
	moves := [][2]string{
		{filepath.Join(dataDir, DatabaseName), filepath.Join(dir, DatabaseName)},
		{filepath.Join(dataDir, DatabaseName+"-wal"), filepath.Join(dir, DatabaseName+"-wal")},
		{filepath.Join(dataDir, DatabaseName+"-shm"), filepath.Join(dir, DatabaseName+"-shm")},
		{filepath.Join(dataDir, "uploads"), filepath.Join(dir, "uploads")},
	}
	if options.KeyFile == "" {
		key := filepath.Join(dataDir, history.KeyFileName)
		moves = append(moves, [2]string{key, filepath.Join(dir, history.KeyFileName)}, [2]string{key + ".lock", filepath.Join(dir, history.KeyFileName+".lock")})
	}
	for _, move := range moves {
		if err := ctx.Err(); err != nil {
			return err
		}
		from, err := present(move[0])
		if err != nil {
			return err
		}
		if !from {
			continue
		}
		to, err := present(move[1])
		if err != nil {
			return err
		}
		if to {
			return fmt.Errorf("tenant: both %s and %s exist. Keep one and start blabbrr again", move[0], move[1])
		}
		if err := os.Rename(move[0], move[1]); err != nil {
			return fmt.Errorf("move %s into the user folder: %w", filepath.Base(move[0]), err)
		}
	}
	// The user folder, its entry in data/users and the users entry in the
	// data folder are all on disk before the migration counts as done.
	for _, each := range []string{dir, filepath.Dir(dir), dataDir} {
		if err := syncDir(each); err != nil {
			return err
		}
	}
	return store.SetMeta(ctx, LegacyStateMeta, doneState)
}

func syncDir(dir string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	handle, err := os.Open(dir)
	if err != nil {
		return err
	}
	return errors.Join(handle.Sync(), handle.Close())
}
