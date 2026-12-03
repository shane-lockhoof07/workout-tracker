package internal

import (
	"testing"
	"time"
)

func TestTrainingSummaryOnlyCoversEightWeeks(t *testing.T) {
	// The bug: this summed the entire activity history and divided by eight.
	// With three years of data it reported roughly six times the athlete's
	// real weekly volume to every model that reads it — including the one
	// designing their block.
	now := time.Date(2026, 9, 5, 12, 0, 0, 0, time.UTC)
	var acts []Activity
	// One hour of running a week for three years.
	for w := 0; w < 156; w++ {
		acts = append(acts, Activity{
			Sport: "run", DurationS: 3600,
			StartTime: now.AddDate(0, 0, -w*7),
		})
	}

	got := summariseTrainingByDiscipline(acts, User{}, now)
	if len(got) != 1 {
		t.Fatalf("got %d disciplines", len(got))
	}
	mins := got[0]["weekly_minutes"].(int)
	if mins < 50 || mins > 70 {
		t.Errorf("weekly_minutes = %d, want about 60 — three years of history "+
			"is being counted as eight weeks", mins)
	}
	if n := got[0]["sessions_8wk"].(int); n > 10 {
		t.Errorf("sessions_8wk = %d; eight weeks of weekly runs is about 8", n)
	}
}

func TestOldActivitiesDoNotCountAsCurrentForm(t *testing.T) {
	// An athlete who trained hard last year and stopped should read as
	// detrained, not as their old self.
	now := time.Date(2026, 9, 5, 12, 0, 0, 0, time.UTC)
	acts := []Activity{
		// A big block a year ago.
		{Sport: "bike", DurationS: 10800, StartTime: now.AddDate(-1, 0, 0)},
		{Sport: "bike", DurationS: 10800, StartTime: now.AddDate(-1, 0, -7)},
		// One easy ride last week.
		{Sport: "bike", DurationS: 1800, StartTime: now.AddDate(0, 0, -7)},
	}
	got := summariseTrainingByDiscipline(acts, User{}, now)
	if len(got) != 1 {
		t.Fatalf("got %d disciplines", len(got))
	}
	if n := got[0]["sessions_8wk"].(int); n != 1 {
		t.Errorf("sessions_8wk = %d, want 1 — last year's block is not current form", n)
	}
}

func TestAnEmptyWindowReportsNothing(t *testing.T) {
	// Nothing recent must read as no training, not as an absent discipline
	// that silently keeps its old numbers.
	now := time.Date(2026, 9, 5, 12, 0, 0, 0, time.UTC)
	acts := []Activity{
		{Sport: "run", DurationS: 3600, StartTime: now.AddDate(0, 0, -200)},
	}
	if got := summariseTrainingByDiscipline(acts, User{}, now); len(got) != 0 {
		t.Errorf("stale activities produced a summary: %+v", got)
	}
}
