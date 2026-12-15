# blabbrr

blabbrr is a self-hosted IRC client for tracker chat. Its server stays connected for the browser and Rune desktop clients. You can [send live announcements to autobrr](#send-live-announcements-to-autobrr) over that same IRC connection and [choose how much history to keep](#manage-message-history).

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

On macOS the desktop app asks for Keychain access again after each update, so choose **Always Allow** to stay signed in. Removing the prompt needs [signing with an Apple developer certificate](https://github.com/autobrr/blabbrr/issues/2).

## Connect to IRC

Choose **Add a network** in the sidebar. Pick a tracker or enter an IRC server such as `irc.example.net:6697`. blabbrr signs in, records history and rejoins your channels after a reconnect. No separate bouncer is required.

If you already use soju, **Import from soju** connects through that server. To share announcements with autobrr, use a direct IRC connection.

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

Run `./blabbrr autobrr revoke 'My network'` to stop sharing. Running `grant` again replaces that network's password and channel list. Removing a granted channel, changing the IRC login or resetting your blabbrr password revokes access.

### Move from The Lounge

Stop blabbrr and run the importer for The Lounge.

```sh
./blabbrr import-thelounge --from ~/.thelounge
```

Point `--from` at the folder that holds `users` and `logs` (the volume mounted at `/var/opt/thelounge` in Docker installs), or leave it out to use `THELOUNGE_HOME` and then `~/.thelounge`. Pass `--user` if The Lounge has more than one user, and `--data-dir` if blabbrr does not use the default `data` folder.

- Copies each network (server address, TLS, nick, server password and SASL login), its channels with keys and mute settings, open private chats and SQLite message history (imported as read).
- Turns on-connect NickServ `identify` commands into the network's account login, and `/msg` commands (such as messages to an invite bot) into invite commands.
- Does not copy other on-connect commands, client certificate logins or proxy settings, and reports them when it finishes.

The importer never changes The Lounge's files, and it skips networks blabbrr already has under the same name so you can run it again without duplicates. Stop The Lounge before you start blabbrr so both clients do not sign in with the same nick.

Import before you add other networks. If blabbrr already has history, Mentions and searches across all networks list the imported messages above it.

## Find your conversations

Open the network menu to join a channel or start a private chat. You can also right-click a nickname (touch and hold on a phone) and choose **Message**, or type `/query nick` to open a chat without sending anything.

To close a private chat, choose **×** in the header or type `/close`. This clears the unread count and hides the chat on all devices. To reopen it with its history, search for the nickname in **Jump to** (**Ctrl+K** or **⌘+K** on Mac). The next incoming message also brings it back.

- Use the conversation menu to pin, move or mute a chat. To pause alerts everywhere, open **Settings → Notifications → Do Not Disturb**.
- Choose **Whois** from a nickname’s menu to see their details in the server buffer. **Ignore** drops their messages and notices on that network. Type `/unignore nick` to receive them again.
- Open a message’s **…** menu to bookmark it, copy a link or mark a received message unread. Find **Show bookmarks** in **Jump to**.
- Type `/` to see commands. Use ↑ and ↓ to recall recent input in the current conversation.
- Press **Alt+Shift+↓** for the next unread conversation. Press **Ctrl+/** (**⌘+/** on Mac) to see the keyboard shortcuts.

## Manage message history

blabbrr keeps history on your server. It works with a direct IRC connection, even when every client is closed. Importing networks from soju is optional.

Open **Settings → Storage** in the browser or Rune. **Keep forever** is the default. You can set a rule for every network, for one network or for a single conversation. A conversation’s own rule takes priority. Choose **Inherit** to follow its network again.

For example, to keep a month of announcements and all your other conversations, leave the default alone. Select the announcement channel, choose **Set limits** and enter **30** in **Days**. Choose **Review changes** to see how many messages would expire before you save.

- **Days** counts from the time blabbrr received the message. **Messages** keeps the newest lines in each conversation. If you enter both, the first limit a message exceeds applies.
- Messages received before the upgrade and imported messages stay unless you include them. Their dates come from the original history. Your own messages, bookmarks and highlights stay protected, so a conversation can contain more than the chosen count.
- **Auto** recognises announcement channels by matching the server and channel against autobrr’s tracker definitions. You can override the label with **Chat** or **Announce**. Changing the label preserves the retention rule and access for autobrr.

**Expiry permanently removes messages from the server’s history.** Choosing **Keep forever** stops cleanup where that rule applies. A network or conversation with its own limit keeps that limit. Changing a rule cannot bring back expired messages. Cleanup runs in small batches. After an extended shutdown or a large clock change, check the server clock and review the paused cleanup in Storage. Uploaded files and separate backups have their own lifetimes.

A long search may stop partway through the history. Choose **Search older messages** to continue. Try `from:ivy in:#lounge after:7d` to narrow the search.

### Leave room for incoming messages

**Storage** shows the database, its write-ahead log, uploads and space the database can reuse. Cleanup frees space inside the database. The file can stay the same size as blabbrr reuses that space. After at least six hours of growth, blabbrr can estimate when uploads might pause. Restarting the server clears those samples.

You can set a budget in MiB. This example allows 20 GiB for the database and uploads together, limits uploads to 2 GiB in total and leaves at least 256 MiB free on disk when accepting a file.

```sh
./blabbrr serve --storage-budget 20480 --upload-budget 2048 --storage-reserve 256
```

Both budgets default to unlimited. The free-space reserve defaults to 64 MiB. Use `--upload-limit` for the size of **one file**. The equivalent environment variables are `BLABBRR_STORAGE_BUDGET`, `BLABBRR_UPLOAD_BUDGET`, `BLABBRR_STORAGE_RESERVE` and `BLABBRR_UPLOAD_LIMIT`.

If blabbrr cannot open the uploads folder at startup, chat stays available. Fix the folder and restart blabbrr to restore file sharing.

At a limit, blabbrr pauses new uploads. History can keep growing beyond the budget. A budget never deletes messages or files. If writes fail, free space and check **Storage** for missed messages or interrupted feeds. The counters cover the time since startup. An interrupted feed can miss announcements even when the messages reached history.

Rotate the server’s own diagnostic logs through your service manager or container runtime. Never rotate, compress or move the open database files (`snug.db`, `snug.db-wal` and `snug.db-shm`).

By default, `--history-sync normal` syncs the journal at checkpoints. A power failure can lose recent commits. For a sync on every commit, use `--history-sync full`. This can delay announcements on slower disks. You can also set `BLABBRR_HISTORY_SYNC`.

## Share files

In a channel or private chat, attach a file with the paperclip button next to the message box, paste a file or image, or drop files on the chat. This works in the web client and desktop app.

blabbrr uploads the file to your server and puts a link in the message box. Nothing goes to IRC until you send the message. Others see an ordinary link in any client. Anyone with the link can open it without signing in. Links have an unguessable random part, but treat posted files as public. Images, video, audio and text open in the browser (HTML and SVG as plain text, never run). Everything else downloads.

- blabbrr stores files in `data/uploads` and never deletes them. Delete a file's folder to take it offline. Browsers that already opened the link may keep their copy.
- Uploads default to 25 MB per file (`--upload-limit` in MB or `BLABBRR_UPLOAD_LIMIT`; `--upload-limit 0` turns them off). Reverse proxies must accept request bodies that large. nginx stops at 1 MB without `client_max_body_size`.
- Links use the address you opened blabbrr at. If others cannot reach it (LAN, VPN or desktop `localhost`), set `--public-url` or `BLABBRR_PUBLIC_URL` to the whole address they use, with any path, such as `https://chat.example.com/` or `https://example.com/blabbrr/`.

## Development

The demo uses a local IRC simulator with 250,000 messages. No tracker account needed.

| Command | Action |
| --- | --- |
| `make demo` | Start the web demo at <http://127.0.0.1:7478> |
| `make rune-demo` | Open the Rune desktop prototype on the simulated network |
| `make parity-timing` | Check pane gestures, phone and desktop scrolling, and viewport changes in Chromium before building Rust |
| `make rune-check` | Test the desktop and web clients without opening a window |
| `make precommit` | Run linters, unit tests and client parity checks |

To test live delivery alongside search and expiry, run this against the local simulator. It uses a temporary database and a TLS client that checks announcement order. The benchmark reports the message count, expired messages and the 99th percentile delivery time. Allow at least five minutes to exercise cleanup and reconnects.

```sh
go test ./internal/autobrr -run '^$' -bench '^BenchmarkAutobrrWhileSearchingAndExpiring$' -benchtime=5m -timeout=10m
```

The desktop demo needs Rust, Bash, curl and OpenSSL. Install Chromium for `make rune-check` and add `golangci-lint` for `make precommit`.

## Licence

blabbrr is licensed under [GPL-2.0-or-later](LICENSE). It uses the session store and tracker definitions from [autobrr](https://github.com/autobrr/autobrr) and themes from [qui](https://github.com/autobrr/qui).
