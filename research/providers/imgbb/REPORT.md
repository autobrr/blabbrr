# ImgBB Direct Upload Evaluation (Issue #153)

- **Status:** Phase 1 and Phase 2 executed; **verdict: `unresolved`** (recommendation withheld)
- **Parent spec:** [autobrr/blabbrr#51](https://github.com/autobrr/blabbrr/issues/51)
- **Issue:** [autobrr/blabbrr#153](https://github.com/autobrr/blabbrr/issues/153)
- **Base revision:** `f865d76a014f56f13bca9a094747558c9ce12cc3` (`origin/main`)
- **Environment:** Linux (`beelink`), Chromium `159.0.8154.58`, Node `v26.14.0`, Rust/Cargo `1.100.1` (`reqwest 0.12.28`, `rustls-tls`)
- **Dates:** Phase 1 & Phase 2 executed 2026-12-17 (live probes 13:53–13:57 UTC; retry 15:09 UTC)

## Verdict

**`unresolved` (withhold recommendation).**

ImgBB publishes an official API (`POST https://api.imgbb.com/1/upload`), its terms do not prohibit voluntary user-initiated self-hosted personal uploads (with major license/privacy caveats below), and live Phase 2 probes proved that `api.imgbb.com` accepts the API key in the `multipart/form-data` body and returns `Access-Control-Allow-Origin: *` on HTTP 400 JSON responses readable from Chromium on a separate origin.

However, **every authenticated live upload attempt failed** with HTTP `400`, `code: 100`, `"Imgbb is currently down for maintenance."` across two separate windows 76 minutes apart (13:53–13:57 UTC and retry at 15:09 UTC), covering Chromium, Rune (`reqwest`), and the exact documented base64 `POST` example while `https://imgbb.com/` served HTTP `200 OK` without a maintenance banner. Because no live `200 OK` upload succeeded, success-response CORS readability, public link validation, signed-out retrieval, format/byte preservation, non-image API enforcement, and `expiration` auto-deletion remain **unproven**. Per #153, a recommendation must be withheld.

---

## 1. Terms of Service & Privacy Policy Review

Sources fetched on 2026-12-17:
- Terms of Service: `https://imgbb.com/tos` (Last updated January 22, 2022)
- Privacy Notice: `https://imgbb.com/privacy` (Last updated January 22, 2022)
- API v1 Docs: `https://api.imgbb.com/`
- Homepage & Pro plans: `https://imgbb.com/`, `https://imgbb.com/upgrade`, `https://imgbb.com/plugin`

### Applicability to voluntary direct uploads from self-hosted blabbrr

1. **Official API invites client uploads:** `https://api.imgbb.com/` states *"Imgbb's API v1 allows you to upload images"*, offers an account *"Get API key"* flow, and documents direct `POST https://api.imgbb.com/1/upload` requests with `YOUR_CLIENT_API_KEY`. `https://imgbb.com/upgrade` also advertises *"API Access"* and *"Direct Linking"*.
2. **Personal / non-commercial boundary (ToS §§ 2, 5):** § 2 grants a limited license *"solely for your personal, non-commercial use."* § 5 bars using the Site *"in connection with any commercial endeavors except those that are specifically endorsed or approved by us"* or for any *"revenue-generating endeavor or commercial enterprise."* Self-hosted personal use fits; commercial / blabbrr Cloud use is outside this investigation (#153) and would require written permission.
3. **Boilerplate anti-automation clauses (ToS §§ 3(5), 5):** ImgBB's ToS uses generic website boilerplate with no API addendum:
   - § 3(5): *"you will not access the Site through automated or non-human means, whether through a bot, script, or otherwise"*
   - § 5: prohibits *"automated use of the system..."* and *"unauthorized script or other software"*
   - **Assessment:** Voluntary human-initiated uploads via the official published API with the user's own API key are neither unauthorized scripts nor bots/scrapers, but the lack of an explicit API carve-out in the ToS is a notable legal ambiguity.
4. **Broad content license & non-confidentiality (ToS §§ 6, 7) — requires clear user disclosure:**
   - § 6: *"Contributions may be viewable by other users of the Site and through third-party websites. As such, any Contributions you transmit may be treated as non-confidential and non-proprietary."*
   - § 7: Grants ImgBB *"an unrestricted, unlimited, irrevocable, perpetual, non-exclusive, transferable, royalty-free, fully-paid, worldwide right, and license to host, use, copy, reproduce, disclose, sell, resell, publish, broadcast, retitle, archive, store, cache, publicly perform, publicly display, reformat, translate, transmit, excerpt (in whole or in part), and distribute such Contributions... for any purpose, commercial, advertising, or otherwise"* and waives moral rights.
5. **No SLA / unilateral enforcement (ToS §§ 1, 4, 12, 15, 16, 17, 20):** 18+ age gate (§ 1); account registration and credential confidentiality (§ 4); ImgBB may delete content, suspend access, or block IP addresses at any time without notice or liability (§§ 7, 12, 15, 16, 20).
6. **Privacy & logging (Privacy Notice §§ 1, 4, 7):** Covers `imgbb.com`, `ibb.co`, and `ibb.co.com`. Automatically logs IP addresses, device/browser info, referring URLs, and usage timestamps, and uses cookies/tracking technologies (matches #51's required IP/origin disclosure).

---

## 2. API v1 Documentation Review (`https://api.imgbb.com/`)

| Property | Documented behavior | Live Phase 2 observation / remaining gap |
| --- | --- | --- |
| **Endpoint** | `POST https://api.imgbb.com/1/upload` (GET discouraged) | Live `POST` returns JSON directly with no redirect (`redirected: false`). |
| **Authentication** | Required `key` parameter (32-char hex account API key). Docs example puts `key` in query string. | **Proven live:** `key` in `multipart/form-data` POST body passed key validation (synthetic invalid key got `"Invalid API v1 key."`, valid key in form body reached the maintenance gate). Avoids query-string key exposure. |
| **Image-only & formats** | API: *"allows you to upload images."* `home.html` JS config (`CHV.obj.config.upload.image_types`) lists image formats (`png`, `jpg`, `gif`, `webp`, `avif`, `heic`, `bmp`, `tiff`, `svg`, RAW) plus `pdf`/`ps`. | **Unproven live:** `text/plain` refusal probe and PNG/WebP uploads all hit the maintenance gate before format checks. |
| **Size limits** | Free: **32 MB** (`max_filesize: 32000000`, decimal MB, not 32 MiB). Pro: **64 MB**. | Offline refusal verified; oversized live upload intentionally omitted. |
| **Expiry** | Optional `expiration` (`60`–`15552000` seconds; omitted = no auto-delete). | **Unproven live** (no object stored due to maintenance refusal). |
| **Public vs. management URLs** | Docs show `data.url`/`data.image.url` (`https://i.ibb.co/...`), `data.display_url`, `data.url_viewer` (`https://ibb.co/<id>`, ad-supported HTML viewer), and `data.delete_url` (`https://ibb.co/<id>/<hash>`, unauthenticated delete link; no DELETE API documented). | **Unproven live** (no `200 OK` payload received). Harness validates direct HTTPS host and strips/forbids `delete_url`. |
| **Browser CORS** | Not documented. | **Partially proven live:** `Access-Control-Allow-Origin: *` was sent on all HTTP `400` responses, and Chromium on a separate local origin read the JSON body (`responseType: "cors"`). `200 OK` success CORS remains **unproven**. |

---

## 3. Phase 1 Offline Harness Results (`research/providers/imgbb/`)

Zero production code was modified. `node research/providers/imgbb/run-offline-checks.mjs` builds `rune-probe` offline (`CARGO_TARGET_DIR` in scratch) and verifies both clients against a local mock on a second origin:

| Check | Chromium (separate origin) | Rune (`reqwest 0.12` + `rustls-tls`) |
| --- | --- | --- |
| Generated fixtures (16×16 random PNG ~1.1 KB, 1×1 lossless WebP 34 B, zero metadata) | Pass (`createImageBitmap` decoded both) | Pass (magic & exact byte match) |
| Direct POST (`key` in form body & in query string) + response read + URL validation | Pass | Pass |
| Cookie / `Referer` / `X-Requested-With` isolation | Pass (none sent) | Pass (none sent) |
| Missing `Access-Control-Allow-Origin` on 200 response rejected (no retry) | Pass (`TypeError`, 1 req) | N/A |
| `302` redirect rejected without following | Pass (`redirect: "error"`, 1 req) | Pass (`Policy::none()`, 1 req) |
| Malformed/truncated JSON flagged as unreadable with exposure warning | Pass | Pass |
| Interrupted transfer (`AbortController` / `tokio::select!`) & mid-transfer drop | Pass (abort, 1 req) | Pass (abort & drop, 1 req) |
| Non-image, bad-key (redacted), and oversized `400` refusals | Pass | Pass |
| Signed-out GET (`200`, `0` `Set-Cookie`, exact bytes) & post-expiry `404` | Pass | Pass |
| `delete_url` stripped from output and never visited | Pass (`0` hits) | Pass (`0` hits) |

---

## 4. Phase 2 Authorized Live Evidence (2026-12-17, 13:53–13:57 UTC & 15:09 UTC Retry)

Executed with explicit user authorization and privately supplied 32-char hex ImgBB API keys (`request_secret` `delivery: "file"`, each deleted immediately afterward).

| Probe (UTC) | Client | Payload & key placement | HTTP | `ACAO` | `Set-Cookie` | Redirect | Readable in client? | ImgBB JSON error |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| 13:53:13 | Chromium (`http://127.0.0.1:<port>`) | 1,108 B random PNG, `expiration=120`, `key` in form body | `400` | `*` (CORS) | `0` | No | **Yes** (`responseType: "cors"`) | `code: 100`, `"Imgbb is currently down for maintenance."` |
| 13:53:14 | Chromium (`http://127.0.0.1:<port>`) | 1,108 B random PNG, `expiration=120`, `key` in query | `400` | `*` (CORS) | `0` | No | **Yes** (`responseType: "cors"`) | `code: 100`, `"Imgbb is currently down for maintenance."` |
| 13:53:14 | Rune (`reqwest 0.12`/`rustls-tls`) | 34 B lossless WebP, `expiration=120`, `key` in query | `400` | `*` | `0` | No | **Yes** | `code: 100`, `"Imgbb is currently down for maintenance."` |
| 13:53:14 | Rune (`reqwest 0.12`/`rustls-tls`) | 30 B `text/plain`, `expiration=60`, `key` in query | `400` | `*` | `0` | No | **Yes** | `code: 100`, `"Imgbb is currently down for maintenance."` |
| 13:53:14 | Chromium (`http://127.0.0.1:<port>`) | 1,108 B random PNG, synthetic invalid key in query | `400` | `*` (CORS) | `0` | No | **Yes** (`responseType: "cors"`) | `code: 100`, `"Invalid API v1 key."` |
| 13:56 | Rune (`reqwest 0.12`/`rustls-tls`) | 34 B lossless WebP, `expiration=120`, `key` in form body | `400` | `*` | `0` | No | **Yes** | `code: 100`, `"Imgbb is currently down for maintenance."` |
| 13:57 | Node `fetch` sanity check | Documented base64 1×1 GIF from `api.imgbb.com`, `expiration=120`, `key` in query | `400` | `*` | `0` | No | **Yes** | `code: 100`, `"Imgbb is currently down for maintenance."` |
| 15:09:36 | Chromium (`http://127.0.0.1:<port>`) | 1,108 B random PNG, `expiration=120`, `key` in form body (retry) | `400` | `*` (CORS) | `0` | No | **Yes** (`responseType: "cors"`) | `code: 100`, `"Imgbb is currently down for maintenance."` |
| 15:09:36 | Rune (`reqwest 0.12`/`rustls-tls`) | 34 B lossless WebP, `expiration=120`, `key` in form body (retry) | `400` | `*` | `0` | No | **Yes** | `code: 100`, `"Imgbb is currently down for maintenance."` |

Control observation at 13:55:43 UTC: `GET https://imgbb.com/` returned `HTTP/2 200` with no maintenance notice. The 15:09 UTC retry stopped immediately after one form-body attempt per client as instructed.

### Key findings from Phase 2

1. **API upload gate unavailable / returning `400` maintenance error:** ImgBB validated the API key first (`"Invalid API v1 key."` for the bad key vs `"Imgbb is currently down for maintenance."` for the valid key) and then refused every upload with HTTP `400` (not `503`) and `code: 100`. Whether this reflects an unannounced maintenance window on `api.imgbb.com` or an ongoing restriction on API v1 / free accounts could not be distinguished during the test window; it also demonstrates that clients cannot rely on HTTP status `5xx` to distinguish ImgBB outages from bad requests.
2. **Form-body API key works:** Passing `key` in `multipart/form-data` passed ImgBB's key check identically to query-string `key`, meaning a future integration would not need to put secrets in URLs.
3. **CORS on error responses works:** `Access-Control-Allow-Origin: *` was returned on all `400` responses, allowing Chromium on a separate origin to read JSON errors cleanly with zero cookies or redirects. `200 OK` success responses remain unproven.

---

## 5. External Research on Maintenance Error & Track Record

Follow-up X and web research (2026-12-17) investigated why `POST https://api.imgbb.com/1/upload` returned HTTP `400`, `code: 100`, `"Imgbb is currently down for maintenance."` while `https://imgbb.com/` returned HTTP `200 OK`:

- **Mechanism (Chevereto API path, not IP block or Pro paywall):**
  - ImgBB runs Chevereto. In Chevereto's `route.api.php` ([Chevereto-Free 1.6.2](https://raw.githubusercontent.com/Chevereto/Chevereto-Free/1.6.2/app/routes/route.api.php)), `code: 100` is a generic pre-upload API v1 exception code (also used for `"Invalid API v1 key."`). Because invalid keys still fail with `"Invalid API v1 key."` while valid keys hit `"Imgbb is currently down for maintenance."`, the app is running key validation and then rejecting uploads at an API-side maintenance check/flag.
  - This is distinct from ImgBB's historical IP/automation block, which returns `code: 103` (`"You have been forbidden to use this website."`, reported in [Make Community](https://community.make.com/t/imgbb-not-running/111062) on 2026-06-19 and [TheRealBarenziah/imgbb-uploader#18](https://github.com/TheRealBarenziah/imgbb-uploader/issues/18) on 2021-12-05).
  - No announcement exists of a free-API shutdown or Pro gate. The "API Access" bullet on `imgbb.com/upgrade` has been unchanged since at least [2023-12-31 (Wayback)](https://web.archive.org/web/20231231211742/https://imgbb.com/), `api.imgbb.com` still documents free keys, and ToS has not changed since 2022-01-22.
  - ImgBB operates no status page; `@imgbb_com` on X posted nothing about the 2026-12-17 outage.
- **Precedent & December 2026 reliability:**
  - The same string (`"Imgbb is currently down for maintenance."`) occurred during a ~24-hour full-site outage on 2023-02-01 ([outagedown.com](https://outagedown.com/web/imgbb.com)).
  - On 2026-12-04 the homepage itself served a maintenance page ([gist](https://gist.github.com/tranchausky/b2ac26e5a6831951380315cc3f0d0526)), and users reported upload failures ("Internal upload error" / "Internal Server Error") on 2026-12-01, 05, 07, and 11 ([outagedown.com](https://outagedown.com/web/imgbb.com)) even while homepage monitors reported HTTP 200.
  - Recurring user reports document hosted images intermittently serving a blue `"Service Unavailable"` placeholder due to slow/failing cold-storage fetches, with unanswered contact-form tickets ([r/imguralternatives Jun 2024](https://www.reddit.com/r/imguralternatives/comments/1ddpokb/imgbb_service_not_available/), [r/imguralternatives Nov 2026](https://www.reddit.com/r/imguralternatives/comments/1xlgko2/imgbb_having_issues/), [r/neocities Dec 2026](https://www.reddit.com/r/neocities/comments/1yiqyk9/what_are_yall_using_for_image_hosting_i_think_i/)).
  - [corbindavenport/imageshare#31](https://github.com/corbindavenport/imageshare/issues/31) (2024-10-28) noted dropping ImgBB due to free-account API throttling.

---

## 6. Cleanup & Residual Exposure

- **Stored objects on ImgBB:** **0** (every upload probe returned HTTP `400`; no public links or `delete_url`s were issued; `live-private.jsonl` was never written).
- **API key file:** Deleted immediately after testing and verified absent (`rm -f` + `ls` ENOENT). Never printed, logged, or committed.
- **Residual exposure:** None.
- **Re-testing later:** If ImgBB API uploads resume, re-run `node research/providers/imgbb/run-live-checks.mjs --allow-live --key-file <path> --expiration 120` (with authorization) to verify `200 OK` CORS, public URLs, signed-out retrieval, non-image refusal, and post-expiry `404`.
