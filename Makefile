.PHONY: check-env build web backend demo dev lint lint-go lint-web test test-go test-web test-deadlock test-race bench e2e presets themes precommit

stamp = BLABBRR__VERSION=$$(sh .github/version.sh) && BLABBRR__COMMIT=$$(git rev-parse HEAD) || BLABBRR__VERSION= BLABBRR__COMMIT=; export BLABBRR__VERSION BLABBRR__COMMIT

build: web backend

web-deps:
	cd web && pnpm install --frozen-lockfile

web: web-deps
	cd web && pnpm build

backend:
	$(stamp); go build -ldflags "-X main.version=$${BLABBRR__VERSION:-dev}" -o blabbrr ./cmd/blabbrr

demo: web
	go run ./cmd/blabbrr demo

dev:
	cd web && pnpm dev

check-env:
	@sh .github/check-env.sh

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

.NOTPARALLEL: precommit
precommit: check-env web-deps lint-go test-go lint-web test-web
	node --test native/browser-jobs.test.mjs compat/rules.test.mjs
	cargo test --config native/runner.toml --locked --manifest-path native/Cargo.toml --workspace

.PHONY: compat
compat:
	node compat/run.mjs releases
	node compat/run.mjs

.PHONY: rune-demo rune-check rune-remaining desktop mac-app linux-app web-deps
.PHONY: parity parity-shared parity-timing parity-macos parity-macos-timing parity-macos-remaining
.NOTPARALLEL: parity parity-macos rune-check

desktop: web-deps
	$(stamp); cargo run --config native/runner.toml --release --locked --manifest-path native/Cargo.toml -p blabbrr-desktop

mac-app: web-deps
	$(stamp); cargo build --release --locked --manifest-path native/Cargo.toml -p blabbrr-desktop --target-dir "$${CARGO_TARGET_DIR:-native/target}" && \
	bash native/macos.sh --package "$${CARGO_TARGET_DIR:-native/target}/release/blabbrr-desktop"

linux-app: web-deps
	$(stamp); cargo build --release --locked --manifest-path native/Cargo.toml -p blabbrr-desktop --target-dir "$${CARGO_TARGET_DIR:-native/target}"
	bash native/linux.sh "$${CARGO_TARGET_DIR:-native/target}/release/blabbrr-desktop"

rune-demo: backend web-deps
	cargo build --release --features rune/tooling --locked --manifest-path native/Cargo.toml -p blabbrr-desktop
	bash native/demo.sh cargo run --release --features rune/tooling --locked --manifest-path native/Cargo.toml -p blabbrr-desktop -- $(RUNE_ARGS)

with_history = bash native/demo.sh --with-history $(MAKE) -j1
parity: parity_checks = parity-shared rune-remaining
rune-check: parity_checks = rune-remaining
parity-timing rune-check parity: web
	$(MAKE) backend
	$(with_history) -o web-deps browser-timing $(parity_checks)

.PHONY: browser-timing browser
browser-timing:
	node native/browser.mjs --timing

browser: web
	$(MAKE) backend
	node native/browser.mjs --only "$$SCENARIO"

rune-remaining:
	cargo test --config native/runner.toml --locked --manifest-path native/Cargo.toml --workspace
	node native/parity.mjs
	node native/browser.mjs --remaining

parity-shared: check-env web-deps
	node --test native/browser-jobs.test.mjs compat/rules.test.mjs
	cd web && node scripts/lint/presentation.mjs
	$(MAKE) compat
	bash native/with-soju.sh node native/server.mjs
	$(MAKE) lint-web
	cargo fmt --manifest-path native/Cargo.toml --all --check
	cargo clippy --locked --manifest-path native/Cargo.toml --workspace --all-targets -- -D warnings

parity-macos: parity_checks = parity-macos-remaining
parity-macos parity-macos-timing: web-deps
	cd web && pnpm heic && pnpm exec vite build
	$(MAKE) backend
	$(with_history) macos-gestures $(parity_checks)

.PHONY: macos-gestures
macos-gestures:
	node native/browser.mjs --macos-gestures

parity-macos-remaining:
	cargo test --config native/runner.toml --locked --manifest-path native/Cargo.toml -p blabbrr-desktop
	BLABBRR__DESKTOP_ONLY=1 node native/parity.mjs
