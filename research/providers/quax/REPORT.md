# qu.ax direct-upload evaluation (#151)

- **Issue**: [autobrr/blabbrr#151](https://github.com/autobrr/blabbrr/issues/151) (parent spec: [#51](https://github.com/autobrr/blabbrr/issues/51))
- **Status**: Phase 1 complete (terms, API review, and offline dual-client harness). Phase 2 (live uploads) is **blocked pending owner authorization**.
- **Verdict**: **`unresolved`** (withheld until authorized live HTTPS uploads from Chromium on a separate origin and from Rune confirm CORS response readability, response schema/expiry metadata, and signed-out retrieval).
- **Production changes**: None. Production controls, provider IDs, Cargo workspace, and advertised support are untouched.

## Tested revision & environment

- **Base revision**: `f865d76` (`origin/main`)
- **Branch**: `research/quax`
- **Host**: Linux (`beelink`), Chromium (`/usr/bin/chromium`), Node `v26.14.0`, Rust/Cargo `1.100.1`, `reqwest 0.12.28` (`rustls-tls`)
- **Primary pages retrieved**: `2026-12-17`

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
   - No prior permission from the qu.ax operator is required by the ToS for harmless generated field-test content.
3. **Privacy, availability & governance (`https://qu.ax/tos`, `https://qu.ax/donate`)**:
   - States a no-logs policy ("we don't track who uploads or downloads what") and that files are not shared unless legally required, though returned URLs are unauthenticated public links. (The website HTML embeds `https://tianji.1337.la/tracker.js`, which direct API calls do not load.)
   - Explicitly disclaims durability: *"qu.ax does not guarantee keeping your files always available"*, terms may change without notice, and violations may result in blocked access.
   - Small donation-funded host (~$250/month listed on `/donate`).
4. **Removal / cleanup (`https://qu.ax/tos`, `https://qu.ax/report`)**:
   - **No self-service delete API or deletion token** is documented.
   - Removal requires manually contacting `poke@qu.ax` or `abuse@qu.ax`, or submitting the captcha-gated `/report` form (which states reports are usually reviewed in under 24 hours).

## 2. Documented API, limits, file types & expiry

| Property | Documented / observed value | Source |
| --- | --- | --- |
| Upload endpoint | `POST https://qu.ax/upload` (older `/upload.php` cited by third-party guides returns `404` on `HEAD`/`OPTIONS`) | `https://qu.ax/tos`, `https://qu.ax/`, `https://qu.ax/static/quax.sxcu` |
| Auth | Keyless (no account, API key, or cookies) | `https://qu.ax/tos`, `https://qu.ax/static/quax.sxcu` |
| Request encoding | `multipart/form-data`, file field `files[]`, optional text field `expiry` | `https://qu.ax/tos`, `https://qu.ax/` |
| Size limit | `256 MiB` (`MAX_FILE_SIZE_MB = 256`); empty (0-byte) files rejected | `https://qu.ax/` inline JS |
| Allowed extensions (web UI) | `.jpg`, `.jpeg`, `.png`, `.gif`, `.webp`, `.avif`, `.svg`, `.mp4`, `.mov`, `.wmv`, `.mpeg`, `.mpg`, `.webm`, `.zip`, `.rar`, `.7z`, `.tar`, `.gz`, `.tar.gz`, `.tar.bz2`, `.pdf`, `.txt` (23 extensions) | `https://qu.ax/` inline JS (`ALLOWED_TYPES`) |
| Expiry choices | `1` (1 day), `7` (7 days), `30` (30 days, default), `365` (1 year), `-1` ("Permanent", best-effort; unaccessed files may be pruned) | `https://qu.ax/tos`, `https://qu.ax/` |
| Success JSON shape | `{ "success": true, "files": [{ "url": "https://qu.ax/...", "size": <bytes>, ... }] }` | `https://qu.ax/`, `https://qu.ax/tos`, `https://qu.ax/static/quax.sxcu` |
| Error codes handled by UI | `400`, `413`, `415`, `429`, `502`-`504` (`{ "success": false, "message" / "description": "..." }`) | `https://qu.ax/` inline JS |

### Key Phase 1 finds

1. **CORS preflight returns 404 with no CORS headers (major browser risk, unproven until Phase 2)**:
   - `OPTIONS https://qu.ax/upload` with `Origin: https://chat.example.org` and `Access-Control-Request-Method: POST` returned `HTTP/2 404` with **no `Access-Control-Allow-Origin` header**.
   - Because `POST multipart/form-data` with no custom headers is a CORS-safelisted ("simple") request, a browser does not send a preflight `OPTIONS` request before transmitting file bytes. If `POST https://qu.ax/upload` also omits `Access-Control-Allow-Origin`, a browser upload will **transmit the file to qu.ax (creating a public object) and then fail in JavaScript as an opaque/CORS error**, leaving the user with no link and an orphaned public file. This must be proven live in Phase 2.
2. **ToS vs web UI file-type discrepancy**:
   - `https://qu.ax/tos` says *"music (that you own the rights to) ... are all welcome"*, yet `ALLOWED_TYPES` in the homepage JS contains **zero audio extensions** (no `.mp3`, `.flac`, `.wav`, `.ogg`), **no `.heic`**, **no `.mkv`**, and **no common log/code formats** (`.json`, `.md`, `.log`, `.csv`). Phase 2 should check whether the server enforces extension restrictions on `/upload`.
3. **No documented expiry metadata in responses**:
   - The homepage JS reads only `response.files[0].url` and `response.files[0].size`; it does not render a server-reported expiration timestamp. Phase 2 must inspect the live JSON body and `GET` headers to establish whether a user can learn expiry only from their chosen `expiry` value (and the FAQ's non-guarantee caveat for `-1`).
4. **No self-service deletion**:
   - Unlike providers with delete tokens, any uploaded test object remains public until its `expiry` elapses (minimum `1` day) unless manually removed via `poke@qu.ax` / `abuse@qu.ax` / `/report`.

## 3. Disposable harness & offline verification (Phase 1)

Files under `research/providers/quax/`:

- `lib.mjs` — generates ~1 KB random RGB PNGs with strictly `IHDR`, `IDAT`, `IEND` chunks (zero EXIF/text/time metadata), plus strict public link validation matching `#51`.
- `mock-server.mjs` — local disposable HTTP server emulating `/upload`, signed-out `/file/<id>`, and fault modes (missing CORS, 302 redirect, `Set-Cookie`, `400`/`413`/`415`/`429`/`502`, malformed JSON, `success:false`, bad link host/credentials/management path, mid-response socket drop, slow response for cancellation).
- `page.html` + `browser-harness.mjs` — serves `page.html` on a separate local origin with a synthetic `blabbrr_session` cookie, runs `fetch(..., { mode: "cors", credentials: "omit", referrerPolicy: "no-referrer", redirect: "error" })` in headless Chromium, and attaches CDP `Network` listeners (`requestWillBeSent`, `responseReceived`, `responseReceivedExtraInfo`, `loadingFailed`, `getResponseBody`) to observe wire status/headers even when CORS blocks page JS.
- `rune-harness/` — standalone Rust crate mirroring `native/core/src/transport.rs` (`reqwest 0.12.28`, `rustls-tls`, `no_proxy()`, `redirect::Policy::none()`, `connect_timeout(6s)`, no cookie jar, `tokio::select!` oneshot cancellation, RFC 7578 `multipart/form-data`). Not part of `native/Cargo.toml`.
- `run-offline.mjs` — runs the full offline matrix for both clients against `mock-server.mjs`.
- `run-live.mjs` — live runner gated behind `--confirm-live-upload` (writes full URLs/records only to `~/.cache/agent-scratch/blabbrr-providers/quax/`; prints sanitized output only).

### Offline proof (`node research/providers/quax/run-offline.mjs`)

- Generated PNG fixture: `1058` bytes, chunks `["IHDR", "IDAT", "IEND"]`.
- **Chromium (separate local origin)**: **16 / 16 passed** — CORS success + signed-out SHA-256 match, cookie/referer/`X-Requested-With` isolation, `missing_cors_blocked_after_upload` detection (wire HTTP `200` + `1058` bytes received by server while JS received `network_or_cors_error` with 0 retries), redirect rejection, provider `Set-Cookie` non-persistence, `400`/`413`/`415`/`429`/`502` with 0 retries, malformed JSON, `success:false`, invalid link host/credentials/management path rejection, mid-response drop, and client `AbortController` cancel.
- **Rune (`reqwest` + `rustls-tls`)**: **16 / 16 passed** — success with and without CORS headers + signed-out SHA-256 match, cookie/referer/`X-Requested-With` isolation, provider `Set-Cookie` non-persistence, redirect rejection, `400`/`413`/`415`/`429`/`502` with 0 retries, malformed JSON, `success:false`, invalid link host/credentials/management path rejection, mid-response drop, and `tokio::sync::oneshot` cancellation.

## 4. Phase 2 live verification plan (awaiting authorization)

No requests have been sent to upload files to `qu.ax`. To resolve the verdict, we request authorization for:

- **Content**: Newly generated ~1 KB (`18x18`) random RGB PNG(s) with zero metadata chunks (`IHDR`/`IDAT`/`IEND` only), plus optionally two negative-test payloads expected to be rejected without storage: 0-byte `empty.png` and 28-byte `probe.bin` (`expiry=1` safety net).
- **Clients & minimum count (default recommendation)**:
  1. **1 upload from Chromium** (separate local origin `http://127.0.0.1:<port>` -> `POST https://qu.ax/upload`, `expiry=1`) to prove whether browser JS can read the success response or hits a CORS block after upload, and capture exact wire headers/status.
  2. **1 upload from Rune** (`quax-rune-harness` -> `POST https://qu.ax/upload`, `expiry=1`) to prove native direct upload, inspect exact JSON keys & any expiry metadata, and verify signed-out `GET` retrieval, headers, redirects, cookies, and SHA-256 byte match.
  3. **2 negative probes from Rune** (0-byte `empty.png` and 28-byte `probe.bin` with `expiry=1`) to verify server-side empty-file and extension enforcement (expected `400`/`415`, no stored file).
- **Optional additional expiry matrix (needs explicit call)**: Testing advertised `expiry=7`, `30`, `365`, and `-1` live would add 4 more ~1 KB random PNG uploads from Rune that would remain publicly reachable for 7 days, 30 days, 1 year, and indefinitely (no self-service delete API).
- **Retention & cleanup**: `qu.ax` has no self-service delete API. Any accepted `expiry=1` test PNG remains publicly reachable at its random short URL for **1 day (24 hours)** unless manually removed by emailing `poke@qu.ax`. All test URLs and full wire captures will be saved privately under `~/.cache/agent-scratch/blabbrr-providers/quax/` and omitted from reports and commits.
