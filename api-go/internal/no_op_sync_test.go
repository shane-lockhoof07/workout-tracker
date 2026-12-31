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

// savesCounted counts the whole-list saves a sync makes.
type savesCounted struct {
	internal.Store
	acts, sessions int
}

func (s *savesCounted) SetActivities(uid int, a []internal.Activity) {
	s.acts++
	s.Store.SetActivities(uid, a)
}
func (s *savesCounted) SetSessions(uid int, p []internal.PlannedSession) {
	s.sessions++
	s.Store.SetSessions(uid, p)
}

func TestASyncWithNothingNewSavesNothing(t *testing.T) {
	now := time.Now()
	day := now.AddDate(0, 0, -1).Format("2006-01-02")
	km := 8000
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/activities" {
			fmt.Fprint(w, `{}`)
			return
		}
		fmt.Fprintf(w, `{"activities":[{"garmin_activity_id":7,"name":"Run","sport":"run","sub_sport":"running","start_time":"%sT06:10:00","duration_s":3000,"distance_m":%d,"intensity":"easy"}]}`, day, km)
	}))
	defer srv.Close()
	st := &savesCounted{Store: demo.NewStore(now, map[int]bool{1: true})}
	st.Store.SetSessions(1, []internal.PlannedSession{{ID: 9, UserID: 1, Date: day, StartTime: "06:00", Sport: "run", DurationMin: 50, Status: "planned"}})
	a := &internal.API{S: st, Garmin: &internal.GarminClient{BaseURL: srv.URL, HTTP: srv.Client()}}
	sync := func() (added, updated, linked int) {
		t.Helper()
		st.acts, st.sessions = 0, 0
		added, updated, _, linked, err := a.SyncGarmin(1, 3)
		if err != nil {
			t.Fatal(err)
		}
		return added, updated, linked
	}

	if added, _, linked := sync(); added != 1 || linked != 1 || st.acts != 2 || st.sessions != 1 {
		t.Fatalf("a new run: %d added, %d linked, saved activities %d and sessions %d times", added, linked, st.acts, st.sessions)
	}
	if s := st.Sessions(1)[0]; s.Status != "completed" || s.LinkedActivity == nil {
		t.Fatalf("the session was not completed by the run: %+v", s)
	}
	if added, updated, linked := sync(); added+updated != 0 || linked != 1 || st.acts != 0 || st.sessions != 0 {
		t.Errorf("the same run again: %d added, %d updated, %d linked, saved activities %d and sessions %d times, want no saves",
			added, updated, linked, st.acts, st.sessions)
	}
	// Corrected in Garmin to well short of an hour's plan: saved again.
	km = 5000
	if _, updated, _ := sync(); updated != 1 || st.acts == 0 || st.Activities(1)[0].DistanceM != 5000 {
		t.Errorf("a corrected run: %d updated, saved %d times, now %v m", updated, st.acts, st.Activities(1)[0].DistanceM)
	}
}
