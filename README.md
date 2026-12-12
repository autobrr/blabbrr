# blabbrr

blabbrr is a self-hosted IRC client for tracker chat. It stays connected while your devices sleep and syncs history and read markers across devices.

Pick a tracker and enter your details. blabbrr handles sign-in, invites and channel joins, even after a reconnect. You can also [add an IRC server or import networks from soju](#add-a-network).

**blabbrr is a prototype.** Check the [known limits](#known-limits) before using it with real accounts.

![blabbrr on a desktop with the Meridian theme](docs/screenshots/desktop-meridian.png)

## Try the demo

With Go, Node.js, pnpm and Make installed, run `make demo` and open <http://127.0.0.1:7478>.

The demo simulates an IRC network locally. It starts with 250,000 messages and keeps generating new ones. No tracker account needed.

The demo uses `demo-data-PROTOTYPE-wipe-me` by default. To run a second demo, give it separate `--listen`, `--sim-listen` and `--data-dir` values.

## Try the Rune desktop prototype

With the demo tools above plus Rust, Bash, curl and OpenSSL installed, run `make rune-demo` to chat on a simulated network with 250,000 messages. With Chromium installed, run `make rune-check` to test both clients without opening a window.

## Run your own server

Build the server and web client into one binary, then create your account and start the server.

```bash
make build
./blabbrr create-user
./blabbrr serve
```

Open <http://127.0.0.1:7478> and sign in. If you skip `create-user`, the first visitor can create the server's only account.

For phone access, put blabbrr behind an HTTPS reverse proxy and start it with `./blabbrr serve --secure-cookies`. For a subpath, add `--base-url /chat/` or your chosen path.

| Flag | Environment variable | Default |
| --- | --- | --- |
| `--listen` | `BLABBRR_LISTEN` | `127.0.0.1:7478` |
| `--data-dir` | `BLABBRR_DATA_DIR` | `data` |
| `--base-url` | `BLABBRR_BASE_URL` | `/` |
| `--secure-cookies` | `BLABBRR_SECURE_COOKIES` | Off |
| `--push-contact` | `BLABBRR_PUSH_CONTACT` | Built-in contact URL |

Set `--push-contact` to your email address or an HTTPS contact page for push services.

Select **Stay signed in on this device** for a 30-day session. Changing your password in **Settings → Account** signs out other devices. To reset it and sign out everywhere, run `./blabbrr change-password` with the same data directory as `serve`.

### Linux releases

Quick install and Docker Compose require the first stable release. Until then, build from source above.

**Linux x86_64 and ARM64**

```sh
curl -fsSL https://blabbrr.app/install.sh | sh
"$HOME/.local/bin/blabbrr" serve --data-dir "$HOME/.local/share/blabbrr"
```

**Docker Compose** · [compose.yaml](compose.yaml)

```sh
docker compose up -d
```

## Add a network

Choose **Add a network** in the sidebar.

- **Your tracker** — Search by name. The date under **Channels** shows when a member last checked the list. If there's no date, check your tracker's IRC page.
- **Another network** — Enter a server such as `irc.example.net:6697`, your nick and any channels to join. Find password fields under **More options**.
- **Import from soju** — Enter your soju address and credentials, then choose the networks to add. blabbrr connects through soju.

![Searching for retro in the tracker list](docs/screenshots/tracker-list.png)

## Chat and search

- **History** — Scroll back while new messages arrive. Open a search result to read the conversation around it.
- **Search** — Try `hardlinks in:#help after:7d` for the past week. Combine `from:zeph`, `has:link`, `is:mention` or `before:2026-12-01` with `"an exact phrase"` or `-word`.
- **Replies** — blabbrr addresses the sender by nick and can quote the start of an older message. On networks with reply tags, the reply links back to the original.
- **Appearance** — The web client displays IRC colours, bold and italics. Pick a theme in the sidebar. Group or hide joins and leaves under **Settings → Chat**.
- **Link previews** — Enable **Show previews** in **Settings → Chat**, or set a preference for one chat. The server fetches the title and image.
- **Channels** — See who's online. With the right permissions you can change the topic, set channel modes and moderate members.

| Shortcut | Action |
| --- | --- |
| `Ctrl+K` | Jump to a chat |
| `Ctrl+F` | Search history |
| `Ctrl+,` | Open settings |
| `Tab` | Complete a nick |
| `Alt+↑` / `Alt+↓` | Choose a message to reply to |

On macOS, use `Cmd` in place of `Ctrl`.

## Notifications

Open blabbrr over HTTPS. On iPhone or iPad, add it to the Home Screen and launch it from there. On each device, go to **Settings → Notifications** and select **Notify me on this device**.

Private messages and mentions trigger alerts. Under **What pings you**, add words or phrases to match alongside your nick. New rules apply to future messages.

Read a message on any device within three seconds to cancel its alert. Several mentions in the same chat during that window share one alert with the latest message. Muted chats stay silent. Tap an alert to jump to the message.

## Known limits

- **Accounts** — Each server supports one user across multiple devices.
- **Storage** — blabbrr hashes your sign-in password. It stores IRC passwords, channel keys and the push signing key unencrypted in SQLite. Keep the data directory and backups private.
- **Custom networks** — **Another network** only accepts one connection per hostname, even on different ports.
- **Sending** — The web client retries temporary failures up to five times while open. If the message still fails, choose **Try again**, **Edit** or **Discard**.
- **Search** — Message search ignores case for A–Z. For other letters, match the original case.
- **Notifications** — Alerts go to all subscribed devices. blabbrr keeps the 16 most recent subscriptions.
- **Files** — You can share links, but you can't upload files.

## Development

The Go server embeds the React and TypeScript web client. Clients send HTTP requests and receive updates over a resumable event stream.

| Directory | Responsibility |
| --- | --- |
| `internal/ircconn`, `internal/bouncer` | IRC connections, reconnects, messages and read markers |
| `internal/history` | SQLite storage, pagination and search |
| `internal/api`, `internal/hub` | HTTP endpoints and live events |
| `internal/auth`, `internal/push` | Sign-in, sessions and push notifications |
| `internal/presets`, `internal/replies` | Tracker setup and reply formatting |
| `web/src/core`, `web/src/ui` | Client state and React views |

```bash
make precommit       # Lint and run Go and web unit tests
make test-deadlock   # Check for deadlocks
make test-race       # Run the Go race detector
make e2e             # Run browser checks with make demo running
make bench           # Benchmark search and pagination
make presets         # Regenerate tracker presets from autobrr
make themes          # Regenerate themes from qui
```

### Scrollback and IRC checks

With the demo running, simulate 300 ms of latency per history page and scroll at 6,000 pixels per second.

```bash
BLABBRR_PAGE_DELAY=300 BLABBRR_SCROLL_SPEED=6000 node web/e2e/scroll.mjs
```

For a local [Ergo](https://ergo.chat) server, run `node web/e2e/real-server.mjs` from the repository root. It checks TLS sign-in, two-way chat and encrypted notifications through a simulated push service. It then sends 30,000 messages, checks storage and tests scrolling.

Set `BLABBRR_ERGO` and `BLABBRR_BIN` to the two binaries, `BLABBRR_ERGO_HOME` to the directory containing `ircd.yaml`, and `BLABBRR_ERGO_CERT` to the server certificate. The push service uses the same certificate and looks for `key.pem` beside it unless you set `BLABBRR_ERGO_KEY`.

## Licence

blabbrr is licensed under the [GNU General Public License](LICENSE), version 2 or, at your option, any later version (`GPL-2.0-or-later`).

blabbrr uses the session store and tracker definitions from [autobrr](https://github.com/autobrr/autobrr) and themes from [qui](https://github.com/autobrr/qui).
