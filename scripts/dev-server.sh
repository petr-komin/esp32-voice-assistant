#!/usr/bin/env bash
# Build and run the voice server for development, reachable from the LAN at
# the host and port in SERVER_URI of secrets/device.env, with the same token
# the device was provisioned with. Recordings are saved to server/recordings/.
# With secrets/server.env (xAI key, model, tools) the device gets spoken answers
# from the agent; without it the server echoes the recording back.
#
#   scripts/dev-server.sh           agent answers (needs secrets/server.env)
#   scripts/dev-server.sh --echo    send every recording back unchanged and
#                                   log its transcript (if server.env has a key)
set -euo pipefail

echo_mode=0
if [ "${1:-}" = "--echo" ]; then echo_mode=1; fi

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
# shellcheck source=scripts/envfile.sh
. "$root/scripts/envfile.sh"
file="$root/secrets/device.env"

uri="$(envfile_get "$file" SERVER_URI)"
token="$(envfile_get "$file" DEVICE_TOKEN)"
[ -n "$token" ] || { echo "no DEVICE_TOKEN in $file; run scripts/provision.sh first" >&2; exit 1; }

# ws://HOST:PORT/path -> bind to exactly that address, not to every interface.
hostport="${uri#*://}"
hostport="${hostport%%/*}"
host="${hostport%:*}"
port="${hostport##*:}"
[ "$port" != "$hostport" ] || port=80

# Docker bridges default to MTU 1500, but this host routes through a WireGuard
# tunnel (MTU 1420) and large TLS packets to the xAI API get lost. The build
# uses the host network; the server runs on its own bridge with MTU 1420, so
# its port is still published to exactly the address from SERVER_URI.
net=voice-dev
docker network inspect "$net" >/dev/null 2>&1 \
    || docker network create -o com.docker.network.driver.mtu=1420 "$net" >/dev/null
docker build -q --network host -t voice-server:dev "$root/server" >/dev/null
mkdir -p "$root/server/recordings"

args=(--rm --name voice-server-dev --network "$net" -p "$host:$port:8090"
    --user "$(id -u):$(id -g)"
    -v "$root/server/recordings:/recordings"
    -v "$root/server/tools:/tools:ro")
server_env="$root/secrets/server.env"
if [ -f "$server_env" ]; then
    args+=(--env-file "$server_env")
else
    echo "no $server_env: echo mode without transcripts" >&2
fi
[ "$echo_mode" = 0 ] || args+=(-e ECHO=1)

echo "voice server on ws://$host:$port/voice (recordings in server/recordings/)"
exec docker run "${args[@]}" \
    --env-file <(printf 'VOICE_TOKEN=%s\nRECORD_DIR=/recordings\nLOG_FORMAT=text\nTZ=%s\n' "$token" "${TZ:-Europe/Prague}") \
    voice-server:dev
