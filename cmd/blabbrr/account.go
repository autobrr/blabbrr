package main

import (
	"bufio"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/s0up4200/blabbrr/internal/auth"
	"github.com/s0up4200/blabbrr/internal/control"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/tenant"
)

func createUserCommand(load func() settings) *cobra.Command {
	var username, password string
	var admin bool
	command := &cobra.Command{
		Use:   "create-user",
		Short: "Create a user that signs in to the web client, without starting the server",
		Long: `Creates a user with a password. Each user has their own networks, history,
settings and notifications. The first user is always an admin.`,
		RunE: func(command *cobra.Command, _ []string) error {
			config := load()
			enabled, _, err := config.OIDC.loginFlags()
			if err != nil {
				return err
			}
			return withAccounts(command.Context(), config, func(ctx context.Context, accounts *auth.Accounts, _ control.ControlStore) error {
				if ready, err := accounts.Ready(ctx); err != nil || (enabled && !ready) {
					return cmp.Or(err, errors.New("create-user cannot create the first user while OpenID Connect is enabled. Start the server to create the owner without a password"))
				}
				prompt := newPrompt(command)
				name, err := prompt.line(username, "Username: ")
				if err != nil {
					return err
				}
				secret, err := prompt.secret(password, "Password: ")
				if err != nil {
					return err
				}
				role := control.Member
				if admin {
					role = control.Admin
				}
				holder, err := accounts.AddUser(ctx, auth.Credentials{Username: name, Password: secret}, role)
				if errors.Is(err, auth.ErrUserExists) {
					return fmt.Errorf("a user called %q already exists; change their password with reset-password", strings.TrimSpace(name))
				}
				if errors.Is(err, auth.ErrSetUp) {
					return errors.New("start blabbrr once first, so the sign-in provider's owner sets up this server")
				}
				if err != nil {
					return err
				}
				command.Printf("Created the %s %q.\n", roleName(holder.Role), holder.Username)
				return nil
			})
		},
	}
	command.Flags().StringVar(&username, "username", "", "username for the new user (asked for when left out)")
	command.Flags().StringVar(&password, "password", "", "password for the new user (asked for when left out)")
	command.Flags().BoolVar(&admin, "admin", false, "let the user manage the server")
	return command
}

func roleName(role control.Role) string {
	if role == control.Admin {
		return "admin"
	}
	return "user"
}

func listUsersCommand(load func() settings) *cobra.Command {
	return &cobra.Command{
		Use:   "list-users",
		Short: "List the users of this server",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			return withAccounts(command.Context(), load(), func(ctx context.Context, accounts *auth.Accounts, _ control.ControlStore) error {
				users, err := accounts.Users(ctx)
				if err != nil {
					return err
				}
				clients, err := accounts.Clients(ctx)
				if err != nil {
					return err
				}
				if len(users) == 0 {
					command.Println("There are no users yet. Create one with blabbrr create-user or in the web client.")
					return nil
				}
				table := tabwriter.NewWriter(command.OutOrStdout(), 0, 0, 2, ' ', 0)
				fmt.Fprintln(table, "USERNAME\tROLE\tSIGN-IN\tSTATE\tCREATED\tID\tNATIVE CLIENTS")
				for _, user := range users {
					signIn, state := "password", "active"
					if !user.HasPassword() {
						signIn = "provider"
					}
					if user.Disabled {
						state = "disabled"
					}
					fmt.Fprintf(table, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", user.Username, roleName(user.Role), signIn, state, user.Created.Local().Format(time.DateOnly), user.ID, cmp.Or(strings.Join(clients[user.ID], ", "), "-"))
				}
				return table.Flush()
			})
		},
	}
}

