#!/bin/sh
# Drop all of a day's changes (POST /?api=reset). Input: {"day":"today"}.
set -eu
# shellcheck source=heating_api.sh source-path=SCRIPTDIR
. ./heating_api.sh
heating_api reset "$(jq -c '{day}')" | jq -c "{zprava: .message, stav: (.state | $heating_summary)}"
