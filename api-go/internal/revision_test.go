package internal

import "testing"

func planBlock() *TrainingBlock {
	return &TrainingBlock{
		ID: 1, Name: "Test block", StartDate: "2026-09-07",
		Weeks: []BlockWeek{
			{Index: 1, WeekStart: "2026-09-07", Phase: PhaseBase, Hours: 8},
			{Index: 2, WeekStart: "2026-09-14", Phase: PhaseBase, Hours: 8.5},
			{Index: 3, WeekStart: "2026-09-21", Phase: PhaseBuild, Hours: 9},
			{Index: 4, WeekStart: "2026-09-28", Phase: PhaseBuild, Hours: 6, Recovery: true},
			{Index: 5, WeekStart: "2026-10-05", Phase: PhaseBuild, Hours: 10},
			{Index: 6, WeekStart: "2026-10-12", Phase: PhasePeak, Hours: 11},
			{Index: 7, WeekStart: "2026-10-19", Phase: PhaseTaper, Hours: 7},
			{Index: 8, WeekStart: "2026-10-26", Phase: PhaseTaper, Hours: 4},
		},
	}
}

func f64(v float64) *float64 { return &v }
func bp(v bool) *bool        { return &v }

func TestRevisionCannotChangeTheCurrentWeek(t *testing.T) {
	// The current week is being lived. Rewriting it retroactively is
	// disorienting and achieves nothing.
	b := planBlock()
	rev := &PlanRevision{
		NeedsRevision: true,
		Revisions: []WeekRevision{
			{WeekStart: "2026-09-21", Hours: f64(7), Why: "back off"},
		},
	}
	rejected := ValidateRevision(rev, b, "2026-09-21", nil)
	if len(rev.Revisions) != 0 {
		t.Errorf("the current week was accepted for revision: %+v", rev.Revisions)
	}
	if len(rejected) != 1 {
		t.Errorf("rejection not reported: %v", rejected)
	}
}

func TestRevisionCannotChangeAPastWeek(t *testing.T) {
	b := planBlock()
	rev := &PlanRevision{
		NeedsRevision: true,
		Revisions: []WeekRevision{
			{WeekStart: "2026-09-07", Hours: f64(4), Why: "too much"},
		},
	}
	ValidateRevision(rev, b, "2026-09-21", nil)
	if len(rev.Revisions) != 0 {
		t.Error("a past week was accepted for revision")
	}
}

func TestTaperIsProtected(t *testing.T) {
	// Cutting the taper to recover lost fitness is the most common way to
	// arrive at a race tired.
	b := planBlock()
	rev := &PlanRevision{
		NeedsRevision: true,
		Revisions: []WeekRevision{
			{WeekStart: "2026-10-19", Hours: f64(11), Why: "make up lost volume"},
			{WeekStart: "2026-10-26", Recovery: bp(false), Why: "more work"},
		},
	}
	rejected := ValidateRevision(rev, b, "2026-09-14", nil)
	if len(rev.Revisions) != 0 {
		t.Errorf("taper weeks were accepted for revision: %+v", rev.Revisions)
	}
	if len(rejected) != 2 {
		t.Errorf("expected 2 rejections, got %v", rejected)
	}
}

func TestRampLimitsAnIncrease(t *testing.T) {
	b := planBlock()
	rev := &PlanRevision{
		NeedsRevision: true,
		Revisions: []WeekRevision{
			// 9h -> 15h is a 67% jump.
			{WeekStart: "2026-09-21", Hours: f64(15), Why: "they can handle more"},
		},
	}
	rejected := ValidateRevision(rev, b, "2026-09-07", nil)
	if len(rev.Revisions) != 1 {
		t.Fatalf("the revision was dropped rather than clamped: %+v", rev.Revisions)
	}
	got := *rev.Revisions[0].Hours
	want := 9 * (1 + MaxWeeklyRampPct/100)
	if got > want+0.05 {
		t.Errorf("hours = %.2f, want clamped to about %.2f", got, want)
	}
	if len(rejected) != 1 {
		t.Error("clamping was not reported")
	}
}

func TestABigReductionIsAllowed(t *testing.T) {
	// Backing off is always safe, and an athlete who cannot complete the plan
	// needs a real reduction rather than an 8% trim.
	b := planBlock()
	rev := &PlanRevision{
		NeedsRevision: true,
		Revisions: []WeekRevision{
			{WeekStart: "2026-10-05", Hours: f64(6), Why: "hitting 55% for a month"},
		},
	}
	ValidateRevision(rev, b, "2026-09-07", nil)
	if len(rev.Revisions) != 1 {
		t.Fatal("a reduction was rejected")
	}
	if *rev.Revisions[0].Hours != 6 {
		t.Errorf("hours = %.1f, want 6 — a 40%% cut should pass unclamped",
			*rev.Revisions[0].Hours)
	}
}

