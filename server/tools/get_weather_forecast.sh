#!/bin/sh
# Weather at the cabin from Open-Meteo (no API key). Input on stdin, already
# validated against the manifest:
#   {"when":"now"}                                 current conditions
#   {"when":"tomorrow","from_hour":18,"to_hour":24}  one day by the hour
#   {"when":"overview","days":7}                   one line per day
#   {"when":"weekend"}, "this_week", "next_week"    the same for those days
# "when" is also "today", a weekday (the next one after today) or YYYY-MM-DD.
# The day is looked up here, in the dates the API returns, because the model
# is unreliable at calendar arithmetic. Needs curl and jq.
set -eu

: "${WEATHER_LAT:?WEATHER_LAT is not set}"
: "${WEATHER_LON:?WEATHER_LON is not set}"

# Coordinates come from the server configuration, not from the model; still
# accept only decimal numbers before putting them into a URL.
for v in "$WEATHER_LAT" "$WEATHER_LON"; do
    case "$v" in '' | *[!0-9.-]*) echo "invalid coordinates" >&2; exit 1 ;; esac
done

# WEATHER_URL is only set in tests.
base="${WEATHER_URL:-https://api.open-meteo.com/v1/forecast}"
case "$base" in
    https://* | http://127.0.0.1:*) ;;
    *) echo "WEATHER_URL must be https" >&2; exit 1 ;;
esac

input=$(cat)

url="$base?latitude=$WEATHER_LAT&longitude=$WEATHER_LON"
url="$url&current=temperature_2m,apparent_temperature,weather_code,wind_speed_10m,precipitation"
url="$url&hourly=temperature_2m,weather_code,precipitation,precipitation_probability,snowfall,wind_speed_10m"
url="$url&daily=weather_code,temperature_2m_max,temperature_2m_min,precipitation_sum,snowfall_sum,wind_speed_10m_max"
url="$url&timezone=Europe%2FPrague&forecast_days=16"

data=$(curl -fsS --max-time 8 "$url") || { echo "předpověď se nepodařilo stáhnout" >&2; exit 1; }

# Hours are short lines of text rather than objects: a third of the tokens, and
# the model gets words instead of WMO codes. Precipitation in the API is the sum
# of the PRECEDING hour, so the hour starting at 14:00 takes the value of 15:00.
# shellcheck disable=SC2016 # a jq program
printf '%s' "$data" | jq -c --argjson in "$input" '
  def wmo:
    {"0":"jasno","1":"skoro jasno","2":"polojasno","3":"zataženo","45":"mlha","48":"mrznoucí mlha",
     "51":"slabé mrholení","53":"mrholení","55":"silné mrholení","56":"mrznoucí mrholení","57":"silné mrznoucí mrholení",
     "61":"slabý déšť","63":"déšť","65":"silný déšť","66":"mrznoucí déšť","67":"silný mrznoucí déšť",
     "71":"slabé sněžení","73":"sněžení","75":"husté sněžení","77":"sněhová zrna",
     "80":"slabé přeháňky","81":"přeháňky","82":"prudké přeháňky","85":"sněhové přeháňky","86":"husté sněhové přeháňky",
     "95":"bouřka","96":"bouřka s kroupami","99":"silná bouřka s kroupami"}[tostring] // "neznámé";
  def weekday: strptime("%Y-%m-%d") | mktime | gmtime | .[6];  # 0 = Sunday
  def dayname: ["neděle","pondělí","úterý","středa","čtvrtek","pátek","sobota"][weekday];
  def wet($mm; $snow): if ($snow // 0) > 0 then "sníh \($snow) cm" elif ($mm // 0) > 0 then "srážky \($mm) mm" else empty end;
  def summary($i): .daily as $d | {
      den: "\($d.time[$i] | dayname) \($d.time[$i])\(if $i == 0 then " (dnes)" elif $i == 1 then " (zítra)" else "" end)",
      souhrn: ([($d.weather_code[$i] | wmo),
                "\($d.temperature_2m_min[$i] | round) až \($d.temperature_2m_max[$i] | round) °C",
                wet($d.precipitation_sum[$i]; $d.snowfall_sum[$i]),
                "vítr až \($d.wind_speed_10m_max[$i] | round) km/h"] | join(", "))};
  def hour($i): .hourly as $h | [
      "\($h.time[$i][11:16]) \($h.temperature_2m[$i] | round) °C",
      ($h.weather_code[$i] | wmo),
      wet($h.precipitation[$i + 1]; $h.snowfall[$i + 1]),
      (($h.precipitation_probability[$i + 1] // 0) | if . >= 20 then "pravděpodobnost srážek \(.) %" else empty end),
      "vítr \($h.wind_speed_10m[$i] | round) km/h"] | join(", ");

  $in.when as $when
  | .daily.time as $dates
  | if $when == "now" then
      {ted: .current.time[11:16], teplota_c: (.current.temperature_2m | round),
       pocitova_c: (.current.apparent_temperature | round), pocasi: (.current.weather_code | wmo),
       srazky_mm: .current.precipitation, vitr_kmh: (.current.wind_speed_10m | round)}
    elif $when | IN("overview", "weekend", "this_week", "next_week") then
      . as $all
      | (($dates[0] | weekday) | if . == 0 then 7 else . end) as $today  # 1 = Monday, 7 = Sunday
      | (if $when == "overview" then [0, ($in.days // 7)]
         elif $when == "this_week" then [0, 8 - $today]
         elif $when == "next_week" then [8 - $today, 15 - $today]
         else [([6 - $today, 0] | max), 8 - $today] end) as [$a, $b]
      | {dny: [range($a; [$b, ($dates | length)] | min) as $i | $all | summary($i)]}
    else
      (if $when == "today" then 0 elif $when == "tomorrow" then 1
       elif $when | test("^[0-9]{4}-[0-9]{2}-[0-9]{2}$") then
         ($dates | index($when)) // error("na \($when) předpověď není, je jen od \($dates[0]) do \($dates[-1]); řekni to uživateli")
       else
         ({sunday:0, monday:1, tuesday:2, wednesday:3, thursday:4, friday:5, saturday:6}[$when]
          // error("neplatné when; když není jasné, na kdy předpověď je, zeptej se uživatele")) as $wd
         | first(range(1; 8) | select(($dates[.] | weekday) == $wd))
       end) as $i
      | ($in.from_hour // 0) as $from | ($in.to_hour // 24) as $to
      | if $from >= $to then error("from_hour musí být menší než to_hour") else . end
      | .current.time[:13] as $now
      | . as $all
      | [range(0; .hourly.time | length)
         | select(($all.hourly.time[.]) as $t
             | $t[:10] == $dates[$i] and ($t[11:13] | tonumber) >= $from and ($t[11:13] | tonumber) < $to
               and $t[:13] >= $now)] as $idx
      | if $idx == [] then error("tahle část dneška už uplynula; zeptej se, na kdy uživatel předpověď chce") else . end
      | ($all | summary($i)) + {hodiny: [$idx[] as $k | $all | hour($k)]}
    end'
