#!/usr/bin/env bash
set -euo pipefail

export BLABBRR_URL="http://127.0.0.1:${BLABBRR_DEMO_PORT:?}"
export BLABBRR_E2E_USER=demo
export BLABBRR_E2E_PASSWORD="${BLABBRR_DEMO_PASSWORD:?}"
if [[ ${1:-} == panes ]]; then
    exec node web/e2e/panes.mjs
fi
if [[ ${1:-} == channel ]]; then
    export BLABBRR_SIM="127.0.0.1:${BLABBRR_SIM_PORT:?}"
    exec node web/e2e/channel.mjs
fi
node web/e2e/viewport.mjs
if [[ ${BLABBRR_TEST_WEBKIT:-0} == 1 ]]; then
    node web/e2e/viewport.mjs --webkit
fi
node web/e2e/order.mjs
(cd web && pnpm exec vitest run src/native/native.test.ts)
BLABBRR_WEB_LAYOUT=$(node web/e2e/client-parity.mjs)
export BLABBRR_WEB_LAYOUT
cargo test --config native/runner.toml --locked --manifest-path native/Cargo.toml -p blabbrr-desktop tests::chat_with_the_demo -- --exact --ignored
