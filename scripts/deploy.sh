#!/usr/bin/env bash
# Deploy the voice server to production (s10). The image is built here and
# copied over SSH, so the server needs neither the sources nor Go. The
# container listens on 127.0.0.1 only; nginx terminates TLS in front of it
# (deploy/krabicka.radiovadilna.cz.conf).
#
#   scripts/deploy.sh            build, upload, restart, health check
#
# Secrets: secrets/server.env (API keys) and DEVICE_TOKEN from
# secrets/device.env are written to ~/voice-server on the host with mode 600.
# Recordings are not kept in production (no RECORD_DIR).
set -euo pipefail

host="${DEPLOY_HOST:-s10}"
name=voice-server
port=8090

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
# shellcheck source=scripts/envfile.sh
. "$root/scripts/envfile.sh"

server_env="$root/secrets/server.env"
[ -f "$server_env" ] || { echo "missing $server_env" >&2; exit 1; }
token="$(envfile_get "$root/secrets/device.env" DEVICE_TOKEN)"
[ -n "$token" ] || { echo "no DEVICE_TOKEN in secrets/device.env" >&2; exit 1; }

version="$(git -C "$root" describe --always --dirty)"
image="$name:$version"

echo "building $image"
docker build -q --network host -t "$image" "$root/server" >/dev/null

echo "uploading to $host"
docker save "$image" | gzip | ssh "$host" docker load -q

# Secrets go over the SSH channel on stdin, never on a command line.
# shellcheck disable=SC2029 # $name is meant to expand here, it is not a secret
ssh "$host" "umask 077 && mkdir -p ~/$name && cat > ~/$name/server.env" < "$server_env"
# shellcheck disable=SC2029
printf 'VOICE_TOKEN=%s\nLOG_FORMAT=text\nTZ=Europe/Prague\n' "$token" |
    ssh "$host" "umask 077 && cat > ~/$name/runtime.env"

echo "restarting $name"
ssh "$host" bash -s -- "$name" "$image" "$port" <<'REMOTE'
set -euo pipefail
name=$1 image=$2 port=$3
docker rm -f "$name" >/dev/null 2>&1 || true
docker run -d --name "$name" --restart unless-stopped \
    -p "127.0.0.1:$port:8090" \
    --env-file ~/"$name"/server.env --env-file ~/"$name"/runtime.env \
    --log-opt max-size=10m --log-opt max-file=3 \
    "$image" >/dev/null
for _ in $(seq 20); do
    if [ "$(curl -s "http://127.0.0.1:$port/health")" = ok ]; then
        echo "healthy: $image"
        # Keep the previous image for a rollback, drop older ones.
        docker images --format '{{.Repository}}:{{.Tag}}' "$name" | grep -vxF "$image" |
            tail -n +2 | xargs -r docker rmi -f >/dev/null
        exit 0
    fi
    sleep 1
done
docker logs --tail 30 "$name" >&2
echo "health check failed" >&2
exit 1
REMOTE
