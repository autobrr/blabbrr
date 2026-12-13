.PHONY: build web backend demo dev lint lint-go lint-web test test-go test-web test-deadlock test-race bench e2e presets themes precommit

build: web backend

web-deps:
	cd web && pnpm install --frozen-lockfile

web: web-deps
	cd web && pnpm build

backend:
	go build -o blabbrr ./cmd/blabbrr

demo: web
	go run ./cmd/blabbrr demo

dev:
	cd web && pnpm dev

lint: lint-go lint-web

lint-go:
	golangci-lint run ./...

lint-web:
	cd web && pnpm typecheck && pnpm lint

test: test-go test-web

test-go:
	go test ./...

test-race:
	go test -race ./...

test-deadlock:
	go test -tags deadlock ./...

test-web:
	cd web && pnpm test

bench:
	go test ./internal/history -run '^$$' -bench . -benchtime 20x

e2e:
	cd web && pnpm e2e

presets:
	go run ./internal/presets/gen -out internal/presets/presets.json

themes:
	cd web && pnpm themes

precommit: lint-go test-go test-web parity

.PHONY: rune-demo rune-check desktop mac-app parity parity-shared parity-macos web-deps

desktop: web-deps
	cargo run --config native/runner.toml --release --locked --manifest-path native/Cargo.toml -p blabbrr-desktop

mac-app: web-deps
	cargo build --release --locked --manifest-path native/Cargo.toml -p blabbrr-desktop --target-dir "$${CARGO_TARGET_DIR:-native/target}"
	bash native/macos.sh --package "$${CARGO_TARGET_DIR:-native/target}/release/blabbrr-desktop"

rune-demo: backend web-deps
	cargo build --release --features rune/tooling --locked --manifest-path native/Cargo.toml -p blabbrr-desktop
	bash native/demo.sh cargo run --release --features rune/tooling --locked --manifest-path native/Cargo.toml -p blabbrr-desktop -- $(RUNE_ARGS)

rune-check: web
	$(MAKE) backend
	cargo test --config native/runner.toml --locked --manifest-path native/Cargo.toml --workspace
	node native/parity.mjs
	node native/browser.mjs

parity: parity-shared rune-check

parity-shared: web-deps
	cd web && node scripts/lint/presentation.mjs
	go test ./internal/archtest
	go test ./internal/simnet -run '^TestChurnKeepsDemoRoles$$'
	go test ./internal/api -run '^TestNotificationsOnlyReachListeningStreamsAndDoNotAdvanceHistory$$'
	go test ./internal/push -run '^(TestWithNoDeviceNothingIsSentAndNothingFails|TestSeveralMentionsInOneChannelNotifyOnceWithTheNewest|TestALineThatIsReadInTimeDoesNotNotify|TestOnlyALineForMeInAChannelThatIsNotMutedNotifies)$$'
	$(MAKE) lint-web
	cargo fmt --manifest-path native/Cargo.toml --all --check
	cargo clippy --locked --manifest-path native/Cargo.toml --workspace --all-targets -- -D warnings

parity-macos: web-deps
	cd web && pnpm exec vite build
	$(MAKE) backend
	cargo test --config native/runner.toml --locked --manifest-path native/Cargo.toml -p blabbrr-desktop
	BLABBRR_DESKTOP_ONLY=1 node native/parity.mjs
	node native/browser.mjs --macos-gestures
