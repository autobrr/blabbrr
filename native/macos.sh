#!/usr/bin/env bash
set -euo pipefail

package=false
if [[ $1 == --package ]]; then
    package=true
    shift
fi
binary=$1
shift
native=$(dirname "$0")
output=$(dirname "$binary")
app="$output/blabbrr.app"
icons="$output/blabbrr.iconset"
executable="$app/Contents/MacOS/blabbrr"
mkdir -p "$app/Contents/MacOS" "$app/Contents/Resources" "$icons"
install -m 644 "$native/../web/public/icon-512.png" "$icons/icon_512x512.png"
iconutil -c icns "$icons" -o "$app/Contents/Resources/blabbrr.icns"
install -m 755 "$binary" "$executable"
install -m 644 "$native/Info.plist" "$app/Contents/Info.plist"
identity=-
if [[ $package == true && -n ${BLABBRR_SIGN_IDENTITY:-} ]]; then
    identity=$BLABBRR_SIGN_IDENTITY
fi
codesign --force --sign "$identity" "$app"
codesign --verify --strict "$app"
if [[ $package == true ]]; then
    printf '%s\n' "$app"
else
    exec "$executable" "$@"
fi
