#!/bin/sh
# Set the target temperature for hours [from_hour, to_hour) of today or
# tomorrow (POST /?api=set). Input, already validated against the manifest:
#   {"day":"today","from_hour":16,"to_hour":22,"temperature":20}
# Hours of today that are already over are skipped (see heating_range).
set -eu
# shellcheck source=heating_api.sh source-path=SCRIPTDIR
. ./heating_api.sh

# Allowed target temperatures. Checked here, not in the manifest schema: a
# limit the model can see, it quietly clamps to ("35" became 30) instead of
# telling the user that the request is out of range.
MIN_C=0
MAX_C=30

input=$(cat)
printf '%s' "$input" | jq -e --argjson min "$MIN_C" --argjson max "$MAX_C" '
  if .temperature < $min or .temperature > $max then
    error("teplotu \(.temperature) °C nastavit nelze, povolený rozsah je \($min) až \($max) °C; nic se nezměnilo")
  else true end' >/dev/null

range=$(heating_range "$input")
temp=$(printf '%s' "$input" | jq '.temperature')
body=$(printf '%s' "$range" | jq -c --argjson t "$temp" \
    '{day, hours: ([range(.from; .to) | {key: tostring, value: $t}] | from_entries)}')

heating_api set "$body" | jq -c --argjson r "$range" --argjson t "$temp" "
  {zprava: .message,
   nastaveno: {od: \"\(\$r.from):00\", \"do\": \"\(\$r.to):00\", zadana_c: \$t},
   poznamka: (if \$r.skipped_to then \"hodiny před \(\$r.skipped_to):00 už dnes uplynuly, nastaveno až od \(\$r.skipped_to):00\" else null end),
   stav: (.state | $heating_summary)}
  | if .poznamka == null then del(.poznamka) else . end"
