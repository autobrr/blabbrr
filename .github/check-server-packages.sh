#!/bin/sh
set -eu

output=${1:?usage: check-server-packages.sh OUTPUT_DIRECTORY}
mkdir "$output"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

jq -r '
    .[]
    | select(.type == "Archive" or (.type == "Binary" and (.name | test("^blabbrr-"))))
    | [.name, .path] | @tsv
' dist/artifacts.json > "$work/built"
while read -r name path; do
    cp "$path" "$output/$name"
done < "$work/built"

cat > "$work/targets" <<'TARGETS'
blabbrr-linux-amd64 linux amd64
blabbrr-linux-arm64 linux arm64
blabbrr-server-freebsd-x86_64.tar.gz freebsd amd64
blabbrr-server-linux-armv6 linux arm 6
blabbrr-server-macos-arm64.tar.gz darwin arm64
blabbrr-server-macos-x86_64.tar.gz darwin amd64
blabbrr-server-windows-x86_64.zip windows amd64
TARGETS
while read -r name os arch arm; do
    awk -v file="$name" '$2 == file' dist/checksums.txt > "$work/checksum"
    (cd "$output" && sha256sum -c "$work/checksum")

    rm -rf "$work/package"
    mkdir "$work/package"
    binary="$work/package/blabbrr"
    case "$name" in
        *.tar.gz) tar -xzf "$output/$name" -C "$work/package" ;;
        *.zip) unzip -q "$output/$name" -d "$work/package"; binary="$binary.exe" ;;
        *) cp "$output/$name" "$binary" ;;
    esac
    case "$name" in
        *.tar.gz|*.zip) cmp LICENSE "$work/package/LICENSE"; test -x "$binary" ;;
    esac
    go version -m "$binary" > "$work/build"
    for setting in "GOOS=$os" "GOARCH=$arch" ${arm:+"GOARM=$arm"} CGO_ENABLED=0; do
        grep -Eq "^[[:space:]]build[[:space:]]$setting\$" "$work/build" || {
            echo "$name was not built with $setting" >&2
            exit 1
        }
    done
done < "$work/targets"

{
    cut -d ' ' -f 1 "$work/targets"
    [ ! -d native/target/packages ] || ls native/target/packages
} | sort > "$work/expected"
awk '{ print $2 }' dist/checksums.txt | sort | diff "$work/expected" -
