#!/usr/bin/env bash
set -uo pipefail

base_sha=2890a01e738926df786cf91ca1a66b9933f30daa
change_sha=01c632af4fb4f962c0b7a6451a787e9e85376c74
work=${PROBE_WORK:-${RUNNER_TEMP:-/tmp}/probe-copy}
here=$(cd "$(dirname "$0")" && pwd)
shard=${PROBE_SHARD:-1}
rounds=${PROBE_ROUNDS:-20}
passes=${PROBE_PASSES:-3}

rm -rf "$work"
mkdir -p "$work"

fetch() {
    mkdir -p "$2"
    curl -fsSL "https://github.com/autobrr/blabbrr/archive/$1.tar.gz" | tar -xz --strip-components 1 -C "$2"
}

for tree in u m; do
    sha=$change_sha
    if [[ $tree == m ]]; then
        sha=$base_sha
    fi
    fetch "$sha" "$work/$tree" || exit 2
    (cd "$work/$tree/web" && pnpm install --frozen-lockfile >/dev/null && pnpm exec vite build >/dev/null) || exit 2
    python3 "$here/probe-copyloop.py" "$work/$tree/web/e2e/activity.mjs" "$work/$tree/web/e2e/copyloop.tmp.mjs" || exit 2
done

echo "PROBE-COPY shard=$shard keeper=$(pgrep -f 'do caffeinate' 2>/dev/null | wc -l | tr -d ' ') $(uptime)"
order="u m"
if [[ $((shard % 2)) == 0 ]]; then
    order="m u"
fi
for pass in $(seq 1 "$passes"); do
    for tree in $order; do
        (cd "$work/$tree" && ROUNDS=$rounds LABEL="$tree$pass" node web/e2e/copyloop.tmp.mjs 2>&1) | grep -a "^COPY" | cut -c1-9200
    done
done
echo "PROBE-COPY done"
