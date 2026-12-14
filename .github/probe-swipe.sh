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
    bash "$here/probe-state.sh" "before-$label"
    : > "$work/ps.mid"
    : > "$work/state.mid"
    ( sleep 70; echo "at70 load=$(load) $(busiest)" >> "$work/ps.mid"; bash "$here/probe-state.sh" "mid-$label" >> "$work/state.mid"; sleep 30; echo "at100 load=$(load) $(busiest)" >> "$work/ps.mid" ) &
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
    cat "$work/state.mid"
    echo "PROBE-PS left $label $(pgrep -lf 'Chromium|chrome|blabbrr' | cut -c1-60 | tr '\n' ';')"
}

instrument() {
    python3 "$here/probe-instrument.py" web/e2e/panes.mjs web/e2e/panes.mjs || exit 2
}

machine
bash "$here/probe-state.sh" timing-start

if [[ $shard == 1 || $shard == 2 || $shard == 3 ]]; then
    remedy=-1
    if [[ $shard == 3 ]]; then
        remedy=28
    fi
    node "$here/probe-raf.mjs" "$PWD/web/node_modules/playwright-core/index.mjs" "$here/probe-state.sh" 42 12000 "$remedy"
    bash "$here/probe-state.sh" timing-end
    echo "PROBE done"
    exit 0
fi

tree=u
sha=$change_sha
fetch "$sha" "$work/$tree" || exit 2
cd "$work/$tree" || exit 2
(cd web && pnpm install --frozen-lockfile >/dev/null) || exit 2
pnpm --dir web exec playwright-core install webkit >/dev/null 2>&1
instrument
(cd web && pnpm exec vite build >/dev/null) || exit 2
go build -o blabbrr ./cmd/blabbrr || exit 2
for turn in 1 2 3 4; do
    once "replica-$tree-$turn"
done
echo "PROBE done"
