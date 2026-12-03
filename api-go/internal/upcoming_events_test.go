package internal

import (
	"strings"
	"testing"
)

// Both athletes had a 70.3 on the calendar and the generate dialog said
// "Maintenance — no event on the calendar". Mode is decided by the training
// block, which is correct, but the brief then told the model there was
// nothing to train for — which was false, and produced a week that ignored
// the race entirely.

func TestUpcomingEventsAreReportedWithoutABlock(t *testing.T) {
	events := []Event{
		{Name: "Desert Springs 70.3", Kind: "triathlon_70.3", Date: "2026-12-06", Priority: "A"},
	}
	got := upcomingEventsFor(events, "2026-09-06")

	if len(got) != 1 {
		t.Fatalf("want the event reported, got %v", got)
	}
	if got[0]["name"] != "Desert Springs 70.3" {
		t.Errorf("name = %v", got[0]["name"])
	}
	// 2026-09-06 to 2026-12-06 is 91 days — the athlete is 13 weeks out.
	if got[0]["weeks_away"] != 13 {
		t.Errorf("weeks_away = %v, want 13", got[0]["weeks_away"])
	}
}

// Events already past say nothing about next week.
func TestPastEventsAreNotReported(t *testing.T) {
	events := []Event{
		{Name: "Old race", Kind: "run", Date: "2026-05-01"},
		{Name: "Desert Springs 70.3", Kind: "triathlon_70.3", Date: "2026-12-06"},
	}
	got := upcomingEventsFor(events, "2026-09-06")
	if len(got) != 1 || got[0]["name"] != "Desert Springs 70.3" {
		t.Fatalf("only the future event should appear, got %v", got)
	}
}

// Nearest first: a model writing one week cares most about what is closest.
func TestUpcomingEventsAreNearestFirst(t *testing.T) {
	events := []Event{
		{Name: "Desert Springs 70.3", Kind: "triathlon_70.3", Date: "2026-12-06"},
		{Name: "Deer Hunt", Kind: "hunt", Date: "2026-10-16"},
		{Name: "Bear Hunt", Kind: "hunt", Date: "2026-11-02"},
	}
	got := upcomingEventsFor(events, "2026-09-06")
	want := []string{"Deer Hunt", "Bear Hunt", "Desert Springs 70.3"}
	for i, w := range want {
		if got[i]["name"] != w {
			t.Errorf("position %d = %v, want %s", i, got[i]["name"], w)
		}
	}
}

// An empty calendar must stay empty rather than becoming an empty list in the
// JSON, which the model would have to read past.
func TestNoEventsReportsNothing(t *testing.T) {
	if got := upcomingEventsFor(nil, "2026-09-06"); got != nil {
		t.Errorf("want nil, got %v", got)
	}
}

// The dialog has to explain itself. "No event on the calendar" next to a
// visible 70.3 is the thing that prompted this whole fix.
func TestPreviewSaysWhyItIsMaintenanceDespiteAnEvent(t *testing.T) {
	setup := &weekPlanSetup{
		weekStart: "2026-09-06",
		brief: WeekBrief{
			Mode: "maintenance", MaintenanceHours: 6.3,
			UpcomingEvents: upcomingEventsFor([]Event{
				{Name: "Desert Springs 70.3", Kind: "triathlon_70.3", Date: "2026-12-06"},
			}, "2026-09-06"),
		},
	}
	facts := weekPreview(setup)["facts"]

	mode := factValue(facts, "Mode")
	if !strings.Contains(mode, "Desert Springs 70.3") {
		t.Errorf("the dialog must name the event it is not planning for: %q", mode)
	}
	if strings.Contains(mode, "no event on the calendar") {
		t.Errorf("that claim is false when an event exists: %q", mode)
	}
	if v := factValue(facts, "Not planned for"); !strings.Contains(v, "Goals & Events") {
		t.Errorf("the dialog should say how to fix it, got %q", v)
	}
}

// With a genuinely empty calendar the old wording is still the right wording.
func TestPreviewStillSaysNoEventWhenThereIsNone(t *testing.T) {
	setup := &weekPlanSetup{
		weekStart: "2026-09-06",
		brief:     WeekBrief{Mode: "maintenance", MaintenanceHours: 6.3},
	}
	mode := factValue(weekPreview(setup)["facts"], "Mode")
	if !strings.Contains(mode, "no event on the calendar") {
		t.Errorf("got %q", mode)
	}
}
