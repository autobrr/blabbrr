.PHONY: build web backend demo dev lint lint-go lint-web test test-go test-web test-deadlock test-race bench e2e presets themes precommit

build: web backend

web:
	cd web && pnpm install --frozen-lockfile && pnpm build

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

precommit: lint test

.PHONY: rune-demo rune-check desktop

desktop:
	cargo run --release --locked --manifest-path native/Cargo.toml -p blabbrr-desktop

rune-demo: backend
	cargo build --release --features rune/tooling --locked --manifest-path native/Cargo.toml -p blabbrr-desktop
	bash native/demo.sh cargo run --release --features rune/tooling --locked --manifest-path native/Cargo.toml -p blabbrr-desktop -- $(RUNE_ARGS)

rune-check: backend
	cargo test --locked --manifest-path native/Cargo.toml -p blabbrr-core
	bash native/demo.sh cargo test --locked --manifest-path native/Cargo.toml -p blabbrr-desktop tests::chat_with_the_demo -- --exact --ignored
