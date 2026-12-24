# Upgrade blabbrr

Read the [release notes](release-notes.md) before you stop the server. Keep the old binary in case you need to roll back.

## Before you stop the server

[Choose whether to keep hosting files](uploads.md#built-in-file-hosting). The upgrade turns off new uploads and takes old links offline unless you enable uploads and set a positive limit.

## Rename old environment variables

Before running the new binary or restarting, rename every `BLABBRR_` or `SNUG_` environment variable to use `BLABBRR__` and keep its value. blabbrr ignores the old names, and a different data directory can make your server look empty.

| Old name | New name |
| --- | --- |
| `BLABBRR_DATA_DIR` | `BLABBRR__DATA_DIR` |
| `BLABBRR_ENCRYPTION_KEY_FILE` | `BLABBRR__ENCRYPTION_KEY_FILE` |
| `BLABBRR_LISTEN` | `BLABBRR__LISTEN` |
| `BLABBRR_PUBLIC_URL` | `BLABBRR__PUBLIC_URL` |

## Stop the server and back up your data

Stop blabbrr and make a private copy of the entire data directory, including each user’s key file. Save any external key files separately. Then [back up the database and uploads](storage.md#back-up-or-compress-history) for each user with the new binary. Do this before starting the server or running commands that write to its database. The upgrade needs exclusive access to the database. If another process has it open, stop that process and try again. The new format keeps existing messages in place. Older versions can open only the pre-upgrade copy. The server now [compresses older messages](storage.md#compress-older-messages-in-the-background) automatically. Your retention settings stay the same.

If you are [upgrading from a version that stored credentials in the clear](encryption.md#upgrading-from-a-version-that-stored-credentials-in-the-clear), keep those old backups private even after the upgrade encrypts your credentials.

### Single-user servers

The first start after upgrading moves `data/blabbrr.db`, its journals, `blabbrr.key` and `data/uploads` into the first user's folder, and copies your username, password, live sign-ins and provider sign-ins into `data/auth.db`. A key file set with `--encryption-key-file` stays where it is and every user's folder uses it. The [user management commands](installation.md#users) move the folder the same way. Until then, the per-user commands work on the old layout in place. An older build finds no `data/blabbrr.db` after the move and starts empty, so roll back by restoring your backup.

### Older database names

The server now uses `blabbrr.db`. On the first start with `snug.db`, it saves any committed writes from the journal before renaming the database. Leave the journal files beside the database. The storage commands can inspect and back up the old name before you start the server. New backups, compacted copies and imported archives use `blabbrr.db`.

If both names exist, blabbrr stops. Keep a backup of the entire directory. Inspect each database with its own journal files in a separate directory and choose which copy to use. Check any backup scripts or volume mounts that name the old file.

## Restart and check the clients

Start the new server, reload the web client and update Rune before editing a network. The server rejects the old invite format so an edit cannot silently leave a command running. In **Edit network**, a pending one-time command appears alongside recurring invites until blabbrr sends it. You can replace or remove it there. A shared key lists every command that uses it.

**Edit network** can show a saved invite as a template when it matches the network’s preset and blabbrr can separate the key without changing the message. The key stays hidden, and the original commands stay in place until you change the invite list or its keys. To send a saved key to a different bot, enter the key again.

If an older server reports `no such column: filename` after an upgrade, stop it. Restart with the newer binary to keep using the upgraded history. To roll back, run the older binary against a copy of the pre-upgrade backup.

## Update the clients

On macOS, release builds are signed with an Apple Developer ID and notarized, so macOS can verify them and updates keep you signed in. A build from source asks for Keychain access again after each update, so choose **Always Allow** to stay signed in.

To check for updates, ask your agent to follow [the update-blabbrr skill](../.agents/skills/update-blabbrr/SKILL.md). It finds existing servers and Rust desktop apps and asks which to update from `main`, the newest branch or the latest release.
