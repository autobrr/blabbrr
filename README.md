# blabbrr

blabbrr is a self-hosted IRC client for tracker chat. It stays connected when you close your browser and syncs chat history and read markers across devices.

![The #lounge conversation in blabbrr on desktop](site/screenshots/showcase/chat.png)

## Run your own server

Install Go, Node.js, pnpm and Make. Run these commands from the repository root.

```sh
make build
./blabbrr create-user
./blabbrr serve
```

Open <http://127.0.0.1:7478> and sign in. Each server supports one account. If you skip `create-user`, the first visitor can claim it.

For access from other devices, put blabbrr behind an HTTPS reverse proxy and run `./blabbrr serve --secure-cookies`. See `./blabbrr serve --help` for all options.

**Keep `data/` and its backups private.** blabbrr stores IRC passwords, channel keys and the push signing key unencrypted in SQLite.

To check for updates, ask your agent to follow [the update-blabbrr skill](.agents/skills/update-blabbrr/SKILL.md). It finds existing servers and Rust desktop apps and asks which to update from `main`, the newest branch or the latest release.

## Connect to IRC

Choose **Add a network** in the sidebar. Pick a tracker, enter an IRC server such as `irc.example.net:6697`, or select **Import from soju**. blabbrr signs in and rejoins your channels after a reconnect.

## Development

The demo uses a local IRC simulator with 250,000 messages. No tracker account needed.

| Command | Action |
| --- | --- |
| `make demo` | Start the web demo at <http://127.0.0.1:7478> |
| `make rune-demo` | Open the Rune desktop prototype on the simulated network |
| `make parity-timing` | Check pane gestures, phone and desktop scrolling, and viewport changes in Chromium before building Rust |
| `make rune-check` | Test the desktop and web clients without opening a window |
| `make precommit` | Run linters, unit tests and client parity checks |

The desktop demo needs Rust, Bash, curl and OpenSSL. Install Chromium for `make rune-check` and add `golangci-lint` for `make precommit`.

## Licence

blabbrr is licensed under [GPL-2.0-or-later](LICENSE). It uses the session store and tracker definitions from [autobrr](https://github.com/autobrr/autobrr) and themes from [qui](https://github.com/autobrr/qui).
