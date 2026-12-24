#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")/../.."
target=x86_64-pc-windows-msvc
export CARGO_TARGET_DIR=${CARGO_TARGET_DIR:-$PWD/native/target}
output="$CARGO_TARGET_DIR/packages"
checks="$CARGO_TARGET_DIR/windows-checks"
mkdir -p "$output" "$checks"
work=$(mktemp -d "${RUNNER_TEMP:-$CARGO_TARGET_DIR}/windows.XXXXXXXX")
trap 'rm -rf "$work"' EXIT
mkdir "$work/files"

BLABBRR__VERSION=$(sh .github/version.sh)
if [[ ${GITHUB_REF_TYPE:-} == tag && $BLABBRR__VERSION != "${GITHUB_REF_NAME#v}" ]]; then
    echo "The tag $GITHUB_REF_NAME does not match the version $BLABBRR__VERSION" >&2
    exit 1
fi
BLABBRR__COMMIT=$(git rev-parse HEAD)
versions=$(bash native/windows/version.sh "$BLABBRR__VERSION")
read -r installer_version BLABBRR__WINDOWS_FILE_VERSION <<< "$versions"
SOURCE_DATE_EPOCH=$(git -c log.showSignature=false log -1 --format=%ct)
export BLABBRR__VERSION BLABBRR__COMMIT BLABBRR__WINDOWS_FILE_VERSION SOURCE_DATE_EPOCH TZ=UTC

curl -fsSL --retry 3 --max-time 120 -o "$work/cargo-xwin.tar.gz" \
    https://github.com/rust-cross/cargo-xwin/releases/download/v0.25.0/cargo-xwin-v0.25.0.x86_64-unknown-linux-musl.tar.gz
echo "0f09f9df77889309550cf868f38172b3adc103f6509078c1130c145fc3016a85  $work/cargo-xwin.tar.gz" | sha256sum -c -
tar -xzf "$work/cargo-xwin.tar.gz" -C "$work" cargo-xwin
export XWIN_ARCH=x86_64 XWIN_SDK_VERSION=10.0.26100 XWIN_CRT_VERSION=14.44.17.14
export RUSTFLAGS="-C target-feature=+crt-static -C link-arg=/Brepro -C link-arg=/DEBUG:NONE"
"$work/cargo-xwin" xwin env --target "$target" --manifest-path native/Cargo.toml > "$work/env"
# shellcheck source=/dev/null
source "$work/env"
export CC_x86_64_pc_windows_msvc="$PWD/native/windows/clang-cl"
build=(--locked --target "$target" --manifest-path native/Cargo.toml)

profile=release
if [[ ${GITHUB_EVENT_NAME:-} == pull_request ]]; then
    profile=dev
    cargo test --no-run "${build[@]}" -p blabbrr-core -p blabbrr-desktop --message-format=json-render-diagnostics > "$work/tests.json"
    jq -r 'select(.profile.test and .executable) | .target.name + " " + .executable' "$work/tests.json" |
        while read -r name file; do
            cp "$file" "$checks/$name-tests.exe"
        done
    test -s "$checks/blabbrr_core-tests.exe"
    test -s "$checks/blabbrr-desktop-tests.exe"
fi
CARGO_PROFILE_RELEASE_STRIP=debuginfo cargo build --profile "$profile" "${build[@]}" -p blabbrr-desktop
cp "$CARGO_TARGET_DIR/$target/${profile/dev/debug}/blabbrr-desktop.exe" "$work/files/blabbrr.exe"
llvm-readobj --coff-imports "$work/files/blabbrr.exe" > "$work/imports"
grep -qi 'Name: kernel32.dll' "$work/imports"
if grep -iE 'Name: (vcruntime|msvcp|ucrtbase|api-ms-win-crt)' "$work/imports"; then
    echo "The Windows build needs a C runtime that a clean Windows does not have" >&2
    exit 1
fi

mapfile -t fonts < <(sed -E 's|^import "(@[^/]+/[^/]+)/.*|web/node_modules/\1/LICENSE|' web/src/app/fonts.ts)
for file in LICENSE "${fonts[@]}" web/public/{heic,webp,emoji}-licenses.txt; do
    cat "$file"
    echo
done > "$work/files/LICENSES.txt"

touch -d "@$SOURCE_DATE_EPOCH" "$work/files"/*
rm -f "$output/blabbrr-windows-x86_64.zip"
zip -X -9 -j "$output/blabbrr-windows-x86_64.zip" "$work/files/blabbrr.exe" "$work/files/LICENSES.txt"

installer() {
    wixl -a x64 -o "$3" -D InstallerVersion="$1" -D Version="$2" -D Files="$work/files" native/windows/blabbrr.wxs
}
installer "$installer_version" "$BLABBRR__VERSION" "$output/blabbrr-windows-x86_64.msi"
printf 'older executable\n' > "$work/files/blabbrr.exe"
printf 'older licenses\n' > "$work/files/LICENSES.txt"
installer 0.0.1 older "$checks/older.msi"
printf '%s\n' "$BLABBRR__VERSION" "$BLABBRR__COMMIT" "$installer_version" "$BLABBRR__WINDOWS_FILE_VERSION" > "$checks/version.txt"
