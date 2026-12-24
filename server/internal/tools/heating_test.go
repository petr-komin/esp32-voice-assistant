package tools

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// fakeHeating mimics the cabin thermostat API (/?api=state, /?api=set) closely
// enough for the bundled heating tools: one default temperature for every
// hour, per-day overrides, null in "set" returns an hour to the default.
type fakeHeating struct {
	mu        sync.Mutex
	now       int
	overrides map[string]map[string]float64 // "today"/"tomorrow" -> hour -> °C
	posts     []map[string]any              // bodies of "set" requests
}

const fakeDefault = 9.0

func newFakeHeating(t *testing.T, now int) *fakeHeating {
	t.Helper()
	f := &fakeHeating{now: now, overrides: map[string]map[string]float64{"today": {}, "tomorrow": {}}}
	srv := httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(srv.Close)
	t.Setenv("HEATING_URL", srv.URL+"/")
	t.Setenv("HEATING_API_KEY", "test-key")
	return f
}

func (f *fakeHeating) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer test-key" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	switch r.URL.Query().Get("api") {
	case "state":
		_ = json.NewEncoder(w).Encode(f.state())
	case "set":
		var body struct {
			Day   string              `json:"day"`
			Hours map[string]*float64 `json:"hours"`
		}
		raw, _ := io.ReadAll(r.Body)
		var generic map[string]any
		if json.Unmarshal(raw, &body) != nil || json.Unmarshal(raw, &generic) != nil || len(body.Hours) == 0 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		f.posts = append(f.posts, generic)
		for h, v := range body.Hours {
			if v == nil || *v == fakeDefault {
				delete(f.overrides[body.Day], h)
			} else {
				f.overrides[body.Day][h] = *v
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"message": "Plán upraven.", "state": f.state()})
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func (f *fakeHeating) state() map[string]any {
	var days []map[string]any
	for _, d := range []string{"today", "tomorrow"} {
		plan := make([]float64, 24)
		for h := range plan {
			plan[h] = fakeDefault
			if v, ok := f.overrides[d][strconv.Itoa(h)]; ok {
				plan[h] = v
			}
		}
		days = append(days, map[string]any{"day": d, "date": "2026-12-20", "plan": plan, "overrides": f.overrides[d]})
	}
	return map[string]any{"currentHour": f.now, "days": days}
}

// postedHours returns the hours of the last "set" request, sorted.
func (f *fakeHeating) postedHours(t *testing.T) []int {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.posts) == 0 {
		t.Fatal("no set request")
	}
	var hours []int
	for h := range f.posts[len(f.posts)-1]["hours"].(map[string]any) {
		n, _ := strconv.Atoi(h)
		hours = append(hours, n)
	}
	sort.Ints(hours)
	return hours
}

func span(from, to int) []int {
	var s []int
	for h := from; h < to; h++ {
		s = append(s, h)
	}
	return s
}

func heatingTools(t *testing.T) *Registry {
	t.Helper()
	for _, bin := range []string{"sh", "curl", "jq"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Skipf("%s not installed", bin)
		}
	}
	r, err := Load("../../tools")
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// Ambiguous, past and corrected time ranges.

func TestSetHeatingRejectsRangeAlreadyOver(t *testing.T) {
	f := newFakeHeating(t, 12) // "6 to 9" said at noon
	r := heatingTools(t)
	_, err := r.Run(context.Background(), "set_heating", `{"day":"today","from_hour":6,"to_hour":9,"temperature":30}`)
	if err == nil || !strings.Contains(err.Error(), "uplynul") {
		t.Fatalf("want an error about a past range, got %v", err)
	}
	if len(f.posts) != 0 {
		t.Fatalf("a past range was sent to the thermostat: %v", f.posts)
	}
}

func TestSetHeatingSkipsHoursAlreadyOver(t *testing.T) {
	f := newFakeHeating(t, 12)
	r := heatingTools(t)
	out, err := r.Run(context.Background(), "set_heating", `{"day":"today","from_hour":6,"to_hour":22,"temperature":30}`)
	if err != nil {
		t.Fatal(err)
	}
	if got := f.postedHours(t); !slices.Equal(got, span(12, 22)) {
		t.Fatalf("hours sent %v, want 12..21", got)
	}
	if !strings.Contains(out, `"poznamka"`) || !strings.Contains(out, `"od":"12:00"`) {
		t.Fatalf("result does not say that the past hours were skipped: %s", out)
	}
}

func TestSetHeatingTomorrowIsNotClipped(t *testing.T) {
	f := newFakeHeating(t, 21) // "7 to 9" said in the evening
	r := heatingTools(t)
	out, err := r.Run(context.Background(), "set_heating", `{"day":"tomorrow","from_hour":7,"to_hour":9,"temperature":30}`)
	if err != nil {
		t.Fatal(err)
	}
	if got := f.postedHours(t); !slices.Equal(got, span(7, 9)) {
		t.Fatalf("hours sent %v, want 7..8", got)
	}
	if strings.Contains(out, "poznamka") {
		t.Fatalf("unexpected note: %s", out)
	}
}

func TestSetHeatingRejectsTemperatureWithoutCallingAPI(t *testing.T) {
	f := newFakeHeating(t, 12)
	r := heatingTools(t)
	if _, err := r.Run(context.Background(), "set_heating", `{"day":"tomorrow","from_hour":7,"to_hour":9,"temperature":35}`); err == nil {
		t.Fatal("35 °C accepted")
	}
	if len(f.posts) != 0 {
		t.Fatalf("request sent: %v", f.posts)
	}
}

// A corrected range: the wrongly set hours go back to
// the default and the summary marks what is still changed.
func TestRestoreHeatingAndSummaryShowChangedSegments(t *testing.T) {
	f := newFakeHeating(t, 12)
	r := heatingTools(t)
	if _, err := r.Run(context.Background(), "set_heating", `{"day":"today","from_hour":12,"to_hour":22,"temperature":30}`); err != nil {
		t.Fatal(err)
	}
	out, err := r.Run(context.Background(), "restore_heating", `{"day":"today","from_hour":6,"to_hour":18}`)
	if err != nil {
		t.Fatal(err)
	}
	if got := f.postedHours(t); !slices.Equal(got, span(12, 18)) {
		t.Fatalf("hours restored %v, want 12..17", got)
	}
	for _, want := range []string{
		`{"od":"0:00","do":"18:00","zadana_c":9,"upraveno":false}`,
		`{"od":"18:00","do":"22:00","zadana_c":30,"upraveno":true}`,
		`{"od":"22:00","do":"24:00","zadana_c":9,"upraveno":false}`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("summary lacks %s:\n%s", want, out)
		}
	}
}

func TestPlanMarksOverrideEqualToNeighbour(t *testing.T) {
	f := newFakeHeating(t, 10)
	f.overrides["today"]["10"] = 20
	f.overrides["today"]["11"] = 20
	r := heatingTools(t)
	out, err := r.Run(context.Background(), "get_heating_plan", `{}`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, `"ted_zadana_c":20,"ted_plati_do":"12:00"`) ||
		!strings.Contains(out, `{"od":"10:00","do":"12:00","zadana_c":20,"upraveno":true}`) {
		t.Fatalf("unexpected plan: %s", out)
	}
}