func deleteUserCommand(load func() settings) *cobra.Command {
	var confirm bool
	command := &cobra.Command{
		Use:   "delete-user USERNAME",
		Short: "Delete a user with their networks, history, uploads and sign-ins",
		Long: `Deletes a user, their sign-ins, linked provider identities and IRC tokens, and
removes their folder with the networks, history, settings and uploads in it.
Stop blabbrr first. This cannot be undone, so back up the user's folder under
users/ first if you may need it again.`,
		Args: cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			if !confirm {
				return errors.New("deleting a user removes their history for good; pass --yes to confirm")
			}
			config := load()
			return withAccounts(command.Context(), config, func(ctx context.Context, accounts *auth.Accounts, store control.ControlStore) error {
				user, err := accounts.DeleteUser(ctx, args[0])
				if errors.Is(err, auth.ErrNoUser) {
					return fmt.Errorf("there is no user called %q", args[0])
				}
				if err != nil {
					return err
				}
				// The deletion recorded the folder, so a removal that fails
				// here is retried when blabbrr next starts.
				if err := tenant.RemoveDeleted(ctx, config.DataDir, store); err != nil {
					return fmt.Errorf("deleted %q, but could not remove their folder yet; blabbrr retries at its next start: %w", user.Username, err)
				}
				command.Printf("Deleted %q and their history.\n", user.Username)
				return nil
			})
		},
	}
	command.Flags().BoolVar(&confirm, "yes", false, "confirm that the user's history goes away for good")
	return command
}

func resetPasswordCommand(load func() settings) *cobra.Command {
	var username, password string
	command := &cobra.Command{
		Use:     "reset-password",
		Aliases: []string{"change-password"},
		Short:   "Set a new password for a user and sign out their devices",
		RunE: func(command *cobra.Command, _ []string) error {
			config := load()
			return withAccounts(command.Context(), config, func(ctx context.Context, accounts *auth.Accounts, _ control.ControlStore) error {
				users, err := accounts.Users(ctx)
				if err != nil {
					return err
				}
				prompt := newPrompt(command)
				name := strings.TrimSpace(username)
				switch {
				case len(users) == 0:
					return errors.New("there is no user yet. Start blabbrr to set one up, or run blabbrr create-user")
				case name == "" && len(users) > 1:
					return errors.New("this server has several users, name one with --username")
				case name == "":
					name = users[0].Username
					if password == "" && users[0].HasPassword() {
						answer, err := prompt.line("", fmt.Sprintf("Username [%s]: ", name))
						if err != nil {
							return err
						}
						if answer = strings.TrimSpace(answer); answer != "" {
							name = answer
						}
					}
				}
				secret, err := prompt.secret(password, "New password: ")
				if err != nil {
					return err
				}
				holder, err := accounts.ResetPassword(ctx, name, secret)
				if errors.Is(err, auth.ErrNoUser) {
					return fmt.Errorf("%w: there is no user called %q", auth.ErrRefused, name)
				}
				if err != nil {
					return err
				}
				command.Printf("Changed the password of %q. Every device of theirs has to sign in again.\n", holder.Username)
				return nil
			})
		},
	}
	command.Flags().StringVar(&username, "username", "", "the user whose password changes; may be left out when the server has one user")
	command.Flags().StringVar(&password, "new-password", "", "the new password (asked for when left out)")
	return command
}

// revokeAutobrr ends a user's autobrr grants after their password changes.
func revokeAutobrr(ctx context.Context, config settings, user string) error {
	err := withTenantStore(ctx, config, user, func(store *history.Store) error { return store.RevokeAllAutobrr(ctx) })
	if err != nil {
		return fmt.Errorf("revoke the user's autobrr access: %w", err)
	}
	return nil
}

