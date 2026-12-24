#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")/.."
unset GITHUB_REPOSITORY GITHUB_REF_TYPE GITHUB_REF_NAME GITHUB_EVENT_NAME BLABBRR__WINDOWS_PACKAGES
unset BLABBRR__SIGN_IDENTITY BLABBRR__SIGN_TEAM BLABBRR__NOTARY_PROFILE
fixture=$(mktemp -d)
fixture=$(cd "$fixture" && pwd -P)
trap 'rm -rf "${fixture:?}"' EXIT
mkdir "$fixture"/{bin,github,runs}
export FIXTURE=$fixture PATH="$fixture/bin:$PATH" TMPDIR="$fixture/runs"
export GIT_ALLOW_PROTOCOL=file GIT_CONFIG_NOSYSTEM=1 GIT_CONFIG_GLOBAL="$fixture/gitconfig"
url=https://github.com/autobrr/blabbrr.git
remote="$fixture/remote.git"
git config --global user.name fixture
git config --global user.email fixture@example.invalid
git config --global init.defaultBranch main
git config --global advice.detachedHead false
git config --global "url.$remote.insteadOf" "$url"

cat > "$fixture/bin/gh" <<'GH'
#!/usr/bin/env bash
set -euo pipefail
echo "$*" >> "$FIXTURE/gh.log"
state="$FIXTURE/github"
answer() {
    if [[ -n $filter ]]; then jq -r "$filter" "$1"; else cat "$1"; fi
}
positional=()
method=GET
filter=
target=
command=$1
shift
while [[ $# -gt 0 ]]; do
    case "$1" in
        -X) method=$2; shift 2 ;;
        --jq) filter=$2; shift 2 ;;
        --target) target=$2; shift 2 ;;
        -H|--repo|--title|--notes|--json) shift 2 ;;
        --draft|--prerelease) shift ;;
        -*) echo "unexpected $1" >&2; exit 1 ;;
        *) positional+=("$1"); shift ;;
    esac
done
case "$command ${positional[0]}" in
    "release create")
        id=$(($(cat "$state/next") + 2))
        echo "$id" > "$state/next"
        cp "${positional[2]}" "$state/asset-$((id + 1))"
        [[ ! -e $FIXTURE/corrupt-upload ]] || echo corrupt >> "$state/asset-$((id + 1))"
        jq -n --argjson id "$id" --arg tag "${positional[1]}" --arg target "$target" --arg name "$(basename "${positional[2]}")" \
            '{id: $id, databaseId: $id, draft: true, isDraft: true, tag_name: $tag, target_commitish: $target, assets: [{id: ($id + 1), name: $name}]}' \
            > "$state/release-$id.json"
        [[ ! -e $FIXTURE/move-main ]] || git -C "$FIXTURE/remote.git" update-ref refs/heads/main "$(cat "$FIXTURE/move-main")"
        ;;
    "release view")
        file=$(grep -lF "\"tag_name\": \"${positional[1]}\"" "$state"/release-*.json)
        answer "$file"
        ;;
    "api repos/autobrr/blabbrr") echo true ;;
    "api repos/autobrr/blabbrr/releases/assets/"*) cat "$state/asset-${positional[0]##*/}" ;;
    "api repos/autobrr/blabbrr/releases/tags/"*) answer "$state/published-${positional[0]##*/}.json" ;;
    "api repos/autobrr/blabbrr/releases/"*)
        file="$state/release-${positional[0]##*/}.json"
        if [[ $method == DELETE ]]; then mv "$file" "$FIXTURE/deleted.json"; else answer "$file"; fi
        ;;
    *) echo "unexpected gh $command ${positional[*]}" >&2; exit 1 ;;
esac
GH
cat > "$fixture/bin/uname" <<'UNAME'
#!/bin/sh
echo Darwin arm64
UNAME
cat > "$fixture/bin/security" <<'SECURITY'
#!/bin/sh
echo security >> "$FIXTURE/apple.log"
cat "$FIXTURE/identities"
SECURITY
cat > "$fixture/bin/xcrun" <<'XCRUN'
#!/bin/sh
echo "xcrun $*" >> "$FIXTURE/apple.log"
XCRUN
cat > "$fixture/bin/go" <<'GO'
#!/bin/sh
while [ "$1" != -o ]; do shift; done
echo server > "$2"
GO
for tool in cargo caffeinate codesign hdiutil node pnpm; do
    printf '#!/bin/sh\n' > "$fixture/bin/$tool"
