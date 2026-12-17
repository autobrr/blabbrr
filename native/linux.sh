#!/usr/bin/env bash
# Installs a launcher for a Linux desktop build. Notification servers look up the entry by the
# id the app posts with, so the file name must stay org.autobrr.blabbrr.desktop.
set -euo pipefail

binary=$(realpath "$1")
native=$(dirname "$0")
data=${XDG_DATA_HOME:-$HOME/.local/share}
entry="$data/applications/org.autobrr.blabbrr.desktop"
# Desktop Entry quoting: wrap the path and escape the characters it reserves.
exec_path=$(sed -e 's/[\\"`$]/\\&/g' -e 's/%/%%/g' <<< "$binary")
exec_path=${exec_path//\\/\\\\}
mkdir -p "$data/applications"
while IFS= read -r line; do
    if [[ $line == Exec=* ]]; then
        line="Exec=\"$exec_path\""
    fi
    printf '%s\n' "$line"
done < "$native/org.autobrr.blabbrr.desktop" > "$entry"
install -Dm644 "$native/../web/public/icon-512.png" "$data/icons/hicolor/512x512/apps/org.autobrr.blabbrr.png"
if command -v desktop-file-validate >/dev/null; then
    desktop-file-validate "$entry"
fi
if command -v update-desktop-database >/dev/null; then
    update-desktop-database "$data/applications"
fi
printf '%s\n' "$entry"
