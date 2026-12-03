package internal

import (
	"testing"
	"time"
)

// Missing tests must not cost an athlete their prediction. Both live
// athletes were shown a 70.3 "finish" of a swim plus transitions (42:38 and
// 6:00) and readiness scores of 28 and 0.

var seventyThree = Event{ID: 1, Kind: "triathlon_70.3", Date: "2026-12-06", SubEvents: []SubEvent{
	{Discipline: "swim", DistanceM: 1900}, {Discipline: "bike", DistanceM: 90000},
	{Discipline: "run", DistanceM: 21100}}}

func trainingHistory(now time.Time) []Activity {
	day := func(n int) time.Time { return now.AddDate(0, 0, -n) }
	return []Activity{
		{ID: 1, Sport: "run", StartTime: day(5), DistanceM: 8047, DurationS: 2450},   // 5 mi in 40:50
		{ID: 2, Sport: "run", StartTime: day(9), DistanceM: 5000, DurationS: 1800},   // slower
		{ID: 3, Sport: "bike", StartTime: day(6), DistanceM: 40000, DurationS: 5400}, // 16.6 mph
		{ID: 4, Sport: "bike", StartTime: day(12), DistanceM: 30000, DurationS: 3600},
		{ID: 5, Sport: "bike", StartTime: day(3), DistanceM: 0, DurationS: 3600}, // trainer, no distance
		{ID: 6, Sport: "swim", StartTime: day(4), DistanceM: 1500, DurationS: 1800},
		{ID: 7, Sport: "run", StartTime: day(200), DistanceM: 10000, DurationS: 2400}, // too old
	}
}

func TestMissingTestsAreEstimatedFromTraining(t *testing.T) {
	now := time.Date(2026, 10, 5, 12, 0, 0, 0, time.UTC)
	refs := EstimateRefsFromHistory(AthleteRefs{}, trainingHistory(now), now)
	if refs.RunRefDistanceM != 8047 || refs.RunRefTimeS != 2450 {
		t.Errorf("run reference = %.0f m / %.0f s, want the best recent run (not the 200-day-old one)",
			refs.RunRefDistanceM, refs.RunRefTimeS)
	}
	if refs.BikeSpeedMS <= 0 || refs.FTPWatts != 0 {
		t.Errorf("bike speed %v, FTP %v: want a speed estimate and no invented FTP", refs.BikeSpeedMS, refs.FTPWatts)
	}
	if refs.SwimCSSPer100S != 120 {
		t.Errorf("swim pace %v s/100m, want 120", refs.SwimCSSPer100S)
	}
	for _, d := range []string{"run", "bike", "swim"} {
		if refs.Estimated[d] == "" {
			t.Errorf("%s estimate is not labelled as one", d)
		}
	}
}

func TestATestAlwaysWinsOverAnEstimate(t *testing.T) {
	now := time.Date(2026, 10, 5, 12, 0, 0, 0, time.UTC)
	refs := EstimateRefsFromHistory(AthleteRefs{FTPWatts: 250, SwimCSSPer100S: 95,
		RunRefDistanceM: 10000, RunRefTimeS: 2700}, trainingHistory(now), now)
	if refs.RunRefTimeS != 2700 || refs.SwimCSSPer100S != 95 || refs.BikeSpeedMS != 0 {
		t.Errorf("tested references were overwritten: %+v", refs)
	}
	if len(refs.Estimated) != 0 {
		t.Errorf("nothing should be marked estimated: %v", refs.Estimated)
	}
}

func TestPredictionIsCompleteOrAbsent(t *testing.T) {
	now := time.Date(2026, 10, 5, 12, 0, 0, 0, time.UTC)
	targets := []Target{{EventID: 1, Discipline: "", TargetTimeS: 22260, Active: true}}

	// Swim only, nothing to estimate the rest from: no finish time, no
	// "ahead of schedule", and the score is not zeroed by empty legs.
	r := ComputeReadiness(seventyThree, targets, AthleteRefs{SwimCSSPer100S: 94},
		map[string]float64{"swim": 30, "bike": 30, "run": 30},
		map[string]float64{"swim": 40, "bike": 40, "run": 40}, nil, 0, nil, 1609, now)
	if r.Overall.PredictedTimeS != 0 {
		t.Errorf("a swim-only prediction was presented as a finish time: %d s", r.Overall.PredictedTimeS)
	}
	if r.Overall.Trajectory != "unknown" {
		t.Errorf("trajectory %q with nothing to compare, want unknown", r.Overall.Trajectory)
	}
	if r.Overall.Score == 0 {
		t.Error("legs without a prediction zeroed the readiness score")
	}

	// With training estimates every leg predicts, and it says so.
	refs := EstimateRefsFromHistory(AthleteRefs{SwimCSSPer100S: 94}, trainingHistory(now), now)
	r = ComputeReadiness(seventyThree, targets, refs,
		map[string]float64{"swim": 30, "bike": 30, "run": 30},
		map[string]float64{"swim": 40, "bike": 40, "run": 40}, nil, 0, nil, 1609, now)
	if r.Overall.PredictedTimeS < 4*3600 || r.Overall.PredictedTimeS > 9*3600 {
		t.Errorf("estimated 70.3 finish %s is implausible", FormatDuration(r.Overall.PredictedTimeS))
	}
	if r.Overall.Note == "" {
		t.Error("a partly estimated prediction must say so")
	}
	for _, d := range r.Disciplines {
		if d.Discipline != "swim" && d.Note == "" {
			t.Errorf("%s leg is estimated but not labelled", d.Discipline)
		}
		if d.Discipline == "swim" && d.Note != "" {
			t.Error("the tested swim leg was labelled as an estimate")
		}
	}
}
