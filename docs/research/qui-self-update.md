# How qui checks for, reports, and installs updates

Research note for `autobrr/blabbrr` ([autobrr/blabbrr#212](https://github.com/autobrr/blabbrr/issues/212), [autobrr/blabbrr#205](https://github.com/autobrr/blabbrr/issues/205)).

Primary sources audited (read-only):

- `autobrr/qui` `origin/main` at commit `48f61118f2ee570b48e99627654a9327ea36f247`
- `autobrr/autobrr` `origin/develop` at commit `8aec12372b96716f91037a0b628f21b99933037c`
- Live `GET` check against `https://api.autobrr.com` on 2026-12-19

---

## 1. Version stamping and delivery to the web UI

- **Build variables and defaults:** `internal/buildinfo/buildinfo.go:12-26` (`qui@48f61118`) defines `Version = "0.0.0-dev"`, `Commit = ""`, `Date = ""`, `Tray = ""`, and builds `UserAgent` in `init()` as `fmt.Sprintf("qui/%s (%s %s)", Version, runtime.GOOS, runtime.GOARCH)`. `buildinfo.IsRelease(version)` parses with `github.com/Masterminds/semver/v3` (`v3.5.0`, `go.mod:9`) and requires both `Prerelease() == ""` and `Metadata() == ""`.
- **Stamping via `-ldflags`:**
  - GoReleaser (`.goreleaser.yml:15-19,52-57`, `.goreleaser.release.yml:15-19,52-57`, `qui@48f61118`) injects `-X github.com/autobrr/qui/internal/buildinfo.Version={{.Version}}`, `.Date={{.Date}}`, and `.Commit={{.Commit}}` into both `qui` and Windows `qui-tray` (the latter also sets `Tray=true`).
  - Local `Makefile:18-28` sets `VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo "dev")` and injects `Version`, `Commit`, and `Date`.
  - Docker (`distrib/docker/Dockerfile:44-46,63-65`) defaults `ARG VERSION=dev`, `GIT_COMMIT=""`, `BUILD_DATE=""` and passes the same `-ldflags`.
- **What a dev build reports:** Plain `go build` without ldflags reports `0.0.0-dev`; Docker without build args or `make` without tags reports `dev`. `pkg/version/version.go:174-181` (`IsDevelop`) treats `pr-*`, `*-dev`, `*-develop`, `"dev"`, `"develop"`, `"main"`, `"latest"`, and `""` as dev builds (which skips update checks).
- **How version reaches the web UI:**
  1. **HTML bootstrap injection:** `internal/web/handler.go:201-212` injects `<script>window.__QUI_BASE_URL__=...;window.__QUI_VERSION__=...;window.__QUI_COMMIT__=...;</script>` into `index.html`'s `<head>`. `web/src/lib/build-info.ts:6-33` reads `window.__QUI_VERSION__` (fallback `"0.0.0-dev"`) and appends the 7-char commit on nightly builds.
  2. **Authenticated JSON endpoints:** `GET /api/version` (`internal/api/handlers/version.go:55-78`) returns `version`, `latestVersion`, `updateAvailable`, `selfUpdate`, `selfUpdateUnavailableReason`, and `restart`. `GET /api/application/info` (`internal/api/handlers/application.go:91-114`) returns `version`, `commit`, `commitShort`, `buildDate`, `startedAt`, and `checkForUpdates`.
  3. **Stale-tab detection:** `web/src/lib/page-version.ts:19-114` and `web/src/components/layout/PageVersionBar.tsx:31-53` compare the tab's `window.__QUI_VERSION__` / `window.__QUI_COMMIT__` against `GET /api/application/info` (refetched on window focus). Idle tabs auto-reload after clearing the service worker; active tabs show a reload bar.

---

## 2. Update check (polling, channels, comparison, opt-out)

- **Target URL and headers:** `pkg/version/version.go:86-113` (`qui@48f61118`) queries `https://api.autobrr.com/repos/autobrr/qui/releases/latest` (appending `?channel=nightly` when on the Nightly channel). It sends `Accept: application/vnd.github.v3+json` and `User-Agent: qui/<version> (<os> <arch>)`. It never queries GitHub directly for background polling.
- **Timeout and schedule:** HTTP timeout is `30 * time.Second` (`pkg/version/version.go:92-94`). `internal/update/service.go:18,49-77` runs an initial check `2 * time.Second` after startup, then polls on a `2 * time.Hour` ticker.
- **Channel and prerelease handling:**
  - Two channels exist: `stable` and `nightly` (`pkg/version/version.go:62-75`), stored in the SQLite/Postgres `update_settings` table (`internal/models/update_settings.go:24-56`, added in [autobrr/qui#4879](https://github.com/autobrr/qui/pull/4879), ADR `docs/adr/0109-nightly-builds-publish-signed-prereleases-that-self-update-takes-on-the-nightly-channel.md`).
  - When no channel is saved, `ChannelOnStart` defaults to the running build's channel; starting a nightly binary (`*-nightly` or `*-nightly.*`) persists `nightly` so a later stable release keeps offering nightlies until the user switches back (`internal/models/update_settings.go:24-36`, ADR 0109 amendment).
  - Nightly tags use `vX.Y.0-nightly.YYYYMMDD` (next minor after the latest stable tag, ADR 0109). On `ChannelStable`, if the current version has no prerelease and the remote tag has a prerelease, `compareVersions` returns `false` (`pkg/version/version.go:163-165`). Switching from Nightly to Stable never downgrades; it waits until a newer stable release ships (`releaseVersion.GreaterThan(currentVersion)`).
- **Semver comparison:** `pkg/version/version.go:152-172` parses both versions with `github.com/hashicorp/go-version` (`v1.9.0`) and reports an update when `releaseVersion.GreaterThan(currentVersion)`. Dev builds short-circuit before making any HTTP call (`service.go:109`, `version.go:135`).
- **In-memory caching:** `internal/update/service.go:28-35,79-181` caches `latestRelease`, `runningRelease` (when current equals remote, used for "What's new"), `lastChecked`, and `lastTag` under a `sync.RWMutex`. HTTP reads never trigger an upstream fetch; only the background loop and `PUT /api/update-channel` (`internal/api/handlers/update_channel.go:61`) call `CheckUpdates`. Disabling checks or changing channels clears the cache (`service.go:152-181`).
- **Configuration and env vars:**
  - `checkForUpdates` / `QUI__CHECK_FOR_UPDATES` — default `true` (`internal/config/config.go:138,239,677-679`). Hot-reloaded via `cfg.RegisterReloadListener` (`cmd/qui/main.go:941-943`); turning it off clears cached update state ([autobrr/qui#1364](https://github.com/autobrr/qui/pull/1364)).
  - `disableSelfUpdate` / `QUI__DISABLE_SELF_UPDATE` — default `false` (`internal/config/config.go:140,242,681-684`, [autobrr/qui#2862](https://github.com/autobrr/qui/pull/2862)). Disables web UI self-update only (requires restart); `qui update` CLI and Restart remain enabled.

---

## 3. What `api.autobrr.com` is and why `autobrr/blabbrr` returns 404

- `api.autobrr.com` is a release service that autobrr maintainers run. For a known project it answers `GET /repos/{org}/{repo}/releases/latest` in GitHub's release JSON shape, with `?channel=nightly` returning the newest nightly prerelease when one is newer than the stable release. qui, autobrr and other autobrr projects use it for their background checks instead of calling the GitHub API directly.
- It serves only a fixed list of autobrr projects, so scanners cannot spend its GitHub API quota. A live `GET https://api.autobrr.com/repos/autobrr/blabbrr/releases/latest` on 2026-12-19 returned `404 {"status":404,"message":"unknown repo: autobrr/blabbrr"}`.
- For blabbrr to be served, an autobrr maintainer has to add `autobrr/blabbrr` to that list and set up its GitHub release webhook, and blabbrr needs at least one published release.
- It counts the update checks it receives by product, version, OS and architecture from the `User-Agent`, as daily totals without IP addresses. A nightly version with `+<commit>` build metadata may not be counted as a nightly, so blabbrr should leave that part out of its `User-Agent`.

---

## 4. Reporting: API endpoints and Web UI

All endpoints live under `/api` behind `middleware.IsAuthenticated` (`internal/api/server.go:625-733`, `qui@48f61118`):

| Endpoint | Middleware | Purpose / response |
| --- | --- | --- |
| `GET /api/version` | Auth | `{version, latestVersion, updateAvailable, selfUpdate, selfUpdateUnavailableReason, restart}` (`handlers/version.go:55-78`) |
| `GET /api/version/latest` | Auth | `200` `{tag_name, name, html_url, published_at, body}`; `204` if up to date; `503` if no check has succeeded yet (`handlers/version.go:80-92`, [autobrr/qui#4870](https://github.com/autobrr/qui/pull/4870)) |
| `GET /api/version/whats-new` | Auth | Running version's release notes + `prompt: bool` (`handlers/version.go:94-112`) |
| `DELETE /api/version/whats-new/prompt` | Auth + `settings.Write` | Persists dismissal of post-update "What's new" prompt (`handlers/version.go:114-121`) |
| `GET/PUT /api/update-channel` | Auth + `settings.Read`/`Write` | Read or switch `stable`/`nightly` (`PUT` saves and triggers `CheckUpdates`, `handlers/update_channel.go:46-63`) |
| `GET /api/application/info` | Auth + `system.Read` | `version`, `commit`, `commitShort`, `buildDate`, `startedAt`, `checkForUpdates`, etc. (`handlers/application.go:91-116`) |
| `GET /api/system/update` | Auth + `system.Read` | Live install progress `{stage, receivedBytes, totalBytes}` (`handlers/system.go:109-111`) |
| `POST /api/system/update` | Auth + `BrowserOnly` | Starts verified install of `{"version": "<tag>"}` and requests restart (`handlers/system.go:63-107`) |
| `POST /api/system/restart` | Auth + `BrowserOnly` | Requests graceful restart (`handlers/system.go:41-57`) |

- **Where the UI shows updates:**
  - **Sidebar banner:** `web/src/components/ui/UpdateBanner.tsx:24-116` (mounted in `Sidebar.tsx:464`) polls `GET /api/version/latest` every 2 minutes (`refetchInterval: 2 * 60 * 1000`). Shows a green "Update available" row with `tag_name` and an `X` dismiss button; clicking opens `WhatsNewDialog` (or links to `/settings?tab=application&modal=whats-new` when in icon-only/flyout mode).
  - **Hidden sidebar / mobile indicators:** `HeaderBrand.tsx:87-125` renders a green dot + tooltip on the sidebar-toggle button when an update is available and undismissed; `MobileFooterNav.tsx:98-105,163-168` shows a green download badge on the "More" tab.
  - **Settings → Application:** `ApplicationSettings.tsx:58-190` displays the running version/commit/build date, update status (`Disabled`, `Dev build`, `Checking`, `Could not check`, `Up to date`, or available `tag_name`), a "What's new" button, `InstallUpdateButton`, and `UpdateChannelSettings`.
  - **Release notes:** `web/src/components/whats-new/WhatsNewDialog.tsx:27-57` renders parsed markdown Highlights/Breaking changes/change groups from `release.body` and includes an external "Full release notes" link to `release.html_url` on GitHub, plus `InstallUpdateButton` as the dialog action.
  - **Dismissal:** `web/src/hooks/useUpdateBannerDismissed.ts:8-24` stores banner dismissal in module-level JS state only (resets on page reload; not saved in `localStorage` or the DB). The separate post-update "What's new" row is dismissed server-side via `DELETE /api/version/whats-new/prompt` ([autobrr/qui#4913](https://github.com/autobrr/qui/pull/4913)).

---

## 5. Self-update installation, verification, restart, and environment detection

qui supports self-update from both the **CLI** (`qui update`, `cmd/qui/main.go:423-447`, originally [autobrr/qui#127](https://github.com/autobrr/qui/pull/127)) and the **Web UI** ("Install update" button, `web/src/components/settings/InstallUpdateButton.tsx`, added across [autobrr/qui#2862](https://github.com/autobrr/qui/pull/2862), [#2876](https://github.com/autobrr/qui/pull/2876), [#2873](https://github.com/autobrr/qui/pull/2873), [#2878](https://github.com/autobrr/qui/pull/2878), [#2885](https://github.com/autobrr/qui/pull/2885), [#3085](https://github.com/autobrr/qui/pull/3085), [#5029](https://github.com/autobrr/qui/pull/5029)).

- **Library and asset matching:** Uses `github.com/creativeprojects/go-selfupdate` (`v1.7.1`, `go.mod:21`) with `selfupdate.NewGitHubSource` (`internal/update/validator.go:25-40`). Downloads go directly to GitHub Releases (not `api.autobrr.com`), selecting the GoReleaser archive matching `runtime.GOOS`/`runtime.GOARCH` (`qui_<ver>_<os>_<arch>.tar.gz`, `.zip` on Windows; `.msi` is ignored per ADR 0013).
  - CLI `qui update` calls `updater.DetectLatest` using the running build's channel (it does not open the DB, `cmd/qui/main.go:430-435`, ADR 0109).
  - Web `POST /api/system/update` calls `updater.Install(ctx, req.Version)` → `updater.DetectVersion` for the exact tag shown to the user, rejecting prereleases on Stable (`ErrStableChannel`) and non-newer tags (`ErrNotNewer`, `internal/update/updater.go:121-155`).
- **Cryptographic & checksum verification:**
  - `internal/update/validator.go:16-17,63-83` embeds a pinned ECDSA P-384 X.509 certificate (`internal/update/release_signing_cert.pem`, `CN=qui release signing`, `secp384r1`) via `//go:embed`.
  - A `selfupdate.PatternValidator` validates `checksums.txt` using `ECDSAValidator` against `checksums.txt.p384.sig` (ECDSA over SHA-256, signed with `openssl dgst -sha256 -sign` in `.goreleaser.release.yml:136-160`), then validates the archive's SHA-256 against `checksums.txt` ([autobrr/qui#1665](https://github.com/autobrr/qui/pull/1665), [#5079](https://github.com/autobrr/qui/pull/5079)).
  - **Key rotation:** After initially rotating via a one-release bridge (ADR 0036, [autobrr/qui#3695](https://github.com/autobrr/qui/pull/3695)), qui switched to shipping dual signature files (`checksums.txt.sig` for P-256 + `checksums.txt.p384.sig` for P-384) for three minor releases (ADR 0116, [autobrr/qui#5079](https://github.com/autobrr/qui/pull/5079)); each build only reads its embedded certificate's signature file.
- **Binary replacement, backup, and rollback:**
  - Resolves symlinks via `os.Executable()` + `filepath.EvalSymlinks` (`availability.go:82-88`).
  - `updater.UpdateTo` replaces the binary and writes the previous binary to `<name>-v<old>.bak` (`.bak.exe` on Windows) via `OldSavePath`; older `.bak` files are pruned (`updater.go:157-174,225-256`).
  - On Windows, if the sibling (`qui.exe` / `qui-tray.exe`) exists in the same folder, `swap` extracts and applies it from the same downloaded zip (`updater.go:176-196`, ADR 0013).
  - SQLite pre-migration copies are created by the *new* binary at startup before migrating, not by the updater (ADR 0110).
- **Restart & web UI reload:**
  - **Unix** (`internal/update/restart.go:50-58`, `restart_unix.go:23-26`): runs 30s graceful shutdown (`cmd/qui/main.go:1164-1203`), then replaces the process in-place with `syscall.Exec(path, os.Args, os.Environ())` (preserving PID for systemd).
  - **Windows** (`internal/update/supervise.go:17-41`, `supervise_windows.go:17-76`, `restart_windows.go:12-15`): `update.Supervise` runs the server as a child inside a kill-on-close Job Object (`QUI_SUPERVISED=1`); on restart, the child shuts down and exits with code `75`, and the parent re-executes the replaced binary.
  - **Web UI flow** (`web/src/hooks/useSelfUpdate.ts:50-158`): records `startedAt` from `/api/application/info`, posts `/api/system/update`, polls `GET /api/system/update` every 500ms for download progress (`stage`, `receivedBytes`, `totalBytes`), then shows `RestartOverlay` and polls `/api/application/info` every 1s until `startedAt` changes, verifies the new version matches, unregisters the service worker, and reloads. If unresponsive after 60s or version did not change, it displays the returned `rollbackCommand`.
- **Refusal under Docker, package managers, dev builds, or read-only installs:**
  - Measured once at startup (`cmd/qui/main.go:988-990`) in `internal/update/availability.go:30-105`:
    ```go
    func Decide(in Inputs) Availability {
        var reason string
        switch {
        case in.AppContainer:
            reason = "container"
        case in.DisableSelfUpdate:
            reason = "disabled"
        case !in.ReleaseVersion:
            reason = "development"
        case !in.DirWritable:
            reason = "directory"
        }
        return Availability{
            SelfUpdate:                  reason == "",
            SelfUpdateUnavailableReason: reason,
            Restart:                     !in.AppContainer,
        }
    }

    func appContainer(exists func(path string) bool, pid int, kubernetes bool) bool {
        return exists("/.dockerenv") || exists("/run/.containerenv") || pid == 1 || kubernetes
    }
    ```
    where `kubernetes` is `os.Getenv("KUBERNETES_SERVICE_HOST") != ""` (`availability.go:54`), `ReleaseVersion` is `buildinfo.IsRelease(version) || qversion.ChannelOf(version) == qversion.ChannelNightly` (`availability.go:56`), and `DirWritable` probes `filepath.Dir(binaryPath)` by creating and deleting a temp file `.qui-write-test-*` (`availability.go:90-105`). PR #2862 notes `appContainer` intentionally excludes Proxmox LXC so Restart works there.
  - Package managers are caught either by `DirWritable == false` (e.g. root-owned `/usr/bin`) or by maintainers setting `QUI__DISABLE_SELF_UPDATE=true`.
  - When `SelfUpdate` is `false`, `POST /api/system/update` returns `403 Forbidden` (`handlers/system.go:64-67`), and the web UI turns the button into "How to update", showing tailored manual instructions and doc links (`web/src/components/settings/update-guidance.ts:15-29`).

---

## 6. Security and privacy

- **Data sent:**
  - **Update polling (`api.autobrr.com`):** Only `GET /repos/autobrr/qui/releases/latest` (or `?channel=nightly`) with `Accept: application/vnd.github.v3+json` and `User-Agent: qui/<version> (<os> <arch>)`. No instance ID, user, torrent, or config data. The service keeps daily totals by version, OS and architecture and no IP addresses.
  - **Update install (GitHub):** Only when triggered by a user; unauthenticated HTTPS requests via `go-selfupdate` to GitHub Releases for release metadata, `checksums.txt`, `checksums.txt.p384.sig`, and the platform archive.
- **Pre-install verification:** Strict semver tag check (`semver.StrictNewVersion`), channel check (no prerelease on Stable), monotonic check (`!release.LessOrEqual(current)`), ECDSA-SHA256 signature verification of `checksums.txt` against the compile-time embedded P-384 cert, SHA-256 verification of the archive against `checksums.txt`, and regular-file + `X_OK` check before `exec` (`handlers/system.go:68-76`, `updater.go:121-152`, `validator.go:63-83`, `restart.go:35-44`). GitHub Immutable Releases and admin-only tag rulesets protect published tags (ADR 0036, 0109).
- **Authorization:**
  - `qui` is a single-user app (one admin login or OIDC).
  - `POST /api/system/update` and `POST /api/system/restart` require `IsAuthenticated` **and** `BrowserOnly` (`internal/api/server.go:730,732`, `internal/api/middleware/auth.go:22-92`): **API keys are explicitly rejected (`403`)**. Browser sessions must also pass CSRF verification (`X-Requested-With` header required on `POST`/`PUT`/`PATCH`/`DELETE`, `auth.go:61-67`; when `authDisabled`, `http.NewCrossOriginProtection()` blocks cross-origin requests, `auth.go:27-32`).
  - `PUT /api/update-channel` requires `IsAuthenticated` + `settings.Write` (`server.go:723`). `GET /api/version*` requires `IsAuthenticated` (never public).
  - A `sync.Mutex` (`restarter.TryLock()`) prevents concurrent updates/restarts (`409 Conflict`, `handlers/system.go:77-80`).

---

## 7. Relevant differences in `autobrr`

- **`autobrr` (`origin/develop@8aec1237`):**
  - Same `api.autobrr.com` check (`pkg/version/version.go:83-120`, 30s timeout, 2h scheduler interval in `internal/scheduler/service.go:65-69`, `checkForUpdates = true`), plus an on-demand `GET /api/updates/check` endpoint (`internal/http/update.go:38`) and an `AppUpdateEvent` bus notification (`internal/update/update.go:85-90`).
  - **No server self-update** and no nightly channel.
  - Its Windows desktop tray wrapper (`cmd/autobrr-desktop/selfupdate.go:67-108`) implements its own zip downloader + SHA-256 check against `autobrr_<ver>_checksums.txt`, **without cryptographic signature verification**, using a named Windows mutex (`lockUpdate`) and relaunching with `--updated-from`.

---

## 8. What this means for blabbrr *(inference)*

*This section maps the sourced facts above onto blabbrr's three surfaces and open specs ([autobrr/blabbrr#212](https://github.com/autobrr/blabbrr/issues/212), [autobrr/blabbrr#205](https://github.com/autobrr/blabbrr/issues/205)). Claims here are architectural inference, not upstream facts.*

### Go server
- **Check (`#212`):** `#212` already matches qui's check design (`api.autobrr.com`, 30s timeout, 2s startup delay, 2h ticker, `dev` skip, stable ignores prereleases, `blabbrr/<version> (<os> <arch>)` UA, on-by-default opt-out). To make `api.autobrr.com` answer `200` instead of `404`, an autobrr maintainer has to add `autobrr/blabbrr` to its list of projects and set up the release webhook, and blabbrr needs a first published release.
- **Nightly UA caveat:** `#205` formats nightly versions as `0.3.1-nightly.20261218153000+8d548ba`. Leave the `+commit` part out of the `User-Agent` so the anonymous count sees a nightly and not a dev build.
- **Self-install (currently out of scope in `#212`):** If blabbrr later wants CLI/web self-update for bare-metal servers, qui's exact stack (`go-selfupdate` + pinned ECDSA/Ed25519 signature over `checksums.txt` + `availability.Decide` + Unix `syscall.Exec` / Windows supervisor + `BrowserOnly` auth) transfers cleanly. Unlike single-user qui, if blabbrr supports multiple accounts, server self-update must also be restricted to server admins.

### Rune desktop client (`#205`)
- **Keep `#205`'s signed-manifest design; do not copy qui's `go-selfupdate` / `api.autobrr.com` path for Rune:**
  - **Conflict 1 (compatibility metadata & API limits):** qui checks `api.autobrr.com` and installs via GitHub Releases API + signed `checksums.txt`. `#205` checks a static Ed25519-signed `latest.json` (`releases/latest/download/latest.json` and `releases/download/nightly/latest.json`) that carries `minimum_server_version` and avoids GitHub API rate limits. Replacing `#205`'s manifest with qui's `checksums.txt` + GitHub release JSON would lose `minimum_server_version` enforcement and add unnecessary API dependence.
  - **Conflict 2 (install UX & OS constraints):** qui installs on-click and immediately restarts the headless server; `#205` downloads in the background, verifies SHA-256 + Ed25519 before prompting, guards unsent drafts, and handles desktop-specific constraints (`$APPIMAGE` in-place rename on Linux; App Translocation and `codesign --verify` designated-requirement checks on macOS) that qui's `availability.go` does not model.
- **Where qui's lessons still help `#205`:**
  - **Key rotation (ADR 0036 → ADR 0116):** `#205` leaves key rotation out of scope for v1, but qui's experience shows that rotating a pinned key with a single bridge release strands users who skip a release. Supporting versioned signature filenames (or multiple keyed signatures) later will make rotation painless.
  - **Explicit unavailability guidance:** Borrowing qui's pattern of surfacing a concrete reason + manual download/move instructions when `$APPIMAGE` is unset or a macOS bundle is translocated/read-only (already planned in `#205` user stories 13–14).
  - **Showing server updates too:** Through shared core (`#212`), Rune can show when the *server* has an update available separately from Rune's own desktop update.

### Web client
- A browser tab cannot self-update the server binary, so "web self-update" has two separate pieces:
  1. **Reporting (and optionally triggering) server updates:** `#212` delivers server update status through shared core so Settings (and optionally a dismissible indicator) can display the newer server release and link to release notes. If server self-update is ever added later, qui's `POST /api/system/update` + progress poll + `RestartOverlay` pattern (with `BrowserOnly` + admin auth, and manual-update guidance in Docker/read-only setups) is the template.
  2. **Refreshing stale web tabs after a server update:** Adopting qui's `PageVersionBar` / `page-version.ts` pattern — stamping the server version/commit into the served HTML and comparing against `GET api/version` — lets the web client automatically reload idle tabs (or show a Reload bar for active tabs with drafts) whenever the server upgrades underneath it.
