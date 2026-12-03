package internal

import (
	"strings"
	"testing"
	"time"
)

// What went wrong in production: both athletes trained most weeks, but almost
// nothing matched the plan, so compliance read 0–50%. Each weekly revision
// treated that as "the plan is too big" and cut it — every cut inside the
// half-per-revision bound, together taking build weeks from 6–9h to 3–4h, a
// taper bigger than every build week, and a generated week with three empty
// weekdays.

func offPlanWeek() ([]PlannedSession, []Activity) {
	sessions := []PlannedSession{
		{ID: 1, Date: "2026-09-27", Sport: "swim", DurationMin: 25, Status: "missed"},
		{ID: 2, Date: "2026-09-29", Sport: "run", DurationMin: 35, Status: "missed"},
		{ID: 3, Date: "2026-09-30", Sport: "swim", DurationMin: 20, Status: "missed"},
		{ID: 4, Date: "2026-10-02", Sport: "swim", DurationMin: 25, Status: "missed"},
		{ID: 5, Date: "2026-10-03", Sport: "bike", DurationMin: 75, Status: "missed", Key: true},
	}
	at := func(id int, day int, sport string, mins int) Activity {
		return Activity{ID: id, Sport: sport, DurationS: mins * 60,
			StartTime: time.Date(2026, 9, day, 18, 0, 0, 0, time.Local)}
	}
	acts := []Activity{
		at(10, 28, "run", 40), at(11, 29, "run", 98), at(12, 30, "run", 30),
		at(13, 30, "swim", 28), at(14, 27, "hike", 65),
	}
	return sessions, acts
}

func TestTrainingThatMissedThePlanIsOffPlanNotIdle(t *testing.T) {
	sessions, acts := offPlanWeek()
	c := ComputeCompliance("2026-09-27", sessions, acts)
	if c.CompliancePct != 0 {
		t.Fatalf("precondition: completion = %.0f", c.CompliancePct)
	}
	if !c.OffPlan {
		t.Errorf("196 min of swim/run against 180 planned is training off-plan, "+
			"not a plan that is too big (planned %d, actual %d)",
			c.PlannedMinutes, c.ActualMinutes)
	}
	if !strings.Contains(c.Note, "off-plan") {
		t.Errorf("note should say the plan was not followed: %q", c.Note)
	}
	facts := complianceFacts(c)
	if facts["off_plan"] != true || facts["actual_hours"] == nil {
		t.Errorf("the model must see off_plan and actual hours: %v", facts)
	}
}

// Walking does not stand in for missed swims and rides.
func TestWalkingDoesNotMakeAWeekOffPlan(t *testing.T) {
	sessions, _ := offPlanWeek()
	acts := []Activity{{ID: 1, Sport: "hike", DurationS: 400 * 60,
		StartTime: time.Date(2026, 9, 28, 18, 0, 0, 0, time.Local)}}
	if c := ComputeCompliance("2026-09-27", sessions, acts); c.OffPlan {
		t.Error("a week of walking against a swim/bike/run plan is not off-plan training")
	}
}

func TestAWeekOffIsNotOffPlan(t *testing.T) {
	sessions, _ := offPlanWeek()
	if c := ComputeCompliance("2026-09-27", sessions, nil); c.OffPlan {
		t.Error("no training at all is under-completion, not off-plan")
	}
}

// Successive revisions, each within the per-revision bound, must not
// compound below half the design.
func TestRevisionsCannotCompoundBelowHalfTheDesign(t *testing.T) {
	b := planBlock()
	// Week of 10-05 was designed at 10h and earlier revisions took it to 6h.
	b.Weeks[4].DesignedHours = 10
	b.Weeks[4].Hours = 6
	rev := &PlanRevision{NeedsRevision: true, Revisions: []WeekRevision{
		{WeekStart: "2026-10-05", Hours: f64(3), Why: "compliance still low"},
	}}
	ValidateRevision(rev, b, "2026-09-07", nil)
	if got := *rev.Revisions[0].Hours; got != 5 {
		t.Errorf("hours = %.1f, want held at 5 — half the 10h design, "+
			"not half the already-cut 6h", got)
	}
}

