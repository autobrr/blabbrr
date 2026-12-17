# ImgBB Direct Upload Evaluation (Issue #153)

- **Status:** Phase 1 complete; **verdict withheld (`unresolved`)** pending Phase 2 live authorization and API key
- **Parent spec:** [autobrr/blabbrr#51](https://github.com/autobrr/blabbrr/issues/51)
- **Issue:** [autobrr/blabbrr#153](https://github.com/autobrr/blabbrr/issues/153)
- **Base revision:** `f865d76a014f56f13bca9a094747558c9ce12cc3` (`origin/main`)
- **Environment:** Linux (`beelink`), Chromium `159.0.8154.58`, Node `v26.14.0`, Rust/Cargo `1.100.1` (`reqwest 0.12.28`, `rustls-tls`)
- **Date reviewed:** 2026-12-17

## Verdict

**Unresolved (Phase 1 only).** ImgBB publishes an official image upload API (`https://api.imgbb.com/1/upload`) and its terms do not prohibit voluntary, user-initiated personal self-hosted uploads through that API (with material terms caveats documented below). However, a published API and offline mock checks do not prove that Chromium on a separate origin can read ImgBB's live upload response (CORS), whether `key` works in the POST body instead of the URL query string, or how signed-out retrieval, format preservation, and `expiration` behave on ImgBB's real servers. Live Phase 2 testing requires explicit user authorization and a privately supplied ImgBB API key.

---

## 1. Terms of Service & Privacy Policy Review

Sources fetched on 2026-12-17:
- Terms of Service: `https://imgbb.com/tos` (Last updated January 22, 2022)
- Privacy Notice: `https://imgbb.com/privacy` (Last updated January 22, 2022)
- API v1 Docs: `https://api.imgbb.com/`
- Homepage & Pro plans: `https://imgbb.com/`, `https://imgbb.com/upgrade`, `https://imgbb.com/plugin`

### Applicability to voluntary direct uploads from self-hosted blabbrr

1. **Official API invites client uploads:** `https://api.imgbb.com/` explicitly states *"Imgbb's API v1 allows you to upload images"*, provides an account *"Get API key"* flow, and documents direct `POST https://api.imgbb.com/1/upload` requests with `YOUR_CLIENT_API_KEY`. `https://imgbb.com/upgrade` also advertises *"API Access"* and *"Direct Linking"*.
2. **Personal / non-commercial boundary (ToS §§ 2, 5):** Section 2 grants a limited license *"solely for your personal, non-commercial use."* Section 5 prohibits using the Site *"in connection with any commercial endeavors except those that are specifically endorsed or approved by us"* or for any *"revenue-generating endeavor or commercial enterprise."* This permits personal self-hosted use; commercial or blabbrr Cloud use is outside this investigation (#153) and would require written permission.
3. **Boilerplate anti-automation clauses (ToS §§ 3(5), 5):** ImgBB's ToS uses a generic website template that does not mention the API by name:
   - § 3(5): *"you will not access the Site through automated or non-human means, whether through a bot, script, or otherwise"*
   - § 5: prohibits *"automated use of the system, such as using scripts to send comments or messages, or using any data mining, robots, or similar data gathering and extraction tools"* and *"unauthorized script or other software"*
   - **Assessment:** Voluntary, human-initiated uploads from a user's own chat client using the official published API and the user's own API key are neither unauthorized scripts nor automated bots/scrapers. Still, because there is no separate API addendum explicitly overriding §§ 3(5)/5, this boilerplate tension should be noted if a future integration proposal is drafted.
4. **Broad content license & non-confidentiality (ToS §§ 6, 7) — must disclose to users:**
   - § 6: *"Contributions may be viewable by other users of the Site and through third-party websites. As such, any Contributions you transmit may be treated as non-confidential and non-proprietary."*
   - § 7: Grants ImgBB *"an unrestricted, unlimited, irrevocable, perpetual, non-exclusive, transferable, royalty-free, fully-paid, worldwide right, and license to host, use, copy, reproduce, disclose, sell, resell, publish, broadcast, retitle, archive, store, cache, publicly perform, publicly display, reformat, translate, transmit, excerpt (in whole or in part), and distribute such Contributions... for any purpose, commercial, advertising, or otherwise"* and waives moral rights.
5. **No retention guarantee & unilateral enforcement (ToS §§ 1, 4, 12, 15, 16, 17, 20):**
   - Users must be 18+ (§ 1) and register an account / keep credentials confidential (§ 4).
   - ImgBB may delete content, restrict access, or block IP addresses at any time without notice or liability (§§ 7, 12, 15, 16, 20).
6. **Privacy & IP/metadata collection (Privacy Notice §§ 1, 4, 7):** Covers `imgbb.com`, `ibb.co`, and `ibb.co.com`. Automatically logs IP addresses, device/browser characteristics, referring URLs, and usage timestamps, and uses cookies/tracking technologies. Aligns with #51's mandatory disclosure of device IP exposure and (in web clients) possible origin disclosure.

---

## 2. API v1 Documentation Review (`https://api.imgbb.com/`)

| Property | Documented behavior | Notes / Phase 2 verification needed |
| --- | --- | --- |
| **Endpoint** | `POST https://api.imgbb.com/1/upload` | GET is documented as discouraged due to URL length/encoding limits; only POST should be used. |
| **Authentication** | Required `key` parameter (account API key from `https://api.imgbb.com/`). | Docs example puts `key` in the URL query string (`?expiration=600&key=...`). Passing secrets in query strings risks leakage in logs/proxies. Phase 2 will test whether `key` is accepted inside the `multipart/form-data` POST body. |
| **Image-only & formats** | API says *"allows you to upload images."* Homepage JS config (`CHV.obj.config.upload.image_types`) lists common image formats (`png`, `jpg`, `gif`, `webp`, `avif`, `heic`, `bmp`, `tiff`, `svg`, RAW) plus `pdf`/`ps`. | Must verify live that API v1 rejects non-image payloads (e.g. `text/plain`) and accepts both PNG and static WebP (#51 default Optimized format), and check whether bytes are preserved or re-encoded. |
| **Size limits** | Free: **32 MB** (`32,000,000` bytes in `home.html` `max_filesize`, decimal MB, not 32 MiB). Pro plans (`imgbb.com/upgrade`): **64 MB**. | Documented limit must be enforced/explained carefully (decimal 32 MB vs 32 MiB). Oversized live upload is intentionally skipped to avoid abusing a free host; refusal path verified offline. |
| **Expiry** | Optional `expiration` parameter: **`60` to `15552000` seconds** (1 minute to 180 days). Omission means no auto-delete (`"expiration": "0"`). | Must verify live that `expiration=120` actually causes `url` and `url_viewer` to stop serving the image after expiry (and check for CDN cache lag). |
| **Public vs. management URLs** | Response returns `data.url` & `data.image.url` (`https://i.ibb.co/...`), `data.display_url` (`https://i.ibb.co/...`), `data.url_viewer` (`https://ibb.co/<id>`), and `data.delete_url` (`https://ibb.co/<id>/<hash>`). | `delete_url` is an **unauthenticated deletion capability link** and MUST NEVER be logged, inserted into drafts, or shared. No programmatic DELETE API is documented. `url_viewer` is an HTML page (ad-supported on free accounts); `data.url` / `data.image.url` is the direct image link. |
| **Browser CORS** | Not documented. | **Unknown until Phase 2.** `FormData` POST with no custom headers is a CORS simple request, so Chromium may send bytes even if ImgBB omits `Access-Control-Allow-Origin` and blocks reading the response. Must prove live. |
| **Rate limits / errors** | Not documented on `api.imgbb.com`. | Phase 2 will record exact 400 JSON error shape and CORS headers on invalid-key and non-image refusals. |

---

## 3. Disposable Harness & Offline Verification (Phase 1)

All harness code lives under `research/providers/imgbb/` (zero production code modified):
- `web/index.html`, `web/app.js`, `validate.mjs`: Static browser harness served from a separate local origin (`http://127.0.0.1:<appPort>`). Sets a synthetic app cookie (`blabbrr_session`) and performs direct cross-origin `fetch(..., { method: "POST", body: formData, mode: "cors", credentials: "omit", redirect: "error", referrerPolicy: "no-referrer" })`.
- `browser-probe.mjs`: Drives headless Chromium (`159.0.8154.58`) via CDP from Node.
- `rune-probe/`: Standalone Rust crate matching `native/core/src/transport.rs` (`reqwest 0.12.28`, `rustls-tls`, `no_proxy()`, `redirect::Policy::none()`, no cookie store, manual `multipart/form-data`, cancellation via `tokio::select!`).
- `mock-server.mjs`: Local mock ImgBB server on a second distinct origin (`http://127.0.0.1:<mockPort>`).
- `run-offline-checks.mjs`: Builds `rune-probe` offline (target dir in `~/.cache/agent-scratch/blabbrr-providers/imgbb/cargo-target`) and exercises both clients.
- `run-live-checks.mjs`: Phase 2 live runner; refuses execution without explicit `--allow-live` and `--key-file <path>`.

### Offline check results (`node research/providers/imgbb/run-offline-checks.mjs`)

| Check | Chromium (separate origin) | Rune (`reqwest 0.12` + `rustls-tls`) |
| --- | --- | --- |
| Generated fixtures valid (16×16 random PNG ~1.1 KB, 1×1 lossless WebP 34 B, zero metadata) | Pass (`createImageBitmap` decoded both) | Pass (magic bytes & exact byte match) |
| Direct POST with `key` in form body + response read + public URL validation | Pass | Pass |
| Direct POST with `key` in query string (WebP) + response read + validation | Pass | Pass |
| Cookie / `Referer` / `X-Requested-With` isolation | Pass (none sent) | Pass (none sent) |
| Missing `Access-Control-Allow-Origin` on 200 response rejected (no retry) | Pass (TypeError, 1 request) | N/A (native client) |
| `302` redirect rejected without following | Pass (`redirect: "error"`, 1 request) | Pass (`Policy::none()`, 1 request) |
| Malformed/truncated JSON flagged as unreadable with exposure warning | Pass | Pass |
| Interrupted transfer (`AbortController` / `tokio::select!`, no retry) | Pass (1 request) | Pass (1 request) |
| Socket drop mid-transfer | Covered via abort | Pass |
| Non-image (`text/plain`) 400 refusal | Pass | Pass |
| Invalid key 400 refusal with key redaction | Pass (key absent from output) | Pass (key absent from output) |
| Oversized 400 refusal | Pass | Pass |
| Signed-out GET retrieval (`200`, `0` `Set-Cookie`, exact bytes) | Pass | Pass |
| Post-expiry GET returns `404` | Pass | Pass |
| `delete_url` stripped from output and never visited | Pass (`0` hits) | Pass (`0` hits) |
| Live runner gate refuses execution without `--allow-live` | Pass (exit 2, 0 network calls) | Pass |

**What remains unproven (requires Phase 2):** live `Access-Control-Allow-Origin` behavior on `https://api.imgbb.com/1/upload` for both 200 and 400 responses, whether ImgBB accepts `key` in multipart form body vs requiring query string, live redirect/cookie behavior on upload and signed-out GET, whether ImgBB re-encodes PNG or WebP, actual API rejection of `text/plain`, and real-world `expiration=120` deletion timing / CDN cache behavior.

---

## 4. Phase 2 Field-Test Plan (Awaiting Authorization & API Key)

No live requests have been sent to `api.imgbb.com`. Once authorized and an API key is supplied privately via local file path:

1. **Chromium (separate local origin `http://127.0.0.1:<port>`):** 1 upload of a freshly generated ~1.1 KB random-pixel 16×16 PNG (zero metadata) to `https://api.imgbb.com/1/upload` with `expiration=120`. Attempt `key` in `multipart/form-data` form field first; only if ImgBB rejects with HTTP 400 (storing nothing), retry once with `key` in the query string.
2. **Rune (`reqwest 0.12` + `rustls-tls`):** 1 upload of a freshly generated 34-byte random 1×1 lossless static WebP (zero metadata) with `expiration=120` using the confirmed key placement.
3. **Refusal checks (0 stored objects expected):**
   - 1 `text/plain` (30 bytes) upload via Rune with `expiration=60` safety net (expect 400 non-image refusal).
   - 1 synthetic invalid-key upload (~1.1 KB PNG) via Chromium (expect 400 auth refusal; tests CORS readability on error responses).
4. **Signed-out retrieval & expiry cleanup:**
   - Immediately fetch returned `data.url` and `data.url_viewer` signed-out (no cookies/auth, no redirects), checking status, headers, cookies, and exact byte match.
   - Wait 135 seconds (> `expiration=120`) and re-fetch `data.url` and `data.url_viewer` to confirm server-side deletion (`404`/gone).
   - Keep all live URLs, `delete_url`, and any residual exposure record strictly in `~/.cache/agent-scratch/blabbrr-providers/imgbb/live-private.jsonl` (mode `0600`), never in git or reports.