func TestHalvingIsTheFloor(t *testing.T) {
	b := planBlock()
	rev := &PlanRevision{
		NeedsRevision: true,
		Revisions: []WeekRevision{
			{WeekStart: "2026-10-05", Hours: f64(1), Why: "give up"},
		},
	}
	ValidateRevision(rev, b, "2026-09-07", nil)
	if got := *rev.Revisions[0].Hours; got != 5 {
		t.Errorf("hours = %.1f, want clamped to 5 (half of 10)", got)
	}
}

func TestUnknownWeekIsRejected(t *testing.T) {
	b := planBlock()
	rev := &PlanRevision{
		NeedsRevision: true,
		Revisions: []WeekRevision{
			{WeekStart: "2027-01-04", Hours: f64(9), Why: "invented"},
		},
	}
	ValidateRevision(rev, b, "2026-09-07", nil)
	if len(rev.Revisions) != 0 {
		t.Error("a week outside the plan was accepted")
	}
}

func TestEverythingRejectedMeansNoRevision(t *testing.T) {
	// If nothing survives validation, the plan is not actually changing and
	// should not be reported to the athlete as though it did.
	b := planBlock()
	rev := &PlanRevision{
		NeedsRevision: true, Severity: "minor",
		Revisions: []WeekRevision{
			{WeekStart: "2026-10-19", Hours: f64(11), Why: "taper"},
		},
	}
	ValidateRevision(rev, b, "2026-09-07", nil)
	if rev.NeedsRevision {
		t.Error("NeedsRevision stayed true with nothing left to apply")
	}
	if rev.Severity != "none" {
		t.Errorf("severity = %q, want none", rev.Severity)
	}
}

func TestRevisionsWithoutTheFlagStillApply(t *testing.T) {
	// A model contradicting itself: specific revisions are a stronger signal
	// than the summary flag.
	b := planBlock()
	rev := &PlanRevision{
		NeedsRevision: false,
		Revisions: []WeekRevision{
			{WeekStart: "2026-10-05", Hours: f64(9), Why: "trim"},
		},
	}
	ValidateRevision(rev, b, "2026-09-07", nil)
	if !rev.NeedsRevision {
		t.Error("revisions were present but NeedsRevision stayed false")
	}
}

func TestApplyRevisionUpdatesWeeksAndFlagsRegeneration(t *testing.T) {
	b := planBlock()
	rev := &PlanRevision{
		NeedsRevision: true,
		Revisions: []WeekRevision{
			{WeekStart: "2026-10-05", Hours: f64(8), Why: "compliance is low", Regenerate: true},
			{WeekStart: "2026-09-28", Recovery: bp(false), Focus: "Bike focus", Why: "moved"},
		},
	}
	regen := ApplyRevision(b, rev)

	if b.Weeks[4].Hours != 8 {
		t.Errorf("hours not applied: %v", b.Weeks[4].Hours)
	}
	if b.Weeks[3].Recovery {
		t.Error("recovery flag not cleared")
	}
	if b.Weeks[3].Focus != "Bike focus" {
		t.Errorf("focus not applied: %q", b.Weeks[3].Focus)
	}
	if b.Weeks[4].Note == "" {
		t.Error("the reason was not recorded on the week")
	}
	if len(regen) != 2 {
		t.Errorf("regenerate list = %v, want both changed weeks", regen)
	}
	// Peak must follow the new maximum, or the block reports a peak it no
	// longer contains.
	if b.PeakHours != 11 {
		t.Errorf("peak = %v, want 11", b.PeakHours)
	}
	if rev.Applied != 2 {
		t.Errorf("applied = %d, want 2", rev.Applied)
	}
}

func TestApplyRevisionIsANoOpWhenNothingChanges(t *testing.T) {
	b := planBlock()
	rev := &PlanRevision{
		Revisions: []WeekRevision{
			// Same hours as already planned.
			{WeekStart: "2026-10-05", Hours: f64(10), Why: "unchanged"},
		},
	}
	regen := ApplyRevision(b, rev)
	if len(regen) != 0 {
		t.Errorf("a no-op revision triggered regeneration: %v", regen)
	}
}

func TestNilInputsAreSafe(t *testing.T) {
	if got := ValidateRevision(nil, planBlock(), "2026-09-07", nil); got != nil {
		t.Error("nil revision was not handled")
	}
	if got := ApplyRevision(nil, &PlanRevision{}); got != nil {
		t.Error("nil block was not handled")
	}
}
