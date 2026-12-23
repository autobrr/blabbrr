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
    https://github.com/autobrr/blabbrr/releases/*) cp "$HOME/${1#https://github.com/autobrr/blabbrr/}" "$3" ;;
    *) exit 1 ;;
esac
CURL
cat > "$HOME/gh" <<'GH'
#!/bin/sh
cat "$HOME/releases.json"
GH
chmod +x "$HOME/curl" "$HOME/gh"

publish() {
    mkdir -p "$HOME/releases/$1"
    for arch in amd64 arm64; do
        cp dist/blabbrr_linux_"${arch}"*/blabbrr "$HOME/releases/$1/blabbrr-linux-$arch"
        printf '%s' "${2-}" >> "$HOME/releases/$1/blabbrr-linux-$arch"
    done
    (cd "$HOME/releases/$1" && sha256sum blabbrr-linux-* > checksums.txt)
}

install_from() {
    cp site/install.sh "$HOME/install.sh"
    sh .github/point-site-at-release.sh "$HOME/install.sh"
    for arch in amd64 arm64; do
        case "$arch" in amd64) machine=x86_64 ;; arm64) machine=aarch64 ;; esac
        cat > "$HOME/uname" <<UNAME
#!/bin/sh
case "\$1" in -s) echo Linux ;; -m) echo $machine ;; esac
UNAME
        chmod +x "$HOME/uname"
        sh < "$HOME/install.sh"
        test -x "$HOME/.local/bin/blabbrr"
        cmp "$HOME/.local/bin/blabbrr" "$HOME/releases/$1/blabbrr-linux-$arch"
    done
}

publish download/v0.1.0-beta.1 first
publish download/v0.1.0-beta.2
cp dist/checksums.txt "$HOME/releases/download/v0.1.0-beta.2/"
cat > "$HOME/releases.json" <<'JSON'
[
  {"tag_name": "v2-preview", "prerelease": true, "draft": false, "published_at": "2026-01-05T00:00:00Z"},
  {"tag_name": "v0.1.0", "prerelease": false, "draft": true, "published_at": null},
  {"tag_name": "v0.1.0-beta.1", "prerelease": true, "draft": false, "published_at": "2026-01-01T00:00:00Z"},
  {"tag_name": "v0.1.0-beta.2", "prerelease": true, "draft": false, "published_at": "2026-01-02T00:00:00Z"}
]
JSON
install_from download/v0.1.0-beta.2

publish latest/download stable
publish download/v0.2.0-beta.1 third
cat > "$HOME/releases.json" <<'JSON'
[
  {"tag_name": "v0.2.0-beta.1", "prerelease": true, "draft": false, "published_at": "2026-01-04T00:00:00Z"},
  {"tag_name": "v0.1.0", "prerelease": false, "draft": false, "published_at": "2026-01-03T00:00:00Z"},
  {"tag_name": "v0.1.0-beta.2", "prerelease": true, "draft": false, "published_at": "2026-01-02T00:00:00Z"}
]
JSON
install_from latest/download

echo corrupt > "$HOME/releases/latest/download/blabbrr-linux-arm64"
cp "$HOME/.local/bin/blabbrr" "$HOME/installed"
if sh < "$HOME/install.sh"; then exit 1; fi
cmp "$HOME/.local/bin/blabbrr" "$HOME/installed"
