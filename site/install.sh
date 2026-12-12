#!/bin/sh
set -eu

install_blabbrr() {
    case "$(uname -s)/$(uname -m)" in
        Linux/x86_64|Linux/amd64) arch=amd64 ;;
        Linux/aarch64|Linux/arm64) arch=arm64 ;;
        *) echo "blabbrr supports Linux on x86_64 and ARM64." >&2; exit 1 ;;
    esac

    bin="${HOME:?}/.local/bin"
    mkdir -p "$bin"
    tmp=$(mktemp -d "$bin/.blabbrr.XXXXXXXX")
    trap 'rm -rf "$tmp"' EXIT
    trap 'exit 1' HUP INT TERM

    url=https://github.com/autobrr/blabbrr/releases/latest/download
    asset="blabbrr-linux-$arch"
    for file in checksums.txt "$asset"; do
        curl --proto '=https' -fsSL --retry 2 --max-time 180 "$url/$file" -o "$tmp/$file"
    done
    (
        cd "$tmp"
        awk -v file="$asset" '$2 == file { print $1 "  " file }' checksums.txt | sha256sum -c -
    )
    chmod 755 "$tmp/$asset"
    mv -fT "$tmp/$asset" "$bin/blabbrr"
    echo 'Start blabbrr with "$HOME/.local/bin/blabbrr" serve --data-dir "$HOME/.local/share/blabbrr"'
}

install_blabbrr
