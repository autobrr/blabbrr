#!/bin/sh
set -eu

fixture=$(mktemp -d)
export HOME="$fixture"
trap 'rm -rf "$fixture"' EXIT
export PATH="$HOME:$PATH"
cat > "$HOME/curl" <<'CURL'
#!/bin/sh
set -eu
while [ "$#" -gt 3 ]; do shift; done
case "$1" in
    https://github.com/autobrr/blabbrr/releases/latest/download/*) cp "$HOME/${1##*/}" "$3" ;;
    *) exit 1 ;;
esac
CURL
chmod +x "$HOME/curl"
cp dist/checksums.txt "$HOME/"
for arch in amd64 arm64; do
    case "$arch" in amd64) machine=x86_64 ;; arm64) machine=aarch64 ;; esac
    cp dist/blabbrr_linux_"${arch}"*/blabbrr "$HOME/blabbrr-linux-$arch"
    cat > "$HOME/uname" <<UNAME
#!/bin/sh
case "\$1" in -s) echo Linux ;; -m) echo $machine ;; esac
UNAME
    chmod +x "$HOME/uname"
    sh < site/install.sh
    test -x "$HOME/.local/bin/blabbrr"
    cmp "$HOME/.local/bin/blabbrr" "$HOME/blabbrr-linux-$arch"
done

echo corrupt > "$HOME/blabbrr-linux-arm64"
if sh < site/install.sh; then exit 1; fi
cmp "$HOME/.local/bin/blabbrr" dist/blabbrr_linux_arm64*/blabbrr