done
chmod +x "$fixture"/bin/*

repository="$fixture/repository"
git init -q --bare "$remote"
git clone -q "$url" "$repository" 2>/dev/null
mkdir "$repository/.github"
cp .github/{version,release-macos,macos-handoff,desktop-packages}.sh "$repository/.github/"
printf '/native/target/\n' > "$repository/.gitignore"
touch "$repository/LICENSE"
cat > "$repository/Makefile" <<'MAKEFILE'
web parity-macos:
	@echo $@ >> "$(FIXTURE)/steps.log"
MAKEFILE
cat > "$repository/.github/check-macos-release.sh" <<'CHECK'
echo handoff-tests >> "$FIXTURE/steps.log"
CHECK
cat > "$repository/.github/check-server.sh" <<'CHECK'
set -eu
test "$(basename "$1")" = blabbrr-server-macos-arm64.tar.gz
tar -tzf "$1" | LC_ALL=C sort | tr '\n' ' ' | grep -Fxq 'LICENSE blabbrr '
echo "server $2" >> "$FIXTURE/steps.log"
CHECK
cat > "$repository/.github/package-desktop.sh" <<'PACKAGE'
set -eu
mkdir -p native/target/packages
echo "image $(sh .github/version.sh) $(git rev-parse HEAD)" > native/target/packages/blabbrr-macos-arm64.dmg
echo "package $BLABBRR__SIGN_IDENTITY $BLABBRR__SIGN_TEAM $BLABBRR__NOTARY_PROFILE" >> "$FIXTURE/steps.log"
PACKAGE
cd "$repository"
git add -A
git commit -qm first
git push -q "$url" HEAD:refs/heads/main

name=blabbrr-macos-arm64.dmg
certificate=0123456789ABCDEF0123456789ABCDEF01234567
identity="  1) $certificate \"Developer ID Application: Fixture (ABCDE12345)\""
other="  2) ${certificate/0/F} \"Developer ID Application: Other (ABCDE67890)\""
printf '%s\n' "$identity" "     1 valid identities found" > "$fixture/identities"
echo 100 > "$fixture/github/next"
unrelated='{"id": 7, "draft": true, "tag_name": "macos-v1.0.0-beta.1-notes", "target_commitish": "main", "assets": []}'
echo "$unrelated" > "$fixture/github/release-7.json"
touch "$fixture"/{gh,apple,steps}.log

refuses() {
    local reason=$1
    shift
    if "$@" > "$fixture/output" 2>&1; then
        echo "Expected a refusal: $reason" >&2
        exit 1
    fi
    if ! grep -Fq -- "$reason" "$fixture/output"; then
        echo "Expected the refusal to say: $reason" >&2
        cat "$fixture/output" >&2
        exit 1
    fi
}
release() {
    bash .github/release-macos.sh "$@"
}
drafts() {
    find "$fixture/github" -name 'release-*.json' | wc -l | tr -d ' '
}
no_remote_tags() {
    test -z "$(git ls-remote --tags "$url")"
}
tag=v1.0.0-beta.1

git switch -qc pull-request
git commit -q --allow-empty -m "pull request"
BLABBRR__SIGN_IDENTITY=$certificate release $tag > "$fixture/output"
printf '%s\n' handoff-tests parity-macos web "server 1.0.0-beta.1" "package   blabbrr" | diff - "$fixture/steps.log"
test ! -s "$fixture/gh.log"
test ! -s "$fixture/apple.log"
no_remote_tags
test -z "$(git tag)"
test -z "$(ls "$fixture/runs")"
grep -Fxq "image 1.0.0-beta.1 $(git rev-parse HEAD)" "native/target/macos-rehearsal/$name"

refuses "Release from the newest main" release --release $tag
git switch -q main
refuses "usage:" release --release 1.0.0-beta.1
touch native/untracked
refuses "Commit or remove the changes" release --release $tag
mv native/untracked native/target/
printf '%s\n' "$identity" "$other" > "$fixture/identities"
refuses "Found 2 matching" release --release $tag
printf '%s\n' "$other" > "$fixture/identities"
BLABBRR__SIGN_IDENTITY=$certificate refuses "Found 0 matching" release --release $tag
printf '%s\n' "$identity" "$identity" > "$fixture/identities"
test "$(drafts)" = 1

touch "$fixture/corrupt-upload"
refuses "does not match its SHA-256" release --release $tag
mv "$fixture/corrupt-upload" "$fixture/corrupt-upload.done"
no_remote_tags
git push -q "$url" pull-request
git rev-parse pull-request > "$fixture/move-main"
refuses "Release from the newest main" release --release $tag
mv "$fixture/move-main" "$fixture/move-main.done"
no_remote_tags
git -C "$remote" update-ref refs/heads/main "$(git rev-parse main)"
test "$(drafts)" = 3

printf '#!/bin/sh\nexit 1\n' > "$remote/hooks/pre-receive"
chmod +x "$remote/hooks/pre-receive"
refuses "Try again with:" release --release $tag
printf '#!/bin/sh\n' > "$remote/hooks/pre-receive"
no_remote_tags
sh -c "$(grep '^git -C ' "$fixture/output")" 2>/dev/null
test "$(git ls-remote --tags "$url" | wc -l | tr -d ' ')" = 2
git -C "$remote" update-ref -d refs/tags/$tag

: > "$fixture/steps.log"
printf '%s\n' "$identity" "$other" > "$fixture/identities"
BLABBRR__SIGN_IDENTITY=$certificate release --release $tag > "$fixture/output" 2>&1
printf '%s\n' handoff-tests parity-macos web "server 1.0.0-beta.1" "package $certificate ABCDE12345 blabbrr" | diff - "$fixture/steps.log"
refuses "already exists on GitHub" release --release $tag
test -z "$(git tag)"
test "$(drafts)" = 5

runs=0
checkout() {
    runs=$((runs + 1))
    linux="$fixture/linux-$runs"
    packages="$linux/native/target/packages"
    git clone -q "$url" "$linux"
    git -C "$linux" checkout -q $tag
    mkdir -p "$packages"
    for file in blabbrr-linux-x86_64.AppImage blabbrr-windows-x86_64.msi blabbrr-windows-x86_64.zip; do
        [[ $file == "${1:-}" ]] || echo package > "$packages/$file"
    done
}
publishing() {
    GITHUB_REF_TYPE=tag GITHUB_REF_NAME=$1 bash "$linux/.github/desktop-packages.sh"
}
refuses_to_publish() {
    refuses "$1" publishing "$2"
    test ! -e "$packages/$name"
}
pull_request() {
    GITHUB_REF_TYPE=branch BLABBRR__WINDOWS_PACKAGES=$1 bash "$linux/.github/desktop-packages.sh"
}
retag() {
    git -C "$linux" tag -f -a --cleanup=verbatim -F - "$1" > /dev/null
    git -C "$linux" push -qf "$url" "refs/tags/$1"
}

checkout
publishing $tag
cmp "$packages/$name" "native/target/macos-release/$name"
refuses "did not come from" publishing $tag
for missing in blabbrr-linux-x86_64.AppImage blabbrr-windows-x86_64.msi blabbrr-windows-x86_64.zip; do
    checkout $missing
    refuses "$missing is missing" publishing $tag
done

: > "$fixture/gh.log"
checkout
pull_request true
checkout blabbrr-windows-x86_64.msi
refuses "blabbrr-windows-x86_64.msi is missing" pull_request true
pull_request false
test ! -s "$fixture/gh.log"

checkout
text=$(git -C "$linux" for-each-ref --format='%(contents)' refs/tags/$tag)
asset=$(sed -n 's/^macos-asset: //p' <<< "$text")
draft=$(sed -n 's/^macos-draft: //p' <<< "$text")
image="$fixture/github/asset-$asset"
mv "$image" "$image.kept"
refuses_to_publish "could not be downloaded" $tag
head -c 10 "$image.kept" > "$image"
refuses_to_publish "does not match its SHA-256" $tag
mv "$image.kept" "$image"

staged="$fixture/github/release-$draft.json"
cp "$staged" "$fixture/staged.json"
refuses_other_drafts() {
    local change
    for change in '.draft = false' '.target_commitish = "main"' '.assets += [{id: 1, name: "other"}]' '.assets = []' \
        '.assets[0].id = 1' '.assets[0].name = "other.dmg"' '.tag_name = "v1.0.0-beta.1"' '.tag_name += "-notes"'; do
        jq "$change" "$fixture/staged.json" > "$staged"
        "$@"
        test -s "$staged"
    done
    cp "$fixture/staged.json" "$staged"
}
refuses_other_drafts refuses_to_publish "is not the staged draft of $tag" $tag
mv "$staged" "$staged.kept"
refuses_to_publish "could not be read" $tag
mv "$staged.kept" "$staged"

git -C "$linux" tag v1.0.0-beta.2
refuses_to_publish "not an annotated tag" v1.0.0-beta.2
retag v1.0.0-beta.2 <<< "$text"
refuses_to_publish "does not describe a macOS image for this version and commit" v1.0.0-beta.2
grep -v '^macos-asset: ' <<< "${text//beta.1/beta.2}" | retag v1.0.0-beta.2
refuses_to_publish "does not describe a macOS image" v1.0.0-beta.2
retag v1.0.0-beta.2 <<< "${text//beta.1/beta.2}"
refuses_to_publish "is not the staged draft of v1.0.0-beta.2" v1.0.0-beta.2
git -C "$linux" commit -q --allow-empty -m later
refuses_to_publish "does not point at" v1.0.0-beta.2
retag v1.0.0-beta.2 <<< "${text//beta.1/beta.2}"
refuses_to_publish "does not describe a macOS image" v1.0.0-beta.2

checkout
git -C "$remote" update-ref refs/tags/$tag "$(git rev-parse main)"
refuses_to_publish "has changed on GitHub" $tag
git -C "$remote" update-ref refs/tags/$tag "$(git -C "$linux" rev-parse refs/tags/$tag)"

clean() {
    bash "$linux/.github/macos-handoff.sh" clean $tag
}
published="$fixture/github/published-$tag.json"
publish() {
    jq -n --argjson draft "$1" --arg digest "sha256:$2" --arg name $name \
        '{draft: $draft, assets: [{name: $name, digest: $digest}]}' > "$published"
}
sha256=$(openssl dgst -sha256 -r "$image" | cut -d ' ' -f 1)
refuses "published-$tag.json" clean
publish true "$sha256"
refuses "so the staged draft stays" clean
publish false other
refuses "so the staged draft stays" clean
publish false "$sha256"
refuses_other_drafts refuses "is not the staged draft of $tag" clean
clean
test ! -e "$staged"
test "$(drafts)" = 4
test "$(cat "$fixture/github/release-7.json")" = "$unrelated"
echo "The macOS release handoff passed"
