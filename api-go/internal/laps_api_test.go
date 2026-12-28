package internal_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"workout-tracker/demo"
	"workout-tracker/internal"
)

func TestLapsAreReadFromGarminOnceAndComparedWithTheSession(t *testing.T) {
	asked, down := 0, false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked++
		if r.URL.String() != "/laps?user_id=1&activity_id=900" {
			t.Errorf("asked for %s", r.URL)
		}
		if down {
			w.WriteHeader(http.StatusBadGateway)
			w.Write([]byte(`{"detail":"no answer"}`))
			return
		}
		w.Write([]byte(`{"laps":[{"duration_s":600,"distance_m":1700},{"duration_s":300,"distance_m":1125,"avg_hr":165,"kind":"active"},{"duration_s":300,"distance_m":800}]}`))
	}))
	defer srv.Close()
	now := time.Date(2026, 12, 21, 9, 0, 0, 0, time.Local)
	st := demo.NewStore(now, nil)
	five := 5
	st.SetActivities(1, []internal.Activity{{ID: 7, UserID: 1, Sport: "run", StartTime: now, GarminActivityID: 900, PlannedSessionID: &five},
		{ID: 8, UserID: 1, Sport: "run", StartTime: now}})
	st.SetSessions(1, []internal.PlannedSession{{ID: 5, UserID: 1, Sport: "run", Date: "2026-12-21",
		Description: "- main set, 5 min: 5 min at threshold (7:04–7:17 /mi)"}})
	a := &internal.API{S: st, Garmin: &internal.GarminClient{BaseURL: srv.URL, HTTP: srv.Client()}}
	get := func(id string) (int, string) {
		w := httptest.NewRecorder()
		a.ActivityLaps(w, internal.WithUser(httptest.NewRequest("GET", "/api/activities/laps?id="+id, nil), 1))
		return w.Code, w.Body.String()
	}

	down = true
	if code, body := get("7"); code != http.StatusBadGateway || !strings.Contains(body, "no answer") {
		t.Errorf("Garmin down: %d %s", code, body)
	}
	down = false
	for range 2 {
		code, body := get("7")
		var out struct {
			Laps []struct {
				Rep     int
				Verdict string
			}
			Sets struct{ Summary string }
		}
		json.Unmarshal([]byte(body), &out)
		if code != http.StatusOK || len(out.Laps) != 3 || out.Laps[1].Rep != 1 || out.Laps[1].Verdict != "on target" || out.Sets.Summary == "" {
			t.Fatalf("%d %s", code, body)
		}
	}
	if asked != 2 {
		t.Errorf("asked Garmin %d times, want the failure and then once", asked)
	}
	// One that did not come from Garmin has none, and is not asked about.
	if code, body := get("8"); code != http.StatusOK || !strings.Contains(body, `"laps":[]`) || asked != 2 {
		t.Errorf("%d %s", code, body)
	}
	if code, _ := get("99"); code != http.StatusNotFound {
		t.Errorf("an unknown activity: %d", code)
	}
	if code, body := get("x"); code != http.StatusBadRequest || !strings.Contains(body, "id") {
		t.Errorf("a bad id: %d %s", code, body)
	}
}

func TestTheRecordingIsReadOnlyWhenTheLapsDoNotShowTheRepeats(t *testing.T) {
	recs, down := 0, true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/laps" {
			w.Write([]byte(`{"laps":[{"duration_s":2400,"distance_m":6000}]}`))
			return
		}
		recs++
		if down {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.Write([]byte(`{"t":[0,300,2100,2400],"d":[0,700,5528,6228],"hr":[100,120,140,130],"w":[0,0,0,0]}`))
	}))
	defer srv.Close()
	now := time.Date(2026, 12, 21, 9, 0, 0, 0, time.Local)
	st := demo.NewStore(now, nil)
	five := 5
	st.SetActivities(1, []internal.Activity{{ID: 7, UserID: 1, Sport: "run", StartTime: now, GarminActivityID: 900, PlannedSessionID: &five}})
	st.SetSessions(1, []internal.PlannedSession{{ID: 5, UserID: 1, Sport: "run", Date: "2026-12-21",
		Description: "- settle in, 5 min: very easy\n- steady part, 30 min: easy, 9:30–10:30 /mi\n- finish, 5 min: easy"}})
	a := &internal.API{S: st, Garmin: &internal.GarminClient{BaseURL: srv.URL, HTTP: srv.Client()}}
	get := func() string {
		w := httptest.NewRecorder()
		a.ActivityLaps(w, internal.WithUser(httptest.NewRequest("GET", "/api/activities/laps?id=7", nil), 1))
		if w.Code != http.StatusOK {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		return w.Body.String()
	}
	if body := get(); !strings.Contains(body, `"duration_s":2400`) {
		t.Errorf("the laps are worth showing without it: %s", body)
	}
	down = false
	for range 2 {
		if body := get(); !strings.Contains(body, "minutes 5 to 35") || !strings.Contains(body, `"avg_hr":140`) {
			t.Error(body)
		}
	}
	if recs != 2 {
		t.Errorf("asked %d times, want the failure and then once", recs)
	}
}
