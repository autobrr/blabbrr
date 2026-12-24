# Run your own server

For a new server, choose how people will sign in before you start. If you already run blabbrr, [check the upgrade steps](upgrading.md) before running a new build.

## Build from source

Follow the [quick start](../README.md#quick-start) to build blabbrr and create a local admin account. For OpenID Connect, follow the [provider setup](oidc.md) before starting the server and skip `create-user`.

## Docker Compose

The [Compose file](../compose.yaml) uses `ghcr.io/autobrr/blabbrr:latest`, which requires the first stable release. To try an unreleased build, change the image in your copy of the file first.

- `ghcr.io/autobrr/blabbrr:main` tracks the `main` branch and may break at any time.
- `ghcr.io/autobrr/blabbrr:sha-<short>` pins a build. Replace `<short>` with the first seven characters of the commit SHA.

From the directory containing `compose.yaml`, run these commands for a password-based installation.

```sh
docker compose run --rm blabbrr create-user
docker compose up -d
```

Open <http://127.0.0.1:7478> on the host. Compose keeps the data in the `blabbrr-data` volume. To run a command such as `./blabbrr list-users` on a running container, use `docker compose exec blabbrr /blabbrr list-users`.

## First sign-in

The first user is an admin. On a password-only installation, the first visitor can claim the server if you skip `create-user`. Create the account before making the server accessible to others.

To sign in with Authentik or Authelia in the browser and Rune, follow [the OpenID Connect guide](oidc.md). On a server with one user, every admitted identity reaches that user, so restrict access in both your provider and blabbrr before exposing the server. On a fresh OIDC install, blabbrr creates the first user without a password at startup. If you remove the provider, [set a password from the command line](oidc.md#recover-a-passwordless-server-or-reset-a-forgotten-password) to regain access.

## Access from other devices

The web client and Rune send your blabbrr password only over HTTPS, or over HTTP to `127.0.0.1` or `[::1]` on the same machine. This covers signing in, creating the first account and changing your password. They refuse plain HTTP to any other address, including `http://localhost`. They also refuse plain HTTP over a VPN or tunnel, such as `http://100.x.y.z:7478`, because they cannot see the tunnel. Use `http://127.0.0.1` with the same port locally. An SSH tunnel to `127.0.0.1` also works.

To use a reverse proxy, point it at `127.0.0.1:7478` and start blabbrr with `./blabbrr serve --secure-cookies`. With [Caddy](https://caddyserver.com/docs/quick-starts/reverse-proxy), point your domain at the server and put this in a `Caddyfile`. Caddy gets the certificate itself.

```caddyfile
chat.example.com {
    reverse_proxy 127.0.0.1:7478
}
```

For nginx, see the subpath and upload example under [Share files](uploads.md#use-the-chat-hostname). With [Tailscale Serve](https://tailscale.com/docs/features/tailscale-serve), run `tailscale serve --bg 7478` on the server and open the `https://` address it prints.

In Rune, change the saved server address with **Change server** on its sign-in screen. See `./blabbrr serve --help` for all options.

## Users

Each user has their own networks, history, settings, uploads and alerts. blabbrr stores each user’s data in a separate folder, `data/users/<id>/`, with its own `blabbrr.db`, key file and uploads. Users, sign-ins, linked provider identities and IRC tokens live in `data/auth.db`.

- `./blabbrr create-user` adds a user. Pass `--admin` to let them manage the server. The first user is always an admin. Usernames cannot contain `/`, because IRC clients sign in as `user/network`.
- `./blabbrr list-users` lists the users with their role, sign-in method and the versions of Rune and the phone clients they are signed in with. The apps send only their name and version, and the server stores them in `data/auth.db` with the sign-in and deletes them with it.
- `./blabbrr reset-password --username NAME` sets a new password, signs out that user's devices and revokes their autobrr grants. `change-password` is the same command.
- `./blabbrr delete-user NAME --yes` removes a user, their sign-ins and their folder for good. Stop blabbrr first. If the folder cannot be removed, blabbrr retries at its next start. No later user gets a deleted user's folder.
- `./blabbrr irc-token create --name DEVICE` prints a password for one external IRC client, and `irc-token list` and `irc-token revoke ID` manage them. See [Use your own IRC client](irc.md#use-your-own-irc-client).

Commands that work on one user's data, such as `storage`, `encryption`, `autobrr` and the importers, take `--user NAME` when the server has more than one user. The importers call it `--into-user`, because their own `--user` picks the user in the source.

**Keep `data/` and its backups private.** blabbrr encrypts IRC passwords, channel keys, invite commands, On connect credentials and the push signing key in SQLite. Messages, uploads and the rest of the database stay readable, and the default key file sits in the same folder. See [Protect saved credentials](encryption.md).

## Lost devices

When **Stay signed in on this device** is on (the default), a lost phone or computer running Rune or a phone client stays signed in until your password changes. On another device, open **Settings → Account → Change password** to sign out every other device. That also stops your autobrr grants, which you must [issue again](autobrr.md). If you forgot your password or sign in through OpenID Connect, the person who runs the server can run `./blabbrr reset-password --username NAME` to sign out all your devices.
