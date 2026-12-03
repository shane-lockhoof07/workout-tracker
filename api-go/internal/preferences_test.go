package internal

import (
	"strings"
	"testing"
	"time"
)

func TestPreferencesValidate(t *testing.T) {
	p := PlanPreferences{SessionsPerWeek: map[string]FrequencyPref{
		"Swim": {Max: 1}, "bike": {Min: 0, Max: 0}, "run": {Min: 2, Max: 4},
	}, Notes: "  very comfortable swimming  "}
	if err := p.Normalize(); err != nil {
		t.Fatal(err)
	}
	if _, ok := p.SessionsPerWeek["bike"]; ok {
		t.Error("an unbounded discipline should be dropped, not stored as 0/0")
	}
	if p.SessionsPerWeek["swim"].Max != 1 || p.Notes != "very comfortable swimming" {
		t.Errorf("normalised = %+v", p)
	}
	for _, bad := range []PlanPreferences{
		{SessionsPerWeek: map[string]FrequencyPref{"run": {Min: 3, Max: 2}}},
		{SessionsPerWeek: map[string]FrequencyPref{"yoga": {Max: 1}}},
		{Notes: strings.Repeat("x", 1001)},
	} {
		if err := bad.Normalize(); err == nil {
			t.Errorf("%+v should be rejected", bad)
		}
	}
}

// One swim a week counts the swim already done this week.
func TestPreferenceWarningsCountTheWholeWeek(t *testing.T) {
	p := &PlanPreferences{SessionsPerWeek: map[string]FrequencyPref{"swim": {Max: 1}, "bike": {Min: 3}}}
	done := []PlannedSession{{Sport: "swim", Status: "completed"}}
	proposal := []PlannedSession{{Sport: "swim"}, {Sport: "bike"}, {Sport: "bike"}, {Sport: "run"}}
	ws := PreferenceWarnings(weekSessionsWith(done, proposal), p)
	if len(ws) != 2 {
		t.Fatalf("warnings = %+v, want too many swims and too few rides", ws)
	}
	if !strings.Contains(ws[0].Message, "bike") || !strings.Contains(ws[1].Message, "at most 1") {
		t.Errorf("warnings = %+v", ws)
	}
	if got := PreferenceWarnings([]PlannedSession{{Sport: "swim"}, {Sport: "bike"}, {Sport: "bike"}, {Sport: "bike"}}, p); len(got) != 0 {
		t.Errorf("a week within the preferences was flagged: %+v", got)
	}
	if PreferenceWarnings(proposal, nil) != nil {
		t.Error("no preferences, no warnings")
	}
}

// A swim cap the athlete chose is not a gap in the plan.
func TestPlanCheckRespectsAChosenSwimCap(t *testing.T) {
	now := time.Date(2026, 9, 10, 12, 0, 0, 0, time.Local)
	ev := &Event{ID: 1, Kind: "triathlon_70.3", Date: "2026-12-06"}
	b := TrainingBlock{Weeks: []BlockWeek{
		{Index: 1, WeekStart: "2026-09-06", Phase: PhaseBuild, Hours: 8},
		{Index: 2, WeekStart: "2026-09-13", Phase: PhaseTaper, Hours: 5},
	}}
	sessions := []PlannedSession{{Date: "2026-09-08", Sport: "swim", DurationMin: 40}}
	status := func(p *PlanPreferences) string {
		for _, c := range AuditPlan(AuditInput{Event: ev, Block: &b, Sessions: sessions,
			PlannerConfigured: true, Now: now, Preferences: p}).Checks {
			if c.ID == "swim_frequency" {
				return c.Status
			}
		}
		return ""
	}
	if got := status(nil); got != AuditWarn {
		t.Errorf("one swim a week without a preference = %s, want warn", got)
	}
	if got := status(&PlanPreferences{SessionsPerWeek: map[string]FrequencyPref{"swim": {Max: 1}}}); got != AuditPass {
		t.Errorf("one swim a week by choice = %s, want pass", got)
	}
}
