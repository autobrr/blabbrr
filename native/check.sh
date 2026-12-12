#!/usr/bin/env bash
set -euo pipefail

export BLABBRR_URL="http://127.0.0.1:${BLABBRR_DEMO_PORT:?}"
export BLABBRR_E2E_USER=demo
export BLABBRR_E2E_PASSWORD="${BLABBRR_DEMO_PASSWORD:?}"
case ${1:-} in
    gate)
        export BLABBRR_WEB_LAYOUT="${BLABBRR_DEMO_DIR:?}/gate.json"
        node web/e2e/gate.mjs > "$BLABBRR_WEB_LAYOUT"
        unset BLABBRR_DEMO_PASSWORD
        shift
        exec "$@"
        ;;
    startup) shift; exec "$@" ;;
    panes|networks) exec node "web/e2e/$1.mjs" ;;
    channel|pings|menus)
        export BLABBRR_SIM="127.0.0.1:${BLABBRR_SIM_PORT:?}"
        exec node "web/e2e/$1.mjs"
        ;;
    chat) shift ;;
    *) exit 2 ;;
esac
node web/e2e/viewport.mjs
if [[ ${BLABBRR_TEST_WEBKIT:-0} == 1 ]]; then
    node web/e2e/viewport.mjs --webkit
fi
node web/e2e/order.mjs
(cd web && pnpm exec vitest run --allowOnly=false --reporter=default --reporter=./scripts/lint/parity.mjs)
export BLABBRR_WEB_LAYOUT="${BLABBRR_DEMO_DIR:?}/layout.json"
node web/e2e/client-parity.mjs > "$BLABBRR_WEB_LAYOUT"
exec "$@"
