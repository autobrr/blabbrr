#!/usr/bin/env bash
set -euo pipefail

export BLABBRR__ACCOUNT_URL="${BLABBRR__URL:?}"
export BLABBRR__URL="http://127.0.0.1:${BLABBRR__DEMO_PORT:?}"
export BLABBRR__E2E_USER=demo
export BLABBRR__E2E_PASSWORD="${BLABBRR__DEMO_PASSWORD:?}"
case ${1:-} in
    emoji) shift; export BLABBRR__SIM="127.0.0.1:${BLABBRR__SIM_PORT:?}"; exec node web/e2e/emoji.mjs "$@" ;;
    destinations|zipline|s3|gofile|upload-default) suite=$1; shift; exec node "web/e2e/$suite.mjs" "$@" ;;
    autobrr)
        export BLABBRR__WEB_LAYOUT="${BLABBRR__DEMO_DIR:?}/autobrr.json"
        grant=(./blabbrr autobrr grant --data-dir "$BLABBRR__DEMO_DIR" Simnet '#announce')
        "${grant[@]}" >/dev/null
        node web/e2e/autobrr.mjs > "$BLABBRR__WEB_LAYOUT"
        "${grant[@]}" >/dev/null
        node web/e2e/autobrr.mjs --settings >/dev/null
        "${grant[@]}" >/dev/null
        shift
        exec "$@"
        ;;
    storage|direct)
        export BLABBRR__WEB_LAYOUT="${BLABBRR__DEMO_DIR:?}/$1.json"
        node "web/e2e/$1.mjs" > "$BLABBRR__WEB_LAYOUT"
        shift
        exec "$@"
        ;;
    conversations)
        export BLABBRR__WEB_LAYOUT="${BLABBRR__DEMO_DIR:?}/conversations.json"
        node web/e2e/conversations.mjs > "$BLABBRR__WEB_LAYOUT"
        shift
        exec "$@"
        ;;
    gate)
        export BLABBRR__WEB_LAYOUT="${BLABBRR__DEMO_DIR:?}/gate.json"
        node web/e2e/gate.mjs > "$BLABBRR__WEB_LAYOUT"
        unset BLABBRR__DEMO_PASSWORD
        shift
        exec "$@"
        ;;
    oidc) unset BLABBRR__DEMO_PASSWORD; shift; exec "$@" ;;
    startup) shift; exec "$@" ;;
    browser)
        shift
        export BLABBRR__SIM="127.0.0.1:${BLABBRR__SIM_PORT:?}"
        suite=$1
        shift
        exec node "web/e2e/$suite.mjs" "$@"
        ;;
    chat) shift ;;
    *) exit 2 ;;
esac
if [[ ${BLABBRR__DESKTOP_ONLY:-0} != 1 ]]; then
    (cd web && pnpm exec vitest run --allowOnly=false --reporter=default --reporter=./scripts/lint/parity.mjs)
fi
hour=$(date -u +%H)
if (( 10#$hour >= 6 && 10#$hour < 18 )); then
    export TZ=UTC
else
    export TZ=Etc/GMT-12
fi
export BLABBRR__WEB_LAYOUT="${BLABBRR__DEMO_DIR:?}/layout.json"
node web/e2e/client-parity.mjs > "$BLABBRR__WEB_LAYOUT"
exec "$@"
