#!/bin/sh
# Current readings of our own sensors. The source returns
#   {"t1":{"t1":4.2,"bat":4.13,"created_at":"2026-11-15 17:35:26.62"},
#    "chata":{"t1":15.4,"rele":1,"rssi":-70,"created_at":"..."},
#    "dum":{"p":0,"t":23.8,"rssi":-85}}
# and this script gives the values names the model can understand, adds the
# age of each reading and marks readings older than STALE_MIN minutes.
# created_at is local time (TZ, Europe/Prague). Needs curl and jq.
set -eu

: "${SENSORS_URL:?SENSORS_URL is not set}"
case "$SENSORS_URL" in https://*) ;; *) echo "SENSORS_URL must be https" >&2; exit 1 ;; esac

curl -fsS --max-time 8 --proto =https "$SENSORS_URL" | jq -c --argjson stale 30 '
  # Minutes since a local "YYYY-MM-DD HH:MM:SS[.ffffff]" timestamp, or null.
  def age_min:
    if type == "string" then
      (try (sub("\\..*$"; "") | strptime("%Y-%m-%d %H:%M:%S") | mktime) catch null) as $t
      | if $t == null then null else (((now | localtime | mktime) - $t) / 60 | floor) end
    else null end;
  def measured(ts):
    (ts | age_min) as $a
    | {mereno: (if $a != null then ts[11:16] else null end), stari_min: $a}
      + (if $a != null and $a > $stale then {zastarale: true} else {} end);
  def compact: with_entries(select(.value != null));
  {
    dvur: ({
      teplota_c: .t1.t1,
      baterie_cidla_v: (if .t1.bat then (.t1.bat * 100 | round / 100) else null end)
    } + measured(.t1.created_at) | compact),
    chata: ({
      teplota_c: .chata.t1,
      # Relay of the cabin thermostat: 1 = the heating is running right now.
      topeni_prave_hreje: (if .chata.rele == null then null else .chata.rele == 1 end),
      wifi_rssi_dbm: .chata.rssi
    } + measured(.chata.created_at) | compact),
    dum: ({
      teplota_policka_c: .dum.t,
      wifi_rssi_dbm: .dum.rssi
    } + measured(.dum.created_at) | compact)
  }'
