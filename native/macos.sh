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
source_icon="$native/../web/public/icon-mac.png"
for size in 16 32 128 256 512; do
    sips -z "$size" "$size" "$source_icon" --out "$icons/icon_${size}x${size}.png" >/dev/null
    retina=$((size * 2))
    sips -z "$retina" "$retina" "$source_icon" --out "$icons/icon_${size}x${size}@2x.png" >/dev/null
done
iconutil -c icns "$icons" -o "$app/Contents/Resources/blabbrr.icns"
install -m 755 "$binary" "$executable"
install -m 644 "$native/Info.plist" "$app/Contents/Info.plist"
signature=(--sign -)
if [[ $package == true ]]; then
    signature=(--options runtime --sign "${BLABBRR__SIGN_IDENTITY:--}")
    if [[ -n ${BLABBRR__VERSION:-} ]]; then
        build=$(git -C "$native" -c log.showSignature=false log -1 --format=%ct)
        plutil -replace CFBundleVersion -string "$build" "$app/Contents/Info.plist"
        plutil -insert CFBundleShortVersionString -string "${BLABBRR__VERSION%%[-+]*}" "$app/Contents/Info.plist"
    fi
    if [[ -n ${BLABBRR__SIGN_TEAM:-} ]]; then
        signature+=(--timestamp)
    fi
fi
codesign --force "${signature[@]}" "$app"
codesign --verify --strict "$app"
if [[ $package == true ]]; then
    printf '%s\n' "$app"
else
    exec "$executable" "$@"
fi
