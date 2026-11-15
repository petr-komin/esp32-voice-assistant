#!/bin/sh
# Heating schedule for today and tomorrow (GET /?api=state).
set -eu
# shellcheck source=heating_api.sh source-path=SCRIPTDIR
. ./heating_api.sh
heating_api state | jq -c "$heating_summary"
