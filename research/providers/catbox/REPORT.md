# Catbox Direct Upload Evaluation (`autobrr/blabbrr#152`)

- **Issue:** [autobrr/blabbrr#152](https://github.com/autobrr/blabbrr/issues/152) (parent [autobrr/blabbrr#51](https://github.com/autobrr/blabbrr/issues/51))
- **Evaluated revision:** `origin/main` (`f865d76`) on branch `research/catbox`
- **Environment:** Linux (`beelink`), Node v26.14.0, `/usr/bin/chromium`, `rustc 1.100.1` (`reqwest 0.12.28` / `rustls-tls`, matching `native/core`)
- **Production changes:** None (research harness and report only under `research/providers/catbox/`)

## Verdict

**Unsuitable** for voluntary direct uploads across both blabbrr clients.

### Summary of Decision

1. **Web client blocked by missing CORS (`Access-Control-Allow-Origin`) — with an orphan-upload hazard:** Live direct HTTPS `POST https://catbox.moe/user/api.php` from Chromium on a separate local origin transmitted the file without a preflight (CORS-safelisted `multipart/form-data`), received **`HTTP 200 OK` with no `Access-Control-Allow-Origin` header**, and was blocked by Chromium (`TypeError: Failed to fetch` / `MissingAllowOriginHeader`). The web app cannot read the returned public link, and failed browser attempts still upload and orphan the user's file publicly on Catbox for up to 2 years of inactivity without returning a URL or offering API deletion.
2. **Server relay is out of scope:** Per [#51](https://github.com/autobrr/blabbrr/issues/51) and [#152](https://github.com/autobrr/blabbrr/issues/152), both clients must upload directly without a blabbrr server relay. Because direct browser uploads cannot read responses, Catbox fails the dual-client requirement.
3. **Rune works only with an explicit `User-Agent`:** Rune's current `reqwest` uploader (`native/core/src/transport.rs`) omits `User-Agent`, which Catbox's nginx immediately drops with a TLS unexpected EOF (nginx `444`). Once an explicit `User-Agent` is supplied, Rune anonymous uploads, strict link validation, signed-out retrieval (`files.catbox.moe`), and blocked-extension refusal (`HTTP 412`) all succeed.
4. **Compounding operational/policy drawbacks:** Non-commercial-only terms without written approval; anonymous uploads cannot be deleted via API (2-year idle retention, $5/file manual removal fee); `userhash` is an unscoped full-account credential (grants delete and album edits); widespread ISP/DNS blocks documented in Catbox's own FAQ.

---

## 1. Terms, Privacy, and Policy Review

All primary pages were fetched on 2026-12-17:
- Legal (Terms of Service, Privacy Policy, Acceptable Use Policy, DMCA): <https://catbox.moe/legal.php>
- FAQ: <https://catbox.moe/faq.php>
- Tools & API documentation: <https://catbox.moe/tools.php>
- Homepage & ShareX config: <https://catbox.moe/>, <https://catbox.moe/resources/catbox.moe.sxcu>
- Blog (retention update): <https://blog.catbox.moe/> ("Removing idle uploads", 2026-07-02)

### Applicable Terms & Restrictions for Self-Hosted blabbrr

1. **Non-commercial restriction** ([Legal — Terms of Service, "Commercial Use"](https://catbox.moe/legal.php); [FAQ — "Banned Content"](https://catbox.moe/faq.php)):
   - ToS: *"Catbox will not engage in commercial use with third party organizations without prior approval. Commercial use includes using Catbox in your organization or project that generates a revenue from any merchandise or services sales. Any commercial use of Catbox without prior approval is in violation of these Terms, and will be subject to Termination. Commercial Use of Catbox is only allowed with written, express permission from Catbox Executives, and will be subject to additional Terms."*
   - FAQ prohibits commercial CDN/hotlink/ecommerce use without prior approval.
   - **Self-hosted impact:** Voluntary personal, non-commercial self-hosted use is consistent with the Terms. Any commercial self-hoster or revenue-generating organization would require written approval from Catbox Executives (blabbrr Cloud policy is outside this investigation).
2. **No reselling/supplying; single-account rule** ([Legal — Terms of Service, "What you're not allowed to do"](https://catbox.moe/legal.php)):
   - Prohibits *"resell or otherwise supply our Services to anyone else"* and *"register multiple accounts"*, and holds account holders responsible for *"all users of your account"*.
   - Voluntary direct uploads from a user's own device via a client (comparable to Catbox's officially listed ShareX/CLI/extension tools on <https://catbox.moe/tools.php>) are individual uploads, not reselling. Under blabbrr ADR 0001 (shared credentials across admitted identities of one account), an optional `userhash` would be shared across that blabbrr account's devices.
3. **Publicly supported interface** ([Legal — Acceptable Use Policy](https://catbox.moe/legal.php); [Tools — API](https://catbox.moe/tools.php)):
   - AUP prohibits accessing services *"by any means other than our publicly supported interfaces"*. Catbox explicitly publishes `https://catbox.moe/user/api.php` for third-party uploads (`fileupload`) and deletion (`deletefiles`).
4. **Retention, deletion, and anonymous removal fee** ([FAQ — "General"](https://catbox.moe/faq.php); [Blog, 2026-07-02](https://blog.catbox.moe/); [Legal — Privacy Policy, "Where"](https://catbox.moe/legal.php)):
   - **Anonymous uploads:** Retained until **2 years of inactivity** (no downloads/hits), applied retroactively since 2026-07-06. **Cannot be deleted via API** (`deletefiles` requires `userhash`). Manual removal of anonymous uploads (including those uploaded by AI agents) carries a **$5/file** fee per FAQ.
   - **Account uploads (`userhash`):** Retained **permanently** until explicitly deleted via `reqtype=deletefiles` (with `userhash`) or the account web UI.
   - **Deduplication caveat** ([Legal — Terms of Service, "Your Content & Permissions"](https://catbox.moe/legal.php)): Exact duplicate uploads may be deduplicated; *"Any right of deletion that you exercise will not apply to a deduplicated file that is associated with another user."* Field tests must upload unique random bytes to avoid colliding with another user's copy.
5. **IP logging, unencrypted storage, and byte preservation** ([Legal — Privacy Policy, "What and Why"](https://catbox.moe/legal.php); [FAQ — "Security"](https://catbox.moe/faq.php)):
   - At upload time, Catbox collects and stores the file size, upload timestamp, and uploader IP address alongside the file in unencrypted form. Account IPs stay in the DB; general access logs are wiped monthly.
   - Catbox does **not** strip EXIF/metadata or compress/resize images (1-to-1 copy). This aligns with blabbrr's on-device media cleaning, provided users are warned before sending originals.
6. **No SLA / unilateral termination** ([Legal — Terms of Service, "Termination", "As-is Service"](https://catbox.moe/legal.php)):
   - Service is provided "as is"; Catbox may suspend or terminate access without notice for any reason.
7. **Widespread regional/ISP/DNS blocking** ([FAQ — "Connectivity Issues"](https://catbox.moe/faq.php)):
   - Catbox documents active DNS/IP/filtering blocks on `catbox.moe` and `files.catbox.moe` affecting Australia (ISP DNS), Iran, Afghanistan, Turkey, Comcast/xFi/SecurityEdge, Spectrum SecurityEdge, Rogers Advanced Security, Verizon DNS, and Quad9 default filtered DNS (`9.9.9.9`). This is a material reliability risk for both uploaders and IRC recipients.
8. **Age & prohibited content** ([Legal — Terms of Service](https://catbox.moe/legal.php); [FAQ — "Banned Content"](https://catbox.moe/faq.php)):
   - Minimum age 13 (US) / 16 (EU). Prohibits CSAM, malware/viruses, full TV/anime episodes, heavy gore, illegal content.

---

## 2. API, Limits, Credentials, and Protocol Risks

From <https://catbox.moe/tools.php>, <https://catbox.moe/>, <https://catbox.moe/faq.php>, <https://catbox.moe/resources/catbox.moe.sxcu>, and <https://catbox.moe/resources/uploadform.js>:

- **Upload endpoint:** `POST https://catbox.moe/user/api.php` (`multipart/form-data`)
  - Fields: `reqtype=fileupload`, optional `userhash=<secret>`, `fileToUpload=<file>`
- **Delete endpoint:** `POST https://catbox.moe/user/api.php` (`multipart/form-data`)
  - Fields: `reqtype=deletefiles`, **required** `userhash=<secret>`, `files="<name1> <name2>"`
- **Public read links:** Plain-text response body containing `https://files.catbox.moe/<id>.<ext>` (direct file URL, not a download page).
- **Documented limits & restrictions:**
  - General file size limit: **200 MB** (<https://catbox.moe/>).
  - `.gif` size limit: **20 MB** (<https://catbox.moe/faq.php>).
  - Blocked extensions: **`.exe`, `.scr`, `.cpl`, `.doc*`, `.jar`** (<https://catbox.moe/faq.php>).
  - `.html`, `.php`, `.ht*` are served as `text/plain` for security (<https://catbox.moe/faq.php>).
- **Private `userhash` handling:**
  - `userhash` is a **static, unscoped, account-wide secret** granting file upload, file deletion (`deletefiles`), and full album creation/editing/deletion (`createalbum`, `editalbum`, `addtoalbum`, `removefromalbum`, `deletealbum`).
  - If ever integrated, it must be stored encrypted at rest, never returned in ordinary settings reads, never logged/cached/inserted into drafts or IRC, and accompanied by a warning equivalent to Zipline's full-account token warning in [#51](https://github.com/autobrr/blabbrr/issues/51).
- **Plain-text API errors on HTTP 200:**
  - Catbox returns plain text (not JSON) and can return error strings on HTTP 200 (as well as 412/400/500). Clients must strictly validate the trimmed response body as a single-line `https://files.catbox.moe/<filename>` URL with no credentials, query, fragment, or control characters, rejecting any non-matching 2xx text as an API failure.
- **Browser CORS & orphan-upload hazard (verified live in Phase 2 — see Section 4):**
  - A `POST` with `multipart/form-data` and no custom headers is a CORS-safelisted ("simple") request — browsers send the upload **without an `OPTIONS` preflight**.
  - Because `https://catbox.moe/user/api.php` omits `Access-Control-Allow-Origin`, Chromium **still transmits the file bytes** (Catbox returns `HTTP 200 OK`) and then **blocks JavaScript from reading the response URL** (`MissingAllowOriginHeader`), creating an orphaned public file on Catbox with no link returned to the user.

---

## 3. Disposable Harness & Offline Verification (Phase 1)

Harness location: `research/providers/catbox/`
- [mock-server.mjs](./mock-server.mjs): Local mock Catbox server + redirect sink + separate-origin static app server + zero-metadata random PNG generator + strict URL validator.
- [public/index.html](./public/index.html): Static browser upload page using `fetch(..., { mode: "cors", credentials: "omit", referrerPolicy: "no-referrer", redirect: "error" })`.
- [browser-harness.mjs](./browser-harness.mjs): Drives `/usr/bin/chromium` over CDP from a separate loopback origin, inspecting both JS readability and raw CDP network/CORS events. Live mode gated behind `--live --authorized`.
- [rune/src/main.rs](./rune/src/main.rs): Standalone Rust client mirroring `native/core/src/transport.rs` (`reqwest 0.12` + `rustls-tls`, `.no_proxy()`, `Policy::none()`, no cookie jar, no chat headers). Live mode gated behind `--live --authorized`.
- [run-offline.mjs](./run-offline.mjs): Offline test runner covering both clients.

### Offline Check Results (`node research/providers/catbox/run-offline.mjs`)

All **9/9** offline cases passed across real `/usr/bin/chromium` (separate loopback origin via CDP) and the Rune Rust harness (`reqwest 0.12.28` / `rustls-tls`):

- `browser_anonymous_ok` — Separate-origin Chromium POST, no chat cookies/Referer/`X-Requested-With`, validated link, signed-out GET SHA-256 match.
- `rune_anonymous_ok` — Rune `reqwest` POST, no cookies/headers, validated link, signed-out GET SHA-256 match.
- `rune_account_upload_and_delete` — Synthetic `userhash` upload (never printed in output), `deletefiles` cleanup, verified 404 after delete.
- `http_200_text_error_rejected` — Both clients reject plain-text error body on HTTP 200.
- `blocked_ext_and_limits_rejected` — Both clients reject `.exe` (412), GIF 20 MB limit text (200), and 200 MB limit (413).
- `redirect_rejected_both_clients` — Both clients reject 302 redirect; zero requests hit redirect sink.
- `missing_cors_orphan_hazard_detected` — Confirmed on local mock: without `Access-Control-Allow-Origin`, Chromium still delivers the POST bytes to the server while blocking JS from reading the URL (`corsErrorStatus`), whereas Rune reads the response normally.
- `unexpected_url_rejected` — Both clients reject wrong-origin and credential-bearing URLs returned on HTTP 200.
- `interrupted_transfer_handled` — Both clients fail cleanly on mid-transfer connection drop without retrying.

Both live entrypoints refuse non-loopback requests unless explicitly invoked with `--live --authorized`.

---

## 4. Phase 2 Live Field Evidence (Authorized 2026-12-17)

Executed anonymously (no `userhash`) with explicit owner authorization, using freshly generated 852-byte 16×16 random RGB PNGs (zero metadata, unique bytes per upload) and one 16-byte synthetic text `.exe` refusal probe. All live URLs, filenames, SHA-256 hashes, and residual exposure records are kept privately in `0600` files under `~/.cache/agent-scratch/blabbrr-providers/catbox/`.

### Per-Client Results

| Client | Test | Outcome | Observed Evidence (Sanitized) |
| --- | --- | --- | --- |
| **Web (Chromium, separate loopback origin `http://127.0.0.1:<port>`)** | Anonymous 852 B PNG `POST https://catbox.moe/user/api.php` (`mode: "cors"`, `credentials: "omit"`, `referrerPolicy: "no-referrer"`, `redirect: "error"`) | **FAIL (unreadable response + orphan upload)** | 1 request sent (no `OPTIONS` preflight, no chat `Cookie`, no `Referer`). CDP `Network.responseReceivedExtraInfo` for the exact upload `requestId` recorded **`statusCode: 200`**, `Content-Type: text/html; charset=UTF-8`, `Set-Cookie` present, `Location` absent, **`Access-Control-Allow-Origin: null`**. Chromium rejected JS read with `TypeError: Failed to fetch` (CDP `net::ERR_FAILED`, `corsError: "MissingAllowOriginHeader"`). Signed-out retrieval could not run from browser JS because the returned URL was hidden. |
| **Rune (`reqwest 0.12.28` / `rustls-tls`, no `User-Agent`, matching current `native/core/src/transport.rs`)** | Anonymous 852 B PNG & 16 B `.exe` `POST https://catbox.moe/user/api.php` (also confirmed on read-only `GET https://catbox.moe/legal.php` and `curl -H "User-Agent:"`) | **FAIL (connection dropped before PHP)** | `peer closed connection without sending TLS close_notify` (nginx `444` drop on missing/empty `User-Agent`). No file stored. |
| **Rune (`reqwest 0.12.28` / `rustls-tls`, explicit `User-Agent: blabbrr-eval/0.1`)** | Anonymous 852 B PNG `POST https://catbox.moe/user/api.php` + signed-out `GET` of returned `files.catbox.moe` link | **PASS** | Upload returned `HTTP 200 OK`, `Set-Cookie` present (ignored — no cookie store), no `Location` redirect; plain-text body passed strict `https://files.catbox.moe/<id>.png` validation. Fresh signed-out, no-cookie, no-redirect `GET` returned `HTTP 200 OK`, `Content-Type: image/png`, no `Set-Cookie`, no `Location`, `Content-Length: 852`, exact SHA-256 byte match. |
| **Rune (`reqwest 0.12.28` / `rustls-tls`, explicit `User-Agent: blabbrr-eval/0.1`)** | Blocked-extension refusal probe (`blocked-probe.exe`, 16 B synthetic plain text) | **PASS (refused cleanly)** | Returned `HTTP 412 Precondition Failed` with plain-text body `"Bad file type! exe isn't allowed!"` (no file stored). |

### Cleanup & Residual Exposure

- **Anonymous uploads cannot be deleted via API** (`reqtype=deletefiles` requires a `userhash`; manual removal of anonymous uploads costs $5/file per FAQ).
- **Residual exposure (recorded privately in `0600` scratch `residual-exposure.json`):**
  - 1 anonymous 852-byte random PNG (zero metadata) uploaded by Rune, publicly accessible on `files.catbox.moe` for up to **2 years of inactivity** from the 2026-12-17 verification GET.
  - 1 anonymous 852-byte random PNG (zero metadata) transmitted by Chromium (`HTTP 200` observed in CDP before CORS blocked JS from reading the URL), orphaned publicly on Catbox for up to **2 years of inactivity**.
  - 0 stored objects from the `.exe` probe (refused `HTTP 412`) or no-`User-Agent` attempts (dropped before PHP).

---

## 5. Additional Finds & Follow-Ups

1. **Rune `reqwest` uploader omits `User-Agent` (`native/core/src/transport.rs`):** `Connection::connect` builds `uploader` with `reqwest::Client::builder()` without `.user_agent(...)`. Hosts behind nginx rules that drop empty `User-Agent` headers (such as Catbox, returning TLS unexpected EOF / nginx `444`) will fail from Rune unless an explicit `User-Agent` is set. Worth considering when wiring external uploaders in Rune (no production edits made in this research task).
2. **Catbox `userhash` is an unscoped account-wide credential:** Grants upload, `deletefiles`, and full album mutation (`createalbum`/`editalbum`/`deletealbum`). Account-mode testing was intentionally skipped per owner direction (option A, anonymous only) since missing CORS already renders Catbox unsuitable for direct web uploads.
3. **Widespread regional/ISP/DNS blocks:** Catbox's FAQ documents ongoing blocks affecting Australia, Comcast/xFi/SecurityEdge, Spectrum SecurityEdge, Rogers Advanced Security, Verizon DNS, Quad9 (`9.9.9.9`), Iran, Afghanistan, and Turkey.
4. **No re-evaluation warranted unless Catbox adds CORS:** If Catbox later adds `Access-Control-Allow-Origin` on `POST https://catbox.moe/user/api.php`, re-evaluation would still need to weigh the non-commercial ToS restriction, 2-year undeletable anonymous retention, unscoped `userhash`, and ISP blocks.
