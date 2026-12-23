#!/bin/sh
set -eu

releases=$(gh api --paginate "repos/${GITHUB_REPOSITORY:-autobrr/blabbrr}/releases?per_page=100")
printf '%s\n' "$releases" | jq -rs '
    add
    | map(select((.draft | not) and (.tag_name | test("^v[0-9]+[.][0-9]+[.][0-9]+(-|$)"))))
    | (map(select(.prerelease | not)) | max_by(.published_at)) // max_by(.published_at)
    | .tag_name // empty
'
