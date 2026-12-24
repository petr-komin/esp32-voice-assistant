#!/bin/sh
# Return hours [from_hour, to_hour) of today or tomorrow to the default
# schedule (POST /?api=set with null for each hour). Input:
#   {"day":"today","from_hour":6,"to_hour":18}
set -eu
# shellcheck source=heating_api.sh source-path=SCRIPTDIR
. ./heating_api.sh

range=$(heating_range "$(cat)")
body=$(printf '%s' "$range" | jq -c \
    '{day, hours: ([range(.from; .to) | {key: tostring, value: null}] | from_entries)}')

heating_api set "$body" | jq -c --argjson r "$range" "
  {zprava: .message,
   vraceno_na_vychozi: {od: \"\(\$r.from):00\", \"do\": \"\(\$r.to):00\"},
   stav: (.state | $heating_summary)}"
