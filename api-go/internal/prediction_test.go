package internal

import (
	"testing"
	"time"
)

func baseReadiness() EventReadiness {
	return EventReadiness{
		Event: Event{ID: 1, Name: "Test 70.3", Kind: "triathlon_70.3"},
		Overall: Readiness{
			Discipline: "", Score: 70, PredictedTimeS: 20000,
			TargetTimeS: 19800, CILowS: 19200, CIHighS: 21800,
		},
		Disciplines: []Readiness{
			{Discipline: "swim", Score: 64, PredictedTimeS: 2100, TargetTimeS: 2000},
			{Discipline: "bike", Score: 72, PredictedTimeS: 10800, TargetTimeS: 10500},
			{Discipline: "run", Score: 68, PredictedTimeS: 6600, TargetTimeS: 6400},
		},
	}
}

func TestApplyPredictionKeepsBothNumbers(t *testing.T) {
	er := baseReadiness()
	rev := &PredictionReview{Adjustments: []PredictionAdjustment{
		{Discipline: "run", AdjustmentS: 250, Reason: "1,900 ft of climbing", Confidence: "medium"},
	}}

	if n := ApplyPredictionReview(&er, rev); n != 1 {
		t.Fatalf("applied %d adjustments, want 1", n)
	}
	run := er.Disciplines[2]
	if run.BasePredictedS != 6600 {
		t.Errorf("base prediction lost: %d", run.BasePredictedS)
	}
	if run.PredictedTimeS != 6850 {
		t.Errorf("adjusted = %d, want 6850", run.PredictedTimeS)
	}
	if run.PredictionAdj != 250 {
		t.Errorf("adjustment not recorded: %d", run.PredictionAdj)
	}
	if run.PredictionNote == "" {
		t.Error("reasoning was dropped — an adjustment you cannot explain is worse than none")
	}
	// Delta against target must follow the adjusted time, or the verdict shown
	// beside it contradicts the number.
	want := float64(6850-6400) / 6400 * 100
	if diff := run.DeltaPct - want; diff > 0.01 || diff < -0.01 {
		t.Errorf("delta_pct = %.2f, want %.2f", run.DeltaPct, want)
	}
}

func TestAdjustmentIsClampedAndReported(t *testing.T) {
	er := baseReadiness()
	// 3000s on a 6600s prediction is 45% — far past what a review should do.
	rev := &PredictionReview{Adjustments: []PredictionAdjustment{
		{Discipline: "run", AdjustmentS: 3000, Reason: "speculation", Confidence: "low"},
	}}
	ApplyPredictionReview(&er, rev)

	limit := int(float64(6600) * MaxAdjustmentPct / 100)
	run := er.Disciplines[2]
	if run.PredictionAdj != limit {
		t.Errorf("adjustment = %d, want clamp at %d", run.PredictionAdj, limit)
	}
	if !rev.Adjustments[0].Clamped {
		t.Error("clamping was not flagged — a model disagreeing this hard is worth seeing")
	}
	if rev.Adjustments[0].RequestedS != 3000 {
		t.Errorf("original request lost: %d", rev.Adjustments[0].RequestedS)
	}
}

func TestNegativeAdjustmentClampsToo(t *testing.T) {
	er := baseReadiness()
	rev := &PredictionReview{Adjustments: []PredictionAdjustment{
		{Discipline: "swim", AdjustmentS: -900, Reason: "downhill swim", Confidence: "low"},
	}}
	ApplyPredictionReview(&er, rev)

	limit := int(float64(2100) * MaxAdjustmentPct / 100)
	if got := er.Disciplines[0].PredictionAdj; got != -limit {
		t.Errorf("adjustment = %d, want %d", got, -limit)
	}
}

func TestUnknownDisciplineIsDropped(t *testing.T) {
	er := baseReadiness()
	rev := &PredictionReview{Adjustments: []PredictionAdjustment{
		{Discipline: "skiing", AdjustmentS: 100, Reason: "invented", Confidence: "high"},
	}}
	if n := ApplyPredictionReview(&er, rev); n != 0 {
		t.Errorf("applied %d, want 0 — the model may not invent disciplines", n)
	}
	for _, d := range er.Disciplines {
		if d.PredictionAdj != 0 {
			t.Errorf("%s was modified by an invented discipline", d.Discipline)
		}
	}
}

func TestConfidenceIntervalMovesWithPrediction(t *testing.T) {
	er := baseReadiness()
	rev := &PredictionReview{Adjustments: []PredictionAdjustment{
		{Discipline: "", AdjustmentS: 600, Reason: "altitude", Confidence: "high"},
	}}
	ApplyPredictionReview(&er, rev)

	o := er.Overall
	if o.CILowS != 19800 || o.CIHighS != 22400 {
		t.Errorf("CI = %d–%d, want 19800–22400", o.CILowS, o.CIHighS)
	}
	if o.PredictedTimeS < o.CILowS || o.PredictedTimeS > o.CIHighS {
		t.Error("adjusted prediction fell outside its own confidence interval")
	}
}

func TestScoreDeltaIsBounded(t *testing.T) {
	er := baseReadiness()
	rev := &PredictionReview{ReadinessNote: []ReadinessNote{
		{Discipline: "swim", ScoreDelta: 40, Why: "technique work is invisible in hours"},
	}}
	ApplyPredictionReview(&er, rev)

	swim := er.Disciplines[0]
	if swim.BaseScore != 64 {
		t.Errorf("base score lost: %d", swim.BaseScore)
	}
	if swim.Score != 64+MaxScoreDelta {
		t.Errorf("score = %d, want %d", swim.Score, 64+MaxScoreDelta)
	}
	if swim.ScoreNote == "" {
		t.Error("reasoning dropped")
	}
}

