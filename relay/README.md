# blabbrr push relay

The relay verifies a signed Web Push request, enforces the account’s allowance and forwards the encrypted record to Apple or Google. Only the phone has the private key that can open the alert. The [phone notification guide](../docs/push.md) covers limits, outages and privacy.

Self-hosting blabbrr doesn’t require running this service. The service needs credentials from the publisher of the phone apps. The public origin is fixed at `https://push.blabbrr.app`.

## Build and check

Use a recent stable Rust toolchain on Linux or macOS. From this directory, fetch the locked dependencies once. The tests use local provider fixtures and temporary databases.

```sh
cargo fetch --locked
cargo fmt --all --check
cargo clippy --offline --locked --all-targets --all-features -- -D warnings
cargo test --offline --locked
cargo build --offline --locked --release
```

This crate has its own workspace. Neither the client build nor `make parity` builds it. The crate forbids unsafe Rust. Its TLS, crypto and SQLite dependencies use native code.

The Go notifier writes [the shared test record](../internal/push/testdata/relay.json). To check it, run `go test ./internal/push -run '^TestRelayRecord$'` at the repository root. After an intentional wire change, inspect the change, rerun with `BLABBRR__RECORD_RELAY=1` and check all consumers. The sample uses a fixed test clock and test keys. No real account or provider key is needed.

With cargo-fuzz and nightly installed, run `cargo +nightly fuzz run record -- -runs=50000 -max_len=3000` here to exercise the record parser, and `cargo +nightly fuzz run authorization -- -runs=50000 -max_len=3000` for the `Authorization` header. The fuzz targets live in a separate workspace under `fuzz/`.

The load and fault harness in `eval/` drives the relay process against a local provider stand-in. Run `cargo run --locked --release -- smoke` there for the short version that CI runs. Its other commands measure throughput, fairness, restarts, limits and storage faults.

## Run one instance

Use a dedicated user, a local disk and a private directory with mode `0700`. The process expects both provider key files to be regular files owned by its user, readable by that user and inaccessible to group and other users. Use `0400` or `0600`. The database must also be private and owned by the service user.

| Environment variable | Value |
| --- | --- |
| `RELAY_DATABASE` | Path to the SQLite file. Its parent directory must exist. |
| `RELAY_APNS_KEY`, `RELAY_APNS_KEY_ID`, `RELAY_APNS_TEAM` | Path to the production Apple push key in PKCS#8 PEM format, its key ID and the Apple team ID. |
| `RELAY_APNS_TOPIC` | Bundle identifier of the receiving app. |
| `RELAY_FCM_KEY` | Path to the Google service account JSON for the sending project. |
| `RELAY_LISTEN` | Loopback socket address. Defaults to `127.0.0.1:8787`. |
| `RELAY_PROXY` | IP of the trusted local TLS proxy, normally `127.0.0.1`. Requests from that peer must carry a single `X-Real-IP` set by the proxy. The relay refuses to start without it, because every phone would otherwise share one registration limit. |
| `RELAY_COUNTRIES` | Optional path to a local MaxMind country database. Missing country results use `ZZ`. |