func ircTokenCommand(load func() settings) *cobra.Command {
	root := &cobra.Command{
		Use:   "irc-token",
		Short: "Manage the passwords that external IRC clients sign in with",
		Long: `Manages one password per external IRC client, so that each client can be
revoked on its own. blabbrr keeps only a hash of each password. No IRC listener
accepts them yet; a later release adds it.`,
	}
	var name string
	create := &cobra.Command{
		Use:   "create",
		Short: "Create a password for one IRC client and print it once",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			config := load()
			return withAccounts(command.Context(), config, func(ctx context.Context, accounts *auth.Accounts, store control.ControlStore) error {
				username, err := commandUser(ctx, store, config.User)
				if err != nil {
					return err
				}
				token, secret, err := accounts.IssueIRCToken(ctx, username, name)
				if err != nil {
					return err
				}
				command.PrintErrf("Created IRC token %s for %q on %q. It is shown only once:\n", token.ID, token.Name, username)
				_, err = fmt.Fprintln(command.OutOrStdout(), secret)
				return err
			})
		},
	}
	create.Flags().StringVar(&name, "name", "", "the device or client the password is for")
	_ = create.MarkFlagRequired("name")
	list := &cobra.Command{
		Use:   "list",
		Short: "List a user's IRC client passwords",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			config := load()
			return withAccounts(command.Context(), config, func(ctx context.Context, accounts *auth.Accounts, store control.ControlStore) error {
				username, err := commandUser(ctx, store, config.User)
				if err != nil {
					return err
				}
				tokens, err := accounts.IRCTokens(ctx, username)
				if err != nil {
					return err
				}
				table := tabwriter.NewWriter(command.OutOrStdout(), 0, 0, 2, ' ', 0)
				fmt.Fprintln(table, "ID\tNAME\tCREATED\tLAST USED")
				for _, token := range tokens {
					used := "never"
					if !token.LastUsed.IsZero() {
						used = token.LastUsed.Local().Format(time.DateTime)
					}
					fmt.Fprintf(table, "%s\t%s\t%s\t%s\n", token.ID, token.Name, token.Created.Local().Format(time.DateOnly), used)
				}
				return table.Flush()
			})
		},
	}
	revoke := &cobra.Command{
		Use:   "revoke ID",
		Short: "Stop one IRC client password from working",
		Args:  cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			config := load()
			return withAccounts(command.Context(), config, func(ctx context.Context, accounts *auth.Accounts, store control.ControlStore) error {
				username, err := commandUser(ctx, store, config.User)
				if err != nil {
					return err
				}
				if err := accounts.RevokeIRCToken(ctx, username, args[0]); err != nil {
					return err
				}
				command.Printf("Revoked IRC token %s of %q.\n", args[0], username)
				return nil
			})
		},
	}
	root.AddCommand(create, list, revoke)
	return root
}

// commandUser names the user a command works on: --user, or the only user.
func commandUser(ctx context.Context, store control.ControlStore, username string) (string, error) {
	if username != "" {
		return username, nil
	}
	users, err := store.Users(ctx)
	if err != nil {
		return "", err
	}
	if len(users) != 1 {
		return "", errors.New("choose a user with --user")
	}
	return users[0].Username, nil
}

func withAccounts(ctx context.Context, config settings, use func(context.Context, *auth.Accounts, control.ControlStore) error) error {
	store, _, err := openControl(ctx, config)
	if err != nil {
		return err
	}
	_, options, err := config.OIDC.loginFlags()
	if err != nil {
		return errors.Join(err, store.Close())
	}
	cleanup := tenantCleanup{config: config, ended: map[string][]string{}}
	options.SessionEnded = cleanup.sessionEnded
	options.PasswordChanged = func(ctx context.Context, user string) error { return revokeAutobrr(ctx, config, user) }
	err = use(ctx, auth.New(store, options), store)
	return errors.Join(err, cleanup.finish(ctx), store.Close())
}

// tenantCleanup does in the users' tenants what a running server does when a
// command ends sign-ins: it drops the notification devices bound to them.
type tenantCleanup struct {
	config settings
	ended  map[string][]string
}

func (c tenantCleanup) sessionEnded(_ context.Context, ended control.EndedSession) {
	c.ended[ended.User] = append(c.ended[ended.User], ended.ID)
}

func (c tenantCleanup) finish(ctx context.Context) error {
	var errs []error
	for _, user := range slices.Sorted(maps.Keys(c.ended)) {
		if err := withTenantStore(ctx, c.config, user, func(store *history.Store) error {
			for _, session := range c.ended[user] {
				if err := store.DropSessionPushDevices(ctx, session); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			errs = append(errs, fmt.Errorf("drop the notification devices of the ended sign-ins: %w", err))
		}
	}
	return errors.Join(errs...)
}

// withTenantStore opens the history database of user, if it exists.
func withTenantStore(ctx context.Context, config settings, user string, use func(*history.Store) error) error {
	path := tenant.Database(config.DataDir, user)
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	store, err := history.OpenWith(ctx, path, history.Options{KeyFile: config.KeyFile})
	if err != nil {
		return err
	}
	return errors.Join(use(store), store.Close(context.WithoutCancel(ctx)))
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
