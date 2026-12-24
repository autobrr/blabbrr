#!/usr/bin/env bash
set -euo pipefail

usage="usage: macos-handoff.sh check TAG | send TAG DMG | retry TAG | summary TAG | receive TAG DIRECTORY APPROVED_TAG_OBJECT"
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
    object=$(git rev-parse --verify --quiet "$ref") || fail "$tag is missing from this checkout"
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
require_same_remote_tag() {
    [[ $(remote_object "$ref") == "$object" ]] || fail "$tag has changed on GitHub since this checkout"
}
approval_values() {
    printf 'version: %s\ncommit: %s\nmacos-sha256: %s\n' "${tag#v}" "$commit" "$sha256"
}
require_staged_draft() {
    stage=$(gh api "repos/$repository/releases/$draft" --jq "
        select(.id == $draft and .draft and .target_commitish == \"$commit\")
        | select(.tag_name | startswith(\"macos-$tag-\") and (ltrimstr(\"macos-$tag-\") | test(\"^[0-9a-f]{12}\$\")))
        | select([.assets[] | [.id, .name]] == [[$asset, \"$name\"]]) | .tag_name") ||
        fail "The staged draft of $tag, release $draft, could not be read"
    [[ -n $stage ]] || fail "Release $draft is not the staged draft of $tag"
}
fetch() {
    require_staged_draft
    gh api -H 'Accept: application/octet-stream' "repos/$repository/releases/assets/$asset" > "$work/$name" ||
        fail "The macOS image of $tag, asset $asset, could not be downloaded"
    [[ $(digest "$work/$name") == "$sha256" ]] || fail "The macOS image of $tag does not match its SHA-256"
}
push_tag() {
    read_tag
    fetch
    require_unreleased_main
    printf '%s\n' "Compare these values with the Distribution summary before approving:" "$(approval_values)"
    git push "$remote" "$ref:$ref" ||
        fail "The tag may not have reached GitHub. The image is staged and the tag is ready. Try again with:" \
            "bash '$PWD/.github/macos-handoff.sh' retry $tag"
    echo "Pushed $tag. Approve the release environment in the Distribution workflow to publish it"
    remind_about_draft
}
remind_about_draft() {
    echo "Keep the draft $stage until $tag is published, then delete it by hand"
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
        push_tag
        ;;
    retry) push_tag ;;
    summary)
        read_tag
        require_same_remote_tag
        {
            printf "### Compare before approving %s\n\n\`\`\`\n%s\n\`\`\`\n\n" "$tag" "$(approval_values)"
            echo "Approve only if every value matches the output of release-macos.sh on the Mac." \
                "They come from the release tag, and GitHub has not checked Apple's signature or notarization."
        } >> "$GITHUB_STEP_SUMMARY"
        echo "macos_tag=$object" >> "$GITHUB_OUTPUT"
        ;;
    receive)
        output=${3:?$usage}
        approved=${4:-}
        mkdir -p "$output"
        [[ ! -e $output/$name ]] || fail "$output already has a $name that did not come from $tag"
        read_tag
        [[ $object == "$approved" ]] || fail "$tag is not the tag in the approval summary"
        require_same_remote_tag
        fetch
        mv "$work/$name" "$output/$name"
        echo "Verified the macOS image of $tag for $commit"
        remind_about_draft
        ;;
    *) fail "$usage" ;;
esac
