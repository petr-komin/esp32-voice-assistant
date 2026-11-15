# shellcheck shell=sh
# Shared by the heating tools. heating_api ACTION [JSON]: GET when no body,
# POST otherwise; prints the response body, or the server's message on stderr
# with a non-zero exit. The API key goes to curl on stdin, never on the
# command line, so it does not show in the process list.

: "${HEATING_URL:?HEATING_URL is not set}"
: "${HEATING_API_KEY:?HEATING_API_KEY is not set}"
case "$HEATING_URL" in
    https://* | http://127.0.0.1[:/]* | http://localhost[:/]*) ;;
    *) echo "HEATING_URL must be https" >&2; exit 1 ;;
esac

heating_api() {
    url="${HEATING_URL%/}/?api=$1"
    out=$(mktemp)
    if [ $# -ge 2 ]; then
        code=$(printf 'Authorization: Bearer %s\n' "$HEATING_API_KEY" |
            curl -sS --max-time 8 -o "$out" -w '%{http_code}' -H @- \
                -H 'Content-Type: application/json' --data-binary "$2" "$url") || code=000
    else
        code=$(printf 'Authorization: Bearer %s\n' "$HEATING_API_KEY" |
            curl -sS --max-time 8 -o "$out" -w '%{http_code}' -H @- "$url") || code=000
    fi
    if [ "$code" != 200 ]; then
        msg=$(jq -r '.message // empty' "$out" 2>/dev/null || true)
        rm -f "$out"
        echo "heating API: HTTP $code${msg:+: $msg}" >&2
        return 1
    fi
    cat "$out"
    rm -f "$out"
}

# Compact view of the state for the model. A 24-item array invites
# off-by-one reading, so the plan is a map "H:00" -> target temperature and
# the current target is spelled out; 0 (no heating) is given as words, or
# the model reads it out as "zero degrees".
# shellcheck disable=SC2034,SC2016 # a jq program, used by the scripts that source this file
heating_summary='
  def target: if . == 0 then "netopí se" else . end;
  {
      ted_hodina: .currentHour,
      ted_zadana_c: (.days[0].plan[.currentHour] | target),
      dny: [.days[] | {
        den: (if .day == "today" then "dnes" else "zitra" end),
        datum: .date,
        po_hodinach: (.plan | to_entries | map({key: "\(.key):00", value: (.value | target)}) | from_entries),
        upravene_hodiny: (.overrides | keys | map(tonumber) | sort)
      }]
    }'
