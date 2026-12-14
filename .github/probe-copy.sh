#!/usr/bin/env bash
set -uo pipefail

base_sha=2890a01e738926df786cf91ca1a66b9933f30daa
work=${PROBE_WORK:-${RUNNER_TEMP:-/tmp}/probe-copy}
here=$(cd "$(dirname "$0")" && pwd)
shard=${PROBE_SHARD:-1}
rounds=${PROBE_ROUNDS:-20}
passes=${PROBE_PASSES:-3}

rm -rf "$work"
mkdir -p "$work/t"
curl -fsSL "https://github.com/autobrr/blabbrr/archive/$base_sha.tar.gz" | tar -xz --strip-components 1 -C "$work/t" || exit 2
(cd "$work/t/web" && pnpm install --frozen-lockfile >/dev/null && pnpm exec vite build >/dev/null) || exit 2
python3 "$here/probe-copyloop.py" "$work/t/web/e2e/activity.mjs" "$work/t/web/e2e/copyloop.m.tmp.mjs" || exit 2
python3 "$here/probe-copyloop.py" "$here/../web/e2e/activity.mjs" "$work/t/web/e2e/copyloop.f.tmp.mjs" || exit 2

echo "PROBE-COPY shard=$shard keeper=$(pgrep -f 'do caffeinate' 2>/dev/null | wc -l | tr -d ' ') $(uptime)"
order="f m"
if [[ $((shard % 2)) == 0 ]]; then
    order="m f"
fi
for pass in $(seq 1 "$passes"); do
    for tree in $order; do
        (cd "$work/t" && ROUNDS=$rounds LABEL="$tree$pass" node "web/e2e/copyloop.$tree.tmp.mjs" 2>&1) | grep -a "^COPY" | cut -c1-600
    done
done
echo "PROBE-COPY done"