func TestScoreStaysInRange(t *testing.T) {
	er := baseReadiness()
	er.Disciplines[0].Score = 8
	rev := &PredictionReview{ReadinessNote: []ReadinessNote{
		{Discipline: "swim", ScoreDelta: -15, Why: "no open water at all"},
	}}
	ApplyPredictionReview(&er, rev)
	if got := er.Disciplines[0].Score; got != 0 {
		t.Errorf("score = %d, want 0 (floored)", got)
	}
}

func TestZeroAdjustmentIsANoOp(t *testing.T) {
	er := baseReadiness()
	rev := &PredictionReview{Adjustments: []PredictionAdjustment{
		{Discipline: "run", AdjustmentS: 0, Reason: "nothing to add", Confidence: "high"},
	}}
	if n := ApplyPredictionReview(&er, rev); n != 0 {
		t.Errorf("applied %d, want 0", n)
	}
	if er.Disciplines[2].BasePredictedS != 0 {
		t.Error("a zero adjustment should leave the record untouched")
	}
}

func TestNilReviewIsSafe(t *testing.T) {
	er := baseReadiness()
	if n := ApplyPredictionReview(&er, nil); n != 0 {
		t.Errorf("applied %d on a nil review", n)
	}
	if er.Overall.PredictedTimeS != 20000 {
		t.Error("nil review changed the prediction")
	}
}

func TestAReviewSurvivesADaysTrainingButNotANewGoal(t *testing.T) {
	er := baseReadiness()
	now := time.Date(2027, 1, 10, 4, 0, 0, 0, time.UTC)
	kept := StoredReview{EventID: 1, Inputs: predictionInputs(er), ReviewedAt: now}

	// A day's training moves the numbers a little. That used to lose it.
	small := baseReadiness()
	small.Overall.PredictedTimeS += 200
	small.Overall.Score++
	small.Disciplines[0].Score -= 2
	if !kept.stillApplies(small, now.AddDate(0, 0, 3)) {
		t.Error("a small change dropped the review")
	}

	for name, change := range map[string]func(*EventReadiness){
		"a new target":           func(e *EventReadiness) { e.Overall.TargetTimeS = 18000 },
		"a new date":             func(e *EventReadiness) { e.Event.Date = "2027-07-01" },
		"a new goal lift":        func(e *EventReadiness) { e.Event.GoalLifts = []GoalLift{{"Deadlift", 200}} },
		"a much faster forecast": func(e *EventReadiness) { e.Overall.PredictedTimeS -= 1500 },
		"a much lower score":     func(e *EventReadiness) { e.Disciplines[0].Score -= 20 },
	} {
		changed := baseReadiness()
		change(&changed)
		if kept.stillApplies(changed, now) {
			t.Errorf("%s kept a review of something else", name)
		}
	}
	if kept.stillApplies(er, now.AddDate(0, 0, 15)) {
		t.Error("a fortnight-old review still applied")
	}
}

func TestLegAdjustmentsRollUpToOverall(t *testing.T) {
	er := baseReadiness()
	rev := &PredictionReview{Adjustments: []PredictionAdjustment{
		{Discipline: "run", AdjustmentS: 240, Reason: "climbing", Confidence: "medium"},
		{Discipline: "bike", AdjustmentS: 120, Reason: "wind", Confidence: "low"},
	}}
	ApplyPredictionReview(&er, rev)

	// The legs are printed under the total; if they do not add up, the page
	// contradicts itself.
	if er.Overall.PredictionAdj != 360 {
		t.Errorf("overall adjustment = %d, want 360", er.Overall.PredictionAdj)
	}
	if er.Overall.PredictedTimeS != 20360 {
		t.Errorf("overall = %d, want 20360", er.Overall.PredictedTimeS)
	}
	if er.Overall.BasePredictedS != 20000 {
		t.Errorf("overall base lost: %d", er.Overall.BasePredictedS)
	}
}

func TestExplicitOverallAdjustmentIsNotDoubleCounted(t *testing.T) {
	er := baseReadiness()
	rev := &PredictionReview{Adjustments: []PredictionAdjustment{
		{Discipline: "", AdjustmentS: 600, Reason: "heat", Confidence: "medium"},
		{Discipline: "run", AdjustmentS: 240, Reason: "climbing", Confidence: "medium"},
	}}
	ApplyPredictionReview(&er, rev)

	// The model judged the race as a whole; adding the leg on top would count
	// the same slowdown twice.
	if er.Overall.PredictionAdj != 600 {
		t.Errorf("overall adjustment = %d, want 600 (not 840)", er.Overall.PredictionAdj)
	}
}

func TestSingleDisciplineEventDoesNotRollUp(t *testing.T) {
	// A 10k has one discipline and the overall IS that discipline; rolling up
	// would apply the same adjustment twice.
	er := EventReadiness{
		Event:   Event{ID: 2, Name: "10k", Kind: "run"},
		Overall: Readiness{PredictedTimeS: 2700, TargetTimeS: 2640},
	}
	rev := &PredictionReview{Adjustments: []PredictionAdjustment{
		{Discipline: "", AdjustmentS: 90, Reason: "hills", Confidence: "high"},
	}}
	ApplyPredictionReview(&er, rev)
	if er.Overall.PredictedTimeS != 2790 {
		t.Errorf("overall = %d, want 2790", er.Overall.PredictedTimeS)
	}
}