func TestApplyRevisionRecordsTheDesign(t *testing.T) {
	b := planBlock()
	ApplyRevision(b, &PlanRevision{Revisions: []WeekRevision{
		{WeekStart: "2026-10-05", Hours: f64(8), Why: "trim"},
	}})
	if b.Weeks[4].DesignedHours != 10 {
		t.Errorf("designed hours = %v, want the pre-revision 10", b.Weeks[4].DesignedHours)
	}
	ApplyRevision(b, &PlanRevision{Revisions: []WeekRevision{
		{WeekStart: "2026-10-05", Hours: f64(7), Why: "trim again"},
	}})
	if b.Weeks[4].DesignedHours != 10 {
		t.Errorf("a later revision overwrote the design: %v", b.Weeks[4].DesignedHours)
	}
}

func TestRevisionCannotCutBelowWhatTheAthleteIsDoing(t *testing.T) {
	b := planBlock()
	rev := &PlanRevision{NeedsRevision: true, Revisions: []WeekRevision{
		{WeekStart: "2026-10-05", Hours: f64(5), Why: "0% compliance"},
	}}
	notes := FloorRevisionToRecentVolume(rev, b, 8)
	if got := *rev.Revisions[0].Hours; got != 7.2 {
		t.Errorf("hours = %.1f, want held at 7.2 (90%% of the 8h they are doing)", got)
	}
	if len(notes) != 1 {
		t.Errorf("the clamp should be reported: %v", notes)
	}
}

func TestVolumeFloorNeverRaisesAWeek(t *testing.T) {
	b := planBlock()
	b.Weeks[4].Hours = 4
	rev := &PlanRevision{NeedsRevision: true, Revisions: []WeekRevision{
		{WeekStart: "2026-10-05", Hours: f64(3.5), Why: "trim"},
	}}
	FloorRevisionToRecentVolume(rev, b, 8)
	if got := *rev.Revisions[0].Hours; got != 4 {
		t.Errorf("hours = %.1f, want left at the current 4 — the floor stops cuts, "+
			"it does not add volume", got)
	}
}

func TestVolumeFloorLeavesRecoveryAndIncreasesAlone(t *testing.T) {
	b := planBlock()
	rev := &PlanRevision{NeedsRevision: true, Revisions: []WeekRevision{
		{WeekStart: "2026-10-05", Hours: f64(5), Recovery: bp(true), Why: "HRV down"},
		{WeekStart: "2026-09-28", Hours: f64(4), Why: "already a recovery week"},
		{WeekStart: "2026-10-12", Hours: f64(11.5), Why: "more"},
	}}
	if notes := FloorRevisionToRecentVolume(rev, b, 8); len(notes) != 0 {
		t.Errorf("recovery weeks and increases should pass untouched: %v", notes)
	}
	if *rev.Revisions[0].Hours != 5 || *rev.Revisions[1].Hours != 4 {
		t.Error("a recovery week was held up by the volume floor")
	}
}

func TestNoVolumeDataMeansNoFloor(t *testing.T) {
	b := planBlock()
	rev := &PlanRevision{Revisions: []WeekRevision{
		{WeekStart: "2026-10-05", Hours: f64(5), Why: "trim"},
	}}
	if FloorRevisionToRecentVolume(rev, b, 0); *rev.Revisions[0].Hours != 5 {
		t.Error("an athlete with no recorded data was clamped")
	}
}

