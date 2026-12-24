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

# heating_range INPUT: the hours a tool will change, as JSON
# {"day", "from", "to", "skipped_to"}. INPUT is the tool's validated arguments
# ({"day", "from_hour", "to_hour"}). Hours of today that are already over are
# left out (skipped_to is then the first hour kept, otherwise null): the model
# reads "od šesti do devíti" said at noon as 6-9, which changes nothing. When
# the whole range is over, nothing is sent and the error tells the model to
# ask whether the user meant the evening or tomorrow.
heating_range() {
    state=$(heating_api state) || return 1
    now=$(printf '%s' "$state" | jq '.currentHour')
    printf '%s' "$1" | jq -c --argjson now "$now" '
      if .from_hour >= .to_hour then error("from_hour must be before to_hour") else . end
      | (if .day == "today" and .from_hour < $now then $now else .from_hour end) as $from
      | if $from >= .to_hour then
          error("úsek od \(.from_hour):00 do \(.to_hour):00 dnes už uplynul (teď je \($now):00), nic se nezměnilo. Nic nedomýšlej a zeptej se uživatele, jestli myslel odpoledne nebo večer (o dvanáct hodin později), nebo zítřek.")
        else . end
      | {day, from: $from, to: .to_hour, skipped_to: (if $from > .from_hour then $from else null end)}'
}

# Compact view of the state for the model. The plan is given as segments with
# an explicit start and end ("od 13:00 do 14:00: 30"): from a per-hour list
# ("13:00": 30) the model kept reading the hour as the end of the slot and
# shifted every answer by an hour. Equal neighbouring hours are merged, and
# 0 (no heating) is given as words, or the model reads it out as "zero degrees".
# Each segment says whether it differs from the default schedule (upraveno):
# without that the model told the user "the rest is back to default" while an
# earlier change was still in place.
# shellcheck disable=SC2034,SC2016 # a jq program, used by the scripts that source this file
heating_summary='
  def target: if . == 0 then "netopí se" else . end;
  def runs($ov):
    . as $p
    | reduce range(0; length) as $h ([];
        ($ov | has($h | tostring)) as $m
        | if length > 0 and .[-1].value == $p[$h] and .[-1].mod == $m then .[-1].to = $h + 1
          else . + [{from: $h, to: ($h + 1), value: $p[$h], mod: $m}] end);
  def show: {od: "\(.from):00", "do": "\(.to):00", zadana_c: (.value | target), upraveno: .mod};
  .currentHour as $now
  | (.days[0].plan | runs({}) | map(select(.from <= $now and $now < .to)) | first) as $cur
  | {
      ted_hodina: $now,
      ted_zadana_c: ($cur.value | target),
      ted_plati_do: "\($cur.to):00",
      dny: [.days[] | .overrides as $ov | {
        den: (if .day == "today" then "dnes" else "zitra" end),
        datum: .date,
        useky: [.plan | runs($ov)[] | show]
      }]
    }'
