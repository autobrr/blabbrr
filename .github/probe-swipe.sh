#!/usr/bin/env bash
set -uo pipefail

base_sha=${PROBE_BASE:-b40edfd5ff0eaa59c5bc4d32665399ed91aa2a6f}
change_sha=${PROBE_CHANGE:-2bae0b75258d3212fa2159689cbb8f91cc6459b8}
work=${PROBE_WORK:-${RUNNER_TEMP:-/tmp}/probe-swipe}
here=$(cd "$(dirname "$0")" && pwd)
shard=${PROBE_SHARD:-1}

rm -rf "$work"
mkdir -p "$work/bin"

fetch() {
    mkdir -p "$2"
    curl -fsSL "https://github.com/autobrr/blabbrr/archive/$1.tar.gz" | tar -xz --strip-components 1 -C "$2"
}

busiest() {
    { ps -Aco pcpu,comm -r 2>/dev/null || ps -eo pcpu,comm --sort=-pcpu; } | sed 1d | head -8 | awk '{ share = $1; $1 = ""; sub(/^ /, ""); printf "%s=%s; ", $0, share }'
}

load() {
    if [[ $(uname) == Darwin ]]; then sysctl -n vm.loadavg | tr -d '{}' | awk '{print $1}'; else cut -d' ' -f1 /proc/loadavg; fi
}

machine() {
    echo "PROBE-MACHINE shard=$shard $(uname -srm) cpus=$(getconf _NPROCESSORS_ONLN) $(uptime)"
    if [[ $(uname) == Darwin ]]; then
        echo "PROBE-MACHINE $(sysctl -n machdep.cpu.brand_string hw.memsize 2>/dev/null | tr '\n' ' ')"
        echo "PROBE-MACHINE therm $(pmset -g therm 2>&1 | tr '\n' ' ')"
        echo "PROBE-MACHINE spotlight $(mdutil -s / 2>&1 | tr '\n' ' ')"
    fi
}

once() {
    local label=$1
    local before started out status took swipe open failed
    echo "PROBE-PS before $label load=$(load) $(busiest)"
    : > "$work/ps.mid"
    ( sleep 70; echo "at70 load=$(load) $(busiest)" >> "$work/ps.mid"; sleep 30; echo "at100 load=$(load) $(busiest)" >> "$work/ps.mid" ) &
    local sampler=$!
    before=$(load)
    started=$SECONDS
    out=$(bash native/demo.sh bash native/check.sh browser panes 2>&1)
    status=$?
    took=$((SECONDS - started))
    kill "$sampler" 2>/dev/null
    wait "$sampler" 2>/dev/null
    swipe=$(grep -a "paints evenly" <<< "$out" | sed -E 's/swiping to either panel in a long chat paints evenly through the drag and release glide //')
    open=$(grep -a "after tabbing" <<< "$out" | sed -E 's/.*"rows":([0-9]+).*"took":([0-9]+).*/rows=\1 open=\2/')
    failed=$(grep -ac "^FAIL" <<< "$out")
    echo "PROBE shard=$shard run=$label exit=$status fails=$failed load=$before secs=$took $open $swipe"
    grep -a "^FAIL" <<< "$out" | grep -av "paints evenly" | cut -c1-300 | sed 's/^/PROBE-OTHER /'
    grep -a "^GPUINFO \|^PROCS " <<< "$out" | sed "s/^/PROBE-INFO run=$label /"
    grep -a "^DETAIL " <<< "$out" | sed "s/^DETAIL /PROBE-DETAIL run=$label /"
    sed "s/^/PROBE-PS mid $label /" "$work/ps.mid"
    echo "PROBE-PS left $label $(pgrep -lf 'Chromium|chrome|blabbrr' | cut -c1-60 | tr '\n' ';')"
}

instrument() {
    python3 "$here/probe-instrument.py" web/e2e/panes.mjs web/e2e/panes.mjs || exit 2
}

machine

if [[ $shard == 4 || $shard == 5 ]]; then
    tree=u
    sha=$change_sha
    if [[ $shard == 5 ]]; then
        tree=m
        sha=$base_sha
    fi
    fetch "$sha" "$work/$tree" || exit 2
    cd "$work/$tree" || exit 2
    (cd web && pnpm install --frozen-lockfile >/dev/null) || exit 2
    pnpm --dir web exec playwright-core install webkit >/dev/null 2>&1
    instrument
    (cd web && pnpm exec vite build >/dev/null) || exit 2
    go build -o blabbrr ./cmd/blabbrr || exit 2
    for turn in 1 2 3; do
        once "replica-$tree-$turn"
    done
    echo "PROBE done"
    exit 0
fi

fetch "$base_sha" "$work/m" || exit 2
fetch "$change_sha" "$work/u" || exit 2
for tree in m u; do
    (cd "$work/$tree/web" && pnpm install --frozen-lockfile >/dev/null && pnpm exec vite build >/dev/null) || exit 2
    (cd "$work/$tree" && go build -o "$work/bin/$tree$tree" ./cmd/blabbrr) || exit 2
done
ls -l "$work/bin"

variants=(uu mm)
if [[ $shard == 2 ]]; then
    variants=(mm uu)
fi
cd "$work/m" || exit 2
instrument
if [[ $shard == 2 ]]; then
    echo "PROBE idle for 240 seconds before the first run"
    sleep 240
fi
if [[ $shard == 3 ]]; then
    echo "PROBE one browser launch before the first run"
    node "$here/probe-launch.mjs" "$work/m/web/node_modules/playwright-core/index.mjs"
fi
turn=0
for ((round = 1; round <= ${PROBE_ROUNDS:-5}; round++)); do
    for ((slot = 0; slot < 2; slot++)); do
        variant=${variants[$(((slot + round) % 2))]}
        ln -sfn "$work/bin/$variant" blabbrr
        turn=$((turn + 1))
        once "$turn-$variant"
    done
done
echo "PROBE done"
