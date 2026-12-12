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

.PHONY: rune-demo rune-check desktop mac-app parity web-deps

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
	cargo test --locked --manifest-path native/Cargo.toml -p blabbrr-core
	node web/e2e/activity.mjs
	bash native/demo.sh --fresh bash native/check.sh gate
	bash native/demo.sh bash native/check.sh
	bash native/demo.sh bash native/check.sh channel
	bash native/demo.sh bash native/check.sh panes
	bash native/demo.sh bash native/check.sh pings
	bash native/demo.sh bash native/check.sh networks
	bash native/demo.sh bash native/check.sh menus

parity: web-deps
	cd web && node scripts/lint/presentation.mjs
	go test ./internal/archtest
	go test ./internal/simnet -run '^TestChurnKeepsDemoRoles$$'
	go test ./internal/api -run '^TestNotificationsOnlyReachListeningStreamsAndDoNotAdvanceHistory$$'
	go test ./internal/push -run '^(TestWithNoDeviceNothingIsSentAndNothingFails|TestSeveralMentionsInOneChannelNotifyOnceWithTheNewest|TestALineThatIsReadInTimeDoesNotNotify|TestOnlyALineForMeInAChannelThatIsNotMutedNotifies)$$'
	$(MAKE) lint-web
	cd web && pnpm exec vitest run src/core/presentation src/core/session src/core/roster src/core/transport src/native/sse.test.ts src/native/rows.test.ts src/ui/kit/viewport.test.ts src/ui/theme/theme.test.ts scripts/themes src/ui/panes src/ui/channel/settings.test.ts src/ui/topic/topic.test.ts src/ui/sidebar/NetworkMark.test.tsx src/ui/setup/TrackerPicker.test.tsx src/ui/timeline/styled.test.tsx src/ui/timeline/relay.test.ts
	cargo fmt --manifest-path native/Cargo.toml --all --check
	cargo clippy --locked --manifest-path native/Cargo.toml --workspace --all-targets -- -D warnings
	$(MAKE) rune-check
