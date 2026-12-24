#!/bin/sh
set -eu

matches=$(git grep -nEI '(^|[^[:alnum:]_])(BLABBRR|SNUG)_([[:alnum:]]|")' || test "$?" -eq 1)
[ -n "$matches" ] || exit 0

if printf '%s\n' "$matches" | grep -Ev \
    -e "^docs/upgrading\.md:[0-9]+:\| \`BLABBRR_[A-Z_]+\` \| \`BLABBRR__[A-Z_]+\` \|$" \
    -e '^cmd/blabbrr/main_test\.go:[0-9]+:[[:space:]]*t\.Setenv\("(SNUG|BLABBRR)_DATA_DIR", t\.TempDir\(\)\)$' \
    -e '^cmd/blabbrr/main_test\.go:[0-9]+:[[:space:]]*t\.Setenv\("BLABBRR_(SERVICE_HOST|SERVICE_PORT|PORT)", "[[:digit:]:./a-z]+"\)$'
then
    echo 'Use BLABBRR__ for blabbrr environment variables.' >&2
    exit 1
else
    test "$?" -eq 1
fi
