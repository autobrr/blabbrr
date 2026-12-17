package main

import (
	"bufio"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/s0up4200/blabbrr/internal/auth"
	"github.com/s0up4200/blabbrr/internal/history"
)

func createUserCommand(load func() settings) *cobra.Command {
	var username, password string
	command := &cobra.Command{
		Use:   "create-user",
		Short: "Create the account that signs in to the web client, without starting the server",
		RunE: func(command *cobra.Command, _ []string) error {
			config := load()
			enabled, _, err := config.OIDC.loginFlags()
			if err != nil {
				return err
			}
			if enabled {
				return errors.New("create-user cannot run while OpenID Connect is enabled. Start the server to create the account without a password")
			}
			return withAccounts(command.Context(), config, func(ctx context.Context, accounts *auth.Accounts) error {
				prompt := newPrompt(command)
				name, err := prompt.line(username, "Username: ")
				if err != nil {
					return err
				}
				secret, err := prompt.secret(password, "Password: ")
				if err != nil {
					return err
				}
				holder, _, err := accounts.Create(ctx, auth.Credentials{Username: name, Password: secret})
				if errors.Is(err, auth.ErrSetUp) {
					return errors.New("an account already exists, and blabbrr has only one; change its password with change-password")
				}
				if err != nil {
					return err
				}
				command.Printf("Created the account %q.\n", holder.Username)
				return nil
			})
		},
	}
	command.Flags().StringVar(&username, "username", "", "username for the new account (asked for when left out)")
	command.Flags().StringVar(&password, "password", "", "password for the new account (asked for when left out)")
	return command
}

func changePasswordCommand(load func() settings) *cobra.Command {
	var username, password string
	command := &cobra.Command{
		Use:   "change-password",
		Short: "Set a new password for the account and sign out every device",
		RunE: func(command *cobra.Command, _ []string) error {
			return withAccounts(command.Context(), load(), func(ctx context.Context, accounts *auth.Accounts) error {
				holder, err := accounts.Holder(ctx)
				if errors.Is(err, auth.ErrNoAccount) {
					return errors.New("there is no account yet. Start blabbrr to set it up")
				}
				if err != nil {
					return err
				}
				prompt := newPrompt(command)
				name := username
				if name == "" && password == "" && holder.HasPassword {
					name, err = prompt.line("", fmt.Sprintf("Username [%s]: ", holder.Username))
					if err != nil {
						return err
					}
				}
				name = cmp.Or(name, holder.Username)
				secret, err := prompt.secret(password, "New password: ")
				if err != nil {
					return err
				}
				if err := accounts.ResetPassword(ctx, name, secret); err != nil {
					return err
				}
				command.Printf("Changed the password of %q. Every device has to sign in again.\n", strings.TrimSpace(name))
				return nil
			})
		},
	}
	command.Flags().StringVar(&username, "username", "", "optional check that the account matches this username")
	command.Flags().StringVar(&password, "new-password", "", "the new password (asked for when left out)")
	return command
}

func withAccounts(ctx context.Context, config settings, use func(context.Context, *auth.Accounts) error) error {
	if err := os.MkdirAll(config.DataDir, 0o700); err != nil {
		return fmt.Errorf("create data folder: %w", err)
	}
	db, err := findDatabase(config.DataDir)
	if err != nil {
		return err
	}
	defer db.close()
	store, err := history.OpenWith(ctx, db.path, history.Options{KeyFile: config.KeyFile})
	if err != nil {
		return err
	}
	return errors.Join(use(ctx, auth.New(store, auth.Options{})), store.Close(context.WithoutCancel(ctx)))
}

type prompt struct {
	in  *bufio.Reader
	out io.Writer
	fd  int
	tty bool
}

func newPrompt(command *cobra.Command) prompt {
	fd := int(os.Stdin.Fd())
	return prompt{in: bufio.NewReader(command.InOrStdin()), out: command.ErrOrStderr(), fd: fd, tty: term.IsTerminal(fd)}
}

func (p prompt) line(given, question string) (string, error) {
	if given != "" {
		return given, nil
	}
	fmt.Fprint(p.out, question)
	answer, err := p.in.ReadString('\n')
	if err != nil && (!errors.Is(err, io.EOF) || answer == "") {
		return "", fmt.Errorf("read the answer: %w", err)
	}
	return strings.TrimRight(answer, "\r\n"), nil
}

func (p prompt) secret(given, question string) (string, error) {
	if given != "" || !p.tty {
		return p.line(given, question)
	}
	fmt.Fprint(p.out, question)
	typed, err := term.ReadPassword(p.fd)
	fmt.Fprintln(p.out)
	if err != nil {
		return "", fmt.Errorf("read the password: %w", err)
	}
	return string(typed), nil
}
