package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/s0up4200/blabbrr/internal/api"
	"github.com/s0up4200/blabbrr/internal/auth"
	"github.com/s0up4200/blabbrr/internal/control"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/tenant"
)

// openControl prepares the data folder for several users and opens auth.db.
// A single-user folder moves into data/users/<id>/ the first time.
func openControl(ctx context.Context, config settings) (*control.SQLite, tenant.Migration, error) {
	if err := os.MkdirAll(config.DataDir, 0o700); err != nil {
		return nil, tenant.Migration{}, fmt.Errorf("create data folder: %w", err)
	}
	if _, err := startupDatabase(ctx, config.DataDir); err != nil {
		return nil, tenant.Migration{}, err
	}
	store, err := control.OpenSQLite(ctx, filepath.Join(config.DataDir, control.FileName))
	if err != nil {
		return nil, tenant.Migration{}, err
	}
	migration, err := tenant.MigrateLegacy(ctx, config.DataDir, history.Options{KeyFile: config.KeyFile}, store, api.RebindLogin)
	if err != nil {
		return nil, tenant.Migration{}, errors.Join(fmt.Errorf("move the single-user data into a user folder: %w", err), store.Close())
	}
	return store, migration, nil
}

// pendingTenant is the tenant that the first user will own. Imports and the
// server use it before anyone signs up. Of several processes that ask at
// once, all get the id that the first one stored.
func pendingTenant(ctx context.Context, store control.ControlStore) (string, error) {
	return store.ClaimMeta(ctx, auth.FirstUserMeta, control.NewID())
}

// tenantOf picks the user a command works on: the named one, the only one,
// or the tenant the first user will own.
func tenantOf(ctx context.Context, store control.ControlStore, username string) (string, error) {
	if username != "" {
		user, err := store.UserByName(ctx, username)
		if errors.Is(err, control.ErrNotFound) {
			return "", fmt.Errorf("there is no user called %q, list them with blabbrr list-users", username)
		}
		return user.ID, err
	}
	users, err := store.Users(ctx)
	if err != nil {
		return "", err
	}
	switch len(users) {
	case 0:
		return pendingTenant(ctx, store)
	case 1:
		return users[0].ID, nil
	}
	return "", fmt.Errorf("this server has %d users, choose one with --user", len(users))
}

// singleUserFolder reports a data folder from before several users that no
// server has moved yet. Its one history database sits in the data folder.
func singleUserFolder(dir string) (bool, error) {
	if _, err := os.Lstat(filepath.Join(dir, control.FileName)); !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	for _, name := range []string{databaseName, legacyDatabase} {
		if _, err := os.Lstat(filepath.Join(dir, name)); !errors.Is(err, os.ErrNotExist) {
			return err == nil, err
		}
	}
	return false, nil
}

// tenantDir resolves the folder of the user a command works on. A folder
// that no server has moved into users/ yet is used as it is, so a command
// never moves data on its own.
func tenantDir(ctx context.Context, config settings) (string, error) {
	if single, err := singleUserFolder(config.DataDir); err != nil || single {
		if single && config.User != "" {
			return "", errors.New("this data folder still holds a single user; start blabbrr once to move it before choosing one with --user")
		}
		return config.DataDir, err
	}
	store, _, err := openControl(ctx, config)
	if err != nil {
		return "", err
	}
	id, err := tenantOf(ctx, store, config.User)
	if err = errors.Join(err, store.Close()); err != nil {
		return "", err
	}
	dir := tenant.Dir(config.DataDir, id)
	return dir, os.MkdirAll(dir, 0o700)
}

// intoUser chooses the blabbrr user for importers whose --user names the
// user in the source.
const intoUser = "into-user"

// scoped points a command at one user's folder, which holds blabbrr.db, its
// key file and its uploads the way the data folder did before several users.
func scoped(load func() settings) (func() settings, func(*cobra.Command, []string) error) {
	var dir string
	scopedLoad := func() settings {
		config := load()
		if dir != "" {
			config.DataDir = dir
		}
		return config
	}
	prepare := func(command *cobra.Command, _ []string) error {
		config := load()
		if empty := command.Flags().Lookup("empty"); empty != nil && empty.Value.String() == "true" {
			// An import into an empty database reads no user's data.
			return nil
		}
		if into := command.Flags().Lookup(intoUser); into != nil && into.Changed {
			config.User = into.Value.String()
		}
		var err error
		dir, err = tenantDir(command.Context(), config)
		return err
	}
	return scopedLoad, prepare
}
