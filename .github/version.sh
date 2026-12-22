#!/bin/sh
set -eu

cd "$(dirname "$0")/.."
if ! prefix=$(git rev-parse --show-prefix) || [ -n "$prefix" ]; then
    echo "The blabbrr version comes from a Git checkout of blabbrr, and this is not one" >&2
    exit 1
fi

newest() {
    release=$1
    shift
    tags=$(git -c versionsort.suffix=- tag "$@" --sort=-version:refname) || return
    printf '%s\n' "$tags" | sed -nE "/^v$release\$/{s/^v//;p;q;}"
}
number='(0|[1-9][0-9]*)'
stable="$number\\.$number\\.$number"

version=$(newest "$stable(-[0-9A-Za-z.-]+)?" --points-at HEAD)
if [ -n "$version" ]; then
    printf '%s\n' "$version"
    exit
fi
if [ "$(git rev-parse --is-shallow-repository)" = true ]; then
    echo "The blabbrr version needs the full history and tags. Run git fetch --unshallow --tags" >&2
    exit 1
fi
last=$(newest "$stable" --merged HEAD)
last=${last:-0.0.0}
time=$(TZ=UTC0 git -c log.showSignature=false log -1 --date=format-local:%Y%m%d%H%M%S --format=%cd)
commit=$(git rev-parse HEAD)
printf '%s.%s-nightly.%s+%.7s\n' "${last%.*}" "$((${last##*.} + 1))" "$time" "$commit"
