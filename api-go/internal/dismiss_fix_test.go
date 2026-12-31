package internal_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"workout-tracker/demo"
	"workout-tracker/internal"
)

func TestADismissedSuggestionStaysAwayUntilTheGoalChanges(t *testing.T) {
	now := time.Date(2026, 3, 13, 9, 0, 0, 0, time.Local)
	st := demo.NewStore(now, nil)
	h := &internal.API{S: st}
	send := func(handler http.HandlerFunc, event int, body string) (int, string) {
		w, r := httptest.NewRecorder(), httptest.NewRequest("POST", "/", strings.NewReader(body))
		r.SetPathValue("id", fmt.Sprint(event))
		handler(w, internal.WithUser(r, 1))
		return w.Code, w.Body.String()
	}
	fixes := func(event int) map[string]bool {
		var d struct {
			Notes []internal.GoalNote `json:"goal_notes"`
		}
		_, body := send(h.DashboardPage, 0, "")
		if err := json.Unmarshal([]byte(body), &d); err != nil {
			t.Fatal(err)
		}
		out := map[string]bool{}
		for _, n := range d.Notes {
			if n.EventID == event {
				for _, f := range n.Fixes {
					out[f.Do+string(f.TestKind)] = f.Dismissed
				}
			}
		}
		return out
	}
	ev := st.SaveEvent(1, internal.Event{Name: "Spring Tri", Kind: "triathlon_olympic", Date: "2026-06-13", Priority: "A",
		SubEvents: []internal.SubEvent{{Discipline: "bike", DistanceM: 40000}, {Discipline: "run", DistanceM: 10000}}})
	// The goal is only offered with a result in every leg.
	st.SaveTest(1, internal.TestResult{Kind: internal.TestFTP20, Date: "2026-03-02", Derived: map[string]float64{"ftp_w": 200}})
	st.SaveTest(1, internal.TestResult{Kind: internal.TestRunThresh, Date: "2026-03-03", Derived: map[string]float64{"threshold_pace_s_per_mi": 480}})
	for _, b := range st.TrainingBlocks(1) {
		b.Status = "superseded"
		st.SaveTrainingBlock(1, b)
	}
	var weeks []internal.BlockWeek
	for i := range 16 {
		weeks = append(weeks, internal.BlockWeek{Index: i + 1, WeekStart: time.Date(2026, 3, 8+7*i, 0, 0, 0, 0, time.UTC).Format("2006-01-02"), Phase: internal.PhaseBuild, Hours: 6})
	}
	st.OnlySessions(1, nil)
	st.SaveTrainingBlock(1, internal.TrainingBlock{Status: "active", StartDate: "2026-03-08", Weeks: weeks})
	send(h.SetEventGoal, ev.ID, `{"targets":[{"target_time_s":7200}]}`)

	before := fixes(ev.ID)
	if gone, ok := before["goal"]; !ok || gone || len(before) < 2 {
		t.Fatalf("suggestions to begin with: %v", before)
	}
	if code, body := send(h.DismissFix, ev.ID, `{"do":"goal","dismissed":true}`); code != 200 {
		t.Fatalf("dismissing: %d %s", code, body)
	}
	after := fixes(ev.ID)
	for k, gone := range after {
		if gone != (k == "goal") {
			t.Errorf("%s dismissed: %v", k, gone)
		}
	}
	if send(h.DismissFix, ev.ID, `{"do":"goal","dismissed":false}`); fixes(ev.ID)["goal"] {
		t.Error("it did not come back when asked to")
	}
	send(h.DismissFix, ev.ID, `{"do":"goal","dismissed":true}`)
	send(h.SetEventGoal, ev.ID, `{"targets":[{"target_time_s":7000}]}`)
	if gone, ok := fixes(ev.ID)["goal"]; !ok || gone {
		t.Error("a new goal is a new question, and it was not asked")
	}

	for body, field := range map[string]string{`{"do":"swim"}`: "do:", `{"do":"test","test_kind":"resting_hr"}`: "test_kind:"} {
		if code, got := send(h.DismissFix, ev.ID, body); code != 400 || !strings.Contains(got, field) {
			t.Errorf("%s: %d %s", body, code, got)
		}
	}
	if code, _ := send(h.DismissFix, 99999, `{"do":"goal","dismissed":true}`); code != 404 {
		t.Errorf("an event that isn't there: %d", code)
	}
}
