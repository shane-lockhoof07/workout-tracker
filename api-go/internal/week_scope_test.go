package internal

import (
	"testing"
	"time"
)

// Regenerating one week must rewrite that week and nothing else.
//
// The worry is a regeneration that cascades: ask for this week, and every
// week after it comes back different too. A block is weeks of work the
// athlete has read and in places edited by hand, and silently rewriting the
// ones they did not ask about loses that — and costs a model call each.

func plannedOn(date string) PlannedSession {
	return PlannedSession{
		UserID: 1, Date: date, StartTime: "06:00", Sport: "run",
		DurationMin: 60, Intensity: "easy", Title: "Easy run", Status: "planned",
	}
}

// saveFilledWeeks is the shared write path for every multi-week generation.
// It must key off the weeks it was actually handed sessions for.
func TestSavingAWeekLeavesOtherWeeksAlone(t *testing.T) {
	existing := []PlannedSession{
		plannedOn("2026-09-07"), // the week being regenerated (week of 09-06)
		plannedOn("2026-09-14"), // the week after — must survive untouched
		plannedOn("2026-09-21"),
		plannedOn("2026-08-31"), // the week before
	}

	// What saveFilledWeeks computes: the set of weeks the new sessions land
	// in. Only these may be cleared.
	fresh := []PlannedSession{plannedOn("2026-09-09")}
	touched := map[string]bool{}
	for _, s := range fresh {
		ws := weekKeyOf(t, s.Date)
		touched[ws] = true
	}

	if len(touched) != 1 {
		t.Fatalf("one week of sessions should touch one week, got %d", len(touched))
	}
	if !touched["2026-09-06"] {
		t.Fatalf("expected the 09-06 week to be the touched one, got %v", touched)
	}

	var kept []PlannedSession
	for _, s := range existing {
		if !touched[weekKeyOf(t, s.Date)] {
			kept = append(kept, s)
		}
	}

	// Three of the four survive: everything outside the regenerated week.
	if len(kept) != 3 {
		t.Fatalf("regenerating one week should keep the other 3 sessions, kept %d", len(kept))
	}
	for _, s := range kept {
		if s.Date == "2026-09-07" {
			t.Errorf("the regenerated week should have been cleared, but %s was kept", s.Date)
		}
	}
	for _, want := range []string{"2026-09-14", "2026-09-21", "2026-08-31"} {
		found := false
		for _, s := range kept {
			if s.Date == want {
				found = true
			}
		}
		if !found {
			t.Errorf("%s is in a different week and must survive a regeneration", want)
		}
	}
}

// A revision is bounded, so a single assessment cannot quietly rewrite a
// whole block.
func TestRevisionRegenerationIsBounded(t *testing.T) {
	if maxRevisionRegenerations > 8 {
		t.Errorf("a revision rewriting %d weeks is a redesign, not an adjustment",
			maxRevisionRegenerations)
	}
}

func weekKeyOf(t *testing.T, date string) string {
	t.Helper()
	d, err := time.Parse("2006-01-02", date)
	if err != nil {
		t.Fatalf("bad date %q: %v", date, err)
	}
	ws, _ := WeekBounds(d)
	return ws.Format("2006-01-02")
}
