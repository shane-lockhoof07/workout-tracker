package internal_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"workout-tracker/demo"
	"workout-tracker/internal"
)

func TestAGoalAndItsTestsCanBeChangedFromTheDashboard(t *testing.T) {
	now := time.Date(2026, 3, 13, 9, 0, 0, 0, time.Local)
	st := demo.NewStore(now, nil)
	h := (&internal.API{S: st})
	ev := st.SaveEvent(1, internal.Event{Name: "Spring Tri", Kind: "triathlon_olympic", Date: "2026-06-13", Priority: "A",
		SubEvents: []internal.SubEvent{{Discipline: "bike", DistanceM: 40000}, {Discipline: "run", DistanceM: 10000}}})
	var weeks []internal.BlockWeek
	for i := range 12 {
		weeks = append(weeks, internal.BlockWeek{Index: i + 1, WeekStart: time.Date(2026, 3, 8+7*i, 0, 0, 0, 0, time.UTC).Format("2006-01-02"), Phase: internal.PhaseBuild, Hours: 6})
	}
	st.OnlySessions(1, nil)
	for _, b := range st.TrainingBlocks(1) {
		b.Status = "superseded"
		st.SaveTrainingBlock(1, b)
	}
	st.SaveTrainingBlock(1, internal.TrainingBlock{Status: "active", StartDate: "2026-03-08", Weeks: weeks})

	send := func(handler http.HandlerFunc, body string) (int, string) {
		w, r := httptest.NewRecorder(), httptest.NewRequest("POST", "/", strings.NewReader(body))
		r.SetPathValue("id", fmt.Sprint(ev.ID))
		handler(w, internal.WithUser(r, 1))
		return w.Code, w.Body.String()
	}
	if code, body := send(h.SetEventGoal, `{"targets":[{"target_time_s":8000,"active":true},{"discipline":"bike","target_time_s":4400,"active":true}]}`); code != 200 || !strings.Contains(body, "8000") {
		t.Errorf("goal: %d %s", code, body)
	}
	if code, body := send(h.SetEventGoal, `{"targets":[{"discipline":"swim","target_time_s":1500}]}`); code != 400 || !strings.Contains(body, "targets") {
		t.Errorf("a leg the event lacks: %d %s", code, body)
	}
	add := fmt.Sprintf(`{"event_id":%d,"test_kind":"ftp_20"}`, ev.ID)
	if code, body := send(h.PlanGoalTest, add); code != 200 || !strings.Contains(body, `"tests":["ftp_20"]`) {
		t.Errorf("test: %d %s", code, body)
	}
	if code, _ := send(h.PlanGoalTest, add); code != http.StatusConflict {
		t.Errorf("the same tests twice: %d", code)
	}
	if code, _ := send(h.PlanGoalTest, fmt.Sprintf(`{"event_id":%d,"test_kind":"resting_hr"}`, ev.ID)); code != 400 {
		t.Errorf("a test no plan holds: %d", code)
	}
}
