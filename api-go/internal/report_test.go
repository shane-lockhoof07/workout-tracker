package internal_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"workout-tracker/demo"
	"workout-tracker/internal"
	"workout-tracker/internal/crypto"
)

// oneTopic is a notification store with room for one athlete.
type oneTopic struct {
	topic *internal.NotifyTopic
	zone  string
}

func (o *oneTopic) NotifyTopic(int) (*internal.NotifyTopic, error) { return o.topic, nil }
func (o *oneTopic) SaveNotifyTopic(_ int, sealed, link, zone string) error {
	o.topic, o.zone = &internal.NotifyTopic{Sealed: sealed, Link: link}, zone
	return nil
}
func (o *oneTopic) DeleteNotifyTopic(int) error           { o.topic = nil; return nil }
func (o *oneTopic) MarkReported(_ int, week string) error { o.topic.ReportedWeek = week; return nil }

// noAudit is an account store that only takes audit entries.
type noAudit struct{ internal.AuthStore }

func (noAudit) Audit(context.Context, internal.AuditEntry) error { return nil }

// notifier is an API whose ntfy answers *status, and what was last sent to it.
func notifier(t *testing.T, now time.Time, status *int) (*internal.API, *oneTopic, *[]map[string]string) {
	t.Helper()
	sent := &[]map[string]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var m map[string]string
		json.NewDecoder(r.Body).Decode(&m)
		*sent = append(*sent, m)
		json.NewEncoder(w).Encode(map[string]int{"status": *status})
	}))
	t.Cleanup(srv.Close)
	keys, err := crypto.Parse("1:" + crypto.NewKey())
	if err != nil {
		t.Fatal(err)
	}
	st := &oneTopic{}
	return &internal.API{S: demo.NewStore(now, nil), Auth: &internal.AuthConfig{Store: noAudit{}},
		Notify: &internal.Notifier{Store: st, Keys: keys, Server: "https://ntfy.sh"},
		Garmin: &internal.GarminClient{BaseURL: srv.URL, HTTP: srv.Client()}}, st, sent
}

func call(h http.HandlerFunc, body string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h(w, internal.WithUser(httptest.NewRequest("POST", "/", strings.NewReader(body)), 1))
	return w
}

func TestThePhoneIsToldOnceOnSundayAtNineWhereTheAthleteIs(t *testing.T) {
	status, nine := 500, time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC) // in Tokyo
	a, st, calls := notifier(t, nine, &status)
	tokyo := internal.User{ID: 1, Timezone: "Asia/Tokyo"}
	send := func(after time.Duration, want bool, wantCalls int) {
		t.Helper()
		if got, _ := a.SendReport(tokyo, nine.Add(after)); got != want || len(*calls) != wantCalls {
			t.Errorf("%v from nine: sent %v after %d calls", after, got, len(*calls))
		}
	}
	send(0, false, 0) // notifications are off
	call(a.NotifyCreate, `{"timezone":"Asia/Tokyo"}`)
	send(-time.Minute, false, 0)
	send(15*time.Hour, false, 0) // Monday
	send(0, false, 1)            // ntfy is down
	status = 200
	send(15*time.Minute, false, 1) // tried again on the hour
	send(time.Hour, true, 2)
	send(2*time.Hour, false, 2)
	if st.topic.ReportedWeek != "2026-12-13" {
		t.Errorf("%+v", st.topic)
	}

	// A failure that goes on is recorded once.
	status = 500
	s, next := internal.NewScheduler(a), nine.AddDate(0, 0, 7)
	first := s.RunReport(tokyo, next, "")
	again := s.RunReport(tokyo, next.Add(time.Hour), first)
	if n := len(s.Status()["recent_runs"].([]internal.JobRun)); first == "" || again != first || n != 1 {
		t.Errorf("%q then %q, recorded %d times", first, again, n)
	}
}

func TestATopicIsShownOnceKeptSealedAndUsedForTheTest(t *testing.T) {
	status := 200
	a, st, calls := notifier(t, time.Now(), &status)
	if w := call(a.NotifyTest, ""); w.Code != http.StatusBadGateway || len(*calls) != 0 {
		t.Errorf("a test was sent while off: %d", w.Code)
	}
	var made struct{ Topic, Server string }
	json.Unmarshal(call(a.NotifyCreate, `{"timezone":"Asia/Tokyo","link":"https://host/workouts/report?mine"}`).Body.Bytes(), &made)
	if len(made.Topic) != 30 || made.Server != "https://ntfy.sh" || st.zone != "Asia/Tokyo" {
		t.Fatalf("%+v, zone %q", made, st.zone)
	}
	if strings.Contains(st.topic.Sealed, made.Topic) {
		t.Error("the topic was stored as it is")
	}
	if body := call(a.NotifyStatus, "").Body.String(); strings.Contains(body, made.Topic) || !strings.Contains(body, `"on":true`) {
		t.Errorf("status: %s", body)
	}
	if w := call(a.NotifyTest, ""); w.Code != http.StatusNoContent {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if m := (*calls)[0]; m["topic"] != made.Topic || m["click"] != "https://host/workouts/report?mine" || m["server"] != "https://ntfy.sh" {
		t.Errorf("%+v", m)
	}
	first := made.Topic
	json.Unmarshal(call(a.NotifyCreate, `{"link":"javascript:alert(1)"}`).Body.Bytes(), &made)
	if made.Topic == first || st.topic.Link != "" {
		t.Errorf("a new topic %q, opening %q", made.Topic, st.topic.Link)
	}
	if call(a.NotifyOff, ""); st.topic != nil {
		t.Error("still on")
	}
}

// A session is only marked missed after two days, so on Sunday morning
// Saturday's is still "planned".
func TestSaturdaysSkippedSessionIsNotLeftOutOnSunday(t *testing.T) {
	now := time.Date(2026, 12, 20, 9, 5, 0, 0, time.UTC)
	st := demo.NewStore(now, map[int]bool{1: true})
	st.OnlySessions(1, []internal.PlannedSession{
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
	st.OnlyActivities(1, acts)
	st.SetMetrics(1, metrics)
	st.OnlySessions(1, []internal.PlannedSession{{ID: 1, Date: "2026-12-16", Status: "completed"}, {ID: 2, Date: "2026-12-17", Status: "missed"}})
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
