package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// fakeWeather serves 16 days from Thursday 2026-12-24, 14:15. The temperature
// is the hour of the day, and it rains 1 mm in the hour before 16:00, the way
// Open-Meteo reports it: the sum of the preceding hour.
func fakeWeather(t *testing.T) *Registry {
	t.Helper()
	for _, bin := range []string{"sh", "curl", "jq"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Skipf("%s not installed", bin)
		}
	}
	start := time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC)
	hourly, daily := map[string][]any{}, map[string][]any{}
	add := func(m map[string][]any, kv ...any) {
		for i := 0; i < len(kv); i += 2 {
			k := kv[i].(string)
			m[k] = append(m[k], kv[i+1])
		}
	}
	for d := range 16 {
		day := start.AddDate(0, 0, d)
		add(daily, "time", day.Format("2006-01-02"), "weather_code", 61,
			"temperature_2m_max", 23.0, "temperature_2m_min", 0.0,
			"precipitation_sum", 1.0, "snowfall_sum", 0.0, "wind_speed_10m_max", 12.4)
		for h := range 24 {
			rain, prob := 0.0, 0
			if h == 16 {
				rain, prob = 1.0, 80
			}
			add(hourly, "time", fmt.Sprintf("%sT%02d:00", day.Format("2006-01-02"), h),
				"temperature_2m", float64(h), "weather_code", 3, "precipitation", rain,
				"precipitation_probability", prob, "snowfall", 0.0, "wind_speed_10m", 5.0)
		}
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"current": map[string]any{"time": "2026-12-24T14:15", "temperature_2m": -2.6,
				"apparent_temperature": -6.0, "weather_code": 71, "wind_speed_10m": 9.0, "precipitation": 0.1},
			"hourly": hourly, "daily": daily,
		})
	}))
	t.Cleanup(srv.Close)
	t.Setenv("WEATHER_URL", srv.URL)
	t.Setenv("WEATHER_LAT", "50.0")
	t.Setenv("WEATHER_LON", "15.0")
	r, err := Load("../../tools")
	if err != nil {
		t.Fatal(err)
	}
	return r
}

type forecast struct {
	Den    string
	Hodiny []string
	Dny    []struct{ Den, Souhrn string }
}

func TestWeatherPicksDayAndHours(t *testing.T) {
	r := fakeWeather(t)
	for _, c := range []struct{ args, day, first, last string }{
		{`{"when":"today"}`, "čtvrtek 2026-12-24 (dnes)", "14:00", "23:00"}, // past hours left out
		{`{"when":"tomorrow"}`, "pátek 2026-12-25 (zítra)", "00:00", "23:00"},
		{`{"when":"tomorrow","from_hour":18,"to_hour":22}`, "pátek 2026-12-25 (zítra)", "18:00", "21:00"},
		{`{"when":"saturday"}`, "sobota 2026-12-26", "00:00", "23:00"},
		{`{"when":"thursday"}`, "čtvrtek 2026-12-31", "00:00", "23:00"}, // not today
		{`{"when":"2027-01-08"}`, "pátek 2027-01-08", "00:00", "23:00"}, // last day
	} {
		out, err := r.Run(context.Background(), "get_weather_forecast", c.args)
		if err != nil {
			t.Errorf("%s: %v", c.args, err)
			continue
		}
		var f forecast
		if err := json.Unmarshal([]byte(out), &f); err != nil {
			t.Fatalf("%s: %v in %q", c.args, err, out)
		}
		if f.Den != c.day || len(f.Hodiny) == 0 ||
			!strings.HasPrefix(f.Hodiny[0], c.first) || !strings.HasPrefix(f.Hodiny[len(f.Hodiny)-1], c.last) {
			t.Errorf("%s: got %s", c.args, out)
		}
	}
}

func TestWeatherRainBelongsToTheHourItFallsIn(t *testing.T) {
	r := fakeWeather(t)
	out, err := r.Run(context.Background(), "get_weather_forecast", `{"when":"today","from_hour":15,"to_hour":17}`)
	if err != nil {
		t.Fatal(err)
	}
	want := `"hodiny":["15:00 15 °C, zataženo, srážky 1 mm, pravděpodobnost srážek 80 %, vítr 5 km/h","16:00 16 °C, zataženo, vítr 5 km/h"]`
	if !strings.Contains(out, want) {
		t.Fatalf("got %s", out)
	}
}

func TestWeatherNowAndOverview(t *testing.T) {
	r := fakeWeather(t)
	out, err := r.Run(context.Background(), "get_weather_forecast", `{"when":"now"}`)
	if err != nil || !strings.Contains(out, `"teplota_c":-3`) || !strings.Contains(out, "slabé sněžení") {
		t.Fatalf("now: %s, %v", out, err)
	}
	for args, want := range map[string]int{`{"when":"overview"}`: 7, `{"when":"overview","days":16}`: 16} {
		out, err := r.Run(context.Background(), "get_weather_forecast", args)
		var f forecast
		if err != nil || json.Unmarshal([]byte(out), &f) != nil || len(f.Dny) != want {
			t.Errorf("%s: %s, %v", args, out, err)
		}
	}
}

func TestWeatherWeeks(t *testing.T) {
	r := fakeWeather(t) // today is a Thursday
	for when, want := range map[string][2]string{
		"weekend":   {"sobota 2026-12-26", "neděle 2026-12-27"},
		"this_week": {"čtvrtek 2026-12-24 (dnes)", "neděle 2026-12-27"},
		"next_week": {"pondělí 2026-12-28", "neděle 2027-01-03"},
	} {
		out, err := r.Run(context.Background(), "get_weather_forecast", `{"when":"`+when+`"}`)
		var f forecast
		if err != nil || json.Unmarshal([]byte(out), &f) != nil || len(f.Dny) == 0 ||
			f.Dny[0].Den != want[0] || f.Dny[len(f.Dny)-1].Den != want[1] {
			t.Errorf("%s: %s, %v", when, out, err)
		}
	}
}

func TestWeatherRejectsUnclearOrUnavailableTime(t *testing.T) {
	r := fakeWeather(t)
	for args, want := range map[string]string{
		`{}`:                    "when",
		`{"when":"soon"}`:       "zeptej se",
		`{"when":"2027-01-09"}`: "2027-01-08",
		`{"when":"today","from_hour":6,"to_hour":9}`:    "uplynula",
		`{"when":"tomorrow","from_hour":9,"to_hour":9}`: "from_hour",
	} {
		_, err := r.Run(context.Background(), "get_weather_forecast", args)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: want an error with %q, got %v", args, want, err)
		}
	}
}
