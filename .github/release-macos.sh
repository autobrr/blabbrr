#!/usr/bin/env bash
set -euo pipefail

fail() {
    printf '%s\n' "$@" >&2
    exit 1
}
mode=rehearsal
work=
finish() {
    local status=$?
    [[ -n $work ]] || return
    if [[ $status == 0 ]]; then
        rm -rf "${work:?}"
    else
        echo "The macOS $mode failed. Its checkout is in $work" >&2
    fi
}
trap finish EXIT
find_identity() {
    local line found=0 wanted=$1
    local developer_id='^ +[0-9]+\) ([0-9A-F]{40}) "Developer ID Application: .+ \(([A-Z0-9]{10})\)"$'
    while IFS= read -r line; do
        [[ $line =~ $developer_id ]] || continue
        [[ ${BASH_REMATCH[1]} != "$identity" ]] || continue
        [[ -z $wanted || ${BASH_REMATCH[1]} == "$wanted" ]] || continue
        identity=${BASH_REMATCH[1]}
        team=${BASH_REMATCH[2]}
        found=$((found + 1))
    done < <(security find-identity -v -p codesigning)
    [[ $found == 1 ]] ||
        fail "Found $found matching Developer ID Application certificates in the Keychain." \
            "Set BLABBRR__SIGN_IDENTITY to the SHA-1 of the one to use"
}

main() {
    if [[ ${1:-} == --release ]]; then
        mode=release
        shift
    fi
    if [[ $# != 1 || ! $1 =~ ^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-[0-9A-Za-z.-]+)?$ ]]; then
        fail "usage: release-macos.sh [--release] vVERSION" "Without --release it signs, uploads and pushes nothing"
    fi
    local tag=$1 repository tool key entry value
    local wanted=${BLABBRR__SIGN_IDENTITY:-}
    local profile=${BLABBRR__NOTARY_PROFILE:-soup-notary}
    identity=
    team=
    unset BLABBRR__SIGN_IDENTITY BLABBRR__SIGN_TEAM BLABBRR__NOTARY_PROFILE BLABBRR__VERSION BLABBRR__COMMIT
    unset CARGO_TARGET_DIR RUNNER_TEMP GITHUB_REPOSITORY GITHUB_EVENT_NAME GITHUB_REF_TYPE GITHUB_REF_NAME

    [[ $(uname -sm) == "Darwin arm64" ]] || fail "Run this on a Mac with Apple silicon"
    repository=$(cd "$(dirname "$0")/.." && pwd -P)
    cd "$repository"
    [[ -z $(git status --porcelain) ]] || fail "Commit or remove the changes in $repository first"
    for tool in cargo codesign go hdiutil jq node pnpm xcrun; do
        command -v "$tool" >/dev/null || fail "Install $tool first"
    done
    if [[ $mode == release ]]; then
        command -v gh >/dev/null || fail "Install gh first"
        bash .github/macos-handoff.sh check "$tag"
        find_identity "$wanted"
        xcrun notarytool history --keychain-profile "$profile" >/dev/null ||
            fail "Save the notary credentials first: xcrun notarytool store-credentials $profile"
        [[ $(gh api repos/autobrr/blabbrr --jq .permissions.push) == true ]] || fail "Sign gh in with push access first"
    fi

    work=$(mktemp -d "${TMPDIR:-/tmp}/blabbrr-macos.XXXXXXXX")
    work=$(cd "$work" && pwd -P)
    caffeinate -di -w $$ &
    git clone --quiet --no-tags --no-checkout "$repository" "$work/source"
    git -C "$work/source" checkout --quiet --detach "$(git rev-parse HEAD)"
    if [[ $mode == release ]]; then
        for key in user.name user.email; do
            git config "$key" >/dev/null || fail "Set $key in Git first"
        done
        local signing='^user\.(name|email|signingkey)$|^tag\.(gpgsign|forcesignannotated)$'
        signing+='|^gpg\.(format|program|ssh\.(program|defaultkeycommand)|openpgp\.program|x509\.program)$'
        while IFS= read -r -d '' entry; do
            key=${entry%%$'\n'*}
            value=true
            [[ $entry != *$'\n'* ]] || value=${entry#*$'\n'}
            if [[ $key == user.signingkey && $value != /* && -f $repository/$value && $(git config gpg.format) == ssh ]]; then
                value="$repository/$value"
            fi
            git -C "$work/source" config --add "$key" "$value"
        done < <(git config --null --get-regexp "$signing")
        git -C "$work/source" push --dry-run https://github.com/autobrr/blabbrr.git "HEAD:refs/tags/$tag"
    fi
    cd "$work/source"
    git update-ref "refs/tags/$tag" HEAD
    [[ $(sh .github/version.sh) == "${tag#v}" ]] || fail "The checkout does not build as ${tag#v}"

    bash .github/check-macos-release.sh
    make parity-macos

    local server=blabbrr-server-macos-arm64.tar.gz
    make web
    mkdir "$work/server"
    CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -trimpath -ldflags "-s -w -X main.version=${tag#v}" \
        -o "$work/server/blabbrr" ./cmd/blabbrr
    cp LICENSE "$work/server/"
    tar -czf "$work/$server" -C "$work/server" blabbrr LICENSE
    sh .github/check-server.sh "$work/$server" "${tag#v}"

    BLABBRR__SIGN_IDENTITY=$identity BLABBRR__SIGN_TEAM=$team BLABBRR__NOTARY_PROFILE=$profile \
        bash .github/package-desktop.sh
    local image=native/target/packages/blabbrr-macos-arm64.dmg
    local output="$repository/native/target/macos-$mode"
    mkdir -p "$output"
    cp "$image" "$output/"
    echo "The macOS image is in $output"
    if [[ $mode == release ]]; then
        bash .github/macos-handoff.sh send "$tag" "$image"
    else
        echo "The rehearsal of $tag passed. Nothing was signed with a certificate, uploaded or pushed"
    fi
}

main "$@"
