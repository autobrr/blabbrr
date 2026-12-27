# blabbrr

> [!CAUTION]
> **blabbrr is not ready for production.** Use it at your own risk.

blabbrr is a self-hosted IRC client. The server stays connected to your networks while you’re away, so you can pick up where you left off in your browser or the Rune desktop app. You can also [send live announcements to autobrr](docs/autobrr.md) over the same connection.

![The #lounge conversation in blabbrr on desktop](site/screenshots/showcase/chat.png)

## Quick start

These steps set up a new server with password sign-in. If you already run blabbrr, [read the upgrade guide](docs/upgrading.md) first. For [OpenID Connect](docs/oidc.md), skip `create-user` and configure your provider before starting the server.

Install Git, Go, Node.js, pnpm, Make, Rust and Cargo. Then build blabbrr and create your first account.

```sh
git clone https://github.com/autobrr/blabbrr
cd blabbrr
rustup target add wasm32-unknown-unknown
make build
./blabbrr create-user
./blabbrr serve
```

Open <http://127.0.0.1:7478> and sign in. The first user is an admin. Choose **Add a network** in the sidebar to connect to IRC.

### Access from other devices

Use HTTPS to sign in from another device, even over a VPN. See [how to set up HTTPS](docs/installation.md#access-from-other-devices) with Caddy, nginx or Tailscale Serve.

## Documentation

### Getting started

- [Install the server and manage users](docs/installation.md)
- [Connect to IRC or use your own IRC client](docs/irc.md)
- [Move from The Lounge, soju or Quassel](docs/migration.md)

### Using blabbrr

- [Find conversations and run IRC commands](docs/chat.md). [Switch conversations with the keyboard](docs/chat.md#keyboard-shortcuts) using **Alt+↑** and **Alt+↓** (**Option** on Mac).
- [Share announcements with autobrr](docs/autobrr.md)
- [Share files](docs/uploads.md)
- [Get phone notifications](docs/push.md)

### Administration

- [Set up OpenID Connect](docs/oidc.md)
- [Manage history, storage limits and backups](docs/storage.md)
- [Protect credentials, rotate keys and recover access](docs/encryption.md)
- [Upgrade blabbrr](docs/upgrading.md)
- [Release notes](docs/release-notes.md)

### Development

- [Build blabbrr, try the demo and run tests](docs/development.md)

## Licence

blabbrr is licensed under [GPL-2.0-or-later](LICENSE). It uses the session store and tracker definitions from [autobrr](https://github.com/autobrr/autobrr) and themes from [qui](https://github.com/autobrr/qui).
