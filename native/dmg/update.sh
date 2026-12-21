#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")"
chromium=${BLABBRR__CHROMIUM:-/Applications/Google Chrome.app/Contents/MacOS/Google Chrome}
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

for scale in 1 2; do
    "$chromium" --headless=new --user-data-dir="$work/chromium" --allow-file-access-from-files --hide-scrollbars \
        --force-device-scale-factor="$scale" --window-size=660,440 --screenshot="$work/$scale.png" "file://$PWD/background.html"
done
tiffutil -cathidpicheck "$work/1.png" "$work/2.png" -out "$work/background.tiff"
tiffutil -lzw "$work/background.tiff" -out background.tiff

mkdir "$work/blabbrr.app" "$work/mount"
cat > "$work/settings.py" <<'PYTHON'
files = [defines["app"]]
symlinks = {"Applications": "/Applications"}
background = "background.tiff"
window_rect = ((300, 300), (660, 456))
default_view = "icon-view"
icon_size = 128
text_size = 13
icon_locations = {"blabbrr.app": (180, 148), "Applications": (480, 148), ".background.tiff": (180, 900), ".DS_Store": (480, 900)}
PYTHON
uvx dmgbuild@2.0.0 -s "$work/settings.py" -D app="$work/blabbrr.app" blabbrr "$work/layout.dmg"
hdiutil attach -readonly -nobrowse -mountpoint "$work/mount" "$work/layout.dmg"
trap 'hdiutil detach "$work/mount"; rm -rf "$work"' EXIT
cp "$work/mount/.DS_Store" layout.dsstore
