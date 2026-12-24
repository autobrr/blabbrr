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
BLABBRR__VERSION=$(sh .github/version.sh)
if [[ ${GITHUB_REF_TYPE:-} == tag && $BLABBRR__VERSION != "${GITHUB_REF_NAME#v}" ]]; then
    echo "The tag $GITHUB_REF_NAME does not match the version $BLABBRR__VERSION" >&2
    exit 1
fi
BLABBRR__COMMIT=$(git rev-parse HEAD)
export BLABBRR__VERSION BLABBRR__COMMIT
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
        "$image" --appimage-extract-and-run --version > version.txt
        ;;
    "Darwin arm64")
        identity=${BLABBRR__SIGN_IDENTITY:-}
        team=${BLABBRR__SIGN_TEAM:-}
        notarize() {
            local result status id
            local profile=(--keychain-profile "${BLABBRR__NOTARY_PROFILE:-soup-notary}")
            result=$(xcrun notarytool submit "$1" "${profile[@]}" --wait --timeout 20m --output-format json) || true
            status=$(plutil -extract status raw - <<< "$result" 2>/dev/null) || status=
            if [[ $status != Accepted ]]; then
                echo "Apple did not notarize $(basename "$1"): ${status:-$result}" >&2
                if id=$(plutil -extract id raw - <<< "$result" 2>/dev/null); then
                    xcrun notarytool log "$id" "${profile[@]}" >&2 || true
                fi
                exit 1
            fi
        }
        built=$(bash native/macos.sh --package "$binary")
        if [[ -n $team ]]; then
            ditto -c -k --keepParent "$built" "$work/blabbrr.zip"
            notarize "$work/blabbrr.zip"
            xcrun stapler staple "$built"
        fi
        mkdir "$work/disk" "$work/mount"
        ditto "$built" "$work/disk/blabbrr.app"
        ln -s /Applications "$work/disk/Applications"
        cp native/dmg/background.tiff "$work/disk/.background.tiff"
        cp native/dmg/layout.dsstore "$work/disk/.DS_Store"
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
        if [[ -n $team ]]; then
            codesign --timestamp --sign "$identity" "$image"
            notarize "$image"
            xcrun stapler staple "$image"
        fi
        disk attach -readonly -nobrowse -mountpoint "$work/mount" "$image"
        trap 'hdiutil detach "$work/mount"' EXIT
        cmp native/dmg/background.tiff "$work/mount/.background.tiff"
        cmp native/dmg/layout.dsstore "$work/mount/.DS_Store"
        app="$work/mount/blabbrr.app"
        codesign --verify --strict "$app"
        signature=$(codesign --display --verbose=2 --requirements - "$app" 2>&1)
        grep -Eq '^CodeDirectory .*flags=0x[0-9a-f]+\(([a-z-]+,)*runtime\)' <<< "$signature"
        if [[ -n $team ]]; then
            developer_id="anchor apple generic and certificate 1[field.1.2.840.113635.100.6.2.6] exists and certificate leaf[field.1.2.840.113635.100.6.1.13] exists and certificate leaf[subject.OU] = \"$team\""
            codesign --verify --strict -R="identifier \"org.autobrr.blabbrr\" and $developer_id" "$app"
            codesign --verify --strict -R="$developer_id" "$image"
            grep -q '^Timestamp=' <<< "$signature"
            xcrun stapler validate "$app"
            xcrun stapler validate "$image"
        fi
        test "$(plutil -extract CFBundleShortVersionString raw "$app/Contents/Info.plist")" = "${BLABBRR__VERSION%%[-+]*}"
        test "$(plutil -extract CFBundleVersion raw "$app/Contents/Info.plist")" = "$(git log -1 --format=%ct)"
        test -s "$app/Contents/Resources/blabbrr.icns"
        "$app/Contents/MacOS/blabbrr" --font-licenses > "$work/licenses.txt"
        "$app/Contents/MacOS/blabbrr" --version > "$work/version.txt"
        ;;
    *) echo "Unsupported desktop platform" >&2; exit 1 ;;
esac
grep -Fxq "blabbrr version $BLABBRR__VERSION" "$work/version.txt"
grep -Fxq "Commit: $BLABBRR__COMMIT" "$work/version.txt"
test -s "$work/licenses.txt"
"$binary" --font-licenses | cmp - "$work/licenses.txt"
