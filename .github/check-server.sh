#!/bin/sh
set -eu

package=${1:?usage: check-server.sh PACKAGE VERSION}
version=${2:?usage: check-server.sh PACKAGE VERSION}
work=$(mktemp -d)
server=
cleanup() {
    status=$?
    [ -z "$server" ] || kill "$server" 2>/dev/null || true
    [ -z "$server" ] || wait "$server" 2>/dev/null || true
    [ "$status" = 0 ] || cat "$work/log" >&2 || true
    rm -rf "$work"
}
trap cleanup EXIT

graceful=true
binary=./blabbrr
case "$package" in
    *.tar.gz) tar -xzf "$package" -C "$work" ;;
    *.zip)
        if command -v cygpath >/dev/null; then
            MSYS2_ARG_CONV_EXCL='*' "$(cygpath -S)/tar.exe" -xf "$(cygpath -w "$package")" -C "$(cygpath -w "$work")"
        else
            unzip -q "$package" -d "$work"
        fi
        binary=./blabbrr.exe
        graceful=false
        ;;
    *) cp "$package" "$work/blabbrr"; chmod +x "$work/blabbrr" ;;
esac
cd "$work"
: > log
test "$("$binary" --version | tr -d '\r')" = "blabbrr version $version"

port=$((20000 + $$ % 20000))
url="http://127.0.0.1:$port"
request() {
    curl -fsS --max-time 20 -b cookies -c cookies \
        -H 'X-Requested-With: check' -H 'Content-Type: application/json' "$@"
}
start() {
    "$binary" serve --listen "127.0.0.1:$port" --data-dir data >> log 2>&1 &
    server=$!
    tries=60
    until curl -fsS --max-time 5 -o index.html "$url/" 2>/dev/null; do
        tries=$((tries - 1))
        if [ "$tries" = 0 ] || ! kill -0 "$server" 2>/dev/null; then
            echo "The server did not start" >&2
            exit 1
        fi
        sleep 0.5
    done
}
stop() {
    kill "$server"
    code=0
    wait "$server" || code=$?
    server=
    if [ "$graceful" = true ] && [ "$code" != 0 ]; then
        echo "The server stopped with status $code" >&2
        exit 1
    fi
}

account='{"username":"smoke","password":"a disposable password"}'
start
script=$(grep -oE 'assets/[A-Za-z0-9_.-]+\.js' index.html | sed -n 1p)
test -n "$script"
curl -fsS --max-time 20 -o script.js "$url/$script"
test -s script.js
request "$url/api/auth/check-setup" | grep -Fq '"setupRequired":true'
request --data "$account" "$url/api/auth/setup" > /dev/null
request -X PUT --data '{"words":["kept-word"]}' "$url/api/mention-words" > /dev/null
stop

rm -f cookies
start
request "$url/api/auth/check-setup" | grep -Fq '"setupRequired":false'
request --data "$account" "$url/api/auth/login" > /dev/null
request "$url/api/mention-words" | grep -Fq '"kept-word"'
stop
echo "$(basename "$package") $version kept its data across a restart"
