#!/usr/bin/env bash
set -euo pipefail

unset BLABBRR__ENCRYPTION_KEY_FILE
export BLABBRR__DEMO_PORT=${BLABBRR__DEMO_PORT:-7495}
sim_port=${BLABBRR__SIM_PORT:-16710}
for port in "$BLABBRR__DEMO_PORT" "$sim_port"; do
    if [[ ! $port =~ ^[1-9][0-9]{0,4}$ ]] || ((port > 65535)); then
        echo "Invalid demo port." >&2
        exit 1
    fi
done
address=127.0.0.1:$BLABBRR__DEMO_PORT
base=/
demo=(./blabbrr demo)
if [[ ${1:-} == --account || ${1:-} == --base ]]; then
    layout=$1
    shift
    base=/irc/blabbrr/
elif [[ ${1:-} == --quiet ]]; then
    shift
    demo+=(--talk-every 1h)
elif [[ ${1:-} == --still ]]; then
    shift
    demo+=(--still)
fi
cache=${XDG_CACHE_HOME:-"$HOME/.cache"}/blabbrr
mkdir -p "$cache"
data=$(mktemp -d "$cache/rune-demo.XXXXXXXX")
server=
trap '
    if [[ -n ${server:-} ]]; then
        kill "$server" 2>/dev/null || true
        wait "$server" || true
    fi
    rm -rf -- "$data"
' EXIT
trap 'exit 130' INT TERM

if [[ ${1:-} == --with-history ]]; then
    shift
    ./blabbrr demo --seed-only --repeat-chat --data-dir "$data/history" --sim-listen "127.0.0.1:$sim_port"
    export BLABBRR__PARITY_HISTORY="$data/history"
    [[ -s $BLABBRR__PARITY_HISTORY/blabbrr.db && ! -s $BLABBRR__PARITY_HISTORY/blabbrr.db-wal ]]
    [[ -s $BLABBRR__PARITY_HISTORY/blabbrr.key ]]
    "$@"
    exit 0
fi

export BLABBRR__URL="http://$address$base"
if curl --noproxy '*' -s --max-time 1 "${BLABBRR__URL}api/auth/check-setup" >/dev/null; then
    echo "Port $BLABBRR__DEMO_PORT is in use. Set BLABBRR__DEMO_PORT to a free port." >&2
    exit 1
fi

password=$(openssl rand -hex 20)
seed=250000
if [[ ${layout:-} == --account ]]; then
    seed=5000
elif [[ ${1:-} == --fresh ]]; then
    shift
    seed=5000
else
    if [[ ${1:-} == --small ]]; then
        shift
        seed=5000
    elif [[ ${1:-} == --long-chat ]]; then
        shift
        demo+=(--repeat-chat)
        if [[ -n ${BLABBRR__PARITY_HISTORY:-} ]]; then
            cp "$BLABBRR__PARITY_HISTORY"/blabbrr.{db,key} "$data/"
        fi
    fi
    printf '%s\n' "$password" | ./blabbrr create-user --oidc-enabled=false --data-dir "$data" --username demo
fi
"${demo[@]}" --data-dir "$data" --listen "$address" --base-url "$base" --secure-cookies=false \
    --sim-listen "127.0.0.1:$sim_port" --seed "$seed" &
server=$!

for ((attempt=0; attempt<1200; attempt++)); do
    if ! kill -0 "$server" 2>/dev/null; then
        echo "The demo server stopped during startup." >&2
        exit 1
    fi
    if curl --noproxy '*' -fs --max-time 1 "${BLABBRR__URL}api/auth/check-setup" >/dev/null; then
        BLABBRR__DEMO_DIR="$data" BLABBRR__SIM_PORT=$sim_port BLABBRR__DEMO_PASSWORD=$password "$@"
        exit 0
    fi
    sleep 0.1
done
echo "The demo server did not start in time." >&2
exit 1
