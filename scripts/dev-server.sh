#!/usr/bin/env bash
# Build and run the voice server for development, reachable from the LAN at
# the host and port in SERVER_URI of secrets/device.env, with the same token
# the device was provisioned with. Recordings are saved to server/recordings/.
#
#   scripts/dev-server.sh
set -euo pipefail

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

docker build -q -t voice-server:dev "$root/server" >/dev/null
mkdir -p "$root/server/recordings"

echo "voice server on ws://$host:$port/voice (recordings in server/recordings/)"
exec docker run --rm --name voice-server-dev \
    -p "$host:$port:8090" \
    --user "$(id -u):$(id -g)" \
    --env-file <(printf 'VOICE_TOKEN=%s\nRECORD_DIR=/recordings\n' "$token") \
    -v "$root/server/recordings:/recordings" \
    voice-server:dev