Start `blabbrr-relay` with no arguments. Terminate it with SIGTERM or SIGINT to drain active sends. Keep its clock synchronized. The [Apple provider token](https://developer.apple.com/documentation/usernotifications/establishing-a-token-based-connection-to-apns) is signed with ES256 and reused for 50 minutes. The [FCM HTTP v1 client](https://firebase.google.com/docs/cloud-messaging/auth-server) uses short-lived OAuth tokens. Both clients connect directly to fixed provider hosts and refuse redirects.

Terminate TLS on the same host, or at a tunnel provider that the [privacy policy](../docs/push.md#push-relay-privacy-policy) names. Replace any incoming `X-Real-IP` with the client address. Behind a tunnel, take that address from the provider’s client address header, and let only the tunnel reach the proxy. Suppress request logs, URL capture, body capture, disk buffering, HTTP retries and caching at every layer. Allow at most 4,096 bytes per request body and give the upstream more than ten seconds to answer. Keep the database, its WAL and backups private. Take a consistent backup with SQLite’s online backup API and test it on a separate disk before relying on it.

Use the same `RELAY_DATABASE` setting and service user for these local commands. The block commands take the account’s public VAPID key as unpadded base64url.

```sh
blabbrr-relay stats
blabbrr-relay block "$PUBLIC_KEY"
blabbrr-relay unblock "$PUBLIC_KEY"
```

The JSON counters cover registered phones, daily delivery totals and active keys grouped by version and country. They do not identify installations. Refusals at the limit are written once a minute and at shutdown, so a crash can lose up to a minute of them. A blocked account can remove its phones. Its sends get the same refusal as an invalid signature.

## Register a phone

1. On the signed-in blabbrr server, `GET /api/push` returns `publicKey`, `session` and `recordSize`. The session tag identifies the current sign-in in the encrypted alert. A missing record size means this server only supports the older notification path.
2. On the relay, `POST /v1/devices` with JSON fields `platform`, `token` and `publicKey`. For `apple`, use a hex device token and add `"environment": "production"`. For `google`, use the FCM registration token and omit `environment`. The public key is the server’s uncompressed P-256 VAPID point in unpadded base64url. Registration allows 30 attempts per source IP in a 60-second window.
3. A `201` response contains `endpoint`, the full push address under `/v1/push/` with a random 24-byte ID, and `secret`, a random 32-byte management secret. Both random values use unpadded base64url. The phone stores the secret privately.
4. On the server, `PUT /api/push/devices` with `endpoint` and `keys` containing `p256dh` and `auth`. These are the phone’s public Web Push encryption key and 16-byte authentication secret. Keep the private key on the phone. If the server refuses registration, delete the relay registration.

On the push address, the phone sends `Authorization: Bearer <secret>` for these operations.

| Method | Result |
| --- | --- |
| `GET` | `200` with `{"pause":null}` or a `pause` object with `reason` (`daily` or `minute`) and `until` (Unix seconds). A provider outage returns `503` to affected phones. |
| `PUT` | Same body as registration, same platform. Replaces the token or authorized public key and returns `204`. |
| `DELETE` | Removes the registration and returns `204`. On the blabbrr server also call `DELETE /api/push/devices?endpoint=` with the URL-encoded push address. |

A missing registration or mismatched secret returns `404`. Register again after a lost database or expired registration. A registration with neither an accepted alert nor a confirmation expires after 24 hours. The other retention rules are in the [privacy policy](../docs/push.md#push-relay-privacy-policy).

## Confirm a registration

The server sends an empty `PATCH` to the push address with the same `Authorization: vapid` header as an alert. The signing key must match the registration. The audience is `https://push.blabbrr.app`. The token must expire within 24 hours. The request must have no body.

A confirmation sets the registration’s last used day to the current UTC day and starts the 60 days again. A registration with a confirmation or an accepted alert expires after 60 days without another. The server can repeat a confirmation at any time. The relay contacts neither Apple nor Google. A confirmation does not count as an alert. It uses none of the account’s allowance and changes neither the daily totals nor the count of active keys.

| HTTP status | Meaning |
| --- | --- |
| `204` | The relay confirmed the registration. |
| `400`, `413` | The request has a body. A body over 4,096 bytes gets `413`. |
| `403` | Bad or missing signature, audience or expiry. The relay answers this before it looks up the address. |
| `404` | Unknown or expired address, blocked key or a registration that belongs to another key. All give the same answer, so a confirmation cannot show which addresses exist. |
| `429` | Too many registrations confirmed within an hour. The body has `reason` set to `confirmations` and `until` in Unix seconds. `Retry-After` is in seconds. |
| `503` | Relay unavailable. |

After any answer except `204`, the server keeps the phone and tries again later. Only a `404` or `410` from a real alert removes a phone from the server.

In a window of one hour, the relay limits first confirmations to 20 per signing key, 100 per source address and 500 in total. An IPv6 address counts as its `/64` network. A registration that already had an accepted alert or a confirmation on an earlier day counts toward a second set of the same limits, so it takes no room from new phones. Another confirmation on the same UTC day changes nothing and is never limited. The relay keeps these counts in memory only, so they start again from zero when it restarts.

## Send a notification

The server sends `POST` to the push address using [VAPID](https://www.rfc-editor.org/rfc/rfc8292.html) and one [encrypted Web Push record](https://www.rfc-editor.org/rfc/rfc8291.html). The signing key must match the registration. The audience is `https://push.blabbrr.app`. The token must expire in the next 24 hours.

Use `Content-Type: application/octet-stream`, `Content-Encoding: aes128gcm`, `TTL` in seconds from 0 through 2,419,200, a `Topic` of 1 to 32 base64url characters and a Web Push `Urgency`. The server pads records to 2,048 bytes. The relay caps them at 2,560 bytes so the encoded record and provider envelope fit. Both providers receive a `ciphertext` field in unpadded base64url. The topic groups pending alerts and the TTL determines expiry.

| HTTP status | Meaning and server action |
| --- | --- |
| `201` | The provider accepted the alert. Delivery to the phone can still fail. |
| `400`, `413` | Malformed request or oversized record. Check the server version. |
| `403` | Bad signature, binding, audience or expiry, or a blocked key. |
| `404`, `410` | Unknown push address or confirmed dead token. Remove the registration for this session. |
| `429` | Too many sends. The body has `reason` and `until`. `Retry-After` is in seconds. Skip the alert. |
| `502`, `503` or no response | Provider or relay unavailable. Wait five seconds, recheck the session, device and conversation, then retry at most once. |

The relay handles up to 512 requests at once and lets at most 384 of them wait on one provider. When either limit is full it answers `503`, so a provider that hangs leaves room for the other provider and for health checks.

If a provider accepts an alert and SQLite rolls back the counter update, the relay still answers `201`. It holds only the unfinished accounting data for in-flight requests in memory. It returns `503` on new work until it can commit those updates. A health check, another request, periodic maintenance and graceful shutdown all retry the write. Stopping before storage recovers can lose those counter updates.

`GET /health` reports `apple` and `google`. Each has `failed`, `lastSuccessSecondsAgo` and `lastFailureSecondsAgo`. A null age means there has been no such result since startup. A failed provider makes the endpoint return `503` until another request to that provider succeeds. A provider’s response confirming a dead device counts as a working connection. When a provider refuses one phone, for example a token issued to another app, the relay answers `502` and leaves health unchanged. Health checks send no test notifications.
