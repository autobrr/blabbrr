# Protect saved credentials

blabbrr has to sign in to IRC while your clients are offline, so it keeps credentials it can use again. It encrypts each one with AES-256-GCM before writing it to SQLite. This covers server, account and soju passwords, channel keys, invite commands and their values, On connect passwords, keys and hidden messages, the login for a network that is moving off soju until that ends, the private push signing key and the secret of each push subscription. The password you sign in to blabbrr with is stored as a one-way hash, as before.

Since migration 034, blabbrr also encrypts upload credentials. Everyone signed in to the account shares those credentials. Destination names and addresses stay readable in the database and its backups. An operator with the database and key file can read those credentials, and a device that receives a reusable token can keep a copy even after sign-out.

By default, blabbrr creates `data/users/<id>/blabbrr.key` beside each user’s database. Only the file owner can read it. Run `./blabbrr list-users` to find the user ID. Changing your blabbrr password leaves the key alone.

On a server with several users, pass `--user NAME` to `encryption check` and `encryption rotate-key` when working on the live data directory.

## Store the key separately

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

**Back up the key file, and keep that backup away from the database backups.** To restore a [storage backup](storage.md#back-up-or-compress-history), supply the original key with `--encryption-key-file` or copy it beside the restored database as `blabbrr.key`. Check the copy before you rely on it. Replace `USER_ID` with the ID from `list-users`.

```sh
./blabbrr encryption check --data-dir ../blabbrr-backup --encryption-key-file ./data/users/USER_ID/blabbrr.key
```

`encryption check` opens every saved value of a stopped server and lists the keys the database uses. It names each value it cannot read, and exits with an error if there is one. The server logs the same at every start.

## Rotate the key

Stop the server, then rotate.

```sh
./blabbrr encryption rotate-key
```

The command checks that it can read every credential before changing the key file. If it stops here, run `./blabbrr encryption check` and restore any missing keys. Once the check passes, blabbrr adds a new key at the top of the file, then re-encrypts the credentials in one database transaction. The old keys stay in the file. Database backups taken before the rotation need them, so keep a copy of the key file for as long as you keep those backups, stored apart from them. An unused key in the log applies only to that database. Before removing it, run `encryption check --data-dir` against every database and restored backup that shares the key file. Keep the key if any copy still needs it.

For a symbolic link, point `rotate-key` at the actual file. When the key file is a read-only secret, run `./blabbrr encryption generate-key`, put the new key on the first line of the secret with the old key below it, and restart. blabbrr re-encrypts everything on start.

Rotation leaves upload destination revisions, autobrr grants and push subscriptions as they are. Changing the IRC server password still revokes the grant. Changing only the NickServ password keeps it.

## A missing or lost key

blabbrr never replaces a key by itself. If the database holds encrypted values and the key file is gone, the server refuses to start and names the file. Put the file back or point `--encryption-key-file` at it.

If the key is lost for good, generate a replacement at the missing path and restart the server. For the default path, replace `USER_ID` in `./blabbrr encryption generate-key --output data/users/USER_ID/blabbrr.key` with the affected user’s ID. The encrypted values stay in the database, but nothing can read them. Each affected network stays disconnected and says which password it cannot read. Edit network shows the same for invite commands, On connect commands and their saved values. A missing On connect credential stops the list and leaves ordinary chat available. Enter them again to replace them. Saved upload credentials also stay unreadable until you restore the original key or replace the credentials. Other settings, messages and uploaded files are unaffected. Web push stays off, because the old signing key is unreadable. If the old key turns up later, add it below the current one in the key file and restart. Every value you have not replaced reads again.

A value encrypted for one network does not open if someone moves it to another row, so a tampered database shows the same unreadable state.

## Upgrading from a version that stored credentials in the clear

The first start after the upgrade encrypts the existing credentials in one transaction. An interrupted upgrade starts over on the next start. Networks, channels, invite commands, autobrr grants and push subscriptions keep working, and each old invite command is kept secret as a whole. Older blabbrr versions cannot open the upgraded database.

During the upgrade, blabbrr asks SQLite to overwrite the space freed by the credential updates and empty the write-ahead log. The upgrade does not rewrite your message history or erase older copies of the files. **Treat backups, snapshots and exports made before the upgrade as containing readable credentials.** This includes copies made while the server was stopped, even if the new copy is named `blabbrr.db`. A filesystem or SSD can also keep old blocks until it reuses them. If an old copy may have leaked, change those IRC passwords and keys at the network or tracker.

Stop older servers and [back up your data](storage.md#back-up-or-compress-history) before upgrading. Keep backups made before encryption private. They can still contain readable credentials. If the upgrade stops partway through, close any other readers and restart blabbrr to finish it before compacting or importing history. You can still run `storage backup` first.

Old database pages and journals may still contain previously deleted credentials. For a clean copy, run `storage backup` after upgrading.
