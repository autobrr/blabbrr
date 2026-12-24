#!/usr/bin/env bash
set -euo pipefail

number='(0|[1-9][0-9]{0,2})'
if [[ $1 =~ ^$number\.$number\.$number(-([a-z]+)\.([0-9]+))?(\+.*)?$ ]]; then
    major=${BASH_REMATCH[1]}
    minor=${BASH_REMATCH[2]}
    patch=${BASH_REMATCH[3]}
    count=${BASH_REMATCH[6]}
    installer_builds_per_patch=200
    case ${BASH_REMATCH[5]} in
        nightly) rank=-1 count=1 most=1 ;;
        alpha) rank=0 most=49 ;;
        beta) rank=50 most=99 ;;
        rc) rank=150 most=48 ;;
        '') rank=198 count=1 most=1 ;;
        *) most=0 ;;
    esac
    if [[ $count =~ ^[1-9][0-9]?$ ]] && (( count <= most && major < 256 && minor < 256 && patch < 327 )); then
        rank=$((rank + count))
        printf '%s.%s.%s %s.%s.%s.%s\n' "$major" "$minor" "$((patch * installer_builds_per_patch + rank))" \
            "$major" "$minor" "$patch" "$rank"
        exit
    fi
fi
echo "Windows Installer cannot order the version '$1'. Use X.Y.Z, optionally with -alpha.N, -beta.N or -rc.N" >&2
exit 1
