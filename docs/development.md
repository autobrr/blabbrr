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

### Publish a version

Run `make parity` on Linux before a release. On the Mac, sign in to GitHub CLI with push access, unlock the login keychain and check that it contains your Developer ID Application certificate and private key. Set up the Apple notary profile once with `xcrun notarytool store-credentials blabbrr`. To select another profile, set `BLABBRR__NOTARY_PROFILE`. If you have several identities, set `BLABBRR__SIGN_IDENTITY` to the certificate fingerprint from `security find-identity -v -p codesigning`.

**The following command pushes a release tag and starts publication.** Run it only from the reviewed commit at the tip of `main` on GitHub. Pick an unused version.

```sh
bash .github/release-macos.sh --release v0.1.0-beta.1
```

The Mac signs and notarizes the app and disk image, stages the DMG in a draft release and verifies the download before pushing the tag. The annotated tag identifies the commit, version, asset and SHA-256 digest. Keep the draft unpublished.

Open the Distribution run and approve the `release` environment if prompted. GitHub Actions checks the staged file against the tag before GoReleaser Pro publishes the downloads and checksums. The GoReleaser license stays in GitHub Actions.

If the command stops, check whether the tag reached GitHub before retrying. For an existing tag, inspect the Distribution run and retry a temporary failure there. Keep the staged image available for that run. Never move a published tag to different bytes.

After publication, the workflow removes the staging draft once it verifies the published DMG's checksum. A failed attempt can leave a separate draft behind. Before deleting one, check that no pending release tag refers to its ID in the `macos-draft` field.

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
