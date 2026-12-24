#!/usr/bin/env bash
set -euo pipefail

usage="usage: macos-handoff.sh check TAG | send TAG DMG | receive TAG DIRECTORY | clean TAG"
command=${1:?$usage}
tag=${2:?$usage}
repository=${GITHUB_REPOSITORY:-autobrr/blabbrr}
remote="https://github.com/$repository.git"
name=blabbrr-macos-arm64.dmg
ref="refs/tags/$tag"
work=$(mktemp -d)
trap 'rm -rf "${work:?}"' EXIT

fail() {
    printf '%s\n' "$@" >&2
    exit 1
}
if [[ ! $tag =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$ ]]; then
    fail "$tag is not a release tag such as v1.2.3 or v1.2.3-beta.1"
fi
cd "$(dirname "$0")/.."
commit=$(git rev-parse HEAD)

digest() {
    openssl dgst -sha256 -r "$1" | cut -d ' ' -f 1
}
message() {
    printf 'blabbrr %s\n\nversion: %s\ncommit: %s\nmacos-draft: %s\nmacos-asset: %s\nmacos-sha256: %s\n' \
        "$tag" "${tag#v}" "$commit" "$1" "$2" "$3"
}
remote_object() {
    local lines
    lines=$(git ls-remote "$remote" "$1") || fail "Could not read $1 from $remote"
    printf '%s\n' "${lines%%[[:space:]]*}"
}
require_unreleased_main() {
    local main existing
    main=$(remote_object refs/heads/main)
    existing=$(remote_object "$ref")
    [[ $main == "$commit" ]] || fail "main on GitHub is ${main:-missing}, not $commit. Release from the newest main"
    [[ -z $existing ]] || fail "$tag already exists on GitHub"
}
read_tag() {
    local text
    [[ $(git cat-file -t "$ref" 2>/dev/null) == tag ]] ||
        fail "$tag is not an annotated tag. Create release tags with .github/release-macos.sh"
    [[ $(git rev-parse "$ref^{commit}") == "$commit" ]] || fail "$tag does not point at $commit"
    text=$(git for-each-ref --format='%(contents:subject)%0a%0a%(contents:body)' "$ref")
    draft=$(sed -n 's/^macos-draft: //p' <<< "$text")
    asset=$(sed -n 's/^macos-asset: //p' <<< "$text")
    sha256=$(sed -n 's/^macos-sha256: //p' <<< "$text")
    if [[ ! $draft =~ ^[1-9][0-9]*$ || ! $asset =~ ^[1-9][0-9]*$ || ! $sha256 =~ ^[0-9a-f]{64}$ ]] ||
        [[ $text != "$(message "$draft" "$asset" "$sha256")" ]]; then
        fail "The message of $tag does not describe a macOS image for this version and commit"
    fi
}
require_staged_draft() {
    local staged
    staged=$(gh api "repos/$repository/releases/$draft" --jq "
        select(.draft and .target_commitish == \"$commit\")
        | select(.tag_name | startswith(\"macos-$tag-\") and (ltrimstr(\"macos-$tag-\") | test(\"^[0-9a-f]{12}\$\")))
        | select([.assets[] | [.id, .name]] == [[$asset, \"$name\"]]) | .id") ||
        fail "The staged draft of $tag, release $draft, could not be read"
    [[ $staged == "$draft" ]] || fail "Release $draft is not the staged draft of $tag"
}
fetch() {
    require_staged_draft
    gh api -H 'Accept: application/octet-stream' "repos/$repository/releases/assets/$asset" > "$work/$name" ||
        fail "The macOS image of $tag, asset $asset, could not be downloaded"
    [[ $(digest "$work/$name") == "$sha256" ]] || fail "The macOS image of $tag does not match its SHA-256"
}

case "$command" in
    check) require_unreleased_main ;;
    send)
        image=${3:?$usage}
        [[ $(basename "$image") == "$name" && -s $image ]] || fail "$image is not $name"
        require_unreleased_main
        stage="macos-$tag-$(openssl rand -hex 6)"
        echo "Staging the macOS image in the draft $stage"
        gh release create "$stage" "$image" --repo "$repository" --draft --prerelease --target "$commit" \
            --title "$stage" --notes "Staged by .github/release-macos.sh. Do not publish this draft." >/dev/null
        draft=$(gh release view "$stage" --repo "$repository" --json databaseId,isDraft --jq 'select(.isDraft) | .databaseId')
        [[ $draft =~ ^[1-9][0-9]*$ ]] || fail "GitHub has no draft named $stage"
        asset=$(gh api "repos/$repository/releases/$draft" --jq ".assets[] | select(.name == \"$name\") | .id")
        if git show-ref --verify --quiet "$ref"; then
            git update-ref -d "$ref" "$commit"
        fi
        message "$draft" "$asset" "$(digest "$image")" | git tag -a --cleanup=verbatim -F - "$tag"
        read_tag
        fetch
        require_unreleased_main
        git push "$remote" "$ref:$ref" ||
            fail "The tag may not have reached GitHub. The image is staged and the tag is ready. Try again with:" \
                "git -C '$PWD' push '$remote' '$ref:$ref'"
        ;;
    receive)
        output=${3:?$usage}
        mkdir -p "$output"
        [[ ! -e $output/$name ]] || fail "$output already has a $name that did not come from $tag"
        read_tag
        [[ $(remote_object "$ref") == "$(git rev-parse "$ref")" ]] || fail "$tag has changed on GitHub since this checkout"
        fetch
        mv "$work/$name" "$output/$name"
        echo "Verified the macOS image of $tag for $commit"
        ;;
    clean)
        read_tag
        published=$(gh api "repos/$repository/releases/tags/$tag" \
            --jq "select(.draft | not) | .assets[] | select(.name == \"$name\") | .digest")
        [[ $published == "sha256:$sha256" ]] || fail "$tag is not published with its macOS image, so the staged draft stays"
        require_staged_draft
        gh api -X DELETE "repos/$repository/releases/$draft"
        ;;
    *) fail "$usage" ;;
esac
