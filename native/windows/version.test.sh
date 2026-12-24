#!/usr/bin/env bash
set -euo pipefail

version=$(dirname "$0")/version.sh
test "$(bash "$version" 0.1.0-beta.1)" = "0.1.51 0.1.0.51"
test "$(bash "$version" 1.2.3)" = "1.2.799 1.2.3.199"
previous=-1
for release in 0.0.1-nightly.20261223170000+ce3f998 0.0.1 0.1.0-alpha.1 0.1.0-alpha.49 0.1.0-beta.1 0.1.0-beta.2 \
    0.1.0-beta.10 0.1.0-beta.99 0.1.0-rc.1 0.1.0-rc.48 0.1.0 0.1.1-beta.1 0.1.1 0.2.0-beta.1 1.0.0-beta.1 1.0.0 255.255.326; do
    read -r installer _ < <(bash "$version" "$release")
    IFS=. read -r major minor build <<< "$installer"
    (( major < 256 && minor < 256 && build < 65536 ))
    order=$(((major << 24) + (minor << 16) + build))
    if (( order <= previous )); then
        echo "$release does not upgrade the release before it" >&2
        exit 1
    fi
    previous=$order
done
for release in dev '' 1.2 v1.2.3 1.2.3-beta 1.2.3-beta.0 1.2.3-beta.100 1.2.3-beta.01 1.2.3-beta.1.2 1.2.3-rc.49 \
    1.2.3-alpha.50 1.2.3-preview.1 1.2.327 1.256.0 256.0.0; do
    if bash "$version" "$release" >/dev/null 2>&1; then
        echo "'$release' has no place in the order and must fail" >&2
        exit 1
    fi
done
