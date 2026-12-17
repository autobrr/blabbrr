# Catbox Direct Upload Evaluation (`autobrr/blabbrr#152`)

- **Issue:** [autobrr/blabbrr#152](https://github.com/autobrr/blabbrr/issues/152) (parent [autobrr/blabbrr#51](https://github.com/autobrr/blabbrr/issues/51))
- **Evaluated revision:** `origin/main` (`f865d76`) on branch `research/catbox`
- **Environment:** Linux (`beelink`), Node v26.14.0, `/usr/bin/chromium`, `rustc 1.100.1` (`reqwest 0.12.28` / `rustls-tls`, matching `native/core`)
- **Production changes:** None (research harness and report only under `research/providers/catbox/`)

## Verdict

**Unresolved — withheld pending Phase 2 live authorization.**

Per [#152](https://github.com/autobrr/blabbrr/issues/152) and [#51](https://github.com/autobrr/blabbrr/issues/51), API documentation and offline mocks cannot establish whether the browser can read a live cross-origin upload response or how Catbox behaves on real direct HTTPS transfers. Phase 1 (terms review, API review, and offline dual-client harness verification) is complete. No files have been uploaded to Catbox.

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
- **Browser CORS & orphan-upload hazard (unverified live — Phase 2 critical check):**
  - A `POST` with `multipart/form-data` and no custom headers is a CORS-safelisted ("simple") request — browsers send the upload **without an `OPTIONS` preflight**.
  - If `https://catbox.moe/user/api.php` does not return `Access-Control-Allow-Origin` matching the web app's origin (or `*`), Chromium will **still transmit the file bytes** to Catbox and then **block JavaScript from reading the response URL**, creating an orphaned public file on Catbox with no link returned to the user.
  - Observation during Phase 1 public-page header inspection: a plain `GET https://catbox.moe/user/api.php` returned `HTTP/1.1 412 Precondition Failed` with **no `Access-Control-Allow-Origin` header**. While `POST` behavior must be verified live in Phase 2, this is a strong early signal that direct browser uploads may be unreadable cross-origin.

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

## 4. Phase 2 Live Verification Plan (Awaiting Owner Authorization)

No live uploads have been performed. To resolve the verdict with real-client evidence, Phase 2 requires owner authorization for the following minimal live test plan:

- **Payload:** Freshly generated ~852-byte 16×16 random RGB PNG with zero metadata (unique random bytes per upload to avoid Catbox deduplication).
- **Uploads (anonymous first, default):** **2 uploads total** to `https://catbox.moe/user/api.php` (`reqtype=fileupload`, no `userhash`) — **1** from Chromium on a separate local loopback origin (`http://127.0.0.1:<port>`) and **1** from the Rune Rust harness — plus 1 signed-out `GET` per readable public link to verify byte-for-byte SHA-256 identity, `Content-Type`, cookies, and redirects, plus 1 blocked-extension refusal check (`.exe`, 16-byte synthetic text, rejected without storing).
- **Retention & removal (anonymous):** Anonymous uploads **cannot be deleted via API** (`deletefiles` requires `userhash`); they remain publicly accessible at `https://files.catbox.moe/<id>.png` until **2 years of inactivity** (manual removal costs $5/file per FAQ). If Catbox omits CORS headers, the Chromium POST may still upload an anonymous file whose URL JS cannot read (the harness records CDP status privately in scratch).
- **Account hash (optional):** Not required for anonymous evaluation. However, if soup prefers clean deletion of test files (and wants account-mode `userhash` + `deletefiles` verified too), providing a disposable `userhash` allows deleting uploaded test PNGs immediately via `reqtype=deletefiles` and verifying HTTP 404 afterward (0 residual exposure, provided unique random bytes avoid deduplication).
- **Sanitization:** All live URLs, filenames, SHA-256 hashes, and residual exposure records will be stored privately under `~/.cache/agent-scratch/blabbrr-providers/catbox/` (mode `0600`) and kept completely out of `REPORT.md` and git commits.
