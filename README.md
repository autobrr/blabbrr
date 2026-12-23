# blabbrr

> [!CAUTION]
> **blabbrr is not ready for production.** Use it at your own risk.

blabbrr is a self-hosted client for any IRC network. Its server stays connected for the browser and Rune desktop clients. You can [send live announcements to autobrr](#send-live-announcements-to-autobrr) over that same IRC connection and [choose how much history to keep](#manage-message-history).

![The #lounge conversation in blabbrr on desktop](site/screenshots/showcase/chat.png)

## Run your own server

### Quick install on Linux

On x86_64 or ARM64, install blabbrr in `~/.local/bin` and start the server.

```sh
curl -fsSL https://blabbrr.app/install.sh | sh
"$HOME/.local/bin/blabbrr" serve --data-dir "$HOME/.local/share/blabbrr"
```

### Docker Compose

Save [compose.yaml](compose.yaml) and run this command in the same directory.

```sh
docker compose up -d
```

It uses `ghcr.io/autobrr/blabbrr:latest`, the newest release. Until the first stable release, that's the newest beta. To stay on one release, use its tag, such as `v0.1.0-beta.1`.

`ghcr.io/autobrr/blabbrr:main` tracks unreleased changes on the `main` branch and may break at any time. To stay on a specific build, use `ghcr.io/autobrr/blabbrr:sha-<short>` with the first seven characters of the commit SHA.

### Build from source

Install Go, Node.js, pnpm, Make, Rust and Cargo, then add the WebAssembly target with `rustup target add wasm32-unknown-unknown`. Run these commands from the repository root.

```sh
make build
./blabbrr create-user
./blabbrr serve
```

### First sign-in

Open <http://127.0.0.1:7478> on the server and create your account. If you ran `create-user`, sign in instead. The first user is an admin. Each user has their own networks, history, settings, uploads and alerts, and no user can see another's. On a password-only install, the first visitor can claim the server if you skip `create-user`.

To sign in with Authentik or Authelia in the browser and Rune, follow [the OpenID Connect guide](docs/oidc.md). On a server with one user, every admitted identity reaches that user, so restrict access in both your provider and blabbrr before exposing the server. On a fresh OIDC install, skip `create-user` so blabbrr creates the first user without a password at startup. If you remove the provider, [set a password from the command line](docs/oidc.md#recover-a-passwordless-server-or-reset-a-forgotten-password) to regain access.

### Access from other devices

The web client and Rune send your blabbrr password only over HTTPS, or over HTTP to `127.0.0.1` or `[::1]` on the same machine. This covers signing in, creating the first account and changing your password. They refuse plain HTTP to any other address, including `http://localhost`. They also refuse plain HTTP over a VPN or tunnel, such as `http://100.x.y.z:7478`, because they cannot see the tunnel. Use `http://127.0.0.1` with the same port locally. An SSH tunnel to `127.0.0.1` also works.

To use a reverse proxy, point it at `127.0.0.1:7478`. Add `--secure-cookies` to the `serve` command or set `BLABBRR__SECURE_COOKIES=true` in the server's environment. With [Caddy](https://caddyserver.com/docs/quick-starts/reverse-proxy), point your domain at the server and put this in a `Caddyfile`. Caddy gets the certificate itself.

```caddyfile
chat.example.com {
    reverse_proxy 127.0.0.1:7478
}
```

For nginx, see the subpath and upload example under [Share files](#share-files). With [Tailscale Serve](https://tailscale.com/docs/features/tailscale-serve), run `tailscale serve --bg 7478` on the server and open the `https://` address it prints.

In Rune, change the saved server address with **Change server** on its sign-in screen. See `./blabbrr serve --help` for all options.

### Users

Each user's data sits in its own folder, `data/users/<id>/`, with its own `blabbrr.db`, key file and uploads. Users, sign-ins, linked provider identities and IRC tokens live in `data/auth.db`.

- `./blabbrr create-user` adds a user. Pass `--admin` to let them manage the server. The first user is always an admin. Usernames cannot contain `/`, because IRC clients sign in as `user/network`.
- `./blabbrr list-users` lists the users with their role, sign-in method and the versions of Rune and the phone clients they are signed in with. The apps send only their name and version, and the server stores them in `data/auth.db` with the sign-in and deletes them with it.
- `./blabbrr reset-password --username NAME` sets a new password, signs out that user's devices and revokes their autobrr grants. `change-password` is the same command.
- `./blabbrr delete-user NAME --yes` removes a user, their sign-ins and their folder for good. Stop blabbrr first. If the folder cannot be removed, blabbrr retries at its next start. No later user gets a deleted user's folder.
- `./blabbrr irc-token create --name DEVICE` prints a password for one external IRC client, and `irc-token list` and `irc-token revoke ID` manage them. See [Use your own IRC client](#use-your-own-irc-client).

These commands use `./blabbrr` from a source build. After a quick install, use `"$HOME/.local/bin/blabbrr"` and add `--data-dir "$HOME/.local/share/blabbrr"`. With Docker Compose, use `docker compose run --rm blabbrr`, such as `docker compose run --rm blabbrr list-users`.

Commands that work on one user's data, such as `storage`, `encryption`, `autobrr` and the importers, take `--user NAME` when the server has more than one user. The importers call it `--into-user`, because their own `--user` picks the user in the source.

**Upgrading from a single-user server.** Back up `data/` first. The first start of this version moves `data/blabbrr.db`, its journals, `blabbrr.key` and `data/uploads` into the first user's folder, and copies your username, password, live sign-ins and provider sign-ins into `data/auth.db`. A key file set with `--encryption-key-file` stays where it is and every user's folder uses it. The user commands above move the folder the same way. Until then, the per-user commands work on the old layout in place. An older build finds no `data/blabbrr.db` after the move and starts empty, so roll back by restoring your backup.

**Keep `data/` and its backups private.** blabbrr encrypts IRC passwords, channel keys, invite commands, On connect credentials and the push signing key in SQLite. Messages, uploads and the rest of the database stay readable, and the default key file sits in the same folder. See [Protect saved credentials](#protect-saved-credentials).

**Breaking change for file links.** Before you stop the server, [choose whether to keep hosting files](#share-files). The upgrade turns off new uploads and takes old links offline unless you opt in with a positive limit. See the [release notes](docs/release-notes.md).

**Breaking change for existing servers.** Before running the new binary or restarting, rename every `BLABBRR_` or `SNUG_` environment variable to use `BLABBRR__` and keep its value. blabbrr ignores the old names, and a different data directory can make your server look empty.

| Old name | New name |
| --- | --- |
| `BLABBRR_DATA_DIR` | `BLABBRR__DATA_DIR` |
| `BLABBRR_ENCRYPTION_KEY_FILE` | `BLABBRR__ENCRYPTION_KEY_FILE` |
| `BLABBRR_LISTEN` | `BLABBRR__LISTEN` |
| `BLABBRR_PUBLIC_URL` | `BLABBRR__PUBLIC_URL` |

**Before upgrading an existing server**, stop it and [back up its data](#back-up-or-compress-history) with the new binary. Do this before starting the server or running commands that write to its database. The upgrade needs exclusive access to the database. If another process has it open, stop that process and try again. The new format keeps existing messages in place. Older versions can open only the pre-upgrade copy. The server now [compresses older messages](#compress-older-messages-in-the-background) automatically. Your retention settings stay the same.

To check for updates, ask your agent to follow [the update-blabbrr skill](.agents/skills/update-blabbrr/SKILL.md). It finds existing servers and Rust desktop apps and asks which to update from `main`, the newest branch or the latest release.

On macOS, release builds are signed with an Apple Developer ID and notarized, so macOS can verify them and updates keep you signed in. A build from source asks for Keychain access again after each update, so choose **Always Allow** to stay signed in.

### Lost devices

When **Stay signed in on this device** is on (the default), a lost phone or computer running Rune or a phone client stays signed in until your password changes. On another device, open **Settings → Account → Change password** to sign out every other device. That also stops your autobrr grants, which you must [issue again](#send-live-announcements-to-autobrr). If you forgot your password or sign in through OpenID Connect, the person who runs the server can run `./blabbrr reset-password --username NAME` to sign out all your devices.

## Get Rune for desktop

[Download Rune](https://blabbrr.app/#clients) for macOS (Apple silicon) or Linux (x86_64 AppImage). On Linux, make the AppImage executable before you open it.

```sh
chmod +x blabbrr-linux-x86_64.AppImage
```

Open Rune, enter your server address and sign in.

## Connect to IRC

Choose **Add a network** in the sidebar. Choose **Another network** to enter any IRC server address, such as `irc.example.net:6697`, or pick a tracker from the list. blabbrr signs in, records history and rejoins your channels after a reconnect. No separate bouncer is required.

If you already use soju, choose **Import from soju** and find your networks. Import the checked networks to keep using soju, or [switch a network to direct IRC](#switch-from-soju-to-direct-irc) to share it with autobrr.

If the IRC network behind soju stops supporting message tags, blabbrr sends replies as plain text until support returns.

### Switch from soju to direct IRC

You can move one network at a time in the web client or Rune. A switch keeps the chats, bookmarks, read positions and storage rules already in blabbrr. Messages stored only in soju stay there.

1. [Back up blabbrr](#back-up-or-compress-history) and restart the server. In **Add a network**, choose **Import from soju**, sign in and select **Move to direct IRC** under the network. If several connections match, choose which one to replace.
2. Check the IRC server, port, TLS and nick. The IRC username can differ from the SASL account. Enter the upstream passwords you need. blabbrr doesn’t reuse your soju login.
3. Review the channels. Check for missing ones if soju couldn’t confirm the whole list. Detached, parted and hidden channels start unchecked. Enter any channel keys and invite commands. An invite is the bot’s nick followed by a space and the message. The bot receives it on every connection.
4. Pause that upstream in soju to free the nick. You can miss messages while it’s paused. Confirm the backup and pause, then choose **Connect and switch**. blabbrr tries the login and every selected channel before saving the connection.
5. Check the network and channels. If a check fails, the old connection stays saved. Correct the settings and retry, or resume the network in soju. After a successful switch, leave the old upstream paused to avoid a nick conflict.

blabbrr leaves your soju installation and other networks alone. A failed attempt can still send the invite commands you supplied to the IRC server.

### Trust a specific IRC certificate

Before choosing **Trust this certificate** on a failed connection or during **Move to direct IRC**, verify the SHA-256 fingerprint of the server's leaf certificate separately with the server admin. You can also enter space-separated fingerprints next to the TLS checkbox in **Add a network** or manage them in **Edit network**, using uppercase or lowercase hex with optional colons.

With fingerprints saved for a network, blabbrr accepts only the listed certificates and rejects all others, ignoring issuer, expiration and hostname. Remove the last fingerprint to restore normal TLS verification.

### Use your own IRC client

IRC clients such as irssi, WeeChat, HexChat or Halloy can share your chat with the web and desktop clients. Start blabbrr with a TLS listener for them. It is off by default and separate from the autobrr listener.

```sh
./blabbrr serve --irc-listen 0.0.0.0:6697 \
  --irc-cert /path/to/cert.pem --irc-key /path/to/key.pem
```

In the client, connect to that address with TLS and sign in with SASL PLAIN, or with a server password where SASL is missing. Use your blabbrr username and either your password or an IRC token from `./blabbrr irc-token create --name DEVICE`. An IRC token keeps working after a password change and can be revoked on its own.

Each connection follows one network. With one network, sign in as `USERNAME`. With more than one, sign in as `USERNAME/NETWORK`, such as `silt/Libera`. With SASL put that in the SASL username. With a server password put it in the client's username setting. Clients that support soju's bouncer networks, such as Goguma and senpai, can sign in as `USERNAME` and list your networks and open each one themselves. They see networks you add, rename or remove in blabbrr. Add and edit networks in blabbrr itself.

The client sees your channels, topics and members when it connects. Messages it sends go to the network, into your history and to every other client. Raw commands such as `WHOIS` or `LIST` answer only the client that sent them. `QUIT` disconnects only that client, and blabbrr stays on the network. While no client is attached to a network, auto away can mark you away there.

A client can ask for `away-notify`, `account-notify`, `chghost` and `extended-join`. It then hears when someone in its channels goes away or comes back, signs in or out, or gets a new host, and each join names the person's account and real name. blabbrr passes on what the network sends. A network without these capabilities sends no changes, and its joins show no account and the nick as the real name. `WHO` and `WHOIS` still tell you who was away before the client connected.

Clients that support IRCv3 chat history load older messages from blabbrr when they need them, including compressed history. Other clients get the last 50 messages of each channel and up to 200 unread messages of each private conversation when they connect, with a notice when more are waiting. Clients that support IRCv3 read markers share read positions with the web and desktop clients. Reading a conversation in one of them clears it everywhere and stops its pending notifications.

### Send live announcements to autobrr

blabbrr can share its direct IRC connection with one autobrr client per network. The listener is off by default. autobrr can read new channel messages but cannot send commands upstream or fetch history. A full queue, a failed history write or a delay of more than two seconds closes the feed. A reconnect starts with live announcements. Anything missed stays out of autobrr.

1. Disable the network in autobrr. In blabbrr, connect directly to the IRC server and join the channels. Keep invite commands and channel keys in blabbrr.
2. Start blabbrr with a private TLS listener. This example assumes both programs run on the same host and autobrr trusts the certificate for `localhost`.

   ```sh
   ./blabbrr serve --autobrr-listen 127.0.0.1:6698 \
     --autobrr-cert /path/to/cert.pem --autobrr-key /path/to/key.pem
   ```

3. In a second terminal, grant access using the network and channel names saved in blabbrr. Use the same `--data-dir` as the server. Copy the password printed once by this command.

   ```sh
   ./blabbrr autobrr grant 'My network' '#announce' '#pre'
   ```

4. In autobrr, edit the disabled network. Keep the original IRC server, port, nick and indexer channels. Turn on **Bouncer**, enter `localhost:6698` and enable TLS with certificate verification. Paste the new password into **Network password**, set **Identification** to **NONE** and turn off bot mode. Clear saved invite commands and channel keys.
5. Check the saved bouncer address before enabling the network. A blank address makes autobrr connect to the original server. Check that the channels reach **Monitoring**.

Run `./blabbrr autobrr revoke 'My network'` to stop sharing. Running `grant` again replaces that network's password and channel list.

Changing your nick or NickServ password keeps the grant as long as the saved **Account** field stays the same, even across a restart. If **Account** is blank, NickServ may use your nick to choose an account. Revoke the grant first if you intend to switch accounts that way.

Changing **Account**, the server address, TLS setting, upstream or server password revokes access, as does removing a granted channel. Resetting your blabbrr password revokes all your autobrr grants.

The web and desktop clients ask before saving a change that revokes a grant or leaving a channel autobrr reads. Cancel to keep monitoring, or confirm to end access to all the granted channels on that network. If your client cannot show the confirmation, make the change in the updated web client.

**Upgrading after a lost grant**

Restarting or upgrading blabbrr cannot recover a deleted grant. Run the grant command again with every channel autobrr should read on that network. Copy the new password into **Network password** in autobrr and check that the channels reach **Monitoring**.

### Move from The Lounge

For a fresh setup, stop blabbrr and run the importer for The Lounge. Like the soju and Quassel importers, it [compresses older messages](#compress-older-messages-in-the-background) by default. Pass `--compress=false` to skip compression during the import. To keep your current connections, [copy just the history](#copy-just-the-history).

```sh
./blabbrr import-thelounge --from ~/.thelounge
```

Point `--from` at the folder that holds `users` and `logs` (the volume mounted at `/var/opt/thelounge` in Docker installs), or leave it out to use `THELOUNGE_HOME` and then `~/.thelounge`. Pass `--user` if The Lounge has more than one user, and `--data-dir` if blabbrr does not use the default `data` folder.

- Copies each network (server address, TLS, nick, server password and SASL login), its channels with keys and mute settings, open private chats and SQLite message history (imported as read).
- Turns on-connect NickServ `identify` commands into the network's account login, and `/msg` commands (such as messages to an invite bot) into invite commands.
- Does not copy other on-connect commands, client certificate logins or proxy settings, and reports them when it finishes.

The storage budget covers the resulting database and uploads. An import also needs temporary disk space for SQLite's write-ahead log. The importer estimates that space before committing, but other programs can still use it. If the importer runs out of space, it rolls back the import. Free up space before trying again.

The importer never changes The Lounge's files, and it skips networks blabbrr already has under the same name so you can run it again without duplicates. Stop The Lounge before you start blabbrr so both clients do not sign in with the same nick.

Import before you add other networks. If blabbrr already has history, Mentions and searches across all networks list the imported messages above it.

#### Copy just the history

If you already use blabbrr, or The Lounge no longer has settings for a network, use `import-thelounge history`. It reads a **standalone SQLite backup** of one user's `logs/<user>.sqlite3`. It never reads the user's configuration. Existing connections, channel keys and autojoins stay in the copy.

Stop blabbrr and back up its data directory first. Leave it stopped until you switch directories. Use SQLite's backup command to include changes in the WAL. Keep both backups private.

```sh
sqlite3 -readonly ~/.thelounge/logs/alex.sqlite3 ".backup '../lounge.sqlite3'"
./blabbrr import-thelounge history --from ../lounge.sqlite3
```

The first run lists network UUIDs and row counts, then asks you to choose one. Use the UUID from the log even if the network was removed. Preview a merge with the existing network's ID (`--into`) or exact name (`--into-name`). Matching names alone never trigger a merge.

```sh
./blabbrr import-thelounge history --from ../lounge.sqlite3 --network UUID \
  --data-dir ./data --into-name Lantern --overlap match
```

Replace `UUID` with the printed value. To recover a network as a disconnected archive, use `--name "Recovered chats"` in place of `--into-name Lantern`. Use `--empty` in place of `--data-dir ./data` to start from scratch.

Check the counts, then add `--output ../with-lounge` to write and verify a new directory. Unsupported events such as invites and away updates, unreadable messages, rows without a destination and rows from other networks are left out. The [soju import instructions](#copy-saved-history-from-soju) explain the same overlap choices, event filters, resume option and switch to the verified copy.

### Copy saved history from soju

The direct IRC switch keeps history already in blabbrr. If older messages are still in soju’s SQLite message store, you can import them separately, one network at a time. The importer works offline. It reads a **standalone SQLite backup** and never sends messages to IRC or autobrr. It cannot read soju text logs or PostgreSQL.

1. Make a private SQLite backup. Keep the original with its journal and WAL files. A copy of the main file alone can be missing recent messages.
2. Stop blabbrr and back up its data directory. Keep it stopped through the import. While it’s stopped, it can miss IRC messages and announcements.
3. Preview the import. Omit `--user` and `--network` to see the choices when there’s more than one. Use the source IDs printed by the command.

```sh
./blabbrr import-soju --from ../soju.db --data-dir ./data
./blabbrr import-soju --from ../soju.db --user 1 --network 3 --data-dir ./data --into-name Lantern
```

By default, the copy gets a separate, disconnected network. Use `--name` to name it. Use `--empty` instead of `--data-dir` to start with a blank directory. The importer leaves the soju login, passwords and join settings behind. **Keep the backup, working files and output private.** A copy of an existing blabbrr directory includes its accounts, uploads and encrypted credentials, without the key file.

To add messages to an existing network in the copy, use its exact name with `--into-name` or its blabbrr ID with `--into`. Check the counts first. blabbrr matches conversations by IRC name. If the time ranges overlap, choose how to handle possible duplicates.

- `--overlap match` pairs lines one for one by millisecond, message type, nick, text and IRC message ID. Two identical source lines and one matching saved line leave two lines. Independent messages can look identical.
- `--overlap keep` keeps both copies of every match. If in doubt, import into a separate network instead.

Saved lines keep their order and original timestamps, even when a server timestamp goes backwards. The importer places each new line before the first saved line with a later timestamp. It also checks for matches farther down the conversation.

Inserting older lines can change later message IDs in the copy. The preview reports how many. blabbrr updates replies and read positions and keeps bookmarks. Reopen connected clients after switching directories. Search across networks follows message IDs, so imported lines can appear before newer conversations.

All supported events are included. Repeat `--skip-events` or list `join,part,quit,nick,mode,topic,kick` separated by commas. Use `activity` for all seven. Messages, actions and notices stay. To fill in skipped events later, import the **same snapshot** into the same network with fewer exclusions. This won’t delete saved lines or change what gets logged in future.

**Processed** counts lines already handled in a previous import of this snapshot. Some may have expired or been removed since. Repeating the import leaves them out. **Present** counts matches in the current history when using `--overlap match`.

Repeat the preview with your chosen options and add `--output` to write a new directory outside the original. Leave space for the original database and uploads, the estimated extra history, and temporary files. The importer [compresses older messages](#compress-older-messages-in-the-background) as it writes the copy. Pass `--compress=false` to skip compression during this import. Use `--json` for a report with counts and sizes only.

```sh
./blabbrr import-soju --from ../soju.db --user 1 --network 3 --data-dir ./data \
  --into-name Lantern --overlap match --skip-events join,part,quit --output ../with-history
```

Windows supports previews only, so run `--output` on Linux, macOS or BSD.

If interrupted on Linux, macOS or BSD, keep the `.partial` directory and rerun the same command with `--resume`. Keep both inputs and the compression setting unchanged. A resumed copy uses the cutoff from the first run. On other platforms that support writing, restart with a new output directory. After verification, point blabbrr at the finished directory. For a copy of an existing installation, point `--encryption-key-file` at the matching key file or restore `blabbrr.key` into the new directory first. Run only one copy. Keep the original for rollback. New messages received after the switch will only be in the new directory.

### Copy saved history from Quassel

Use a standalone backup of `quassel-storage.sqlite` (schema 32) or a private local PostgreSQL copy (schema 31). The command checks the schema in the database. It doesn’t need your Quassel password, connect to Quassel Core or run a SQL dump.

Stop blabbrr and back up its data directory first. Keep both inputs unchanged through verification. Preview one user and network at a time. Omit `--user` and `--network` to see the choices when there’s more than one.

```sh
./blabbrr import-quassel --from ../quassel-storage.sqlite --empty
./blabbrr import-quassel --from ../quassel-storage.sqlite --user 3 --network 1 \
  --data-dir ./data --into-name Lantern --skip-events join,part,quit
```

For PostgreSQL, point to the directory containing the restored server’s Unix socket. Use a local role with read access to the Quassel tables in `public`. Choose a role that the restored server accepts locally without a password. The command uses your OS username unless you set `--pg-role`. Use `--pg-port` if the socket uses a port other than 5432. The importer takes a read-only, repeatable-read snapshot. Keep the restored database available and unchanged if you need to resume.

```sh
./blabbrr import-quassel --pg-socket /run/postgresql --pg-database quassel_copy \
  --user 3 --network 1 --empty --name Archive --skip-events activity --json
```

Check the totals. Older messages are [compressed by default](#compress-older-messages-in-the-background). Pass `--compress=false` to leave them uncompressed. Add `--output ../with-history` to write a verified copy. See [the copy and rollback steps](#copy-saved-history-from-soju) for choosing a network, handling overlap, filling in skipped events later and resuming an interrupted job. Neither command changes live logging or sends old announcements to autobrr.

The importer reads status buffers, channels and private chats, including channels you left. It skips groups, unsupported records and lines without a usable sender. The report counts rows without a valid owner separately across the database. It uses Quassel’s last seen message for a new conversation and keeps existing read positions when merging. If the clock moved backward, a few read lines can appear unread to keep unread messages visible.

To check PostgreSQL support locally, put `initdb`, `pg_ctl` and `psql` on your path and run `go test -count=1 -tags postgres ./internal/backlog`. The test creates a temporary cluster with network listening disabled. It uses synthetic data.

## Find your conversations

Open the network menu to join a channel or start a private chat. You can also right-click a nickname (touch and hold on a phone) and choose **Message**, or type `/query nick` to open a chat without sending anything.

To close a private chat, choose **×** in the header or type `/close`. This clears the unread count and hides the chat on all devices. To reopen it with its history, search for the nickname in **Jump to** (**Ctrl+K** or **⌘+K** on Mac). The next incoming message also brings it back.

- Use the conversation menu to pin, move or mute a chat. To pause alerts everywhere, open **Settings → Notifications → Do Not Disturb**.
- Choose **Whois** from a nickname’s menu to see their details in the server buffer. **Ignore** drops their messages and notices on that network. Type `/unignore nick` to receive them again.
- Open a message’s **…** menu to bookmark it, copy a link or mark a received message unread. Find **Show bookmarks** in **Jump to**.
- Type `/` to see commands and syntax. Press **Tab** to complete a suggestion or choose one with **↑** and **↓** and press **Enter**. Pressing **Enter** without choosing runs what you typed. When the list is closed, **↑** and **↓** recall recent input in this conversation.
- Press **Alt+Shift+↓** for the next unread conversation. Press **Ctrl+/** (**⌘+/** on Mac) to see the keyboard shortcuts.

See [Phone notifications](docs/push.md) for closed-app alerts, the free limits shared by your phones and what the push relay keeps.

### Send an IRC command

Type `/motd irc.example` to request a server’s message of the day. Look in **Open server messages** on that network for replies and errors. A cleared message box only means blabbrr sent the command. The IRC server decides whether to accept it.

You can also use a server mask like `/motd *.example.net`. Look for the name of the server that answered, which can differ from the name you typed. If several servers reply under the same name, wait for one greeting before requesting the next. Overlapping replies under that name can appear together or replace the saved network greeting.

Server replies follow your [history settings](#manage-message-history). They can include details such as hostnames in `/who` results. By default, blabbrr keeps them forever.

blabbrr handles built-in commands like `/join` first. It sends other slash commands, including typos and their arguments, to the current network. Keep passwords out of the message box. Forwarded commands stay out of chat and input recall. If the connection drops, blabbrr won’t retry them.

To share an example in chat, type `//motd` to send the literal text `/motd`. Use `/quote VERSION` or `/raw VERSION` to send an explicit IRC line.

### Sign in as an IRC operator

Connect to blabbrr over HTTPS to sign in as an IRC operator. For a local server, you can also use HTTP with a loopback IP address such as `127.0.0.1` or `[::1]`.

If a reverse proxy handles HTTPS, the clients can’t check how the proxy connects to blabbrr. Use loopback on the same host or an authenticated, encrypted tunnel between hosts.

For remote IRC connections, turn on TLS and certificate verification. blabbrr allows plaintext operator sign-in only when its direct peer has a loopback address. If you use a local relay, make sure it uses TLS and verifies the remote IRC server’s certificate.

Type `/oper` on the network you want to manage. Use `/oper alex` to fill in the name. Enter your password only in the masked field. Choose **Sign in** to submit or **Cancel** to close the form without sending anything. blabbrr never saves this password and blocks `OPER` through `/raw` and `/quote`.

When the server confirms, **IRC operator** appears under the conversation name on that network. If the server refuses, the form shows an error. The label disappears when you lose privileges or disconnect. Sign in again after reconnecting unless you [run commands on connect](#run-commands-on-connect). Channel operators (`@nick`) have a separate role.

For example, `/sajoin alex #help` asks the server to move Alex into `#help`. The server decides which commands you can use and what syntax they accept.

### Run commands on connect

Open **Edit network** and turn on **Run commands on connect** to run an ordered list of commands on a network. The setting is off by default for each network. The server runs the list once on each new IRC connection, even when all clients are closed. It waits for SASL or NickServ to confirm your account login. If login times out, blabbrr skips the list for that connection. Without an account login, the list starts after IRC registration. Saving changes to an enabled list reconnects the network.

You can add, reorder and remove rows. blabbrr supports four command forms.

- `/mode +R` sets user modes on your current nick.
- `/msg Gate login ${secret:service_key}` sends a bot or service message using separate masked secret fields. Plain `/msg` rows without a secret reference stay hidden once saved. Templates stay visible, so keep secrets in the masked fields instead of typing them directly into a command.
- `/oper alex ${secret:oper_password}` signs in as an IRC operator using the dedicated operator password field. Turn on **Save and reuse IRC operator password** to allow it. OperServ messages do not grant IRC operator status.
- `/sajoin #channel` or `/sajoin nick #channel` runs only after IRC operator status is confirmed on the same connection. Syntax depends on the IRC server, and blabbrr does not guess or retry it.

Saving new secrets requires HTTPS or a direct loopback connection to blabbrr. Automatic operator sign-in requires verified TLS or a loopback connection to the IRC server. Anyone signed in to your blabbrr account can change this list. Changing the server address, TLS setting, account or server password requires fresh confirmation before blabbrr carries your commands and secrets over. A bouncer login can select a different network. If you connect through a relay, check that it verifies TLS on the onward connection.

Turn off **Run commands on connect** to stop future runs while keeping your settings. To delete a saved operator password, turn off automation, uncheck **Save and reuse IRC operator password** and save. Removing rows deletes unused secret keys when you save. Manual `/oper` sign-in in chat remains temporary and never saves to automation. For invite bots, keep using **Invite commands** with the bot’s nick and message without `/msg`.

## Manage message history

blabbrr keeps history on your server. It works with a direct IRC connection, even when every client is closed. Importing networks from soju is optional.

Open **Settings → Storage** in the browser or Rune. **Keep forever** is the default. You can set a rule for every network, for one network or for a single conversation. A conversation’s own rule takes priority. Choose **Inherit** to follow its network again.

For example, to keep a month of announcements and all your other conversations, leave the default alone. Select the announcement channel, choose **Set limits** and enter **30** in **Days**. Choose **Review changes** to see how many messages would expire before you save.

- **Days** counts from the time blabbrr received the message. **Messages** keeps the newest lines in each conversation. If you enter both, the first limit a message exceeds applies.
- Messages received before the upgrade and imported messages stay unless you include them. Their dates come from the original history. Your own messages, bookmarks and highlights stay protected, so a conversation can contain more than the chosen count.
- **Auto** recognises announcement channels by matching the server and channel against autobrr’s tracker definitions. You can override the label with **Chat** or **Announce**. Changing the label preserves the retention rule and access for autobrr.

To delete a conversation and all its history for good, choose **Delete conversation and history…** in its sidebar menu, or select a channel you left or a chat you closed in **Settings → Storage**. blabbrr leaves the channel or closes the chat first and refuses a channel that autobrr reads, and a later join starts a new, empty conversation.

**Choose events** controls what blabbrr saves from now on, including events played back after a reconnect. All event types start enabled. Choose **Save** or **Skip** for joins, parts, quits, nick changes, mode changes, topic changes and kicks. **Inherit** follows the network or the default for that event. A conversation can save joins even when its network skips them.

Existing history stays intact. Skipped events can’t be recovered from blabbrr. Messages, actions, notices and errors still go into history. Use **Settings → Chat** to hide saved events. Offline imports have their own `--skip-events` option.

To remove old events once, choose **Clean up past events**. Select the event types and choose **Preview cleanup**. The preview counts events to delete and events that stay protected. A more specific **Save** choice protects that event type. Imports and pre-upgrade history need a separate check mark.

**Permanently delete** removes only reviewed events. You can stop cleanup and preview the remaining events later. Stopping cannot restore deleted events. The database can reuse space before the file shrinks. Cleanup leaves future logging and retention rules unchanged.

**Expiry permanently removes messages from the server’s history.** Choosing **Keep forever** stops cleanup where that rule applies. A network or conversation with its own limit keeps that limit. Changing a rule cannot bring back expired messages. Cleanup runs in small batches. After an extended shutdown or a large clock change, check the server clock and review the paused cleanup in Storage. Uploaded files and separate backups have their own lifetimes.

blabbrr rotates the search index as history grows. Each new index covers up to 250,000 message IDs. Rotation keeps earlier conversations searchable and leaves your retention rules alone.

blabbrr reclaims space in small, mostly empty search indexes in the background. It also refreshes search data for compressed messages. Both tasks run even with compression turned off. Your history limits still decide which messages to keep.

Both clients search recent and compressed messages together. A long search may stop partway through the history. Choose **Search older messages** to continue. Try `from:ivy in:#lounge after:7d` to narrow the search.

### Leave room for incoming messages

**Storage** shows the database, its write-ahead log, uploads and space the database can reuse. Cleanup frees space inside the database. The file may stay the same size until you compact a copy. After at least six hours of growth, blabbrr can estimate when uploads might pause. Restarting the server clears those samples.

You can set a budget in MiB. This example allows 20 GiB for the database and uploads together, limits uploads to 2 GiB in total and leaves at least 256 MiB free on disk when accepting a file.

```sh
./blabbrr serve --storage-budget 20480 --upload-budget 2048 --storage-reserve 256
```

Both budgets default to unlimited. The free-space reserve defaults to 64 MiB. Use `--upload-limit` for the size of **one file**. The equivalent environment variables are `BLABBRR__STORAGE_BUDGET`, `BLABBRR__UPLOAD_BUDGET`, `BLABBRR__STORAGE_RESERVE` and `BLABBRR__UPLOAD_LIMIT`.

If blabbrr cannot open the uploads folder at startup, chat stays available. Fix the folder and restart blabbrr to restore file sharing.

At a limit, blabbrr pauses new uploads. Background compression needs 32 MiB of headroom under the combined budget and above the free-space reserve. It resumes automatically when space returns. The upload-only budget does not affect compression.

Live history can keep growing beyond the budget. A budget never deletes messages or files. If writes fail, free space and check **Storage** for missed messages or interrupted feeds. The counters cover the time since startup. An interrupted feed can miss announcements even when the messages reached history.

Rotate the server’s own diagnostic logs through your service manager or container runtime. Never rotate, compress or move the open database files (`blabbrr.db`, `blabbrr.db-wal` and `blabbrr.db-shm`).

By default, `--history-sync normal` syncs the journal at checkpoints. A power failure can lose recent commits. For a sync on every commit, use `--history-sync full`. This can delay announcements on slower disks. You can also set `BLABBRR__HISTORY_SYNC`.

### Back up or compress history

The server now uses `blabbrr.db`. On the first start with `snug.db`, it saves any committed writes from the journal before renaming the database. Leave the journal files beside the database. The storage commands can inspect and back up the old name before you start the server. New backups, compacted copies and imported archives use `blabbrr.db`.

If both names exist, blabbrr stops. Keep a backup of the entire directory. Inspect each database with its own journal files in a separate directory and choose which copy to use. Check any backup scripts or volume mounts that name the old file.

Use the same `--data-dir` as the server. Run `./blabbrr storage inspect` for a breakdown of table, index and upload sizes. For large histories, inspect the stopped server or a backup. A long read can keep the live write-ahead log growing.

Stop blabbrr before running `storage backup`, `storage verify` or `storage compact`. While it is stopped, blabbrr cannot receive IRC messages or forward announcements. Put each copy in a new directory outside the data directory. For a backup, allow at least the size of the database and uploads, plus the free disk reserve. For compaction, allow three times the database size, plus uploads and the reserve, on the destination volume. SQLite can also need space for temporary files.

```sh
./blabbrr storage backup ../blabbrr-backup
./blabbrr storage verify --data-dir ../blabbrr-backup
./blabbrr storage compact ../blabbrr-compact
./blabbrr storage inspect --data-dir ../blabbrr-compact
```

**Backup** copies the database and uploads, then checks the copy. **Compact** creates a separate copy that stores older announcement text and formatting in compressed blocks. By default it skips the last seven days and the newest 2,048 messages per conversation. You can search both in the same window and open a result in its original conversation. Use `--all` to include chats and private messages.

Increasing `--days` or `--recent` leaves existing blocks compressed. Start from an uncompressed source if you need a larger uncompressed window. Compare the two directories with `storage inspect` to see how much space you saved.

Each command publishes its destination only after verification. Both leave the original in place. Keep every copy private. After an interrupted shutdown, SQLite can recover committed messages from the write-ahead log when you run a storage command. Keep the database and its journal files together.

To use a verified copy, point the stopped server at the new data directory and start it once. The copy has no key file, so pass `--encryption-key-file` or copy `blabbrr.key` into it first. Check an older message and an uploaded file. Only the running copy receives new messages and retention changes. Going back to an older copy can lose new messages and bring expired ones back.

If an older server reports `no such column: filename` after an upgrade, stop it. Restart with the newer binary to keep using the upgraded history. To roll back, run the older binary against a copy of the pre-upgrade backup.

### Protect saved credentials

blabbrr has to sign in to IRC while your clients are offline, so it keeps credentials it can use again. It encrypts each one with AES-256-GCM before writing it to SQLite. This covers server, account and soju passwords, channel keys, invite commands and their values, On connect passwords, keys and hidden messages, the private push signing key and the secret of each push subscription. The password you sign in to blabbrr with is stored as a one-way hash, as before.

Migration 034 adds encrypted upload credentials shared by everyone who can sign in to the account, while destination names and addresses stay readable in the database and its backups. An operator with the database and key file can read those credentials, and a device that receives a reusable token can keep a copy even after sign-out.

The key is a file. On first start blabbrr writes `blabbrr.key` to the data folder, readable by its owner alone. The key has nothing to do with your blabbrr password, and changing that password leaves it alone.

Stop older servers and back up your data before upgrading. Keep backups made before encryption private. They can still contain readable credentials. If the upgrade stops partway through, close any other readers and restart blabbrr to finish it before compacting or importing history. You can still run `storage backup` first.

Old database pages and journals may still contain previously deleted credentials. For a clean copy, run `storage backup` after upgrading.

After upgrading, reload the web client and update Rune before editing a network. The server rejects the old invite format so an edit cannot silently leave a command running. In **Edit network**, a pending one-time command appears alongside recurring invites until blabbrr sends it. You can replace or remove it there. A shared key lists every command that uses it.

**Edit network** can show a saved invite as a template when it matches the network’s preset and blabbrr can separate the key without changing the message. The key stays hidden, and the original commands stay in place until you change the invite list or its keys. To send a saved key to a different bot, enter the key again.

Keep the key outside `uploads/`. The copy commands stop if they find the configured key or the default key among your uploads.

What the encryption protects depends on where the key is.

- After the upgrade, `storage backup` builds a new database from the live rows. It leaves out unused pages and the key file. Keep a separate copy of the key.
- A copy of the whole data folder holds the database and the default key together. Anyone who gets it can read the credentials.
- Someone who controls the running host can read the key file and the server's memory. Encryption at rest does not help there.

To keep the key apart from the data, point `--encryption-key-file` or `BLABBRR__ENCRYPTION_KEY_FILE` at a Docker or Kubernetes secret. blabbrr never generates a key at a configured path, so a missing secret stops startup instead of losing credentials. The server only reads a configured file, so a read-only mount works.

```sh
./blabbrr encryption generate-key --output blabbrr.key
./blabbrr serve --encryption-key-file /run/secrets/blabbrr.key
```

`encryption generate-key --output` writes a key file with mode 0600 and fails when the file exists. Without `--output` it prints one key. Each key is a line of 32 random bytes in base64, and `openssl rand -base64 32` makes one too. The first key seals new values. Keys below it only open values sealed before a rotation. blabbrr warns at startup when others can read the file or someone besides its owner can write it.

```yaml
services:
  blabbrr:
    environment:
      BLABBRR__ENCRYPTION_KEY_FILE: /run/secrets/blabbrr_key
    secrets: [blabbrr_key]
secrets:
  blabbrr_key:
    file: ./blabbrr.key
```

**Back up the key file, and keep that backup away from the database backups.** To restore, put a database copy and the key file it was made with on the same machine, then start blabbrr with `--encryption-key-file`, or with the key copied into the data folder as `blabbrr.key`. Check a restored copy before you rely on it.

```sh
./blabbrr encryption check --data-dir ../blabbrr-backup --encryption-key-file ./data/blabbrr.key
```

`encryption check` opens every saved value of a stopped server and lists the keys the database uses. It names each value it cannot read, and exits with an error if there is one. The server logs the same at every start.

#### Rotate the key

Stop the server, then rotate.

```sh
./blabbrr encryption rotate-key
```

The command checks that it can read every credential before changing the key file. If it stops here, run `./blabbrr encryption check` and restore any missing keys. Once the check passes, blabbrr adds a new key at the top of the file, then re-encrypts the credentials in one database transaction. The old keys stay in the file. Database backups taken before the rotation need them, so keep a copy of the key file for as long as you keep those backups, stored apart from them. An unused key in the log applies only to that database. Before removing it, run `encryption check --data-dir` against every database and restored backup that shares the key file. Keep the key if any copy still needs it.

For a symbolic link, point `rotate-key` at the actual file. When the key file is a read-only secret, run `./blabbrr encryption generate-key`, put the new key on the first line of the secret with the old key below it, and restart. blabbrr re-encrypts everything on start.

Rotation leaves upload destination revisions, autobrr grants and push subscriptions as they are. Changing the IRC server password still revokes the grant. Changing only the NickServ password keeps it.

#### A missing or lost key

blabbrr never replaces a key by itself. If the database holds encrypted values and the key file is gone, the server refuses to start and names the file. Put the file back or point `--encryption-key-file` at it.

If the key is lost for good, write a new one with `./blabbrr encryption generate-key --output data/blabbrr.key` and start the server. The encrypted values stay in the database, but nothing can read them. Each affected network stays disconnected and says which password it cannot read. Edit network shows the same for invite commands, On connect commands and their saved values. A missing On connect credential stops the list and leaves ordinary chat available. Enter them again to replace them. Saved upload credentials also stay unreadable until you restore the original key or replace the credentials. Other settings, messages and uploaded files are unaffected. Web push stays off, because the old signing key is unreadable. If the old key turns up later, add it below the current one in the key file and restart. Every value you have not replaced reads again.

A value encrypted for one network does not open if someone moves it to another row, so a tampered database shows the same unreadable state.

#### Upgrading from a version that stored credentials in the clear

The first start with this version encrypts the existing credentials in one transaction. An interrupted upgrade starts over on the next start. Networks, channels, invite commands, autobrr grants and push subscriptions keep working, and each old invite command is kept secret as a whole. Older blabbrr versions cannot open the upgraded database.

During the upgrade, blabbrr asks SQLite to overwrite the space freed by the credential updates and empty the write-ahead log. The upgrade does not rewrite your message history or erase older copies of the files. **Treat backups, snapshots and exports made before the upgrade as containing readable credentials.** This includes copies made while the server was stopped, even if the new copy is named `blabbrr.db`. A filesystem or SSD can also keep old blocks until it reuses them. If an old copy may have leaked, change those IRC passwords and keys at the network or tracker.

### Compress older messages in the background

blabbrr keeps history forever by default. To save space, it compresses older messages in channels and private chats. A message must be more than seven days old and outside the newest 2,048 messages in its conversation. A quiet chat with fewer messages stays uncompressed. You can scroll, search and follow replies across both parts of the history.

The server and all three importers use `--history-compression` or `BLABBRR__HISTORY_COMPRESSION`. An explicit setting still applies after you upgrade.

| Setting | Which messages can be compressed |
| --- | --- |
| `all` (default) | Older messages in all conversations |
| `announce` | Older messages in channels marked as announcements in Storage or recognized from the server and channel name |
| `off` | None. Previously compressed messages stay readable and searchable. |

With `announce`, automatic detection needs both the IRC server address and the channel name. A disconnected archive with no address needs a manual channel choice in **Settings → Storage**.

Pass `--compress=false` to any importer to skip compression for that run. The server follows its own setting when you start it. The optional [offline compact command](#back-up-or-compress-history) has separate controls.

After an upgrade, the server prepares indexes in small batches while you stay connected. It yields to live traffic and pauses after slow writes or when space runs low. Check the server log for storage warnings. A busy server can need a quiet period to catch up.

Run `./blabbrr storage progress --data-dir ./data` while the server is running. It reports how far indexing has reached and the number of compressed blocks. Once the indexes are ready, the block count can grow as older messages qualify. For a full count of compressed messages and reusable space, run [`storage inspect`](#back-up-or-compress-history) on a backup or the stopped server.

SQLite may need extra space while it builds the indexes. It reuses freed pages for future messages, so the file can keep its current size. Compression never deletes messages or changes your [history limits](#manage-message-history).

## Share files

You can [upload directly to Chibisafe v7 or Zipline](docs/uploads.md#before-attaching-a-file) without hosting files on blabbrr. Set `--external-uploads-enabled` or `BLABBRR__EXTERNAL_UPLOADS_ENABLED=true`, then add a destination in **Settings → Uploads**.

### Built-in file hosting

`blabbrr serve` and `blabbrr demo` start with built-in file hosting off on both new and upgraded servers. When hosting stays off, blabbrr refuses new uploads and returns `404` for existing upload links. blabbrr has no read-only mode for older links.

Existing files in each user's `uploads` folder stay on disk when uploads are off. blabbrr still counts them in storage totals and budgets, and `storage backup` still includes them. Browsers, proxies and devices that already opened a link can keep cached copies.

Update the web client and Rune on every device before re-enabling uploads. Older clients may send original files without cleaning or confirmation.

Enable uploads explicitly with `--uploads-enabled` or `BLABBRR__UPLOADS_ENABLED=true`, and keep a positive `--upload-limit` or `BLABBRR__UPLOAD_LIMIT`. The per-file limit defaults to `25` MB. Setting `--upload-limit 0` or `BLABBRR__UPLOAD_LIMIT=0` keeps uploads off and overrides `--uploads-enabled` and `BLABBRR__UPLOADS_ENABLED=true` in both `serve` and `demo`. Starting the server with uploads on at the same file address and path restores existing links.

In a channel or private chat, attach a file with the paperclip button next to the message box, paste a file or image, or drop files on the chat. This works in the web client and desktop app.

On the first upload from each device, blabbrr asks you to approve the chat server and public file address. The approval stays on that device, and blabbrr asks again if the public file address or hosting configuration revision changes. If local storage is unavailable, blabbrr asks each time.

By default, pasting or dropping a static JPEG, PNG or WebP uploads an [optimized copy without source metadata](docs/uploads.md#before-attaching-a-file). Use the paperclip to choose a full-size PNG or an original file. For each original image or video the client recognizes, choose **Original file** to upload it with its metadata or **Cancel** to skip it. Clients can miss renamed or unusual formats and upload them without that prompt.

blabbrr adds the link at the cursor in your draft. If you switch chats, the link goes at the end of the draft in the original chat.

If you cancel an upload, sign out during a transfer or lose the server’s reply, the file may already be public. After a lost reply, **Choose again** opens the file picker so you can retry.

Nothing goes to IRC until you send the message. Others see an ordinary link in any client. Anyone with the link can open it without signing in. Links have an unguessable random part, but treat posted files as public. Images, video, audio and text open in the browser (HTML and SVG as plain text, never run). Everything else downloads.

- blabbrr stores files in `data/users/<id>/uploads` and never deletes them. Delete a file's folder to take it offline. Browsers that already opened the link may keep their copy.
- Links use the address you opened blabbrr at. If others cannot reach it (LAN, VPN or desktop `localhost`), set `--public-url` or `BLABBRR__PUBLIC_URL` to the whole address they use, with any path, such as `https://chat.example.com/` or `https://example.com/blabbrr/`.

To keep your chat address out of public links, [set up a dedicated file hostname](docs/uploads.md) with `--uploads-url` or `BLABBRR__UPLOADS_URL`. Switching hosts breaks old file links and restricts chat to the host and port in `--public-url`.

This single-host example serves blabbrr under `/blabbrr/` with a `25` MB file limit.

```sh
./blabbrr serve \
  --base-url /blabbrr/ \
  --public-url https://example.com/blabbrr/ \
  --secure-cookies \
  --uploads-enabled \
  --upload-limit 25
```

Match that subpath and file limit in nginx, with separate rate limits for `POST /api/uploads` and `GET /uploads/`. Drop `/blabbrr` from the `location` paths, `--base-url` and `--public-url` if you serve blabbrr at the domain root.

```nginx
# Place limit_req_zone in the http block
limit_req_zone $binary_remote_addr zone=blabbrr_upload:10m rate=10r/m;
limit_req_zone $binary_remote_addr zone=blabbrr_download:10m rate=30r/m;

# Add these locations to the existing HTTPS server block

location = /blabbrr/api/uploads {
    client_max_body_size 25m;
    limit_req zone=blabbrr_upload burst=5 nodelay;
    limit_req_status 429;
    proxy_pass http://127.0.0.1:7478;
    proxy_set_header Host $host;
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
}

location /blabbrr/uploads/ {
    limit_req zone=blabbrr_download burst=20 nodelay;
    limit_req_status 429;
    proxy_pass http://127.0.0.1:7478;
    proxy_set_header Host $host;
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
}

location /blabbrr/ {
    proxy_buffering off;
    proxy_read_timeout 1h;
    proxy_pass http://127.0.0.1:7478;
    proxy_set_header Host $host;
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
}
```

## Development

Install Rust, Cargo and the [WebAssembly target](#run-your-own-server) before running `make demo` or `make dev` from the repository root, or `pnpm dev` from `web/`.

The demo uses a local IRC simulator with 250,000 messages. You do not need an IRC account.

| Command | Action |
| --- | --- |
| `make demo` | Start the web demo at <http://127.0.0.1:7478> |
| `make rune-demo` | Open the Rune desktop prototype on the simulated network |
| `make browser SCENARIO=menus` | Run one browser scenario and its variants on a disposable simulator |
| `make parity-timing` | Check pane gestures, phone and desktop scrolling, viewport changes and chat latency in Chromium |
| `make rune-check` | Test the desktop and web clients without opening a window |
| `make precommit` | Run linters and Go, web and Rust tests without starting the simulator |
| `make parity` | Run the full local client checks before a release |
| `make parity-macos` | Run the macOS checks with Chromium, WebKit and Rune |

For everyday changes, run the tests for the code you touched. Use `make browser SCENARIO=menus` for `web/e2e/menus.mjs`, for example. You can run full parity in the background. Give timing checks an idle machine.

Full parity seeds 250,000 messages once and copies the closed database for each test that needs deep history. Smaller scenarios use 5,000 messages. Each simulator gets a fresh account or starts with account setup. After timing checks, up to two independent browser scenarios run at a time by default. Set `BLABBRR__BROWSER_JOBS=1` for serial browser scenarios on a busy machine or choose up to four workers.

To measure history storage, run this once on 300,000 generated messages. It reports the original and compressed bytes per line, including the indexes. Both copies live in temporary directories.

```sh
go test ./internal/history -run '^$' -bench '^BenchmarkCompactHistory$' -benchtime=1x -timeout=10m
```

To test live delivery alongside search and expiry, run this against the local simulator. It uses a temporary database and a TLS client that checks announcement order. The benchmark reports the message count, expired messages and the 99th percentile delivery time. Allow at least five minutes to exercise cleanup and reconnects.

```sh
go test ./internal/autobrr -run '^$' -bench '^BenchmarkAutobrrWhileSearchingAndExpiring$' -benchtime=5m -timeout=10m
```

The desktop demo needs Rust, Bash, curl and OpenSSL. Install Chromium for `make rune-check` and add `golangci-lint` for `make precommit`.

## Licence

blabbrr is licensed under [GPL-2.0-or-later](LICENSE). It uses the session store and tracker definitions from [autobrr](https://github.com/autobrr/autobrr) and themes from [qui](https://github.com/autobrr/qui).
