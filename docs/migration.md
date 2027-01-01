# Import networks and history

- [The Lounge](#move-from-the-lounge) can supply networks and history together or [just the history](#copy-just-the-history).
- For soju, [choose how to connect](irc.md#switch-from-soju-to-direct-irc) and [bring old messages](irc.md#bring-your-old-messages-from-soju). You can also [import a SQLite backup](#copy-saved-history-from-soju) offline.
- Quassel can supply [networks and history together](#move-from-quassel) or [just the history](#copy-saved-history-from-quassel), from SQLite or PostgreSQL.

If blabbrr has multiple users, pass `--into-user NAME` to choose the destination account. The `--user` option selects the user in the source.

## Move from The Lounge

For a fresh setup, stop blabbrr and run the importer for The Lounge. Like the soju and Quassel importers, it [compresses older messages](storage.md#compress-older-messages-in-the-background) by default. Pass `--compress=false` to skip compression during the import. To keep your current connections, [copy just the history](#copy-just-the-history).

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

### Copy just the history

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

## Move from Quassel

Stop Quassel Core and blabbrr, and back up blabbrr's data directory. If you keep the encryption key somewhere else, back it up too. Then run the importer. Point `--from` at `quassel-storage.sqlite` or the folder that holds it. Pass `--user NAME` if Quassel has more than one user, and `--data-dir` if blabbrr does not use the default `data` folder.

```sh
./blabbrr import-quassel --from /var/lib/quassel --user alex
```

If the importer asks for a standalone SQLite backup, Quassel stopped without writing all its changes to the main file. Make a private backup with SQLite's backup command and pass that file to `--from`. Do not delete the `-wal` or `-journal` file, because it can hold recent messages.

```sh
(umask 077; sqlite3 /var/lib/quassel/quassel-storage.sqlite ".backup 'quassel-backup.sqlite'")
```

The backup holds your IRC passwords, and only the account that made it can read it. If blabbrr runs under another account, change the file's owner to that account with `chown` first. Delete the backup when the import is done.

If Quassel uses PostgreSQL, restore a private local copy and pass [its socket and database](#copy-saved-history-from-quassel) instead of `--from`. The importer needs schema 32 for SQLite or schema 31 for PostgreSQL. It does not need your Quassel password.

- Copies each network with its server address, TLS, nick, username, real name, server password and SASL or NickServ login. Networks that were connected in Quassel connect when blabbrr starts. Networks that were disconnected, or that had a proxy set on any server, stay disconnected until you connect them. blabbrr does not support proxies, so connecting shows the server your own IP address.
- Joins the channels you were in, with their keys, and the channels that `/join` lines in the perform list name. Channels you left keep their history and stay closed.
- Turns `/msg` lines in the perform list into invite commands.
- Copies the messages and keeps your read positions.
- Uses the first server of a network with several, and lists the others when it finishes.
- Does not copy other perform commands, client certificates, proxy settings or Blowfish keys, and reports them when it finishes. Ignore lists, aliases, highlight rules and chat list layouts also stay behind.

The importer only reads the Quassel database. It skips networks blabbrr already has under the same name, so you can run it again without duplicates. It builds a new database in a folder beside blabbrr's and swaps it in at the end. If the import stops early, nothing is imported and you start again. By then it may already have upgraded blabbrr's database for this version, so restore the backup if you want to go back to an older one. Keep Quassel Core stopped when you start blabbrr, so the two do not sign in with the same nick.

Large histories are read and compressed in parallel. In a test on a desktop with 16 cores and an SSD, 126 million messages took 18 minutes, used 2 GB of memory and made a 28 GB database. Plan for about 300 bytes of free disk space per message, plus room for a copy of the database blabbrr already has. The importer checks the space before it starts copying. Pass `--workers 1` on a machine with little memory. Each worker needs about 300 MB, and at least 600 MB is used in total. `--compress=false` takes longer and makes a larger database.

To add old messages to a network you already set up in blabbrr, [copy just the history](#copy-saved-history-from-quassel).

## Copy saved history from soju

If you still connect through soju, upgrade to **soju 0.6.0 or newer** before adding networks with [**Import from soju**](irc.md#bring-your-old-messages-from-soju). You can keep chatting while older messages arrive. [Moving to a direct connection](irc.md#switch-from-soju-to-direct-irc) keeps the history already in blabbrr.

Use the offline command below for networks already on direct IRC, networks added before online history imports were available or networks imported offline. It reads one network at a time from a **standalone SQLite backup** and sends nothing to IRC or autobrr. Use a backup from soju 0.6.0 or newer with `message-store db`. The offline command cannot read soju text logs or PostgreSQL.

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

Once an offline import adds messages to a network, use the offline command for any more history on that network. Live chat works as usual. Messages that arrive after the backup and before you first connect through soju stay in soju. To get them, stop blabbrr, make a newer backup and import it into the same network with `--overlap match`.

Saved lines keep their order and original timestamps, even when a server timestamp goes backwards. The importer places each new line before the first saved line with a later timestamp. It also checks for matches farther down the conversation.

Inserting older lines can change later message IDs in the copy. The preview reports how many. blabbrr updates replies and read positions and keeps bookmarks. Reopen connected clients after switching directories. Search across networks follows message IDs, so imported lines can appear before newer conversations.

All supported events are included. Repeat `--skip-events` or list `join,part,quit,nick,mode,topic,kick` separated by commas. Use `activity` for all seven. Messages, actions and notices stay. To fill in skipped events later, import the **same snapshot** into the same network with fewer exclusions. This won’t delete saved lines or change what gets logged in future.

**Processed** counts lines already handled in a previous import of this snapshot. Some may have expired or been removed since. Repeating the import leaves them out. **Present** counts matches in the current history when using `--overlap match`.

Repeat the preview with your chosen options and add `--output` to write a new directory outside the original. Leave space for the original database and uploads, the estimated extra history, and temporary files. The importer [compresses older messages](storage.md#compress-older-messages-in-the-background) as it writes the copy. Pass `--compress=false` to skip compression during this import. Use `--json` for a report with counts and sizes only.

```sh
./blabbrr import-soju --from ../soju.db --user 1 --network 3 --data-dir ./data \
  --into-name Lantern --overlap match --skip-events join,part,quit --output ../with-history
```

Windows supports previews only, so run `--output` on Linux, macOS or BSD.

If interrupted on Linux, macOS or BSD, keep the `.partial` directory and rerun the same command with `--resume`. Keep both inputs and the compression setting unchanged. A resumed copy uses the cutoff from the first run. On other platforms that support writing, restart with a new output directory. After verification, point blabbrr at the finished directory. For a copy of an existing installation, point `--encryption-key-file` at the matching key file or restore `blabbrr.key` into the new directory first. Run only one copy. Keep the original for rollback. New messages received after the switch will only be in the new directory.

## Copy saved history from Quassel

`import-quassel history` copies messages without the connection settings. Use a standalone backup of `quassel-storage.sqlite` (schema 32) or a private local PostgreSQL copy (schema 31). The command checks the schema in the database. It doesn’t need your Quassel password, connect to Quassel Core or run a SQL dump.

Stop blabbrr and back up its data directory first. Keep both inputs unchanged through verification. Preview one user and network at a time. Omit `--user` and `--network` to see the choices when there’s more than one.

```sh
./blabbrr import-quassel history --from ../quassel-storage.sqlite --empty
./blabbrr import-quassel history --from ../quassel-storage.sqlite --user 3 --network 1 \
  --data-dir ./data --into-name Lantern --skip-events join,part,quit
```

For PostgreSQL, point to the directory containing the restored server’s Unix socket. Use a local role with read access to the Quassel tables in `public`. Choose a role that the restored server accepts locally without a password. The command uses your OS username unless you set `--pg-role`. Use `--pg-port` if the socket uses a port other than 5432. The importer takes a read-only, repeatable-read snapshot. Keep the restored database available and unchanged if you need to resume.

```sh
./blabbrr import-quassel history --pg-socket /run/postgresql --pg-database quassel_copy \
  --user 3 --network 1 --empty --name Archive --skip-events activity --json
```

Check the totals. Older messages are [compressed by default](storage.md#compress-older-messages-in-the-background). Pass `--compress=false` to leave them uncompressed. Add `--output ../with-history` to write a verified copy. See [the copy and rollback steps](#copy-saved-history-from-soju) for choosing a network, handling overlap, filling in skipped events later and resuming an interrupted job. Neither command changes live logging or sends old announcements to autobrr.

The importer reads status buffers, channels and private chats, including channels you left. It skips groups, unsupported records and lines without a usable sender. The report counts rows without a valid owner separately across the database. It uses Quassel’s last seen message for a new conversation and keeps existing read positions when merging. If the clock moved backward, a few read lines can appear unread to keep unread messages visible.
