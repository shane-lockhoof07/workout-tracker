package internal

import (
	"strings"
	"testing"
)

// The preview is the first thing the generate dialog shows, and its job is to
// let the athlete catch a wrong assumption before spending a model call on it.
// A preview that describes a different week than the one generated would be
// worse than no preview, so these check it reports the brief it is given.

func factValue(facts any, label string) string {
	fs, ok := facts.([]map[string]string)
	if !ok {
		return ""
	}
	for _, f := range fs {
		if f["label"] == label {
			return f["value"]
		}
	}
	return ""
}

func TestPreviewDescribesABlockWeek(t *testing.T) {
	setup := &weekPlanSetup{
		weekStart: "2026-09-06", weekEnd: "2026-09-12",
		ev: &Event{Name: "Lakeside 70.3", Kind: "triathlon_70.3", Date: "2026-11-30"},
		brief: WeekBrief{
			Mode: "block", Phase: "build", TargetHours: 9.5,
			Focus: "Race-specific intensity", WeekIndex: 3, TotalWeeks: 12,
			Event: map[string]any{"weeks_away": 12},
			Availability: []DayAvailability{
				{Date: "2026-09-06", Windows: []string{"08:00-11:00"}},
				{Date: "2026-09-07", Windows: []string{"17:00-19:00"}, Note: "NIGHT SHIFT"},
				{Date: "2026-09-08"},
			},
		},
	}
	out := weekPreview(setup)

	if got := out["mode"]; got != "block" {
		t.Errorf("mode = %v, want block", got)
	}
	if got := factValue(out["facts"], "Phase"); got != "build" {
		t.Errorf("Phase = %q", got)
	}
	if got := factValue(out["facts"], "Week"); got != "4 of 12" {
		t.Errorf("Week = %q, want '4 of 12'", got)
	}
	if got := factValue(out["facts"], "Target volume"); !strings.Contains(got, "9.5") {
		t.Errorf("Target volume = %q", got)
	}
	// Two of the three days have a window; the preview must not count the
	// empty one, because availability is the constraint athletes check first.
	if got := factValue(out["facts"], "Days available"); got != "2 of 7" {
		t.Errorf("Days available = %q, want '2 of 7'", got)
	}
	if got := factValue(out["facts"], "Work days to plan around"); got != "1" {
		t.Errorf("Work days = %q, want 1", got)
	}
	if got := factValue(out["facts"], "Event"); !strings.Contains(got, "Lakeside") {
		t.Errorf("Event = %q", got)
	}
}

func TestPreviewDescribesAMaintenanceWeek(t *testing.T) {
	setup := &weekPlanSetup{
		weekStart: "2026-09-06", weekEnd: "2026-09-12",
		brief: WeekBrief{Mode: "maintenance", MaintenanceHours: 6.5},
	}
	out := weekPreview(setup)

	if got := factValue(out["facts"], "Mode"); !strings.Contains(got, "Maintenance") {
		t.Errorf("Mode = %q", got)
	}
	if got := factValue(out["facts"], "Target volume"); !strings.Contains(got, "6.5") {
		t.Errorf("Target volume = %q", got)
	}
	// A maintenance week has no phase to report, and inventing one would be a
	// lie about what the model is told.
	if got := factValue(out["facts"], "Phase"); got != "" {
		t.Errorf("maintenance week should have no phase, got %q", got)
	}
}

// A recovery week is the one an athlete is most likely to think is a mistake,
// so it has to be named rather than left as "build".
func TestPreviewNamesARecoveryWeek(t *testing.T) {
	setup := &weekPlanSetup{
		weekStart: "2026-09-06",
		brief:     WeekBrief{Mode: "block", Phase: "base", Recovery: true, TargetHours: 5},
	}
	if got := factValue(weekPreview(setup)["facts"], "Phase"); !strings.Contains(got, "recovery") {
		t.Errorf("Phase = %q, want it to mention recovery", got)
	}
}

func TestPreviewReportsLastWeekCompliance(t *testing.T) {
	setup := &weekPlanSetup{
		weekStart: "2026-09-06",
		brief: WeekBrief{
			Mode: "maintenance",
			LastWeek: []map[string]any{
				{"status": "completed"}, {"status": "modified"},
				{"status": "missed"}, {"status": "planned"},
			},
		},
	}
	if got := factValue(weekPreview(setup)["facts"], "Last week"); got != "2 of 4 sessions completed" {
		t.Errorf("Last week = %q, want '2 of 4 sessions completed'", got)
	}
}

// The discipline guidance is shown so the athlete can see why no ruck appears
// — otherwise its absence looks like the model forgetting.
func TestPreviewSurfacesDisciplineGuidance(t *testing.T) {
	g := disciplineGuidance(nil)
	setup := &weekPlanSetup{
		weekStart: "2026-09-06",
		brief:     WeekBrief{Mode: "maintenance", Disciplines: &g},
	}
	if got := factValue(weekPreview(setup)["facts"], "Discipline guidance"); !strings.Contains(got, "rucking") {
		t.Errorf("guidance = %q", got)
	}
}
