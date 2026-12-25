package db

import (
	"net/http/httptest"
	"strings"
	"testing"

	"workout-tracker/internal"
)

func TestTrainingTimesAreTheAthletesOwnAndSurviveTheOtherForm(t *testing.T) {
	a, s := archiveAPI(t)
	call := func(method, path, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		a.Routes().ServeHTTP(rec, signedIn(httptest.NewRequest(method, path, strings.NewReader(body))))
		return rec
	}
	user := func(id int) internal.User {
		for _, u := range s.Users() {
			if u.ID == id {
				return u
			}
		}
		t.Fatalf("no user %d", id)
		return internal.User{}
	}
	me, other := user(1), user(2)

	rec := call("PUT", "/api/training-times?user=1",
		`{"weekday":["18:00"],"weekend":[],"work_start":"08:00","work_end":"16:00","typical_weekly_hours":7}`)
	if rec.Code != 200 {
		t.Fatalf("save returned %d: %s", rec.Code, rec.Body.String())
	}
	if got := call("GET", "/api/training-times?user=1", "").Body.String(); got != rec.Body.String() {
		t.Errorf("read back %s, saved %s", got, rec.Body.String())
	}
	want := me
	want.WorkStart, want.WorkEnd, want.TypicalWeeklyHours = "08:00", "16:00", 7
	if got := user(1); got != want {
		t.Errorf("profile = %+v, want only the three fields changed: %+v", got, want)
	}
	if user(2) != other || !s.Preferences(2).Empty() {
		t.Error("the other athlete changed")
	}

	// The planning preferences form does not know about the times.
	if rec := call("PUT", "/api/preferences?user=1", `{"notes":"long ride Saturdays"}`); rec.Code != 200 {
		t.Fatalf("preferences returned %d", rec.Code)
	}
	p := s.Preferences(1)
	if p.TrainingTimes == nil || len(p.TrainingTimes.Weekday) != 1 || p.Notes == "" {
		t.Errorf("after saving the other form: %+v", p)
	}

	// Cleared, the planner goes back to its own times, and the notes stay.
	if rec := call("PUT", "/api/training-times?user=1", `{}`); rec.Code != 200 {
		t.Fatalf("clearing returned %d: %s", rec.Code, rec.Body.String())
	}
	if p := s.Preferences(1); p.TrainingTimes != nil || p.Notes == "" || user(1).WorkStart != "" {
		t.Errorf("after clearing: %+v, %+v", p, user(1))
	}
	if rec := call("PUT", "/api/training-times?user=1", `{"work_end":"17:00"}`); rec.Code != 400 ||
		!strings.Contains(rec.Body.String(), "work_start") {
		t.Errorf("half a working day returned %d %s", rec.Code, rec.Body.String())
	}
}
