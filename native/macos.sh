#!/usr/bin/env bash
set -euo pipefail

binary=$1
shift
app="$(dirname "$binary")/blabbrr.app"
executable="$app/Contents/MacOS/blabbrr"
mkdir -p "$app/Contents/MacOS"
install -m 755 "$binary" "$executable"
install -m 644 "$(dirname "$0")/Info.plist" "$app/Contents/Info.plist"
codesign --force --sign - "$app"
codesign --verify --strict "$app"
exec "$executable" "$@"
