#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")/.."
packages=native/target/packages
required=(blabbrr-linux-x86_64.AppImage)
if [[ ${GITHUB_REF_TYPE:-} == tag ]]; then
    bash .github/macos-handoff.sh receive "$GITHUB_REF_NAME" "$packages" "${BLABBRR__MACOS_TAG:-}"
    required+=(blabbrr-macos-arm64.dmg)
fi
if [[ ${GITHUB_REF_TYPE:-} == tag || ${BLABBRR__WINDOWS_PACKAGES:-} == true ]]; then
    required+=(blabbrr-windows-x86_64.msi blabbrr-windows-x86_64.zip)
fi
for name in "${required[@]}"; do
    if [[ ! -s $packages/$name ]]; then
        echo "The desktop package $name is missing" >&2
        exit 1
    fi
done
