# qu.ax direct-upload evaluation (#151)

- **Issue**: [autobrr/blabbrr#151](https://github.com/autobrr/blabbrr/issues/151) (parent spec: [#51](https://github.com/autobrr/blabbrr/issues/51))
- **Status**: Phase 1 (terms, API review, offline harness) and authorized Phase 2 (live probes) complete.
- **Overall verdict**: **`unsuitable`** for voluntary direct uploads from both clients (no server relay permitted under `#51`).
  - **Web app (browser, separate origin)**: **`unsuitable`** — proven live. `POST https://qu.ax/upload` omits `Access-Control-Allow-Origin`. Because `multipart/form-data` skips CORS preflight, Chromium transmits the file and `qu.ax` publishes it (`HTTP 200`, 177-byte JSON), then Chromium blocks JavaScript from reading the response (`MissingAllowOriginHeader` / `TypeError: Failed to fetch`), leaving an orphaned public file with no self-service deletion.
  - **Rune (desktop, `reqwest`/`rustls`)**: **`unresolved` (upload succeeded; retrieval & negative probes blocked by post-upload TCP drop)** — upload returned `HTTP 200` and a valid extensionless `https://qu.ax/<redacted>` slug, but `qu.ax` (`43.250.54.126:443`) dropped all subsequent TCP connections from this IP immediately after the second upload (~1s after Chromium's), blocking signed-out `GET` retrieval and the two negative probes (`empty.png`, `probe.bin`). Even if Rune retrieval later succeeds, `qu.ax` cannot meet `#151`/`#51` direct-upload parity across both clients without a relay.
- **Production changes**: None. Production controls, provider IDs, Cargo workspace, and advertised support are untouched.

## Tested revision & environment

- **Base revision**: `f865d76` (`origin/main`)
- **Branch**: `research/quax`
- **Host**: Linux (`beelink`), Chromium (`/usr/bin/chromium`, HeadlessChrome 159), Node `v26.14.0`, Rust/Cargo `1.100.1`, `reqwest 0.12.28` (`rustls-tls`)
- **Primary pages retrieved**: `2026-12-17` (`13:35 UTC`)
- **Live field probes executed**: `2026-12-17` (`13:51 UTC`, authorized by owner)

## 1. Terms of service & policy findings

Primary sources reviewed directly over HTTPS on `2026-12-17`:

- `https://qu.ax/tos` (Terms of Service & FAQ)
- `https://qu.ax/` (homepage upload UI and inline upload script)
- `https://qu.ax/static/quax.sxcu` (official ShareX custom uploader config)
- `https://qu.ax/report` (abuse / file report form)
- `https://qu.ax/donate` (operator funding page)
- `https://qu.ax/robots.txt`

### Applicable terms

1. **Permitted & prohibited content (`https://qu.ax/tos`)**:
   - **Not Allowed**: Sexual content involving minors or animals ("Harmful Content", reported to authorities); viruses/malware/trojans ("Malicious Software", automated scanning); illegal material including copyrighted material and private information ("Illegal Material").
   - **Perfectly Fine**: Standard uploads and legal consenting adult content ("General Content"); art/photography/writing ("Creative Works"); documents, images, music you own rights to, and typical files ("Standard Files").
2. **Third-party / programmatic uploads (`https://qu.ax/tos`, `https://qu.ax/static/quax.sxcu`)**:
   - The FAQ explicitly documents and encourages non-website uploads ("Quick Upload Guide"): `curl`, ShareX (`.sxcu`), and Flameshot scripts.
   - No term prohibits voluntary uploads from third-party chat clients or direct public linking.
   - No prior operator permission is required by the ToS for harmless generated field-test content.
3. **Privacy, availability & governance (`https://qu.ax/tos`, `https://qu.ax/donate`)**:
   - Claims a no-logs policy ("we don't track who uploads or downloads what") and no sharing unless legally required, though returned URLs are unauthenticated public links. (The website HTML embeds `https://tianji.1337.la/tracker.js`, which direct API calls do not load.)
   - Disclaims durability: *"qu.ax does not guarantee keeping your files always available"*, terms may change at any time, and violations may result in blocked access.
   - Small donation-funded host (~$250/month listed on `/donate`).
4. **Removal / cleanup (`https://qu.ax/tos`, `https://qu.ax/report`)**:
   - **No self-service delete API or deletion token** is documented.
   - Removal requires manually contacting `poke@qu.ax` or `abuse@qu.ax`, or submitting the captcha-gated `/report` form (which states reports are usually reviewed in under 24 hours).

## 2. Documented API, limits, file types & expiry

| Property | Documented / observed value | Source |
| --- | --- | --- |
| Upload endpoint | `POST https://qu.ax/upload` (older `/upload.php` returns `404` on `HEAD`/`OPTIONS`) | `https://qu.ax/tos`, `https://qu.ax/`, `https://qu.ax/static/quax.sxcu` |
| Auth | Keyless (no account, API key, or cookies) | `https://qu.ax/tos`, `https://qu.ax/static/quax.sxcu` |
| Request encoding | `multipart/form-data`, file field `files[]`, optional text field `expiry` | `https://qu.ax/tos`, `https://qu.ax/` |
| Size limit | `256 MiB` (`MAX_FILE_SIZE_MB = 256`); empty (0-byte) files rejected in UI JS | `https://qu.ax/` inline JS |
| Allowed extensions (web UI) | `.jpg`, `.jpeg`, `.png`, `.gif`, `.webp`, `.avif`, `.svg`, `.mp4`, `.mov`, `.wmv`, `.mpeg`, `.mpg`, `.webm`, `.zip`, `.rar`, `.7z`, `.tar`, `.gz`, `.tar.gz`, `.tar.bz2`, `.pdf`, `.txt` (23 extensions) | `https://qu.ax/` inline JS (`ALLOWED_TYPES`) |
| Expiry choices | `1` (1 day), `7` (7 days), `30` (30 days, default), `365` (1 year), `-1` ("Permanent", best-effort; unaccessed files may be pruned) | `https://qu.ax/tos`, `https://qu.ax/` |
| Success JSON shape | `{ "success": true, "files": [{ "url": "https://qu.ax/<slug>", "size": <bytes>, ... }] }` | `https://qu.ax/`, `https://qu.ax/tos`, `https://qu.ax/static/quax.sxcu`, Phase 2 live Rune check |
| Error codes handled by UI | `400`, `413`, `415`, `429`, `502`-`504` (`{ "success": false, "message" / "description": "..." }`) | `https://qu.ax/` inline JS |

### How users learn when a link stops working

- `qu.ax`'s web UI reads only `response.files[0].url` and `response.files[0].size`; it displays no server-returned expiry timestamp.
- Because the live Rune capture exited before persisting response keys (see Phase 2 gap below) and `qu.ax` dropped subsequent TCP connections, server-returned expiry headers/fields were not confirmed live. Per `https://qu.ax/tos`, users can rely only on the chosen `expiry` parameter (`1`/`7`/`30`/`365` days; `30` default) and must be warned that `-1` ("Permanent") is best-effort and files may still be pruned or lost without notice.

## 3. Offline disposable harness verification (Phase 1)

Files under `research/providers/quax/`:

- `lib.mjs` — generates ~1 KB random RGB PNGs with strictly `IHDR`, `IDAT`, `IEND` chunks (zero metadata), plus strict public link validation matching `#51`.
- `mock-server.mjs` — local disposable HTTP server emulating `/upload`, signed-out `/file/<id>`, and fault modes (missing CORS, 302 redirect, `Set-Cookie`, `400`/`413`/`415`/`429`/`502`, malformed JSON, `success:false`, bad link host/credentials/management path, mid-response socket drop, slow response for cancellation).
- `page.html` + `browser-harness.mjs` — serves `page.html` on a separate local origin with a synthetic `blabbrr_session` cookie, runs `fetch(..., { mode: "cors", credentials: "omit", referrerPolicy: "no-referrer", redirect: "error" })` in headless Chromium, and attaches CDP `Network` listeners (`requestWillBeSent`, `requestWillBeSentExtraInfo`, `responseReceived`, `responseReceivedExtraInfo`, `loadingFailed`, `getResponseBody`).
- `rune-harness/` — standalone Rust crate mirroring `native/core/src/transport.rs` (`reqwest 0.12.28`, `rustls-tls`, `no_proxy()`, `redirect::Policy::none()`, `connect_timeout(6s)`, no cookie jar, `tokio::select!` oneshot cancellation, RFC 7578 `multipart/form-data`). Not part of `native/Cargo.toml`.
- `run-offline.mjs` — offline dual-client runner.
- `run-live.mjs` — live runner gated behind `--confirm-live-upload`.

### Offline proof (`node research/providers/quax/run-offline.mjs`)

- Generated PNG fixture: `1058` bytes, chunks `["IHDR", "IDAT", "IEND"]`.
- **Chromium (separate local origin)**: **16 / 16 passed** — CORS success + signed-out SHA-256 match, cookie/referer/`X-Requested-With` isolation, `missing_cors_blocked_after_upload` detection, redirect rejection, provider `Set-Cookie` non-persistence, `400`/`413`/`415`/`429`/`502` with 0 retries, malformed JSON, `success:false`, invalid link host/credentials/management path rejection, mid-response drop, and client `AbortController` cancel.
- **Rune (`reqwest` + `rustls-tls`)**: **16 / 16 passed** — success with and without CORS headers + signed-out SHA-256 match, cookie/referer/`X-Requested-With` isolation, provider `Set-Cookie` non-persistence, redirect rejection, `400`/`413`/`415`/`429`/`502` with 0 retries, malformed JSON, `success:false`, invalid link host/credentials/management path rejection, mid-response drop, and `tokio::sync::oneshot` cancellation.

## 4. Authorized live field-test evidence (Phase 2)

Executed on `2026-12-17` at `13:51 UTC` after explicit owner authorization (option A: `expiry=1` only; longer expiry choices `7`/`30`/`365`/`-1` were **not** tested).

### 4.1 Browser (Chromium from separate origin) — **FAILED (CORS block after upload)**

- **Request**: `1` request (`POST https://qu.ax/upload`) from `http://127.0.0.1:<port>` with `1058`-byte random RGB PNG (`IHDR`/`IDAT`/`IEND` only, 0 metadata), `expiry=1`.
- **Request hygiene (CDP `requestWillBeSentExtraInfo`)**:
  - Sent `origin: http://127.0.0.1:<port>`, `sec-fetch-mode: cors`, `sec-fetch-site: cross-site`.
  - Sent **no `Cookie`**, **no `Referer`**, **no `X-Requested-With`**, and **no `OPTIONS` preflight** (1 wire request total; 0 retries).
- **Wire response (CDP `responseReceivedExtraInfo`)**:
  - **Status**: `HTTP/2 200`
  - `content-type: application/json; charset=utf-8`
  - `content-length: 177`
  - `cache-control: no-store, no-cache, must-revalidate, proxy-revalidate, max-age=0`
  - `referrer-policy: strict-origin-when-cross-origin`
  - `x-content-type-options: nosniff`
  - `x-xss-protection: 1; mode=block`
  - `server: nginx`
  - **`access-control-allow-origin`: absent**
  - **`set-cookie`: absent**
- **Browser JS outcome**:
  - CDP `loadingFailed`: `errorText: "net::ERR_FAILED"`, `corsErrorStatus.corsError: "MissingAllowOriginHeader"`.
  - `fetch()` threw `TypeError: Failed to fetch`; CDP `Network.getResponseBody` was `null` (Chromium discarded the blocked body).
- **Result**: **Disqualifying failure for the web app.** A cross-origin browser upload silently publishes the user's file on `qu.ax` (`HTTP 200`, 177-byte JSON) and then fails in JS as an unreadable error, leaving an orphaned public file with no URL and no self-service deletion.

### 4.2 Rune (`reqwest 0.12.28` + `rustls-tls`) — **UPLOAD SUCCEEDED; RETRIEVAL & NEGATIVE PROBES BLOCKED BY TCP DROP**

- **Request**: `1` request (`POST https://qu.ax/upload`) from `quax-rune-harness` with ~1 KB random RGB PNG (`IHDR`/`IDAT`/`IEND` only, 0 metadata), `expiry=1`, no cookies, no `Referer`, no `X-Requested-With`, redirects disabled.
- **Upload outcome**:
  - **Succeeded with `HTTP 200`** and a valid JSON payload (`success: true`, `files[0].url` passed strict `validate_public_link`).
  - **Link shape observed**: Extensionless 5-character slug (`https://qu.ax/<redacted>`), not `https://qu.ax/<slug>.png`.
- **Signed-out retrieval & negative probes (blocked)**:
  - Immediately after the Rune `POST /upload` returned (~1 second after the Chromium upload from the same IP), the fresh signed-out `GET https://qu.ax/<redacted>` timed out at TCP connect (`43.250.54.126:443`).
  - Follow-up read-only checks to `https://qu.ax/tos` from the same IP also timed out at TCP connect (`13:52:00 UTC` through `13:54:03 UTC`, >3 minutes after the 2nd upload), while `https://github.com/` responded `HTTP/2 200` (IPv6 `2406:4fc0:1002::137` was unreachable on this host).
  - Because `qu.ax` stopped accepting TCP connections from this IP immediately after two ~1 KB uploads ~1s apart, the following remain **unverified live**:
    - Signed-out `GET` retrieval of the Rune link (HTTP status, `Content-Type`, `Content-Disposition`, inline vs download page, cookies, redirects, expiry headers, SHA-256 byte match).
    - Exact JSON keys / server-returned expiry field of the Rune `POST /upload` response (the initial harness returned early on signed-out GET error before writing the Rune scratch JSON; `rune-harness/src/main.rs` has since been fixed to persist `0600` capture before retrieval).
    - The 2 authorized Rune negative probes (`empty.png` 0-byte, `probe.bin` 28-byte), which were **never sent** (total live uploads sent: 2, not 4).

## 5. Summary of finds

1. **Missing CORS on `POST https://qu.ax/upload` (web hard blocker)**: Confirmed live (`HTTP 200`, `177`-byte JSON, no `Access-Control-Allow-Origin`, `MissingAllowOriginHeader`). Simple `multipart/form-data` skips preflight, so browser uploads create orphaned public files that JS cannot read.
2. **Immediate IP-level TCP drop after 2 rapid uploads (reliability hazard)**: After two ~1 KB PNG uploads ~1 second apart (browser + Rune, comparable to a 2-file batch upload), `43.250.54.126:443` timed out all new TCP connections from this IP for >3 minutes, blocking even reading back the just-uploaded file and `GET /tos`.
3. **Extensionless returned URLs**: The live Rune upload returned `https://qu.ax/<5-char>` without a `.png` extension, diverging from older Pomf-style docs (`https://qu.ax/<id>.png`).
4. **ToS vs web UI file-type mismatch**: `https://qu.ax/tos` welcomes music, but homepage JS `ALLOWED_TYPES` lists 23 extensions with 0 audio formats, no `.heic`, no `.mkv`, and no `.json`/`.md`/`.log`/`.csv`.
5. **No self-service deletion & no availability guarantee**: Uploaded files cannot be deleted via API; removal requires emailing `poke@qu.ax` / `abuse@qu.ax` or submitting `/report` (captcha-gated, <24h).

## 6. Residual exposure & cleanup

- **Total live uploads sent**: `2` (~1 KB generated random RGB PNGs with strictly `IHDR`/`IDAT`/`IEND` chunks, zero metadata, `expiry=1`). Negative probes (`empty.png`, `probe.bin`) and longer expiries (`7`/`30`/`365`/`-1`) were not sent.
- **Residual exposure**: Both ~1 KB PNGs remain publicly reachable on `qu.ax` for **1 day** (expected automatic expiry ~`2026-12-18T13:51Z`). Because `qu.ax` has no self-service delete API, no automated deletion was possible; the browser-uploaded file's URL is unknown due to the CORS block.
- **Sanitization & private records**: Zero test URLs, slugs, tokens, or secrets appear in this report or in git. Full private captures and residual exposure details are stored locally with `0600` permissions in `~/.cache/agent-scratch/blabbrr-providers/quax/` (`0700` directory).
