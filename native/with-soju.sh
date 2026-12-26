#!/usr/bin/env bash
set -euo pipefail

bin=$(mktemp -d)
trap 'rm -rf "$bin"' EXIT
for version in v0.5.2 v0.6.0; do
    GOBIN="$bin/$version" go install "git.sr.ht/~emersion/soju/cmd/soju@$version"
done
for version in v0.8.2 v0.11.1; do
    GOBIN="$bin/$version" go install "codeberg.org/emersion/soju/cmd/"{soju,sojuctl}"@$version"
done
BLABBRR__SOJU="$bin" BLABBRR__REQUIRE_SOJU=1 PATH="$bin/v0.11.1:$PATH" "$@"
