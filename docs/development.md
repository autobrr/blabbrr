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
