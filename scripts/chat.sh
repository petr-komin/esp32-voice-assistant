#!/usr/bin/env bash
# Console for the voice agent: type what you would say to the device; the
# answer is printed and spoken through this computer's speakers (xAI TTS,
# PulseAudio/PipeWire). Uses secrets/server.env (keys, model, voice, tools).
#
#   scripts/chat.sh                  interactive, spoken answers
#   scripts/chat.sh --text           text only
#   scripts/chat.sh -v               also log tool calls
#   scripts/chat.sh -save /out ...   also save answers as WAV (path inside the container)
#   scripts/chat.sh -q "Jaké bude zítra počasí?"
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
env_file="$root/secrets/server.env"
[ -f "$env_file" ] || { echo "missing $env_file (copy secrets/server.env.example)" >&2; exit 1; }

speak=1
if [ "${1:-}" = "--text" ]; then speak=0; shift; fi

# Host networking: Docker bridges use MTU 1500, but this host routes through a
# WireGuard tunnel (MTU 1420) and large TLS packets from a bridge get lost.
docker build -q --network host -f "$root/server/Dockerfile.agent" -t voice-agent:dev "$root/server" >/dev/null

args=(--rm --network host --env-file "$env_file" -v "$root/server/tools:/tools:ro")
[ -t 0 ] && args+=(-it)

flags=()
pulse="${XDG_RUNTIME_DIR:-/run/user/$(id -u)}/pulse/native"
if [ "$speak" = 1 ]; then
    if [ -S "$pulse" ]; then
        # Same uid as the desktop session, so the audio server accepts us.
        args+=(--user "$(id -u):$(id -g)" -e HOME=/tmp
            -v "$pulse:/run/pulse/native" -e PULSE_SERVER=unix:/run/pulse/native)
        flags+=(-speak)
    else
        echo "no PulseAudio/PipeWire socket at $pulse; answers will be text only" >&2
    fi
fi

exec docker run "${args[@]}" voice-agent:dev "${flags[@]}" "$@"
