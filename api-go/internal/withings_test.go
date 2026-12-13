package internal_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"workout-tracker/demo"
	"workout-tracker/internal"
)

// A weigh-in reaches the number the rest of the app uses, whatever Garmin has
// for the same day, and a scale that is not connected changes nothing.
func TestAScalesWeightReachesTheAthletesNumbers(t *testing.T) {
	now := time.Now()
	today := now.Format("2006-01-02")
	connected := "false"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("user_id") != "1" {
			t.Errorf("asked about user %s", r.URL.Query().Get("user_id"))
		}
		switch r.URL.Path {
		case "/withings/status":
			fmt.Fprintf(w, `{"configured":true,"connected":%s}`, connected)
		case "/withings/weights":
			fmt.Fprintf(w, `{"connected":true,"metrics":[{"date":%q,"weight_kg":81.25,"body_fat_pct":14.5}]}`, today)
		default:
			t.Errorf("unexpected call to %s", r.URL.Path)
		}
	}))
	defer srv.Close()
	st := demo.NewStore(now, nil)
	st.SetMetrics(1, []internal.DailyMetric{{UserID: 1, Date: today, HRVMs: 61, WeightKg: 90}})
	for _, x := range st.Tests(1) {
		st.DeleteTest(1, x.ID)
	}
	a := &internal.API{S: st, Garmin: &internal.GarminClient{BaseURL: srv.URL, HTTP: srv.Client()}}

	if n, err := a.SyncWithings(1, 30); n != 0 || err != nil {
		t.Fatalf("not connected: %d %v", n, err)
	}
	connected = "true"
	if n, err := a.SyncWithings(1, 30); n != 1 || err != nil {
		t.Fatalf("%d %v", n, err)
	}
	m := st.Metrics(1)
	if got := m[len(m)-1]; got.WeightKg != 81.25 || got.BodyFatPct != 14.5 || got.HRVMs != 61 {
		t.Errorf("metrics: %+v", got)
	}
	if kg := st.Refs(1).WeightKg; kg < 81.2 || kg > 81.3 {
		t.Errorf("the athlete's weight is %.2f", kg)
	}
}

func TestTheCallbackOnlySendsTheBrowserHome(t *testing.T) {
	a := &internal.API{Auth: internal.DefaultAuthConfig(nil)}
	for query, want := range map[string]string{
		"?code=abc&state=x%26y": "/workouts/account?withings_code=abc&withings_state=x%26y",
		"?error=access_denied":  "/workouts/account?withings_error=1",
		"":                      "",
	} {
		w := httptest.NewRecorder()
		a.WithingsCallback(w, httptest.NewRequest("GET", "/api/withings/callback"+query, nil))
		if got := w.Header().Get("Location"); got != want || (want == "") != (w.Code == 200) {
			t.Errorf("%q: %d %q", query, w.Code, got)
		}
	}
}
