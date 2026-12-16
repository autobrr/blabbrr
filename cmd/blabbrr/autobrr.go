package main

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/s0up4200/blabbrr/internal/bouncer"
	"github.com/s0up4200/blabbrr/internal/history"
)

func autobrrCommand(load func() settings) *cobra.Command {
	root := &cobra.Command{Use: "autobrr", Short: "Manage read-only access to live IRC announcements"}
	run := func(command *cobra.Command, args []string) error {
		ctx := command.Context()
		config := load()
		db, err := findDatabase(config.DataDir)
		if err != nil {
			return err
		}
		defer db.close()
		if _, err := os.Stat(db.path); err != nil {
			return fmt.Errorf("find the blabbrr database: %w", err)
		}
		store, err := history.OpenWith(ctx, db.path, history.Options{KeyFile: config.KeyFile})
		if err != nil {
			return err
		}
		var password string
		if len(args) == 1 {
			err = store.RevokeAutobrr(ctx, args[0])
		} else {
			password, err = bouncer.IssueAutobrrGrant(ctx, store, args[0], args[1:])
		}
		if err = errors.Join(err, store.Close(context.WithoutCancel(ctx))); err != nil {
			return err
		}
		if password != "" {
			_, err = fmt.Fprintln(command.OutOrStdout(), password)
		}
		return err
	}
	root.AddCommand(
		&cobra.Command{Use: "grant NETWORK CHANNEL [CHANNEL...]", Short: "Replace this network's grant and print its new autobrr password once", Args: cobra.MinimumNArgs(2), RunE: run},
		&cobra.Command{Use: "revoke NETWORK", Short: "Stop sharing this network with autobrr", Args: cobra.ExactArgs(1), RunE: run},
	)
	return root
}
