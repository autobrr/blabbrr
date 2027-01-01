# Development

Install the [build prerequisites](../README.md#quick-start), including the WebAssembly target. Run `make build` from the repository root to build the server and web client. For local development, run `make dev` from the root or `pnpm dev` from `web/`.

## Try the demo and run checks

The demo uses a local IRC simulator with 250,000 messages. You do not need an IRC account.

| Command | Action |
| --- | --- |
| `make demo` | Start the web demo at <http://127.0.0.1:7478> |
| `make rune-demo` | Open the Rune desktop client on the simulated network |
| `make browser SCENARIO=menus` | Run one browser scenario and its variants on a disposable simulator |
| `make parity-timing` | Check pane gestures, phone and desktop scrolling, viewport changes and chat latency in Chromium |
| `make rune-check` | Test the desktop and web clients without opening a window |
| `node .github/check-docs.mjs` | Check local documentation links and section headings offline |
| `node .github/agent-docs.mjs` | Check the size limits of `AGENTS.md` and `docs/agents/` |
| `make precommit` | Run linters and Go, web and Rust tests without starting the simulator |
| `make parity` | Run the full local client checks before a release |
| `make parity-macos` | Run the macOS checks with Chromium, WebKit and Rune |

The desktop demo needs Rust, Bash, curl and OpenSSL. Install Chromium for `make rune-check` and add `golangci-lint` for `make precommit`.

For everyday changes, run the tests for the code you touched. Use `make browser SCENARIO=menus` for `web/e2e/menus.mjs`, for example. You can run full parity in the background. Give timing checks an idle machine.

Full parity seeds 250,000 messages once and copies the closed database for each test that needs deep history. Smaller scenarios use 5,000 messages. Each simulator gets a fresh account or starts with account setup. After timing checks, up to two independent browser scenarios run at a time by default. Set `BLABBRR__BROWSER_JOBS=1` for serial browser scenarios on a busy machine or choose up to four workers.

## Prepare a release on Apple silicon

Use a trusted checkout on an Apple silicon Mac with Xcode installed. Run the commands in Terminal as the user who owns the signing identity. The Mac runs the tests and builds the disk image locally. GitHub Actions builds the Linux and Windows apps and the seven server downloads. It also tests the Intel Mac server on an Intel runner.

### Rehearse without publishing

Install the browsers once, and repeat the installation when Playwright changes.

```sh
make web-deps
(cd web && pnpm exec playwright-core install chromium webkit)
```

Start with a clean checkout. Substitute the version you want to test.

```sh
bash .github/release-macos.sh v0.1.0-beta.1
```

The command builds the current commit in a temporary checkout. It runs `make parity-macos`, checks that the Apple silicon server keeps its data across a restart, and builds and verifies the DMG. Open the image in `native/target/macos-rehearsal/` to inspect it. The rehearsal uses an ad hoc signature. It skips notarization, uploads and tag pushes.

### Check by hand before a release

**Browsers and desktops**

- [ ] In each browser and desktop client, use a real mouse’s side buttons to go back and forward between chats.
- [ ] In Chrome and Firefox, press Shift+Esc. Check whether Mark all as read runs or the browser task manager opens.
- [ ] On real devices, allow and block notifications. Check the system prompts, banners and the chat that opens when you click a banner.
- [ ] Compare fonts, dialog contents and theme colors in the browser and Rune, including colors outside the automated comparison.

**On each desktop**

- [ ] With a phone signed in, close blabbrr on every other device. Work in another window and get mentioned. Keep working, then lock the screen within five minutes of the mention. Check that the phone stays quiet until then and alerts you right after.
- [ ] Restart the app and check that chat still uses the font you saved.
- [ ] Pinch to zoom in the image viewer and save a picture through the system dialog.
- [ ] Check the tray icon, unread dot, tooltip, menu and taskbar or Dock mention count. Close to the tray and reopen the window.
- [ ] Drag, resize from the edges, snap and tile the window. Try the window buttons. On Linux, repeat with blabbrr’s title bar after restarting.

**Across devices and upgrades**

- [ ] Sign out and restart offline with a customized appearance. Try the same profile with an older server.
- [ ] Share appearance on one account across two devices with different fonts, accents and text sizes. Check which choices follow the account and which stay local.
- [ ] Check saved bookmarks and hidden mention controls on an older server. Keep Search open while reconnecting after the upgrade.
- [ ] After upgrading, compare the first sidebar drag with the same move by keyboard and through the phone bridge.
- [ ] Close private chats from two sessions. Try a lost response, a message arriving during confirmation and unfinished sends and uploads.

### Publish a version

Run `make parity` on Linux before a release. On the Mac, sign in to GitHub CLI with push access, unlock the login keychain and check that it contains your Developer ID Application certificate and private key. Set up the Apple notary profile once with `xcrun notarytool store-credentials soup-notary`. To select another profile, set `BLABBRR__NOTARY_PROFILE`. If you have several identities, set `BLABBRR__SIGN_IDENTITY` to the certificate fingerprint from `security find-identity -v -p codesigning`.

**The following command pushes a release tag and starts publication.** Run it only from the reviewed commit at the tip of `main` on GitHub. Pick an unused version.

```sh
bash .github/release-macos.sh --release v0.1.0-beta.1
```

The Mac signs and notarizes the app and disk image, checks the signatures and stapled tickets, stages the DMG in a draft release and verifies the download before pushing the tag. Keep the draft unpublished. Save the version, commit and DMG SHA-256 printed by the Mac for the release reviewer.

### Review the Mac download

Before approving the `release` environment, compare the version, full commit and DMG SHA-256 in the Distribution run summary with the output from the trusted Mac. If you didn't run the command yourself, get those values directly from the maintainer who did. Stop if any value differs or if you can't confirm that the Mac completed its signing and notarization checks.

The Linux job checks that the tag and staged download match what you reviewed. It relies on the Mac for Apple's signature and notarization checks. GoReleaser Pro publishes the downloads and checksums from GitHub Actions. The license stays there.

### Recover from an interrupted release

If a tag push fails, check whether the tag reached GitHub. If it's missing, use the retry command printed by the Mac. It rechecks the draft, the DMG and the tip of `main`. If the tag already exists, inspect the Distribution run and retry a temporary failure there. Never move a published tag to different bytes.

The workflow leaves the staging draft in place for retries. After publication, compare the published DMG's SHA-256 with the one from the Mac. Before removing a staging draft, check that it is still a draft and that no pending release tag refers to its ID in the `macos-draft` field.

## Benchmarks

To measure history storage, run this once on 300,000 generated messages. It reports the original and compressed bytes per line, including the indexes. Both copies live in temporary directories.

```sh
go test ./internal/history -run '^$' -bench '^BenchmarkCompactHistory$' -benchtime=1x -timeout=10m
```

To test live delivery alongside search and expiry, run this against the local simulator. It uses a temporary database and a TLS client that checks announcement order. The benchmark reports the message count, expired messages and the 99th percentile delivery time. Allow at least five minutes to exercise cleanup and reconnects.

```sh
go test ./internal/autobrr -run '^$' -bench '^BenchmarkAutobrrWhileSearchingAndExpiring$' -benchtime=5m -timeout=10m
```

## Quassel imports

To check PostgreSQL support locally, put `initdb`, `pg_ctl` and `psql` on your path and run `go test -count=1 -tags postgres ./internal/backlog`. The test creates a temporary cluster with network listening disabled. It uses synthetic data.
