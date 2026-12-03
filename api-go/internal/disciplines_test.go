package internal

import (
	"strings"
	"testing"
)

// The bug this file exists for: an athlete with no hunt on the calendar was
// still being prescribed loaded carries, because nothing in the brief ever
// said not to.

func TestNoHuntDiscouragesRucking(t *testing.T) {
	events := []Event{
		{Kind: "triathlon_70.3", Name: "Lakeside", Date: "2026-06-13"},
	}
	g := disciplineGuidance(events)

	if !discourages(g.Discouraged, "ruck") {
		t.Fatalf("want ruck discouraged, got %v", g.Discouraged)
	}
	// The model is given the reason, not just the prohibition — that is what
	// lets it still honour an explicit request from the athlete.
	if !strings.Contains(g.Note, "hunting") {
		t.Errorf("note should explain why, got %q", g.Note)
	}
}

func TestHuntJustifiesRucking(t *testing.T) {
	events := []Event{
		{Kind: "hunt", Name: "Elk", Date: "2026-10-01"},
	}
	if g := disciplineGuidance(events); len(g.Discouraged) != 0 {
		t.Fatalf("a hunt justifies rucking, got %v", g.Discouraged)
	}
}

// A ruck leg on a multi-sport event justifies rucking even when the event
// kind itself does not.
func TestRuckSubEventJustifiesRucking(t *testing.T) {
	events := []Event{{
		Kind: "other", Name: "Mountain challenge", Date: "2026-08-01",
		SubEvents: []SubEvent{{Discipline: "ruck", DistanceM: 20000}},
	}}
	// About rucking specifically: hiking is judged on its own terms, and a
	// ruck leg says nothing about whether this athlete should be hiking.
	if g := disciplineGuidance(events); discourages(g.Discouraged, "ruck") {
		t.Fatalf("a ruck leg justifies rucking, got %v", g.Discouraged)
	}
}

// No events at all is the onboarding case, and the maintenance case after an
// event passes. Neither justifies rucking.
func TestNoEventsDiscouragesRucking(t *testing.T) {
	if g := disciplineGuidance(nil); !discourages(g.Discouraged, "ruck") {
		t.Fatalf("want ruck discouraged with no events, got %v", g.Discouraged)
	}
}

// Swimming is deliberately not suppressed: it is the standard low-impact
// substitute for an injured runner, and a standalone swim race is entered as
// "other", so suppressing it would misfire.
func TestSwimmingIsNeverDiscouraged(t *testing.T) {
	g := disciplineGuidance([]Event{{Kind: "run", Date: "2026-05-01"}})
	for _, d := range g.Discouraged {
		if d == "swim" {
			t.Fatal("swimming should not be suppressed")
		}
	}
}

func TestUnjustifiedSessionsWarnsOncePerDiscipline(t *testing.T) {
	events := []Event{{Kind: "run", Name: "Half", Date: "2026-05-01"}}
	sessions := []PlannedSession{
		{Sport: "ruck", Date: "2026-01-05"},
		{Sport: "ruck", Date: "2026-01-08"},
		{Sport: "run", Date: "2026-01-06"},
	}
	w := UnjustifiedSessions(sessions, events)
	if len(w) != 1 {
		t.Fatalf("want one warning for two rucks, got %v", w)
	}
	if !strings.Contains(w[0], "ruck") {
		t.Errorf("warning should name the discipline, got %q", w[0])
	}
}

func TestUnjustifiedSessionsSilentWhenJustified(t *testing.T) {
	events := []Event{{Kind: "hunt", Date: "2026-10-01"}}
	sessions := []PlannedSession{{Sport: "ruck", Date: "2026-01-05"}}
	if w := UnjustifiedSessions(sessions, events); len(w) != 0 {
		t.Fatalf("want no warnings, got %v", w)
	}
}

// discourages reports whether the guidance names a discipline. Named for what
// it asks rather than as a generic helper — `contains` is already taken by a
// substring check in linking_test.go.
func discourages(xs []string, want string) bool {
	for _, x := range xs {
		if x == want {
			return true
		}
	}
	return false
}

// Hiking is hunt preparation too, and it is the subtler of the two: it looks
// like general aerobic work, so it slid past the ruck rule and kept appearing
// in a triathlete's week. For an athlete with no hunt it is slower running
// with none of the specificity.
func TestNoHuntAlsoDiscouragesHiking(t *testing.T) {
	g := disciplineGuidance([]Event{
		{Kind: "triathlon_70.3", Name: "Desert Springs", Date: "2026-12-06"},
	})

	if !discourages(g.Discouraged, "hike") {
		t.Errorf("want hiking discouraged for a non-hunter, got %v", g.Discouraged)
	}
	if !strings.Contains(g.Note, "trail run") {
		t.Errorf("the guidance should point at the alternative, got %q", g.Note)
	}
}

func TestHuntJustifiesHiking(t *testing.T) {
	g := disciplineGuidance([]Event{{Kind: "hunt", Date: "2026-10-16"}})
	if discourages(g.Discouraged, "hike") {
		t.Errorf("a hunting athlete keeps their hiking, got %v", g.Discouraged)
	}
}

// The point of the whole change: running is never suppressed, so a trail run
// remains available to everyone. Trail is a *run* venue, not a hike venue.
func TestRunningIsNeverDiscouraged(t *testing.T) {
	g := disciplineGuidance([]Event{{Kind: "triathlon_70.3", Date: "2026-12-06"}})
	if discourages(g.Discouraged, "run") {
		t.Fatal("running must never be suppressed")
	}

	// And the trail venue survives pruning, so "run on a trail" is still
	// expressible for an athlete who cannot hike.
	b := WeekBrief{Disciplines: &g}
	for _, v := range Venues {
		b.Venues = append(b.Venues, map[string]any{"id": v.ID, "sport": v.Sport})
	}
	pruneVenues(&b)

	var trail bool
	for _, v := range b.Venues {
		if v["id"] == "trail" {
			trail = true
		}
		if v["sport"] == "hike" {
			t.Errorf("a hike venue survived: %v", v)
		}
	}
	if !trail {
		t.Error("the mountain trail venue was pruned — trail runs are the whole point")
	}
}
