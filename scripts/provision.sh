#!/usr/bin/env bash
# Write the device configuration (Wi-Fi, server URI, device id, token) into the
# NVS partition of a connected board. The application firmware is not touched.
#
#   scripts/provision.sh [-p /dev/ttyUSB0] [-f secrets/device.env]
#
# Secrets are passed to the ESP-IDF container through a private temp file and
# the generated NVS image is deleted afterwards.
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
# shellcheck source=scripts/envfile.sh
. "$root/scripts/envfile.sh"

port=/dev/ttyUSB0
file="$root/secrets/device.env"
while getopts "p:f:" opt; do
    case "$opt" in
        p) port="$OPTARG" ;;
        f) file="$OPTARG" ;;
        *) echo "usage: $0 [-p PORT] [-f ENV_FILE]" >&2; exit 2 ;;
    esac
done

if [ ! -f "$file" ]; then
    echo "missing $file; start from secrets/device.env.example" >&2
    exit 1
fi

# NVS partition from firmware/partitions.csv
NVS_OFFSET=0x9000
NVS_SIZE=0x4000

ssid="$(envfile_get "$file" WIFI_SSID)"
password="$(envfile_get "$file" WIFI_PASSWORD)"
uri="$(envfile_get "$file" SERVER_URI)"
device="$(envfile_get "$file" DEVICE_ID)"
token="$(envfile_get "$file" DEVICE_TOKEN)"

fail() { echo "error: $*" >&2; exit 1; }
if [ -z "$ssid" ] || [ "${#ssid}" -gt 32 ]; then fail "WIFI_SSID must be 1-32 characters"; fi
[ "${#password}" -eq 0 ] || { [ "${#password}" -ge 8 ] && [ "${#password}" -le 64 ]; } \
    || fail "WIFI_PASSWORD must be empty or 8-64 characters"
if ! [[ "$uri" =~ ^wss?://[^/]+/ ]] || [ "${#uri}" -ge 128 ]; then fail "SERVER_URI must be ws(s)://host[:port]/path"; fi
[[ "$device" =~ ^[A-Za-z0-9_-]{1,32}$ ]] || fail "DEVICE_ID: 1-32 of [A-Za-z0-9_-]"

if [ -z "$token" ]; then
    token="$(openssl rand -hex 16)"
    sed -i "s/^DEVICE_TOKEN=.*/DEVICE_TOKEN=$token/" "$file"
    echo "generated a new DEVICE_TOKEN in $file"
fi
[[ "$token" =~ ^[0-9a-f]{32,64}$ ]] || fail "DEVICE_TOKEN must be 32-64 lowercase hex characters"

# Private working directory inside the project (bind-mounted into the container).
flag="${XDG_RUNTIME_DIR:-/tmp}/esp-serial-$(basename "$port").pause"
mkdir -p "$root/firmware/build"
work="$(mktemp -d "$root/firmware/build/provision.XXXXXX")"
chmod 700 "$work"
trap 'rm -rf "$work"; rm -f "$flag"' EXIT

python3 - "$work/nvs.csv" "$ssid" "$password" "$uri" "$device" "$token" <<'EOF'
import csv, sys
path, ssid, password, uri, device, token = sys.argv[1:]
with open(path, "w", newline="") as f:
    w = csv.writer(f)
    w.writerow(["key", "type", "encoding", "value"])
    w.writerow(["vt", "namespace", "", ""])
    for key, value in [("wifi_ssid", ssid), ("wifi_pass", password), ("server_uri", uri),
                       ("device_id", device), ("token", token)]:
        w.writerow([key, "data", "string", value])
EOF

# Pause scripts/monitor.py while the port is in use.
touch "$flag"
sleep 0.3

rel="${work#"$root"/}"
docker run --rm -v "$root:/project" -w "/project/$rel" -u "$(id -u):$(id -g)" -e HOME=/tmp \
    --device "$port" "${IDF_IMAGE:-espressif/idf:v6.0.3}" bash -c "
        set -e
        python -m esp_idf_nvs_partition_gen generate nvs.csv nvs.bin $NVS_SIZE >/dev/null
        python -m esptool --chip esp32 -p $port write-flash $NVS_OFFSET nvs.bin
    " 2>&1 | grep -E 'Wrote|Hash of data|rror' || true

echo "provisioned '$device' -> $uri (Wi-Fi '$ssid')"
