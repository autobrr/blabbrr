#!/usr/bin/env bash
set -uo pipefail

base_sha=${PROBE_BASE:-b40edfd5ff0eaa59c5bc4d32665399ed91aa2a6f}
change_sha=${PROBE_CHANGE:-2bae0b75258d3212fa2159689cbb8f91cc6459b8}
rounds=${PROBE_ROUNDS:-5}
read -r -a variants <<< "${PROBE_VARIANTS:-mm uu mu um}"
work=${PROBE_WORK:-${RUNNER_TEMP:-/tmp}/probe-swipe}

rm -rf "$work"
mkdir -p "$work/bin" "$work/m" "$work/u"
fetch() {
    curl -fsSL "https://github.com/autobrr/blabbrr/archive/$1.tar.gz" | tar -xz --strip-components 1 -C "$2"
}
fetch "$base_sha" "$work/m" || exit 2
fetch "$change_sha" "$work/u" || exit 2

for tree in m u; do
    (cd "$work/$tree/web" && pnpm install --frozen-lockfile >/dev/null && pnpm exec vite build >/dev/null) || exit 2
    mv "$work/$tree/web/dist" "$work/dist-$tree"
done
for variant in mm uu mu um; do
    server=${variant:0:1}
    web=${variant:1:1}
    rm -rf "$work/$server/web/dist"
    cp -R "$work/dist-$web" "$work/$server/web/dist"
    (cd "$work/$server" && go build -o "$work/bin/$variant" ./cmd/blabbrr) || exit 2
done
ls -l "$work/bin"

load() {
    if [[ $(uname) == Darwin ]]; then sysctl -n vm.loadavg | tr -d '{}' | awk '{print $1}'; else cut -d' ' -f1 /proc/loadavg; fi
}

cd "$work/m"
count=${#variants[@]}
for ((round = 1; round <= rounds; round++)); do
    for ((slot = 0; slot < count; slot++)); do
        variant=${variants[$(((slot + round) % count))]}
        ln -sfn "$work/bin/$variant" blabbrr
        before=$(load)
        started=$SECONDS
        out=$(bash native/demo.sh bash native/check.sh browser panes 2>&1)
        status=$?
        took=$((SECONDS - started))
        swipe=$(grep -a "paints evenly" <<< "$out" | sed -E 's/swiping to either panel in a long chat paints evenly through the drag and release glide //')
        open=$(grep -a "after tabbing" <<< "$out" | sed -E 's/.*"rows":([0-9]+).*"took":([0-9]+).*/rows=\1 open=\2/')
        failed=$(grep -ac "^FAIL" <<< "$out")
        echo "PROBE round=$round variant=$variant exit=$status fails=$failed load=$before secs=$took $open $swipe"
        grep -a "^FAIL" <<< "$out" | grep -av "paints evenly" | cut -c1-300 | sed 's/^/PROBE-OTHER /'
    done
done
echo "PROBE done"
