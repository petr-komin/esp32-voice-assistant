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

# Compact view of the state for the model. The plan is given as segments with
# an explicit start and end ("od 13:00 do 14:00: 30"): from a per-hour list
# ("13:00": 30) the model kept reading the hour as the end of the slot and
# shifted every answer by an hour. Equal neighbouring hours are merged, and
# 0 (no heating) is given as words, or the model reads it out as "zero degrees".
# shellcheck disable=SC2034,SC2016 # a jq program, used by the scripts that source this file
heating_summary='
  def target: if . == 0 then "netopí se" else . end;
  def runs:
    . as $p
    | reduce range(0; length) as $h ([];
        if length > 0 and .[-1].value == $p[$h] then .[-1].to = $h + 1
        else . + [{from: $h, to: ($h + 1), value: $p[$h]}] end);
  def show: {od: "\(.from):00", "do": "\(.to):00", zadana_c: (.value | target)};
  .currentHour as $now
  | (.days[0].plan | runs | map(select(.from <= $now and $now < .to)) | first) as $cur
  | {
      ted_hodina: $now,
      ted_zadana_c: ($cur.value | target),
      ted_plati_do: "\($cur.to):00",
      dny: [.days[] | {
        den: (if .day == "today" then "dnes" else "zitra" end),
        datum: .date,
        useky: [.plan | runs[] | show],
        upravene_hodiny: (.overrides | keys | map(tonumber) | sort)
      }]
    }'
