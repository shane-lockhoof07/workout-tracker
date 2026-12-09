package internal

import (
	"strings"
	"testing"
)

// A hunt from last autumn went on justifying rucking indefinitely, because
// "has a hunt" never asked whether the hunt was still ahead.
func TestPastHuntNoLongerJustifiesRucking(t *testing.T) {
	events := []Event{{ID: 1, Name: "Elk hunt", Kind: "hunt", Date: "2025-10-01"}}
	live := currentEvents(events, "2026-12-08")
	if len(live) != 0 {
		t.Fatalf("a past hunt should not be current, got %v", live)
	}
	g := disciplineGuidance(live)
	if !hasString(g.Discouraged, "ruck") {
		t.Errorf("with the hunt over, rucking should be discouraged; got %v", g.Discouraged)
	}
}

// A multi-day event is current until its last day, not its first.
func TestMultiDayEventIsCurrentUntilItEnds(t *testing.T) {
	e := Event{Kind: "hunt", Date: "2026-12-01", EndDate: "2026-12-12"}
	if eventIsPast(e, "2026-12-08") {
		t.Error("a hunt that ends on the 12th is not over on the 8th")
	}
	if !eventIsPast(e, "2026-12-13") {
		t.Error("it is over on the 13th")
	}
	got := upcomingEventsFor([]Event{e}, "2026-12-06")
	if len(got) != 1 || got[0]["in_progress"] != true {
		t.Errorf("an event under way should be reported as in progress, got %v", got)
	}
}

// A goal in a specific discipline is a reason to train it, hunt or no hunt.
func TestGoalJustifiesRucking(t *testing.T) {
	goals := []Goal{{Name: "Carry 50 lb for 10 mi", Discipline: "ruck", Active: true}}
	g := disciplineGuidance(nil, goals...)
	if hasString(g.Discouraged, "ruck") {
		t.Errorf("a rucking goal should justify rucking, got %v", g.Discouraged)
	}
	if !hasString(g.Discouraged, "hike") {
		t.Errorf("it should not justify hiking too, got %v", g.Discouraged)
	}
	if w := UnjustifiedSessions([]PlannedSession{{Sport: "ruck"}}, nil, goals...); len(w) != 0 {
		t.Errorf("no warning expected for a ruck the goal calls for, got %v", w)
	}
}

func TestCurrentGoals(t *testing.T) {
	today := "2026-12-08"
	pastEvent, futureEvent := 1, 2
	events := []Event{
		{ID: pastEvent, Date: "2026-06-01"},
		{ID: futureEvent, Date: "2027-05-01"},
	}
	goals := []Goal{
		{ID: 10, Name: "open-ended", Active: true},
		{ID: 11, Name: "dated, ahead", Active: true, TargetDate: "2027-01-01"},
		{ID: 12, Name: "dated, past", Active: true, TargetDate: "2026-11-01"},
		{ID: 13, Name: "inactive", Active: false},
		{ID: 14, Name: "for past event", Active: true, EventID: &pastEvent},
		{ID: 15, Name: "for future event", Active: true, EventID: &futureEvent},
	}
	got := map[int]bool{}
	for _, g := range currentGoals(goals, events, today) {
		got[g.ID] = true
	}
	for id, want := range map[int]bool{10: true, 11: true, 12: false, 13: false, 14: false, 15: true} {
		if got[id] != want {
			t.Errorf("goal %d current = %v, want %v", id, got[id], want)
		}
	}
}

// Goals reach the brief as intent, with progress where it is measurable and
// the event they serve by name.
func TestGoalsForBrief(t *testing.T) {
	ev := 7
	out := goalsForBrief([]Goal{{
		Name: "Squat 1.5x bodyweight", Priority: "B", Kind: "performance",
		Discipline: "strength", CurrentValue: 225, TargetValue: 275, Unit: "lb",
		EventID: &ev,
	}}, []Event{{ID: ev, Name: "Spring meet"}})
	if len(out) != 1 {
		t.Fatalf("want one goal, got %v", out)
	}
	g := out[0]
	if g["target"] != 275.0 || g["current"] != 225.0 || g["unit"] != "lb" {
		t.Errorf("progress missing: %v", g)
	}
	if g["for_event"] != "Spring meet" {
		t.Errorf("for_event = %v", g["for_event"])
	}
	if goalsForBrief(nil, nil) != nil {
		t.Error("no goals should leave the field out of the brief")
	}
}

// The athlete's free text in a week brief is redacted like everything else
// that goes to a provider.
func TestWeekFreeTextIsRedacted(t *testing.T) {
	users := []User{{ID: 1, Name: "Alex Example", Username: "alex"}, {ID: 2, Name: "Sam Sample", Username: "sam"}}
	red := NewRedactor(users, 1, true)
	b := WeekBrief{
		UpcomingEvents: []map[string]any{{"name": "Hunt with Sam Sample"}},
		Goals:          []map[string]any{{"name": "Keep up with Sam Sample"}},
		Answers:        []WeekAnswer{{Question: "Who?", Answer: "Sam Sample"}},
	}
	redactWeekFreeText(red, &b)
	for _, s := range []string{
		b.UpcomingEvents[0]["name"].(string), b.Goals[0]["name"].(string), b.Answers[0].Answer,
	} {
		if strings.Contains(s, "Sam Sample") {
			t.Errorf("name leaked: %q", s)
		}
	}
}

func hasString(xs []string, x string) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}
