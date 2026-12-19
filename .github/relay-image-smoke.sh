#!/usr/bin/env bash
set -euo pipefail

image=${1:?usage: relay-image-smoke.sh IMAGE}
curl_image=curlimages/curl:8.24.0@sha256:7e4453d5b75226300a567e6b7b865d8c0da503d1550bbf5cd57849d69c8d9d4c
work=$(mktemp -d)
relay=
cleanup() {
	if [[ -n $relay ]]; then docker rm -f "$relay" >/dev/null; fi
	rm -rf "$work"
}
trap cleanup EXIT

user=$(docker image inspect --format '{{.Config.User}}' "$image")
[[ $user == 65532:65532 ]] || { echo "image runs as '$user', want 65532:65532" >&2; exit 1; }

uid=$(id -u)
gid=$(id -g)
mkdir -m 0700 "$work/keys"
openssl genpkey -algorithm EC -pkeyopt ec_paramgen_curve:P-256 -out "$work/keys/apns.p8" 2>/dev/null
openssl genpkey -algorithm RSA -pkeyopt rsa_keygen_bits:2048 -out "$work/rsa.pem" 2>/dev/null
jq -n --rawfile key "$work/rsa.pem" \
	'{project_id: "smoke-project", client_email: "relay@smoke-project.example.invalid", private_key: $key}' \
	>"$work/keys/fcm.json"
chmod 0400 "$work/keys/apns.p8" "$work/keys/fcm.json"
public_key=$(openssl ecparam -name prime256v1 -genkey -noout 2>/dev/null |
	openssl ec -pubout -outform DER 2>/dev/null | tail -c 65 |
	openssl base64 -A | tr '+/' '-_' | tr -d '=')

relay=$(docker run -d --user "$uid:$gid" --read-only --cap-drop=ALL --security-opt=no-new-privileges \
	--tmpfs "/data:uid=$uid,gid=$gid,mode=0700" -v "$work/keys:/keys:ro" \
	-e RELAY_DATABASE=/data/relay.sqlite -e RELAY_PROXY=127.0.0.1 \
	-e RELAY_APNS_KEY=/keys/apns.p8 -e RELAY_APNS_KEY_ID=SMOKE00001 -e RELAY_APNS_TEAM=SMOKE00001 \
	-e RELAY_APNS_TOPIC=org.example.smoke -e RELAY_FCM_KEY=/keys/fcm.json "$image")

request() {
	docker run --rm --network "container:$relay" "$curl_image" -sS --retry 10 --retry-connrefused --retry-delay 1 \
		-H 'X-Real-IP: 192.0.2.1' -w '\n%{http_code}' "$@"
}

health=$(request http://127.0.0.1:8787/health) || { docker logs "$relay" >&2; exit 1; }
[[ ${health##*$'\n'} == 200 ]] || { echo "health answered ${health##*$'\n'}" >&2; exit 1; }
jq -e '.apple.failed == false and .google.failed == false' <<<"${health%$'\n'*}" >/dev/null

registration=$(request -X POST -H 'Content-Type: application/json' \
	--data "{\"platform\":\"google\",\"token\":\"smoke-token\",\"publicKey\":\"$public_key\"}" \
	http://127.0.0.1:8787/v1/devices)
[[ ${registration##*$'\n'} == 201 ]] || { echo "registration answered ${registration##*$'\n'}" >&2; exit 1; }
jq -e '.endpoint | startswith("https://push.blabbrr.app/v1/push/")' <<<"${registration%$'\n'*}" >/dev/null

echo "relay image ok: runs as $user, healthy, registers a phone at push.blabbrr.app"
