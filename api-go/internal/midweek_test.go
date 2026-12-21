package internal

import (
	"strings"
	"testing"
	"time"
)

// Regenerating on a Thursday is not the same request as regenerating on a
// Sunday. Before this, the model was handed a blank seven days and planned
// over training the athlete had already done — Monday's completed run replaced
// by a fresh plan for Monday.

func weekDays(weekStart string) []DayAvailability {
	var out []DayAvailability
	d, _ := time.Parse("2006-01-02", weekStart)
	for i := 0; i < 7; i++ {
		day := d.AddDate(0, 0, i)
		out = append(out, DayAvailability{
			Date:    day.Format("2006-01-02"),
			Weekday: day.Format("Monday"),
			Windows: []string{"06:00–08:00"},
		})
	}
	return out
}

func TestPastDaysAreClosedForPlanning(t *testing.T) {
	days := markPastDaysUnavailable(weekDays("2026-09-06"), "2026-09-09")

	for _, d := range days {
		past := d.Date < "2026-09-09"
		if past && len(d.Windows) != 0 {
			t.Errorf("%s has already passed but still offers %v", d.Date, d.Windows)
		}
		if past && !strings.Contains(d.Note, "already passed") {
			t.Errorf("%s should say why it is closed, got %q", d.Date, d.Note)
		}
		if !past && len(d.Windows) == 0 {
			t.Errorf("%s is still to come and should be plannable", d.Date)
		}
	}
}

// The days stay in the list: the model should see that Monday existed and
// what happened on it, even though it cannot plan there.
func TestPastDaysAreStillVisible(t *testing.T) {
	if got := len(markPastDaysUnavailable(weekDays("2026-09-06"), "2026-09-09")); got != 7 {
		t.Errorf("want all 7 days present, got %d", got)
	}
}

func TestWeekSoFarReportsDoneMissedAndUnplanned(t *testing.T) {
	sessions := []PlannedSession{
		{Date: "2026-09-06", Sport: "bike", Title: "Long ride", DurationMin: 100,
			Status: "completed", Key: true},
		{Date: "2026-09-07", Sport: "swim", Title: "CSS", DurationMin: 45,
			Status: "missed", StatusNote: "pool closed"},
		// Still ahead: must not appear.
		{Date: "2026-09-11", Sport: "run", Title: "Tempo", DurationMin: 50,
			Status: "planned"},
	}
	acts := []Activity{
		activityAt(9, "2026-09-08T07:00:00", "run", 30), // unplanned
	}

	got := summariseWeekSoFar(sessions, acts, "2026-09-06", "2026-09-09", nil)

	if len(got) != 3 {
		t.Fatalf("want the three days already lived, got %d: %v", len(got), got)
	}
	if got[0]["status"] != "completed" || got[0]["key"] != true {
		t.Errorf("completed key session not reported: %v", got[0])
	}
	if got[1]["status"] != "missed" || got[1]["reason"] != "pool closed" {
		t.Errorf("the athlete's own reason should carry through: %v", got[1])
	}
	if got[2]["status"] != "unplanned" {
		t.Errorf("unplanned training still costs them something: %v", got[2])
	}
}

// A session linked to a planned one is that session, not extra training.
func TestWeekSoFarDoesNotDoubleCountLinkedActivities(t *testing.T) {
	id := 9
	sessions := []PlannedSession{
		{Date: "2026-09-06", Sport: "run", Title: "Easy", DurationMin: 40,
			Status: "completed", LinkedActivity: &id},
	}
	acts := []Activity{activityAt(9, "2026-09-06T07:00:00", "run", 40)}

	got := summariseWeekSoFar(sessions, acts, "2026-09-06", "2026-09-09", nil)
	if len(got) != 1 {
		t.Fatalf("the linked activity was counted twice: %v", got)
	}
}

func TestWeekSoFarIsEmptyOnTheFirstDay(t *testing.T) {
	sessions := []PlannedSession{
		{Date: "2026-09-06", Sport: "run", Title: "Easy", DurationMin: 40, Status: "planned"},
	}
	if got := summariseWeekSoFar(sessions, nil, "2026-09-06", "2026-09-06", nil); got != nil {
		t.Errorf("nothing has happened yet, got %v", got)
	}
}

// The brief asks the model not to plan into the past; validation makes it so.
func TestSessionsDatedBeforePlanFromAreDropped(t *testing.T) {
	proposed := []PlannedSession{
		{Date: "2026-09-07", StartTime: "06:00", Sport: "run", DurationMin: 40,
			Title: "Replans Monday"},
		{Date: "2026-09-10", StartTime: "06:00", Sport: "bike", DurationMin: 60,
			Title: "Thursday ride"},
	}
	got, problems := validateWeekSessionsFrom(proposed, "2026-09-06", "2026-09-09")

	if len(got) != 1 || got[0].Title != "Thursday ride" {
		t.Fatalf("want only the future session, got %v", got)
	}
	if len(problems) == 0 || !strings.Contains(problems[0], "already passed") {
		t.Errorf("the drop should be reported, got %v", problems)
	}
}

// With no floor the behaviour is unchanged — whole-week generation still works.
func TestNoPlanFromKeepsTheWholeWeek(t *testing.T) {
	proposed := []PlannedSession{
		{Date: "2026-09-07", StartTime: "06:00", Sport: "run", DurationMin: 40, Title: "Mon"},
		{Date: "2026-09-10", StartTime: "06:00", Sport: "bike", DurationMin: 60, Title: "Thu"},
	}
	if got, _ := validateWeekSessionsFrom(proposed, "2026-09-06", ""); len(got) != 2 {
		t.Errorf("want both, got %d", len(got))
	}
}

func TestVolumeTrendCoversTheLookbackWindow(t *testing.T) {
	var acts []Activity
	// One 60-minute run in each of the four weeks before 2026-09-06.
	for i := 1; i <= 4; i++ {
		d := "2026-09-06"
		t0, _ := time.Parse("2006-01-02", d)
		day := t0.AddDate(0, 0, -7*i)
		acts = append(acts, activityAt(i, day.Format("2006-01-02")+"T07:00:00", "run", 60))
	}

	got := summariseVolumeTrend(acts, "2026-09-06", PlanningLookbackWeeks)

	if len(got) != PlanningLookbackWeeks {
		t.Fatalf("want %d weeks reported, got %d", PlanningLookbackWeeks, len(got))
	}
	// Oldest first, so the trend reads left to right.
	if got[0]["week_start"].(string) > got[len(got)-1]["week_start"].(string) {
		t.Error("weeks should run oldest to newest")
	}
	// The four weeks with training should each show an hour.
	withHours := 0
	for _, w := range got {
		if h, _ := w["hours"].(float64); h > 0 {
			withHours++
		}
	}
	if withHours != 4 {
		t.Errorf("want 4 weeks with training, got %d", withHours)
	}
}

// A quiet week is information — a gap, not missing data.
func TestVolumeTrendReportsEmptyWeeks(t *testing.T) {
	got := summariseVolumeTrend(nil, "2026-09-06", 3)
	if len(got) != 3 {
		t.Fatalf("want 3 weeks, got %d", len(got))
	}
	for _, w := range got {
		if h, _ := w["hours"].(float64); h != 0 {
			t.Errorf("want 0 hours, got %v", h)
		}
	}
}
