#!/usr/bin/env bash
set -euo pipefail

packages=$(realpath "$1")
checks=$(realpath "$2")
run=()
test_threads=()
native_path() { cygpath -w "$1"; }
if [[ $(uname -s) == Linux ]]; then
    run=(wine)
    test_threads=(--test-threads=1)
    native_path() { winepath -w "$1"; }
fi
export MSYS2_ARG_CONV_EXCL='*'
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
{ read -r version; read -r commit; read -r installer_version; read -r file_version; } < "$checks/version.txt"

for tests in "$checks"/*-tests.exe; do
    [[ -e $tests ]] || continue
    "${run[@]}" "$tests" "${test_threads[@]}"
done

value() { "${run[@]}" cmd.exe /d /c "echo %$1%" | tr -d '\r'; }
unix_path() {
    if [[ ${#run[@]} == 0 ]]; then cygpath -u "$1"; else winepath -u "$1"; fi
}
local_data=$(unix_path "$(value LOCALAPPDATA)")
roaming=$(unix_path "$(value APPDATA)")
folder="$local_data/Programs/blabbrr"
shortcut="$roaming/Microsoft/Windows/Start Menu/Programs/blabbrr.lnk"
settings="$local_data/blabbrr/desktop.json"

mkdir "$work/zip"
archive="$packages/blabbrr-windows-x86_64.zip"
if [[ ${#run[@]} == 0 ]]; then
    "$(cygpath -S)/tar.exe" -xf "$(native_path "$archive")" -C "$(native_path "$work/zip")"
else
    unzip -q "$archive" -d "$work/zip"
fi
check_program() {
    local option
    "${run[@]}" "$1/blabbrr.exe" --version | tr -d '\r' > "$work/version"
    grep -Fxq "blabbrr version $version" "$work/version"
    grep -Fxq "Commit: $commit" "$work/version"
    for option in font heic webp emoji; do
        "${run[@]}" "$1/blabbrr.exe" "--$option-licenses"
        echo
    done > "$work/licenses"
    test -s "$work/licenses"
    tail -c "$(wc -c < "$work/licenses")" "$1/LICENSES.txt" | cmp - "$work/licenses"
}
check_program "$work/zip"

msi() {
    local action=$1 file code=0
    file=$(native_path "$2")
    "${run[@]}" msiexec.exe "/$action" "$file" /qn /l*v "$(native_path "$work/msi.log")" || code=$?
    if [[ $code != "$3" ]]; then
        echo "msiexec /$action $(basename "$2") ended with $code, not $3" >&2
        iconv -f UTF-16LE -t UTF-8 "$work/msi.log" >&2 || cat "$work/msi.log" >&2
        exit 1
    fi
}
registry() { "${run[@]}" reg.exe query "$1" /s 2>/dev/null | tr -d '\r' || true; }
listed_versions() {
    local hive
    for hive in HKCU HKLM; do
        registry "$hive\\Software\\Microsoft\\Windows\\CurrentVersion\\Uninstall"
    done | awk '/^HK/ { name = version = "" }
        $1 == "DisplayName" { name = $3 }
        $1 == "DisplayVersion" { version = $3 }
        name == "blabbrr" && version { print version; name = "" }'
}
products() { registry "$1" | awk '$1 == "ProductName" && $3 == "blabbrr"' | wc -l; }
user_products() { products 'HKCU\Software\Microsoft\Installer\Products'; }
machine_products() { products 'HKLM\Software\Classes\Installer\Products'; }
installed() {
    test "$(listed_versions)" = "$1"
    test "$(user_products)" = 1
    test "$(machine_products)" = 0
    cmp "$2/blabbrr.exe" "$folder/blabbrr.exe"
    cmp "$2/LICENSES.txt" "$folder/LICENSES.txt"
    test -s "$shortcut"
}
new="$packages/blabbrr-windows-x86_64.msi"
test ! -e "$folder"
refused=$((1603 & 255))
kept=
if [[ ! -e $settings ]]; then
    mkdir -p "$(dirname "$settings")"
    printf '{}' > "$settings"
    kept=1
fi
mkdir "$work/older"
printf 'older executable\n' > "$work/older/blabbrr.exe"
printf 'older licenses\n' > "$work/older/LICENSES.txt"
msi i "$checks/older.msi" 0
installed 0.0.1 "$work/older"
msi i "$new" 0
installed "$installer_version" "$work/zip"
check_program "$folder"
msi i "$checks/older.msi" "$refused"
installed "$installer_version" "$work/zip"
msi x "$new" 0
test ! -e "$folder"
test ! -e "$shortcut"
test -z "$(listed_versions)"
test "$(user_products)" = 0
test -e "$settings"
[[ -z $kept ]] || rm "$settings"
echo "Installed, upgraded and removed blabbrr $version ($installer_version, file version $file_version)"
