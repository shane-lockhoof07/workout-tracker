package internal

import "testing"

// A committed proposal is the one path where session data comes back from the
// browser rather than from a model or the store. Whatever the client sends has
// to be clamped the same way model output is.

func TestProposalDatesAreClampedToTheWeek(t *testing.T) {
	// A session dated outside the week — whether from a stale proposal or a
	// tampered request — must not land on another week's calendar.
	proposal := []PlannedSession{
		{Date: "2026-09-08", StartTime: "06:00", Sport: "run", DurationMin: 60},
		{Date: "2026-12-25", StartTime: "06:00", Sport: "bike", DurationMin: 90},
	}
	got, problems := ValidateWeekSessions(proposal, "2026-09-06")

	for _, s := range got {
		if s.Date < "2026-09-06" || s.Date > "2026-09-12" {
			t.Errorf("session escaped the week: %s", s.Date)
		}
	}
	if len(problems) == 0 {
		t.Error("a date outside the week should be reported, not silently moved")
	}
}

// Zero-duration sessions are a structural error rather than a choice, and a
// proposal carrying one would otherwise be stored as an unschedulable entry.
func TestProposalZeroDurationIsRepaired(t *testing.T) {
	proposal := []PlannedSession{
		{Date: "2026-09-08", StartTime: "06:00", Sport: "run", DurationMin: 0},
	}
	got, _ := ValidateWeekSessions(proposal, "2026-09-06")
	if len(got) > 0 && got[0].DurationMin <= 0 {
		t.Errorf("zero-duration session survived validation: %+v", got[0])
	}
}
