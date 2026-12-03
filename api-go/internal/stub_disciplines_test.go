package internal

import (
	"strings"
	"testing"
)

// Alex's calendar has no hunt, the brief said "do not prescribe rucking",
// and the built-in generator handed her a week of rucks anyway. The share is
// derived from recent training, and her recent training was full of rucks
// from the plans that caused this in the first place — so the fallback
// laundered the original mistake into a habit.

func briefWithRecent(bySport map[string]int, g *DisciplineGuidance) WeekBrief {
	var recent []map[string]any
	for d, m := range bySport {
		recent = append(recent, map[string]any{"discipline": d, "weekly_minutes": m})
	}
	return WeekBrief{
		Mode: "block", TargetHours: 5, WeekStart: "2026-09-06",
		RecentByDisc: recent,
		Disciplines:  g,
		Availability: []DayAvailability{
			{Date: "2026-09-06", Weekday: "Sun", Windows: []string{"08:00–11:00"}},
			{Date: "2026-09-07", Weekday: "Mon", Windows: []string{"06:00–08:00"}},
			{Date: "2026-09-08", Weekday: "Tue", Windows: []string{"06:00–08:00"}},
			{Date: "2026-09-09", Weekday: "Wed", Windows: []string{"06:00–08:00"}},
			{Date: "2026-09-10", Weekday: "Thu", Windows: []string{"06:00–08:00"}},
			{Date: "2026-09-11", Weekday: "Fri", Windows: []string{"06:00–08:00"}},
			{Date: "2026-09-12", Weekday: "Sat", Windows: []string{"08:00–11:00"}},
		},
	}
}

func TestStubDoesNotPrescribeADiscouragedDiscipline(t *testing.T) {
	g := disciplineGuidance(nil) // no events at all: rucking is unjustified
	if len(g.Discouraged) == 0 {
		t.Fatal("precondition: rucking should be discouraged with no events")
	}

	// Recent training is mostly rucking — exactly Alex's situation.
	b := briefWithRecent(map[string]int{"ruck": 300, "run": 60, "bike": 40}, &g)
	res := StubWeek(b)

	if len(res.Sessions) == 0 {
		t.Fatal("the fallback must still produce a week")
	}
	for _, s := range res.Sessions {
		if strings.EqualFold(s.Sport, "ruck") {
			t.Errorf("the built-in generator prescribed a ruck despite the "+
				"brief discouraging it: %+v", s)
		}
	}
}

// The guidance must not empty the week: dropping every discipline the athlete
// has been doing has to leave something to train.
func TestStubStillProducesAWeekWhenEverythingRecentIsDiscouraged(t *testing.T) {
	g := disciplineGuidance(nil)
	b := briefWithRecent(map[string]int{"ruck": 300}, &g)

	res := StubWeek(b)
	if len(res.Sessions) == 0 {
		t.Fatal("want a usable week, got none")
	}
	for _, s := range res.Sessions {
		if strings.EqualFold(s.Sport, "ruck") {
			t.Errorf("ruck survived: %+v", s)
		}
	}
}

// An athlete who does have a hunt keeps their rucks.
func TestStubKeepsRuckingWhenAHuntJustifiesIt(t *testing.T) {
	g := disciplineGuidance([]Event{{Kind: "hunt", Date: "2026-10-12"}})
	if len(g.Discouraged) != 0 {
		t.Fatalf("precondition: a hunt justifies rucking, got %v", g.Discouraged)
	}

	b := briefWithRecent(map[string]int{"ruck": 300, "run": 60}, &g)
	res := StubWeek(b)

	found := false
	for _, s := range res.Sessions {
		if strings.EqualFold(s.Sport, "ruck") {
			found = true
		}
	}
	if !found {
		t.Error("a hunting athlete's week lost its rucking")
	}
}

// No guidance at all must behave exactly as before.
func TestStubIsUnchangedWithoutGuidance(t *testing.T) {
	b := briefWithRecent(map[string]int{"ruck": 300, "run": 60}, nil)
	if res := StubWeek(b); len(res.Sessions) == 0 {
		t.Fatal("want a week, got none")
	}
}

// A fallback that does not say why it happened is worse than a failure: the
// athlete gets "ruck 34 min" where they expected a written session, with
// nothing to explain it. Earlier in this project the same silence hid a
// schema bug for hours behind plausible-looking output.
func TestStubWeekCarriesNoReasonByDefault(t *testing.T) {
	// StubWeek itself does not know why it was called; the caller sets that.
	if got := StubWeek(briefWithRecent(map[string]int{"run": 60}, nil)); got.StubReason != "" {
		t.Errorf("want empty, got %q", got.StubReason)
	}
}

func TestNoPlannerIsReportedAsTheReason(t *testing.T) {
	a := &API{Planner: nil}
	setup := &weekPlanSetup{weekStart: "2026-09-06"}
	got := a.runWeekGeneration(1, setup, briefWithRecent(map[string]int{"run": 60}, nil))

	if got.StubReason == "" {
		t.Fatal("a stubbed week must say why it was stubbed")
	}
	if !strings.Contains(got.StubReason, "PLANNER_SERVICE_URL") {
		t.Errorf("the reason should name what to fix, got %q", got.StubReason)
	}
}

// Hiking has to be dropped by the built-in generator too. The share is derived
// from recent training, and an athlete who was handed hikes by mistake has a
// history full of them — so without this the fallback keeps handing out more.
func TestStubDropsHikingForANonHunter(t *testing.T) {
	g := disciplineGuidance([]Event{
		{Kind: "triathlon_70.3", Date: "2026-12-06"},
	})
	// Recent training dominated by hiking, which is exactly the real case.
	b := briefWithRecent(map[string]int{"hike": 400, "bike": 70, "run": 50}, &g)

	res := StubWeek(b)
	if len(res.Sessions) == 0 {
		t.Fatal("the fallback must still produce a week")
	}
	for _, s := range res.Sessions {
		if strings.EqualFold(s.Sport, "hike") || strings.EqualFold(s.Sport, "ruck") {
			t.Errorf("hunt-specific work prescribed to a triathlete: %+v", s)
		}
	}
}

// Running survives, so the trail-run substitute is always reachable.
func TestStubKeepsRunningForANonHunter(t *testing.T) {
	g := disciplineGuidance([]Event{{Kind: "triathlon_70.3", Date: "2026-12-06"}})
	b := briefWithRecent(map[string]int{"hike": 400, "run": 120}, &g)

	found := false
	for _, s := range StubWeek(b).Sessions {
		if strings.EqualFold(s.Sport, "run") {
			found = true
		}
	}
	if !found {
		t.Error("running was lost — it is the substitute for the dropped hiking")
	}
}
