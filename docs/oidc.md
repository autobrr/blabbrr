# Sign in with OpenID Connect

> [!WARNING]
> **On a server with one blabbrr user, everyone who signs in reaches that user.** This includes all IRC connections, private chats, message history, uploads and settings. Restrict access both at your provider and in blabbrr. Once a server has several users, each provider identity stays linked to the user it first signed in to, and an identity that is not linked yet is refused unless you turn on `--oidc-auto-provision`. With auto-provisioning, only the passwordless owner that startup creates on a new installation goes to the first identity. A passwordless owner moved over from a single-user server without a live provider sign-in stays out of reach until you set `--oidc-allowed-subject` or `--oidc-allowed-email` to its identity and sign in once.

This guide sets up OpenID Connect (OIDC) for the blabbrr web client and the Rune desktop app with an existing Authentik or Authelia server. Register one application for both clients.

## Before you start

1. **Rename old environment variables first.** Stop blabbrr and rename every `BLABBRR_` and `SNUG_` variable to `BLABBRR__` before running the new binary or backing up. Keep your existing paths and values (`BLABBRR__DATA_DIR`, `BLABBRR__ENCRYPTION_KEY_FILE`, `BLABBRR__LISTEN`, `BLABBRR__PUBLIC_URL` and any `BLABBRR__BASE_URL`) and do not overwrite them with examples from this guide (see [README.md](../README.md#run-your-own-server)). blabbrr has no aliases for old prefixes, so running the new binary with old names can open the default `data` folder.
2. **Back up an existing server with the new binary.** While blabbrr is stopped and the renamed variables are set, [back up its data](../README.md#back-up-or-compress-history) with the new binary before starting it or changing sign-in settings. Store backups and your encryption key file privately and separately ([protect saved credentials](../README.md#protect-saved-credentials)).
3. **Keep encryption key paths consistent.** On a new server, omit `BLABBRR__ENCRYPTION_KEY_FILE` so blabbrr creates `blabbrr.key` inside `BLABBRR__DATA_DIR`. On an upgrade, keep your existing encryption key file and path so saved IRC credentials stay readable.
4. **Check precedence and secret files.** Command-line flags override `BLABBRR__` variables, and `--oidc-client-secret-file` (`BLABBRR__OIDC_CLIENT_SECRET_FILE`) overrides `--oidc-client-secret` (`BLABBRR__OIDC_CLIENT_SECRET`). blabbrr trims trailing CR and LF bytes from the secret file and stops at startup if a configured file is missing, unreadable or empty.

## Callback URL and reverse proxy

The examples in this guide serve blabbrr under `/chat/` with `BLABBRR__BASE_URL=/chat/`, `BLABBRR__PUBLIC_URL=https://chat.example.com/chat/` and `BLABBRR__OIDC_REDIRECT_URL=https://chat.example.com/chat/api/auth/oidc/callback`. Configure your reverse proxy to preserve the `/chat/` prefix. At a domain root, set `BLABBRR__BASE_URL=/` and omit `/chat`. Adjust every example URL and path in this guide to your actual `BLABBRR__BASE_URL`.

When `BLABBRR__PUBLIC_URL` is set, `BLABBRR__OIDC_REDIRECT_URL` must equal it plus `api/auth/oidc/callback`, and the callback path must match `BLABBRR__BASE_URL`. Both the issuer URL and redirect URL must use `https` with no query string, userinfo or `#` fragment. Plain `http` works only on `localhost`, `127.0.0.1` or `::1`. An `https` redirect URL marks session and sign-in cookies `Secure`, and keeping `BLABBRR__SECURE_COOKIES=true` behind HTTPS keeps them `Secure` if you disable OIDC later.

Use your public HTTPS URL in both clients while limiting access to your IP address or VPN. Starting sign-in on a different host breaks the callback cookie.

Rune opens the system browser on the same computer. After the provider redirects to blabbrr, the browser returns to Rune through a temporary loopback listener. Each sign-in attempt must finish within 5 minutes.

## Register a client at your provider

Register one confidential authorization-code client per blabbrr installation with PKCE (`S256`), scopes `openid` and `email`, the exact callback URL `https://chat.example.com/chat/api/auth/oidc/callback` and no loopback redirect URI.

### Authentik

Follow the [Authentik OAuth2/OpenID provider documentation](https://docs.goauthentik.io/add-secure-apps/providers/oauth2/) to create the provider and application.

1. Create a **Confidential** OAuth2/OpenID Provider with a strict **Redirect URIs/Origins** match for `https://chat.example.com/chat/api/auth/oidc/callback`. Copy the generated **Client ID** for `BLABBRR__OIDC_CLIENT_ID` and copy the **Client Secret** into blabbrr's secret file.
2. Select an **RSA** signing key under **Signing Key** (leaving it unset uses HS256, which blabbrr cannot verify through JWKS). Set **Subject mode** to **Based on user UUID** and enable the `openid` and `email` scope mappings.
3. Attach the provider to a dedicated **Application** bound to a policy or group for the people who should have access.
4. Copy the per-application discovery issuer URL verbatim including its trailing slash, such as `https://auth.example.com/application/o/blabbrr/` from `https://auth.example.com/application/o/blabbrr/.well-known/openid-configuration`.
5. For `BLABBRR__OIDC_ALLOWED_SUBJECT`, replace `owner` with the target username and print the UUID inside Authentik with `ak shell -c 'from authentik.core.models import User; print(User.objects.get(username="owner").uuid)'`.

Since Authentik 2025.10, `email_verified` defaults to `false` on the default email scope mapping. blabbrr requires `email_verified` to be `true` when matching by email, so prefer `BLABBRR__OIDC_ALLOWED_SUBJECT` or emit `email_verified` as `true` only for verified addresses.

### Authelia

Follow the [Authelia OpenID Connect clients documentation](https://www.authelia.com/configuration/identity-providers/openid-connect/clients/) to add a client under `identity_providers.oidc.clients`.

1. Generate a random plaintext secret and digest with `authelia crypto hash generate pbkdf2 --variant sha512 --random --random.length 72 --random.charset rfc3986`. Put the complete digest in Authelia's YAML and the plaintext secret in blabbrr's secret file.
2. Add the client entry below. Because `two_factor` admits any eligible Authelia user, set `BLABBRR__OIDC_ALLOWED_SUBJECT` (or `BLABBRR__OIDC_ALLOWED_EMAIL`) and tighten Authelia's policy before exposing blabbrr.

   ```yaml
   identity_providers:
     oidc:
       clients:
         - client_id: 'blabbrr'
           client_name: 'blabbrr'
           client_secret: '<replace with complete digest>'
           public: false
           authorization_policy: 'two_factor'
           require_pkce: true
           pkce_challenge_method: 'S256'
           redirect_uris:
             - 'https://chat.example.com/chat/api/auth/oidc/callback'
           scopes:
             - 'openid'
             - 'email'
           response_types:
             - 'code'
           grant_types:
             - 'authorization_code'
           token_endpoint_auth_method: 'client_secret_basic'
   ```

3. Restart Authelia to apply the client configuration. Set `BLABBRR__OIDC_ISSUER` to the exact `issuer` value in `https://auth.example.com/.well-known/openid-configuration`, usually your portal root URL without a trailing slash such as `https://auth.example.com`.
4. Export existing user identifiers into a private writable directory with `authelia storage user identifiers export --config /config/configuration.yml --file /private/ids.yml`. If Authelia reports `no data to export`, it creates no file and you can proceed to step 5. On a successful export, read the `identifier` for service `openid` matching your username with a blank `sector_id` (this example sets no sector identifier), use it as `BLABBRR__OIDC_ALLOWED_SUBJECT`, and remove `/private/ids.yml`.
5. If no matching `openid` entry exists for that user, replace `owner` with the username and assign a fresh UUID v4 with `authelia storage user identifiers add owner --config /config/configuration.yml --identifier 'replace-with-fresh-uuid-v4'`. Set `BLABBRR__OIDC_ALLOWED_SUBJECT` to that UUID.

## Configure blabbrr

Set `BLABBRR__OIDC_ALLOWED_SUBJECT` (exact `issuer` and `sub` match, preferred) or `BLABBRR__OIDC_ALLOWED_EMAIL` (exact `issuer` and verified email, ASCII case-insensitive). Setting both stops startup. Leaving both unset logs a warning and admits every identity the provider authorizes.

| Flag | Environment variable | Default | Purpose |
| --- | --- | --- | --- |
| `--oidc-enabled` | `BLABBRR__OIDC_ENABLED` | `false` | Enable OIDC sign-in and create the admin `blabbrr` without a password if no user exists |
| `--oidc-issuer` | `BLABBRR__OIDC_ISSUER` | empty | Exact OIDC issuer URL matching the provider discovery document |
| `--oidc-client-id` | `BLABBRR__OIDC_CLIENT_ID` | empty | Registered confidential client ID |
| `--oidc-client-secret` | `BLABBRR__OIDC_CLIENT_SECRET` | empty | Plaintext client secret (prefer `--oidc-client-secret-file`) |
| `--oidc-client-secret-file` | `BLABBRR__OIDC_CLIENT_SECRET_FILE` | empty | Path to a file containing the plaintext client secret |
| `--oidc-redirect-url` | `BLABBRR__OIDC_REDIRECT_URL` | empty | Exact public callback URL ending in `/api/auth/oidc/callback` |
| `--oidc-allowed-subject` | `BLABBRR__OIDC_ALLOWED_SUBJECT` | empty | Restrict sign-in to this exact provider `sub` value |
| `--oidc-allowed-email` | `BLABBRR__OIDC_ALLOWED_EMAIL` | empty | Restrict sign-in to this verified email address (ASCII case-insensitive) |
| `--oidc-disable-built-in-login` | `BLABBRR__OIDC_DISABLE_BUILT_IN_LOGIN` | `false` | Disable username and password sign-in even when a password exists (requires `--oidc-enabled`) |
| `--oidc-auto-redirect` | `BLABBRR__OIDC_AUTO_REDIRECT` | `false` | Automatically redirect fresh signed-out browser loads when OIDC is available (requires `--oidc-enabled`) |
| `--oidc-auto-provision` | `BLABBRR__OIDC_AUTO_PROVISION` | `false` | Give each admitted identity that is not linked to a user yet its own new user at its first sign-in (requires `--oidc-enabled`) |

For a new standalone server, replace the issuer, client, URL and subject values below. Make the secret file readable only by the service user. On an upgrade, keep your existing paths and `BLABBRR__ENCRYPTION_KEY_FILE`.

```sh
export BLABBRR__DATA_DIR=/var/lib/blabbrr
export BLABBRR__LISTEN=127.0.0.1:7478
export BLABBRR__BASE_URL=/chat/
export BLABBRR__PUBLIC_URL=https://chat.example.com/chat/
export BLABBRR__SECURE_COOKIES=true
export BLABBRR__OIDC_ENABLED=true
export BLABBRR__OIDC_ISSUER=https://auth.example.com/application/o/blabbrr/
export BLABBRR__OIDC_CLIENT_ID=blabbrr
export BLABBRR__OIDC_CLIENT_SECRET_FILE=/etc/blabbrr/oidc.secret
export BLABBRR__OIDC_REDIRECT_URL=https://chat.example.com/chat/api/auth/oidc/callback
export BLABBRR__OIDC_ALLOWED_SUBJECT='replace-with-subject'
export BLABBRR__OIDC_DISABLE_BUILT_IN_LOGIN=false
./blabbrr serve
```

### Docker Compose and Kubernetes

Keep the image defaults for `BLABBRR__LISTEN` (`0.0.0.0:7478`) and `BLABBRR__DATA_DIR` (`/data`). Give the server a private persistent volume at `/data`. Mount the client secret read-only outside that volume, readable by UID and GID `65532`. If you already use a separate encryption key, keep its mount and `BLABBRR__ENCRYPTION_KEY_FILE` setting.

- **Docker Compose.** Add the URL, cookie and OIDC variables above to the service's `environment`. Publish the port on loopback with `127.0.0.1:7478:7478` for a reverse proxy on the host.
- **Kubernetes.** Use a single replica, restrict access through your Service and Ingress and add the variables to `env`. The double underscore avoids collisions with Kubernetes Service variables. Mount secret files from Secrets with `readOnly: true` and set the pod's `fsGroup` to `65532`.

## Start and verify sign-in

### New installations and managed deployments

1. Limit access to your IP address or VPN from first boot until verification succeeds. Set `BLABBRR__OIDC_ENABLED=true` and `BLABBRR__OIDC_ALLOWED_SUBJECT` (or `BLABBRR__OIDC_ALLOWED_EMAIL`).
2. Skip `./blabbrr create-user` (it refuses to create the first user while OIDC is enabled) and start blabbrr. On first boot, blabbrr creates the admin `blabbrr` without a password even if the provider is unreachable.
3. Verify `GET /chat/api/auth/check-setup` returns `mode` `"oidc"` and `setupRequired` `false`.
4. Open the public HTTPS URL in both the browser and Rune. Choose **Sign in with OpenID Connect** and check **Settings → Account** in each client before allowing wider access.

For managed deployments, preinitialize each instance before exposing it by starting with restricted OIDC on first boot or running `./blabbrr create-user` privately before starting `blabbrr serve` for password-only instances. Your deployment system handles signup, billing and the mapping between customers and instances.

### Upgraded servers

1. Keep your existing data directory, encryption key file and other paths so your username, password hash, IRC networks, history, uploads and settings stay intact.
2. Limit access to your IP address or VPN, then start blabbrr with `BLABBRR__OIDC_ENABLED=true`, your subject or email restriction and `BLABBRR__OIDC_DISABLE_BUILT_IN_LOGIN=false`.
3. Verify `GET /chat/api/auth/check-setup` returns `mode` `"both"`.
4. Test **Sign in with OpenID Connect** at your public HTTPS URL in both the browser and Rune. Confirm both clients open your existing chat data and check **Settings → Account**.
5. To require OpenID Connect, set `BLABBRR__OIDC_DISABLE_BUILT_IN_LOGIN=true` and restart once both clients work. Existing password sessions end immediately.

### Day-to-day behavior

- **Auto-redirect and sessions.** Setting `BLABBRR__OIDC_AUTO_REDIRECT=true` redirects only if OIDC is available when a fresh signed-out web page first loads, using a session-only cookie (`remember=false`). Rune waits for **Sign in with OpenID Connect**, and cancelled or failed browser sign-ins stop on the sign-in screen without looping. With **Stay signed in on this device** on (the default), a browser sign-in ends after 30 days, while a sign-in in Rune or a phone client lasts until that device signs out or the password changes. With that option off, a sign-in in Rune or a phone client ends after 30 days and the app forgets it when it closes.
- **Account settings and password changes.** Open **Settings → Account** to view your sign-in method or sign out. Signing out ends that device's blabbrr session and leaves your provider session open. In-app password changes work only on a password session, keep only the current device signed in and revoke all autobrr grants.
- **Policy changes and web push.** Provider-side changes apply at the next sign-in. Local OIDC policy changes delete non-matching sessions from SQLite on restart, keep existing autobrr grants active and never revive ended sessions when relaxed. Web push delivers only to eligible active sessions, so revoking a session stops new pushes. Legacy subscriptions from versions before session-bound push resume after authenticated re-registration without browser permission prompts when you open blabbrr (or **Settings → Notifications**) in a signed-in browser.
- **Removing a person at the provider.** blabbrr asks the provider only at sign-in, so removing or blocking a person there does not sign out a Rune or phone client that is already signed in. Run `./blabbrr reset-password --username NAME` to sign out all of that user's devices. The command also sets a password if the user does not have one, and that password works only while username and password sign-in is on (`BLABBRR__OIDC_DISABLE_BUILT_IN_LOGIN` is `false`). Tightening blabbrr's OIDC settings still ends sign-ins that no longer match at the next restart.
- **Provider outages and retry.** Active sessions, IRC connections, history and autobrr feeds keep running during a provider outage. Password sign-in stays available during an outage if a local password exists and `BLABBRR__OIDC_DISABLE_BUILT_IN_LOGIN` is `false`. When discovery fails, new OIDC sign-ins show **OpenID Connect is unavailable.** with a **Try again** button (`GET /chat/api/auth/check-setup?retry=true`), and blabbrr retries discovery every 5 seconds. Once discovery recovers, try signing in again without restarting blabbrr.

## Health checks, recovery and rollback

[Probe the chat page and setup endpoint](uploads.md#monitor-chat) before shutdown and after restart. With a dedicated file hostname, use the configured chat hostname and port even over loopback.

Poll `GET /chat/api/auth/check-setup` in monitoring. It returns `mode` (`setup`, `password`, `oidc`, `both` or `none`), `oidc`, `oidcAvailable`, `autoRedirect` and `setupRequired`, and omits `oidc` when OIDC is disabled. `oidcAvailable` reports the last discovery check and can stay `true` until a sign-in attempt fails. For OIDC, wait for `oidcAvailable` to become `true` and test a sign-in to confirm the provider accepts the registration. Always check `mode` because `mode` `"none"` means sign-in is locked out even when `setupRequired` is `false`.

### Recover an upgraded server with a known password

1. Keep your existing data directory and encryption key file.
2. Set `BLABBRR__OIDC_DISABLE_BUILT_IN_LOGIN=false`. If removing OIDC, also set `BLABBRR__OIDC_ENABLED=false` and `BLABBRR__OIDC_AUTO_REDIRECT=false`, and unset `BLABBRR__OIDC_CLIENT_SECRET_FILE` if the file is removed.
3. Restart blabbrr and confirm `GET /chat/api/auth/check-setup` returns `mode` `"both"` or `"password"`.
4. Sign in with your original username and password. Existing autobrr grants stay active, and previously ended sessions remain closed.

### Recover a passwordless server or reset a forgotten password

Disabling OIDC on a server whose only user has no password starts blabbrr in `mode` `"none"`. `./blabbrr create-user` would add a second user and leave `blabbrr` without a password, so set one with `change-password` instead.

Running `change-password` ends all of that user's sessions and revokes their autobrr grants. Your IRC networks, encrypted credentials, history, uploads and settings stay intact.

1. Stop blabbrr and run `change-password` against your existing data directory and encryption key. On a server with one user, `change-password` picks that user, skips the username prompt when they have no password and sets a password of at least 8 characters. With several users, pass `--username`.
   - **Standalone binary.** Run the command as the blabbrr service user. Omit `--encryption-key-file` when using the default `blabbrr.key` inside `BLABBRR__DATA_DIR`, and pass `--encryption-key-file` for a custom key path.

     ```sh
     ./blabbrr change-password --data-dir /var/lib/blabbrr
     ```

   - **Docker Compose.** Stop the service with `docker compose stop blabbrr`, then run `docker compose run --rm blabbrr change-password`. If the service sets `--data-dir` or `--encryption-key-file` in its `serve` command, append those flags with the same values after `change-password` because Compose replaces the service command.
   - **Kubernetes.** Scale the Deployment or StatefulSet down to zero replicas. Run one interactive pod using the same image, `change-password` arguments and the same data volume, encryption key mount and environment settings, then remove that pod before scaling back up.
2. Set `BLABBRR__OIDC_DISABLE_BUILT_IN_LOGIN=false` because setting a password leaves `BLABBRR__OIDC_DISABLE_BUILT_IN_LOGIN=true` in place. If removing OIDC, also set `BLABBRR__OIDC_ENABLED=false` and `BLABBRR__OIDC_AUTO_REDIRECT=false`, and unset any removed secret file variable.
3. Restart blabbrr and confirm `GET /chat/api/auth/check-setup` returns `mode` `"password"` or `"both"`.
4. Sign in with `blabbrr` (or your original username on an upgraded server).
5. For each shared network, [issue a new autobrr grant](../README.md#send-live-announcements-to-autobrr) and update the password in autobrr.

### Roll back to an older release

A build from before several users finds no `data/blabbrr.db` once blabbrr has moved it into `data/users/`, and starts empty. Restore the backup you took before upgrading instead. An older build can also refuse an upgraded database, ignore `BLABBRR__` variables, or lack OIDC restrictions and re-open password sign-in when a password hash exists. For a passwordless account, an older build can show a password form and fail with HTTP 500, so keep your provider enabled on a compatible build or set a password first.

1. Limit access to your IP address or VPN and stop the newer blabbrr binary.
2. Start the older binary against a copy of your pre-upgrade backup and its matching encryption key, using the older binary's environment variable prefix if required.
3. Verify sign-in and chat access. Messages and settings added after the upgrade stay in the newer copy, and messages expired since the backup reappear in the older copy.
