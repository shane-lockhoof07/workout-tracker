package db

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"workout-tracker/internal"
)

// Saving a list no longer deletes what is missing from it, so everything that
// means to take a planned session away has to name it.
func TestSessionsMeantToGoAreDeletedAndNoOthers(t *testing.T) {
	a, s := archiveAPI(t)
	ws, _ := internal.WeekBounds(time.Now().AddDate(0, 0, 14))
	week := ws.Format("2006-01-02")
	day := func(n int) string { return ws.AddDate(0, 0, n).Format("2006-01-02") }
	const mine, planned, done, later = 9031, 9032, 9033, 9034

	race := s.SaveEvent(1, internal.Event{Name: "Race", Kind: "run", Date: ws.AddDate(0, 0, 70).Format("2006-01-02"), Priority: "A"})
	proposal := fmt.Sprintf(`[{"date":%q,"sport":"run","duration_min":40,"intensity":"easy","title":"New","status":"planned"}]`, day(3))
	for _, tc := range []struct {
		name, path, body string
		left             []int // of the four
	}{
		{"delete one", "/api/sessions/edit", `{"session_id":9032,"delete":true}`, []int{mine, done, later}},
		{"apply a plan to the week", "/api/plan/apply",
			fmt.Sprintf(`{"sessions":[{"id":9031,"date":%q,"sport":"bike","duration_min":75,"status":"planned"}]}`, day(1)), []int{mine, later}},
		{"write the week again", "/api/plan/week",
			fmt.Sprintf(`{"week_start":%q,"mode":"commit","replace":true,"proposal":%s}`, week, proposal), []int{done, later}},
		{"restart the plan", "/api/blocks/restart", fmt.Sprintf(`{"event_id":"%d"}`, race.ID), []int{done}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var all []int
			for _, x := range s.Sessions(1) {
				all = append(all, x.ID)
			}
			s.ReplaceSessions(1, []internal.PlannedSession{
				{ID: mine, UserID: 1, Date: day(1), Sport: "bike", DurationMin: 60, Status: "planned"},
				{ID: planned, UserID: 1, Date: day(2), Sport: "run", DurationMin: 30, Status: "planned"},
				{ID: done, UserID: 1, Date: day(2), Sport: "swim", DurationMin: 30, Status: "completed"},
				{ID: later, UserID: 1, Date: day(9), Sport: "swim", DurationMin: 30, Status: "planned"},
			}, all)
			if code := post(t, a, tc.path, tc.body); code != 200 {
				t.Fatalf("answered %d", code)
			}
			var left []int
			for _, x := range s.Sessions(1) {
				if x.ID >= mine {
					left = append(left, x.ID)
				}
			}
			slices.Sort(left)
			if !slices.Equal(left, tc.left) {
				t.Errorf("left %v, want %v", left, tc.left)
			}
		})
	}
}