func TestRecentDisciplineHoursCountsOnlyThePlansSports(t *testing.T) {
	weekStart := time.Date(2026, 10, 4, 0, 0, 0, 0, time.Local)
	day := func(d int) time.Time { return time.Date(2026, 9, d, 18, 0, 0, 0, time.Local) }
	acts := []Activity{
		{Sport: "run", DurationS: 120 * 60, StartTime: day(28)},
		{Sport: "bike", DurationS: 120 * 60, StartTime: day(20)},
		{Sport: "hike", DurationS: 600 * 60, StartTime: day(27)},
		// The current week is not complete and does not count.
		{Sport: "run", DurationS: 600 * 60, StartTime: weekStart.Add(18 * time.Hour)},
	}
	got := RecentDisciplineHours(acts, []string{"swim", "bike", "run"}, weekStart, 4)
	if got != 1 {
		t.Errorf("got %.1f h/week, want 1.0 (4h of swim/bike/run over 4 weeks)", got)
	}
	if all := RecentDisciplineHours(acts, nil, weekStart, 4); all != 3.5 {
		t.Errorf("with no disciplines every sport counts: got %.1f, want 3.5", all)
	}
}

// ---- Athlete-set peaks: bigger changes wait for approval -----------------

func TestRevisionOnAnAthleteSetBlockHoldsBigChanges(t *testing.T) {
	b := planBlock()
	b.PeakSetByAthlete = true
	rev := &PlanRevision{NeedsRevision: true, Revisions: []WeekRevision{
		{WeekStart: "2026-10-05", Hours: f64(10.5), Why: "small nudge"},            // +5%: applies
		{WeekStart: "2026-10-12", Hours: f64(6), Why: "assessment says plan less"}, // -45%: held
		{WeekStart: "2026-09-21", Recovery: bp(true), Why: "HRV down"},             // new recovery: held
		{WeekStart: "2026-09-28", Focus: "Bike emphasis", Why: "limiter"},          // focus only: applies
	}}
	held := SplitForApproval(rev, b)
	if len(held) != 2 || len(rev.Revisions) != 2 {
		t.Fatalf("held %d, applied %d — want 2 and 2", len(held), len(rev.Revisions))
	}
	for _, h := range held {
		if h.WeekStart != "2026-10-12" && h.WeekStart != "2026-09-21" {
			t.Errorf("%s was held but is a small change", h.WeekStart)
		}
	}
}

func TestRevisionOnADerivedBlockStillAppliesItself(t *testing.T) {
	b := planBlock() // peak not set by the athlete
	rev := &PlanRevision{Revisions: []WeekRevision{
		{WeekStart: "2026-10-12", Hours: f64(6), Why: "cut"},
	}}
	if held := SplitForApproval(rev, b); len(held) != 0 || len(rev.Revisions) != 1 {
		t.Error("a block the athlete did not set keeps today's automatic behaviour")
	}
}

// In one run, the second athlete's week 2 was raised 5.75 -> 6.2h, within 8% of its
// own hours but 24% over week 1's 5.0h. A revision may not steepen a ramp.
func TestRevisionCannotSteepenTheRampFromPriorWeeks(t *testing.T) {
	b := &TrainingBlock{Weeks: []BlockWeek{
		{Index: 1, WeekStart: "2026-10-04", Phase: PhaseBase, Hours: 5.0},
		{Index: 2, WeekStart: "2026-10-11", Phase: PhaseBase, Hours: 5.75},
		{Index: 3, WeekStart: "2026-10-18", Phase: PhaseBase, Hours: 4.5, Recovery: true},
		{Index: 4, WeekStart: "2026-10-25", Phase: PhaseBuild, Hours: 5.6},
	}}
	rev := &PlanRevision{NeedsRevision: true, Revisions: []WeekRevision{
		{WeekStart: "2026-10-11", Hours: f64(6.2), Why: "more bike"},
		{WeekStart: "2026-10-25", Hours: f64(6.0), Why: "more bike"},
	}}
	ValidateRevision(rev, b, "2026-10-04", nil)
	if got := *rev.Revisions[0].Hours; got != 5.75 {
		t.Errorf("week 2 = %.2fh, want held at its current 5.75 (already over the ramp from 5.0)", got)
	}
	// Week 4 may rise, but only to 8% over the biggest of the weeks before
	// it (5.75 -> 6.21), and not past its own +8% (5.6 -> 6.05).
	if got := *rev.Revisions[1].Hours; got != 6.0 {
		t.Errorf("week 4 = %.2fh, want 6.0 (within both bounds)", got)
	}
}
