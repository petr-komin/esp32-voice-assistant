#!/usr/bin/env bash
# Ask the voice agent one question: the answer is printed and spoken.
#
#   scripts/ask.sh "Jaké bude zítra počasí?"
#   scripts/ask.sh -v Kolik bude stupňů v sobotu     # also log tool calls
#   scripts/ask.sh --text Bude pršet                  # text only
set -euo pipefail

pre=() flags=()
while [ $# -gt 0 ]; do
    case "$1" in
        --text) pre=(--text) ;;
        -v) flags+=(-v) ;;
        *) break ;;
    esac
    shift
done
[ $# -gt 0 ] || { echo "usage: $0 [--text] [-v] text..." >&2; exit 2; }

exec "$(dirname "${BASH_SOURCE[0]}")/chat.sh" "${pre[@]}" "${flags[@]}" -q "$*"
