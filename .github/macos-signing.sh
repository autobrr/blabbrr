#!/usr/bin/env bash
set -euo pipefail

keychain="$RUNNER_TEMP/blabbrr-signing.keychain-db"
if [[ ${1:-} == --remove ]]; then
    if [[ -e $keychain ]]; then
        security delete-keychain "$keychain"
    fi
    exit 0
fi

work=$(mktemp -d "$RUNNER_TEMP/signing.XXXXXXXX")
trap 'rm -rf "$work"' EXIT
bundle="$work/identity.p12"
if [[ ${GITHUB_REF_TYPE:-} == tag ]]; then
    identity=autobrr
    if [[ -z ${BLABBRR__MACOS_SIGNING_P12:-} || -z ${BLABBRR__MACOS_SIGNING_PASSWORD:-} ]]; then
        echo "The release environment has no macOS signing certificate" >&2
        exit 1
    fi
    base64 --decode <<< "$BLABBRR__MACOS_SIGNING_P12" > "$bundle"
    bundle_password=$BLABBRR__MACOS_SIGNING_PASSWORD
else
    identity="blabbrr test build"
    bundle_password=$(/usr/bin/openssl rand -hex 24)
    cat > "$work/certificate.cnf" <<EOF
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
EOF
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
identities=$(security find-identity -p codesigning "$keychain")
if ! grep -Fq "\"$identity\"" <<< "$identities"; then
    echo "The signing keychain has no identity named $identity" >&2
    exit 1
fi
echo "BLABBRR__SIGN_IDENTITY=$identity" >> "$GITHUB_ENV"
