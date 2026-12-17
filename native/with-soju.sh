#!/usr/bin/env bash
set -euo pipefail

bin=$(mktemp -d)
trap 'rm -rf "$bin"' EXIT
GOBIN="$bin" go install codeberg.org/emersion/soju/cmd/{soju,sojuctl}@v0.11.1
BLABBRR__REQUIRE_SOJU=1 PATH="$bin:$PATH" "$@"
