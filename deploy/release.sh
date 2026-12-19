#!/bin/bash
set -euo pipefail
export PATH=/usr/local/bin:/usr/bin:/bin LC_ALL=C GIT_TERMINAL_PROMPT=0
umask 022

# Require 40 ASCII hex bytes, one newline and EOF. Read one extra byte to catch overflow.
revision=$(timeout 5 python3 -I -c '
import re, sys
line = sys.stdin.buffer.read(42)
if not re.fullmatch(rb"[0-9a-f]{40}\n", line):
    sys.exit(1)
print(line[:40].decode("ascii"))
') || {
    echo 'Expected one full lowercase revision.' >&2
    exit 1
}
exec </dev/null
cd /opt/seats
exec 9>deploy.lock
flock -w 600 9

compose() {
    REVISION="$1" docker compose -p seats --env-file /opt/seats/.env -f /opt/seats/compose.yaml "${@:2}"
}

check_main() {
    timeout -k 5s 60s git -C "$src" fetch -q --depth 1 --no-tags https://github.com/khoipn21/seats.git refs/heads/main
    if [[ $(git -C "$src" rev-parse --verify FETCH_HEAD) != "$revision" ]]; then
        echo 'Refusing a revision other than current main.' >&2
        exit 1
    fi
}

health() {
    curl -fsS --max-time 5 --retry 20 --retry-delay 1 --retry-max-time 30 --retry-all-errors "$1/healthz" |
        python3 -I -c '
import json, sys
result = json.load(sys.stdin)
sys.exit(result.get("status") != "ok" or result.get("revision") != sys.argv[1])
' "$2"
}

activate() {
    compose "$1" up -d --no-deps --no-build app
    health http://127.0.0.1:8234 "$1"
}

previous=
if [[ -f last-good ]]; then
    read -r previous <last-good
    [[ $previous =~ ^[0-9a-f]{40}$ ]]
    docker image inspect "seats:$previous" >/dev/null
fi

switching=false
cleanup() {
    local status=$?
    trap '' HUP INT TERM PIPE
    set +e
    if [[ $switching == true ]]; then
        if [[ -n $previous ]]; then
            echo "Release failed; restoring $previous." >&2
            activate "$previous"
        else
            echo 'First release failed; stopping the app.' >&2
            compose "$revision" stop app
        fi
    fi
    rm -rf -- "$src"
    exit "$status"
}

src=$(mktemp -d /tmp/seats.XXXXXXXX)
trap cleanup EXIT
trap 'exit 1' HUP INT TERM
git -C "$src" init -q
check_main
# A repeated delivery must not overwrite the image used for rollback.
if [[ $revision != "$previous" ]]; then
    git -C "$src" checkout -q --detach "$revision"
    timeout -k 15s 10m docker build -f "$src/Dockerfile" -t "seats:$revision" "$src"
fi
compose "$revision" up -d --wait --wait-timeout 90 db
check_main
# Recovery must still run if the runner closes the SSH output streams.
umask 077
exec >release.log 2>&1
switching=true
activate "$revision"
health https://seats.khoipn.com "$revision"
printf '%s\n' "$revision" >last-good.new
mv -f last-good.new last-good
switching=false
