# Manage message history

blabbrr keeps history on your server. It works with a direct IRC connection, even when every client is closed. Importing networks from soju is optional.

Open **Settings → Storage** in the browser or Rune. **Keep forever** is the default. You can set a rule for every network, for one network or for a single conversation. A conversation’s own rule takes priority. Choose **Inherit** to follow its network again.

## Set history limits

For example, to keep a month of announcements and all your other conversations, leave the default alone. Select the announcement channel, choose **Set limits** and enter **30** in **Days**. Choose **Review changes** to see how many messages would expire before you save.

- **Days** counts from the time blabbrr received the message. **Messages** keeps the newest lines in each conversation. If you enter both, the first limit a message exceeds applies.
- Messages received before the upgrade and imported messages stay unless you include them. Their dates come from the original history. Your own messages, bookmarks and highlights stay protected, so a conversation can contain more than the chosen count.
- **Auto** recognises announcement channels by matching the server and channel against autobrr’s tracker definitions. You can override the label with **Chat** or **Announce**. Changing the label preserves the retention rule and access for autobrr.

To delete a conversation and all its history for good, choose **Delete conversation and history…** in its sidebar menu, or select a channel you left or a chat you closed in **Settings → Storage**. blabbrr leaves the channel or closes the chat first and refuses a channel that autobrr reads, and a later join starts a new, empty conversation.

## Choose which events to keep

**Choose events** controls what blabbrr saves from now on, including events played back after a reconnect. All event types start enabled. Choose **Save** or **Skip** for joins, parts, quits, nick changes, mode changes, topic changes and kicks. **Inherit** follows the network or the default for that event. A conversation can save joins even when its network skips them.

Existing history stays intact. Skipped events can’t be recovered from blabbrr. Messages, actions, notices and errors still go into history. Use **Settings → Chat** to hide saved events. Offline imports have their own `--skip-events` option.

To remove old events once, choose **Clean up past events**. Select the event types and choose **Preview cleanup**. The preview counts events to delete and events that stay protected. A more specific **Save** choice protects that event type. Imports and pre-upgrade history need a separate check mark.

**Permanently delete** removes only reviewed events. You can stop cleanup and preview the remaining events later. Stopping cannot restore deleted events. The database can reuse space before the file shrinks. Cleanup leaves future logging and retention rules unchanged.

## Expiry and search

**Expiry permanently removes messages from the server’s history.** Choosing **Keep forever** stops cleanup where that rule applies. A network or conversation with its own limit keeps that limit. Changing a rule cannot bring back expired messages. Cleanup runs in small batches. After an extended shutdown or a large clock change, check the server clock and review the paused cleanup in Storage. Uploaded files and separate backups have their own lifetimes.

blabbrr rotates the search index as history grows. Each new index covers up to 250,000 message IDs. Rotation keeps earlier conversations searchable and leaves your retention rules alone.

blabbrr reclaims space in small, mostly empty search indexes in the background. It also refreshes search data for compressed messages. Both tasks run even with compression turned off. Your history limits still decide which messages to keep.

Both clients search recent and compressed messages together. A long search may stop partway through the history. Choose **Search older messages** to continue. Try `from:ivy in:#lounge after:7d` to narrow the search.

## Leave room for incoming messages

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

## Back up or compress history

For an older database named `snug.db`, read the [upgrade instructions](upgrading.md#older-database-names) first.

Use the same `--data-dir` as the server. On a server with several users, pass `--user NAME` to select one user. A storage backup covers that user’s database and uploads. For a full server backup, stop blabbrr and copy the entire data directory, including `auth.db`, and save any external key files separately.

Run `./blabbrr storage inspect` for a breakdown of table, index and upload sizes. For large histories, inspect the stopped server or a backup. A long read can keep the live write-ahead log growing.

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

To restore the whole server, use the full data directory backup with its matching keys. To open a verified copy of one user’s history on its own, point the stopped server at the new directory. The copy has no [key file](encryption.md#store-the-key-separately), so pass `--encryption-key-file` or copy `blabbrr.key` into it before starting the server. Check an older message and an uploaded file. Only the running copy receives new messages and retention changes. Going back to an older copy can lose new messages and bring expired ones back.

## Compress older messages in the background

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
