package internal_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"workout-tracker/demo"
	"workout-tracker/internal"
)

// onePhone is a push store with one browser in it.
type onePhone struct {
	internal.PushStore
	sub  internal.PushSubscription
	gone bool
}

func (p *onePhone) PushSubscriptions(int) ([]internal.PushSubscription, error) {
	return []internal.PushSubscription{p.sub}, nil
}
func (p *onePhone) DeletePushSubscription(int, string) error { p.gone = true; return nil }
func (p *onePhone) MarkReported(_ int, _, week string) error { p.sub.ReportedWeek = week; return nil }
func (p *onePhone) PushKey(fresh string) (string, error)     { return fresh, nil }

func TestPhonesAreToldOnceOnSundayAtNineWhereTheAthleteIs(t *testing.T) {
	status, calls := 500, 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		json.NewEncoder(w).Encode(map[string]int{"status": status})
	}))
	defer srv.Close()
	nine := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC) // in Tokyo
	phone := &onePhone{sub: internal.PushSubscription{Endpoint: "https://web.push.apple.com/x"}}
	a := &internal.API{S: demo.NewStore(nine, nil), Push: phone, Garmin: &internal.GarminClient{BaseURL: srv.URL, HTTP: srv.Client()}}
	send := func(after time.Duration, wantSent, wantCalls int) {
		t.Helper()
		n, _ := a.SendReport(internal.User{ID: 1, Timezone: "Asia/Tokyo"}, nine.Add(after))
		if n != wantSent || calls != wantCalls {
			t.Errorf("%v from nine: sent %d after %d calls", after, n, calls)
		}
	}
	send(-time.Minute, 0, 0)
	send(15*time.Hour, 0, 0) // Monday
	send(0, 0, 1)            // the push service is down
	status = 201
	send(15*time.Minute, 0, 1) // tried again on the hour
	send(time.Hour, 1, 2)
	send(2*time.Hour, 0, 2)
	if phone.sub.ReportedWeek != "2026-12-13" || phone.gone {
		t.Errorf("%+v", phone)
	}
	status = 410
	if send(7*24*time.Hour, 0, 3); !phone.gone {
		t.Error("a browser that is gone was kept")
	}

	// Turned off on the phone is not a failure, and a failure is recorded once.
	s, tokyo, week3 := internal.NewScheduler(a), internal.User{ID: 1, Timezone: "Asia/Tokyo"}, nine.AddDate(0, 0, 14)
	if got := s.RunReport(tokyo, week3, ""); got != "" {
		t.Errorf("a browser that is gone was a failure: %q", got)
	}
	status = 500
	first := s.RunReport(tokyo, week3, "")
	again := s.RunReport(tokyo, week3.Add(time.Hour), first)
	if n := len(s.Status()["recent_runs"].([]internal.JobRun)); first == "" || again != first || n != 1 {
		t.Errorf("%q then %q, recorded %d times", first, again, n)
	}
}

func TestABrowserIsToldWhichAddressesAreTheCallers(t *testing.T) {
	phone := &onePhone{sub: internal.PushSubscription{Endpoint: "https://web.push.apple.com/x"}}
	a := &internal.API{S: demo.NewStore(time.Now(), nil), Push: phone, Garmin: &internal.GarminClient{}}
	w := httptest.NewRecorder()
	a.PushStatus(w, internal.WithUser(httptest.NewRequest("GET", "/api/push", nil), 1))
	var got struct {
		Available bool     `json:"available"`
		Endpoints []string `json:"endpoints"`
	}
	json.Unmarshal(w.Body.Bytes(), &got)
	if !got.Available || len(got.Endpoints) != 1 || got.Endpoints[0] != phone.sub.Endpoint {
		t.Errorf("%s", w.Body)
	}
}

// A session is only marked missed after two days, so on Sunday morning
// Saturday's is still "planned".
func TestSaturdaysSkippedSessionIsNotLeftOutOnSunday(t *testing.T) {
	now := time.Date(2026, 12, 20, 9, 5, 0, 0, time.UTC)
	st := demo.NewStore(now, map[int]bool{1: true})
	st.SetSessions(1, []internal.PlannedSession{
		{ID: 1, Date: "2026-12-16", Sport: "run", DurationMin: 45, Status: "completed", Key: true},
		{ID: 2, Date: "2026-12-19", Sport: "run", DurationMin: 120, Status: "planned", Key: true},
		{ID: 3, Date: "2026-12-20", Sport: "run", DurationMin: 30, Status: "planned"}, // this week's
	})
	w := httptest.NewRecorder()
	(&internal.API{S: st}).ReportPage(w, internal.WithUser(httptest.NewRequest("GET", "/api/report", nil), 1))
	var r internal.WeeklyReport
	json.Unmarshal(w.Body.Bytes(), &r)
	if r.Plan == nil || r.Plan.Planned != 2 || r.Plan.KeySessionsHit != 1 || r.Plan.KeySessions != 2 || r.Unrecorded != 1 {
		t.Errorf("%+v, plan %+v", r, r.Plan)
	}
}

func TestTheReportCoversLastWeekAndNothingElse(t *testing.T) {
	now := time.Date(2026, 12, 20, 16, 0, 0, 0, time.UTC)
	st := demo.NewStore(now, map[int]bool{1: true})
	var acts []internal.Activity
	var metrics []internal.DailyMetric
	for i, minutes := range []int{30, 60, 90, 200} { // today, then 1, 4 and 8 days ago
		acts = append(acts, internal.Activity{ID: i + 1, Sport: "run", DurationS: minutes * 60, StartTime: now.AddDate(0, 0, -[]int{0, 1, 4, 8}[i])})
	}
	for i := range 20 {
		metrics = append(metrics, internal.DailyMetric{Date: now.AddDate(0, 0, -i).Format("2006-01-02"), HRVMs: []int{99, 50, 0, 50, 50, 50, 50, 50}[min(i, 7)] + i/8*10})
	}
	st.SetActivities(1, acts)
	st.SetMetrics(1, metrics)
	st.SetSessions(1, []internal.PlannedSession{{ID: 1, Date: "2026-12-16", Status: "completed"}, {ID: 2, Date: "2026-12-17", Status: "missed"}})
	st.SaveEvent(1, internal.Event{Name: "Local 5k", Kind: "run", Date: "2026-12-21"})
	w := httptest.NewRecorder()
	(&internal.API{S: st}).ReportPage(w, internal.WithUser(httptest.NewRequest("GET", "/api/report", nil), 1))
	var r internal.WeeklyReport
	json.Unmarshal(w.Body.Bytes(), &r)
	if r.WeekStart != "2026-12-13" || r.Minutes != 150 || r.MinutesBySport["run"] != 150 || r.UsualMinutes != 50 {
		t.Errorf("%+v", r)
	}
	if len(r.Health) != 1 || r.Health[0].Avg != 50 || r.Health[0].Usual <= 0 {
		t.Errorf("a day without a reading is not a reading of nothing: %+v", r.Health)
	}
	if r.Summary != "You trained 2h 30m last week (2 workouts), with 1 of 2 planned sessions done." || len(r.Events) != 1 {
		t.Errorf("%q %+v", r.Summary, r.Events)
	}
}
