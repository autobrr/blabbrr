#!/usr/bin/env bash
set -euo pipefail

export BLABBRR_ACCOUNT_URL="${BLABBRR_URL:?}"
export BLABBRR_URL="http://127.0.0.1:${BLABBRR_DEMO_PORT:?}"
export BLABBRR_E2E_USER=demo
export BLABBRR_E2E_PASSWORD="${BLABBRR_DEMO_PASSWORD:?}"
case ${1:-} in
    storage)
        export BLABBRR_WEB_LAYOUT="${BLABBRR_DEMO_DIR:?}/storage.json"
        node web/e2e/storage.mjs > "$BLABBRR_WEB_LAYOUT"
        shift
        exec "$@"
        ;;
    conversations)
        export BLABBRR_WEB_LAYOUT="${BLABBRR_DEMO_DIR:?}/conversations.json"
        node web/e2e/conversations.mjs > "$BLABBRR_WEB_LAYOUT"
        shift
        exec "$@"
        ;;
    gate)
        export BLABBRR_WEB_LAYOUT="${BLABBRR_DEMO_DIR:?}/gate.json"
        node web/e2e/gate.mjs > "$BLABBRR_WEB_LAYOUT"
        unset BLABBRR_DEMO_PASSWORD
        shift
        exec "$@"
        ;;
    startup) shift; exec "$@" ;;
    browser)
        shift
        export BLABBRR_SIM="127.0.0.1:${BLABBRR_SIM_PORT:?}"
        suite=$1
        shift
        exec node "web/e2e/$suite.mjs" "$@"
        ;;
    chat) shift ;;
    *) exit 2 ;;
esac
if [[ ${BLABBRR_DESKTOP_ONLY:-0} != 1 ]]; then
    (cd web && pnpm exec vitest run --allowOnly=false --reporter=default --reporter=./scripts/lint/parity.mjs)
fi
hour=$(date -u +%H)
if (( 10#$hour >= 6 && 10#$hour < 18 )); then
    export TZ=UTC
else
    export TZ=Etc/GMT-12
fi
export BLABBRR_WEB_LAYOUT="${BLABBRR_DEMO_DIR:?}/layout.json"
node web/e2e/client-parity.mjs > "$BLABBRR_WEB_LAYOUT"
exec "$@"
