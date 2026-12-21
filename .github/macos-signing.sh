#!/usr/bin/env bash
set -euo pipefail

keychain="$RUNNER_TEMP/blabbrr-signing.keychain-db"
notary=(--keychain-profile blabbrr --keychain "$keychain")
if [[ ${1:-} == --remove ]]; then
    if [[ -e $keychain ]]; then
        security delete-keychain "$keychain"
    fi
    exit 0
fi
if [[ ${1:-} == --notarize ]]; then
    result=$(xcrun notarytool submit "$2" "${notary[@]}" --wait --timeout 20m --output-format json) || true
    status=$(plutil -extract status raw - <<< "$result" 2>/dev/null) || status=
    if [[ $status != Accepted ]]; then
        echo "Apple did not notarize $(basename "$2"): ${status:-$result}" >&2
        if id=$(plutil -extract id raw - <<< "$result" 2>/dev/null); then
            xcrun notarytool log "$id" "${notary[@]}" >&2 || true
        fi
        exit 1
    fi
    exit 0
fi

work=$(mktemp -d "$RUNNER_TEMP/signing.XXXXXXXX")
trap 'rm -rf "$work"' EXIT
bundle="$work/identity.p12"
release=false
if [[ ${GITHUB_REF_TYPE:-} == tag ]]; then
    release=true
    for name in SIGNING_P12 SIGNING_PASSWORD NOTARY_KEY NOTARY_KEY_ID NOTARY_ISSUER; do
        secret=BLABBRR__MACOS_$name
        if [[ -z ${!secret:-} ]]; then
            echo "The release environment has no MACOS_$name" >&2
            exit 1
        fi
    done
    base64 --decode <<< "$BLABBRR__MACOS_SIGNING_P12" > "$bundle"
    bundle_password=$BLABBRR__MACOS_SIGNING_PASSWORD
else
    identity="blabbrr test build"
    bundle_password=$(/usr/bin/openssl rand -hex 24)
    cat > "$work/certificate.cnf" <<CONFIG
[req]
distinguished_name = subject
x509_extensions = usage
prompt = no
[subject]
CN = $identity
[usage]
basicConstraints = critical,CA:false
keyUsage = critical,digitalSignature
extendedKeyUsage = critical,codeSigning
CONFIG
    /usr/bin/openssl req -x509 -newkey rsa:3072 -nodes -days 2 -config "$work/certificate.cnf" \
        -keyout "$work/key.pem" -out "$work/certificate.pem" 2>/dev/null
    BLABBRR__BUNDLE_PASSWORD=$bundle_password /usr/bin/openssl pkcs12 -export -name "$identity" \
        -inkey "$work/key.pem" -in "$work/certificate.pem" -out "$bundle" \
        -keypbe PBE-SHA1-3DES -certpbe PBE-SHA1-3DES -macalg sha1 -passout env:BLABBRR__BUNDLE_PASSWORD
fi

keychain_password=$(/usr/bin/openssl rand -hex 24)
security create-keychain -p "$keychain_password" "$keychain"
security set-keychain-settings -lut 3600 "$keychain"
security unlock-keychain -p "$keychain_password" "$keychain"
security import "$bundle" -f pkcs12 -P "$bundle_password" -k "$keychain" -T /usr/bin/codesign >/dev/null
security set-key-partition-list -S apple-tool:,apple: -s -k "$keychain_password" "$keychain" >/dev/null
searched=("$keychain")
while IFS= read -r path; do
    searched+=("$path")
done < <(security list-keychains -d user | sed -E 's/^ *"(.*)"$/\1/')
security list-keychains -d user -s "${searched[@]}"
if [[ $release == true ]]; then
    developer_id='^ +[0-9]+\) ([0-9A-F]{40}) "Developer ID Application: .+ \(([A-Z0-9]{10})\)"$'
    identity=
    while IFS= read -r line; do
        if [[ $line =~ $developer_id ]]; then
            identity=${BASH_REMATCH[1]}
            team=${BASH_REMATCH[2]}
        fi
    done < <(security find-identity -v -p codesigning "$keychain")
    if [[ -z $identity ]]; then
        echo "The release environment's certificate is not a valid Developer ID Application certificate" >&2
        exit 1
    fi
    printf '%s\n' "$BLABBRR__MACOS_NOTARY_KEY" > "$work/notary.p8"
    xcrun notarytool store-credentials blabbrr --key "$work/notary.p8" --key-id "$BLABBRR__MACOS_NOTARY_KEY_ID" \
        --issuer "$BLABBRR__MACOS_NOTARY_ISSUER" --keychain "$keychain" >/dev/null
    echo "BLABBRR__SIGN_TEAM=$team" >> "$GITHUB_ENV"
else
    identities=$(security find-identity -p codesigning "$keychain")
    if ! grep -Fq "\"$identity\"" <<< "$identities"; then
        echo "The signing keychain has no identity named $identity" >&2
        exit 1
    fi
fi
echo "BLABBRR__SIGN_IDENTITY=$identity" >> "$GITHUB_ENV"
