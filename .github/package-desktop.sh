#!/usr/bin/env bash
set -euo pipefail

export CARGO_TARGET_DIR="$PWD/native/target"
export CARGO_PROFILE_RELEASE_STRIP=debuginfo
output="$CARGO_TARGET_DIR/packages"
mkdir -p "$output"
work=$(mktemp -d "${RUNNER_TEMP:-$CARGO_TARGET_DIR}/package.XXXXXXXX")
profile=release
if [[ ${GITHUB_EVENT_NAME:-} == pull_request ]]; then
    profile=dev
else
    make web-deps
fi
cargo build --profile "$profile" --locked --manifest-path native/Cargo.toml -p blabbrr-desktop
binary="$CARGO_TARGET_DIR/${profile/dev/debug}/blabbrr-desktop"

case "$(uname -sm)" in
    "Linux x86_64")
        app="$work/blabbrr.AppDir"
        install -Dm755 "$binary" "$app/usr/bin/blabbrr"
        ln -s usr/bin/blabbrr "$app/AppRun"
        cp web/public/icon-512.png "$app/org.autobrr.blabbrr.png"
        cp native/org.autobrr.blabbrr.desktop "$app/"
        desktop-file-validate "$app/org.autobrr.blabbrr.desktop"
        cd "$work"
        curl -fsSL --retry 3 --max-time 120 -o appimagetool https://github.com/AppImage/appimagetool/releases/download/1.9.1/appimagetool-x86_64.AppImage
        curl -fsSL --retry 3 --max-time 120 -o runtime https://github.com/AppImage/type2-runtime/releases/download/20251108/runtime-x86_64
        sha256sum -c - <<'EOF'
ed4ce84f0d9caff66f50bcca6ff6f35aae54ce8135408b3fa33abfc3cb384eb0  appimagetool
2fca8b443c92510f1483a883f60061ad09b46b978b2631c807cd873a47ec260d  runtime
EOF
        chmod +x appimagetool
        image="$output/blabbrr-linux-x86_64.AppImage"
        ARCH=x86_64 ./appimagetool --appimage-extract-and-run --runtime-file "$work/runtime" "$app" "$image"
        "$image" --appimage-extract-and-run --font-licenses > licenses.txt
        ;;
    "Darwin arm64")
        version=0.0.0
        if [[ ${GITHUB_REF_TYPE:-} == tag ]]; then
            version=${GITHUB_REF_NAME#v}
        fi
        export BLABBRR__VERSION=${version%%[-+]*}
        identity=${BLABBRR__SIGN_IDENTITY:-}
        if [[ ${GITHUB_REF_TYPE:-} == tag && $identity != autobrr ]]; then
            echo "Release builds must be signed by autobrr" >&2
            exit 1
        fi
        bash native/macos.sh --package "$binary"
        mkdir "$work/disk" "$work/mount"
        ditto "$(dirname "$binary")/blabbrr.app" "$work/disk/blabbrr.app"
        ln -s /Applications "$work/disk/Applications"
        image="$output/blabbrr-macos-arm64.dmg"
        disk() {
            local delay
            for delay in 2 5 10 20; do
                hdiutil "$@" && return
                sleep "$delay"
            done
            hdiutil "$@"
        }
        disk create -volname blabbrr -srcfolder "$work/disk" -format UDZO -ov "$image"
        disk attach -readonly -nobrowse -mountpoint "$work/mount" "$image"
        trap 'hdiutil detach "$work/mount"' EXIT
        app="$work/mount/blabbrr.app"
        codesign --verify --strict "$app"
        if [[ -n $identity ]]; then
            signature=$(codesign --display --verbose=2 --requirements - "$app" 2>&1)
            grep -Fxq "Authority=$identity" <<< "$signature"
            grep -Eq '^designated => identifier "org\.autobrr\.blabbrr" and certificate leaf = H"[0-9a-f]{40}"$' <<< "$signature"
        fi
        test "$(plutil -extract CFBundleShortVersionString raw "$app/Contents/Info.plist")" = "$BLABBRR__VERSION"
        test -s "$app/Contents/Resources/blabbrr.icns"
        "$app/Contents/MacOS/blabbrr" --font-licenses > "$work/licenses.txt"
        ;;
    *) echo "Unsupported desktop platform" >&2; exit 1 ;;
esac
test -s "$work/licenses.txt"
"$binary" --font-licenses | cmp - "$work/licenses.txt"
