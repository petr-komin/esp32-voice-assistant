#!/bin/sh
# Weather forecast from Open-Meteo (no API key). Input: {"days": N} on stdin.
# Output: compact JSON from the API. Needs curl.
set -eu

: "${WEATHER_LAT:?WEATHER_LAT is not set}"
: "${WEATHER_LON:?WEATHER_LON is not set}"

days=$(sed -n 's/.*"days":\([0-9]*\).*/\1/p')
days=${days:-3}
case "$days" in [1-7]) ;; *) days=3 ;; esac

# Coordinates come from the server configuration, not from the model; still
# accept only decimal numbers before putting them into a URL.
for v in "$WEATHER_LAT" "$WEATHER_LON"; do
    case "$v" in '' | *[!0-9.-]*) echo "invalid coordinates" >&2; exit 1 ;; esac
done

url="https://api.open-meteo.com/v1/forecast?latitude=$WEATHER_LAT&longitude=$WEATHER_LON"
url="$url&current=temperature_2m,weather_code,wind_speed_10m,precipitation"
url="$url&daily=weather_code,temperature_2m_max,temperature_2m_min,precipitation_sum,wind_speed_10m_max"
url="$url&timezone=Europe%2FPrague&forecast_days=$days"

exec curl -fsS --max-time 8 --proto =https "$url"
