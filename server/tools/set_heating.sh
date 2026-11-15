#!/bin/sh
# Set the target temperature for hours [from_hour, to_hour) of today or
# tomorrow (POST /?api=set). Input, already validated against the manifest:
#   {"day":"today","from_hour":16,"to_hour":22,"temperature":20}
set -eu
# shellcheck source=heating_api.sh source-path=SCRIPTDIR
. ./heating_api.sh

# Allowed target temperatures. Checked here, not in the manifest schema: a
# limit the model can see, it quietly clamps to ("35" became 30) instead of
# telling the user that the request is out of range.
MIN_C=0
MAX_C=30

body=$(jq -c --argjson min "$MIN_C" --argjson max "$MAX_C" '
  if .temperature < $min or .temperature > $max then
    error("teplotu \(.temperature) °C nastavit nelze, povolený rozsah je \($min) až \($max) °C; nic se nezměnilo")
  else . end
  | if .from_hour >= .to_hour then error("from_hour must be before to_hour") else . end
  | .temperature as $t
  | {day, hours: ([range(.from_hour; .to_hour) | {key: tostring, value: $t}] | from_entries)}
')

heating_api set "$body" | jq -c "{zprava: .message, stav: (.state | $heating_summary)}"
