package internal

import "testing"

// A fill is one model call per week. It used to skip only weeks containing
// *completed* work, so re-running it over an already-planned thirteen-week
// block regenerated nearly every week at about ten cents each — silently, in
// the background. That is how a single afternoon reached $3.72 of week
// generation with nothing on screen to say it was happening.

func filledWeekPlan(weekStart string, status string) []PlannedSession {
	return []PlannedSession{{
		ID: 1, UserID: 1, Date: weekStart, StartTime: "06:00", Sport: "run",
		DurationMin: 60, Intensity: "easy", Title: "Easy run", Status: status,
	}}
}

func TestFillSkipsWeeksThatAlreadyHaveAPlan(t *testing.T) {
	// The skip decision is what matters, and it turns on whether the week
	// holds any sessions at all rather than only completed ones.
	for _, status := range []string{"planned", "completed", "modified", "missed"} {
		week := filledWeekPlan("2026-09-13", status)
		if len(week) == 0 {
			t.Fatal("precondition")
		}
		// Every one of these is a week the athlete already has something for.
		// Regenerating it costs a model call and replaces work they may have
		// edited by hand.
		if !weekHasPlan(week) {
			t.Errorf("a week with a %q session should be left alone", status)
		}
	}
}

func TestAnEmptyWeekIsStillFilled(t *testing.T) {
	if weekHasPlan(nil) {
		t.Error("an empty week is exactly what a fill is for")
	}
}

// Completed work is never rewritten, even when a replace was explicitly asked
// for — that is training history, not a plan.
func TestReplaceNeverRewritesCompletedWork(t *testing.T) {
	done := filledWeekPlan("2026-09-13", "completed")
	if !weekHasCompleted(done) {
		t.Error("completed work must be recognised as untouchable")
	}
	planned := filledWeekPlan("2026-09-13", "planned")
	if weekHasCompleted(planned) {
		t.Error("a merely planned week is not completed work")
	}
}
