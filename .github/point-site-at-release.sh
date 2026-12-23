#!/bin/sh
set -eu

release=$(sh "$(dirname "$0")/newest-release.sh")
case "$release" in
    *-*) sed -i "s|/releases/latest/download|/releases/download/$release|g" "$@" ;;
    *) sed -i '/<small class="availability">Beta<\/small>/d' "$@" ;;
esac
