# blabbrr

blabbrr keeps you on IRC and gives you a chat client in the browser and on your phone. It is one program that you host yourself. It stays connected while your devices sleep, stores every line, and shows the same history everywhere.

It is built for tracker IRC. Pick your tracker from a list, fill in what that tracker asks for, and blabbrr signs in and joins the channels for you.

**blabbrr is a prototype.** It runs and it is tested, but it has been on a public IRC network only once, for a short test. Read [What is missing](#what-is-missing) before you rely on it.

![blabbrr on a desktop with the Meridian theme](docs/screenshots/desktop-meridian.png)

## Try the demo

You need Go, Node and pnpm.

```bash
make demo
```

Open <http://127.0.0.1:7478>. The demo runs a simulated IRC network on your machine with 250,000 lines of history and people who keep talking. Nothing leaves your machine. The demo keeps its data in `demo-data-PROTOTYPE-wipe-me`, which you can delete at any time.

To run a second demo next to the first, give it its own `--listen`, `--sim-listen` and `--data-dir`.

## Try the Rune desktop prototype

With Rust, Go, Bash, curl and OpenSSL installed, run `make rune-demo` to chat on a simulated network with 250,000 messages. Run `make rune-check` to test the same screen without opening a window.

## Run it

```bash
make build
./blabbrr serve
```

| Flag | Environment variable | Default | What it does |
| --- | --- | --- | --- |
| `--listen` | `BLABBRR_LISTEN` | `127.0.0.1:7478` | The address of the web client. |
| `--data-dir` | `BLABBRR_DATA_DIR` | `data` | The folder for the database. |
| `--base-url` | `BLABBRR_BASE_URL` | `/` | The path that blabbrr is served under, such as `/blabbrr/`, when a reverse proxy serves it in a folder. |
| `--secure-cookies` | `BLABBRR_SECURE_COOKIES` | off | Set this when blabbrr is behind HTTPS. |
| `--push-contact` | `BLABBRR_PUSH_CONTACT` | the blabbrr project page | An https link or an email address where a push service can reach the person who runs this server. |

The first person to open blabbrr creates its one account, so open it yourself right after the first start. To use it from your phone, put it behind a reverse proxy with HTTPS and set `--secure-cookies`. A phone can install the page as an app only over HTTPS.

With Stay signed in ticked, you stay signed in for 30 days, also when blabbrr restarts. A new password signs out every other device, and `blabbrr change-password` sets one from the terminal.

## Use it on your phone

Open blabbrr on your phone over HTTPS and add it to the home screen. It opens in its own window. Without a connection it still opens, says that the server did not answer, and lets you try again.

To get notifications, press the bell in the sidebar and then "Notify me on this device". A notification comes when someone mentions you or sends you a private message. Tap it to open that line.

- blabbrr waits 3 seconds before it sends a notification. If you read the line on another device in that time, no notification comes.
- Several mentions in one channel give one notification, with the newest line.
- Muted channels send no notifications.
- On an iPhone, add blabbrr to the home screen first. Safari offers notifications only to a web app on the home screen.

A notification goes through the push service of your phone's browser, which is run by Apple, Google or Mozilla. The text is encrypted for your device, so the push service cannot read it.

## Add a network

Press "Add a network" at the bottom of the sidebar.

![The tracker list, narrowed by typing](docs/screenshots/tracker-list.png)

- **A tracker.** The list holds 121 trackers. Each form asks only for what that tracker needs, and the rest is under "More options".
- **Another network.** For any other IRC server, give the server as `host:port`, a nick and the channels. An account and a server password are optional.

blabbrr signs in again and joins the channels again after every reconnect.

## What it does

- **Scrollback.** History loads before you reach it, in both directions, and further ahead the faster you scroll. The line you are reading stays where it is. A channel opens where you left off.
- **Search.** Type words, or narrow the search with `from:nick`, `in:#channel`, `has:link`, `is:mention`, `after:2026-12-01`, `before:7d`, `"an exact phrase"` and `-word`. The search box shows how it read each filter. Press Enter on a result to go to that line in its channel.
- **Replies.** Reply to a line and blabbrr adds the nick and, when the line is far back, its first words, so that people on other clients can follow. On servers that support reply tags, the reply also links to the line.
- **Notifications.** Mentions and private messages reach your phone when the app is closed. See [Use it on your phone](#use-it-on-your-phone).
- **Link previews.** To see a title and picture under a link, turn on Show previews in Chat settings. You can also choose previews for individual chats.
- **Sending.** Your line shows the moment you press Enter. If the connection is away, the line waits and goes out once. If it fails, you can try again, edit it, or discard it.
- **Themes.** The 51 themes of [qui](https://github.com/autobrr/qui) and one of blabbrr's own, each in light and dark where the theme has both.
- **Keyboard.** `Ctrl+K` jumps to a channel, `Ctrl+F` searches, `Tab` completes a nick, and `Alt+Up` and `Alt+Down` pick the line to reply to.

## What is missing

- blabbrr has connected to its simulated network, to an [Ergo](https://ergo.chat) server on the same machine, and once to Ergo's public test network. It has never connected to a tracker.
- One user per server.
- IRC account passwords and the key that signs notifications are stored unencrypted in the database.
- Notifications were tested on an iPhone through Apple's push service, and with a stand-in push service on the same machine. They were never tested on Android, or with the push service of Google or Mozilla.
- Every device that has notifications on gets each notification, unless you read the line within 3 seconds.
- No file uploads.
- Colours and bold in IRC lines are removed, not shown.
- Search ignores case only for the letters a to z.
- A line waits about 40 seconds for a network that is away. After that, you have to press "Try again".
- Two networks on the same host cannot be added as "Another network", because the host is the name.
- The tracker forms use the help texts of autobrr, and some of them speak about a bot.

## How it is built

The server is Go and the client is TypeScript with React. Each part hides one job behind a small interface, and lint rules stop other parts from going around it.

| Part | Its job |
| --- | --- |
| `internal/ircconn` | One IRC connection: sign-in, reconnect, send. The only code that speaks IRC. |
| `internal/bouncer` | Puts every change in one order: lines in, lines out, networks, read markers. |
| `internal/history` | The database. The only code that runs SQL. Paging and search live here. |
| `internal/hub` | Sends events to the open pages. A slow page is dropped, and it catches up. |
| `internal/api` | HTTP: the REST calls and the event stream, which resumes after a drop. |
| `internal/auth` | The one account: its password, the limit on wrong guesses, and which sign-ins still hold. |
| `internal/presets` | The tracker list, generated from the tracker definitions of autobrr. |
| `internal/replies` | The text of a reply. |
| `internal/push` | Notifications to phones: it waits 3 seconds, drops a line that was read, and forgets a phone that is gone. |
| `web/src/core` | Transport, the timeline, the session and the notification switch, with no React. |
| `web/src/ui` | The screens, on shadcn components. |

The rules are in `.golangci.yml` for Go and in `web/scripts/lint` for the client. Each message of a rule says what to call in place of the forbidden import.

```bash
make precommit       # lint and unit tests, Go and web
make test-deadlock   # the Go tests with lock checking
make test-race       # the Go tests with the race detector
make e2e             # browser checks, also of install and notifications; needs `make demo` running
make bench           # search and paging speed
make presets         # write the tracker list again from autobrr
make themes          # write the theme files again from qui
```

To check scrollback on a slow connection, run `BLABBRR_PAGE_DELAY=300 BLABBRR_SCROLL_SPEED=6000 node e2e/scroll.mjs` in `web`. It delays each page of history by 300 ms and scrolls up at 6,000 px a second.

`web/e2e/real-server.mjs` runs blabbrr against a real Ergo server on `127.0.0.1`. It signs in over TLS, chats both ways, and checks that a private message reaches a stand-in push service and that only the device can read it. Then it sends 30,000 lines through the server, checks that blabbrr stored each one, and runs the scroll check on that history.

It needs the paths of an Ergo binary, an Ergo folder with `ircd.yaml`, the server certificate and the blabbrr binary in `BLABBRR_ERGO`, `BLABBRR_ERGO_HOME`, `BLABBRR_ERGO_CERT` and `BLABBRR_BIN`. The stand-in push service uses the same certificate, with the key in `key.pem` next to it or in `BLABBRR_ERGO_KEY`.

## Licence

blabbrr links the session store of [autobrr](https://github.com/autobrr/autobrr), ships a tracker list that is generated from autobrr's tracker definitions, and ships the themes of qui. All three are GPL-2.0-or-later, so a release of blabbrr must be GPL-2.0-or-later too. The repository has no licence file yet.
