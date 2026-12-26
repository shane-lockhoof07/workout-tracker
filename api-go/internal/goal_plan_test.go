package internal

import (
	"math"
	"testing"
)

func triShortOnTheBike() (EventReadiness, testRecord) {
	e := EventReadiness{Event: Event{ID: 4, Kind: "triathlon_olympic", Date: "2026-06-05", SubEvents: []SubEvent{
		{Discipline: "swim", DistanceM: 1500}, {Discipline: "bike", DistanceM: 40000}, {Discipline: "run", DistanceM: 10000}}},
		DaysOut: 84, Overall: Readiness{TargetTimeS: 9360, PredictedTimeS: 9960},
		Disciplines: []Readiness{{Discipline: "swim", PredictedTimeS: 1800, TargetTimeS: 1800},
			{Discipline: "bike", PredictedTimeS: 4800, TargetTimeS: 4000}, {Discipline: "run", PredictedTimeS: 3000, TargetTimeS: 3200}}}
	return e, testRecord{refs: AthleteRefs{WeightKg: 80}, results: []TestResult{
		{Kind: TestCSS, Date: "2026-03-01", Derived: map[string]float64{"css_per_100yd_s": 90}},
		bikeTest("2026-03-02", 200),
		{Kind: TestRunThresh, Date: "2026-03-03", Derived: map[string]float64{"threshold_pace_s_per_mi": 420}}}}
}

func TestARaceLeansTowardsTheSportItsGoalIsShortIn(t *testing.T) {
	e, k := triShortOnTheBike()
	mix := eventMix(e.Event)
	tests := goalTests(e, k, "2026-03-13")

	unfit := leanMix(mix, e, tests)
	if unfit["bike"] <= mix["bike"] || unfit["strength"] != mix["strength"] {
		t.Errorf("from %v to %v", mix, unfit)
	}
	e.Disciplines[2].Components = map[string]float64{"fitness_ratio": 1}
	fit := leanMix(mix, e, tests)
	if fit["run"] >= unfit["run"] || fit["bike"] <= unfit["bike"] {
		t.Errorf("a runner fit for the distance gives up more: %v, then %v", unfit, fit)
	}
	sum := 0.0
	for _, v := range fit {
		sum += v
	}
	if math.Abs(sum-1) > 1e-9 {
		t.Errorf("the split adds up to %f", sum)
	}
	k.results[1] = bikeTest("2026-03-02", 400)
	if got := leanMix(mix, e, goalTests(e, k, "2026-03-13")); got["bike"] != mix["bike"] {
		t.Errorf("nothing is short, and the split still moved: %v", got)
	}
}

func TestGoalTestsKeepTheirDistanceAndLeaveWrittenWeeksAlone(t *testing.T) {
	var b TrainingBlock
	for i := range 14 {
		b.Weeks = append(b.Weeks, BlockWeek{Index: i + 1, WeekStart: addDays("2026-03-08", 7*i), Phase: PhaseBuild, Recovery: i%4 == 3})
	}
	b.Weeks[12].Phase = PhaseTaper
	results := []TestResult{bikeTest("2026-03-02", 200)}
	weeks := goalWeeks(b, TestFTP20, results, map[string]bool{"2026-03-15": true}, "2026-03-13", "2026-06-05")
	if len(weeks) < 2 {
		t.Fatalf("weeks %v", weeks)
	}
	if !b.Weeks[weeks[0]].Recovery && b.Weeks[weeks[0]+1].Recovery {
		t.Errorf("passed over the easy week after %s", b.Weeks[weeks[0]].WeekStart)
	}
	last := "2026-03-02"
	for _, i := range weeks {
		if daysBetween(last, b.Weeks[i].WeekStart) < 28 {
			t.Errorf("%s is under four weeks after %s", b.Weeks[i].WeekStart, last)
		}
		last = b.Weeks[i].WeekStart
	}
	written := map[string]bool{}
	for _, w := range b.Weeks {
		written[w.WeekStart] = true
	}
	if got := goalWeeks(b, TestFTP20, results, written, "2026-03-13", "2026-06-05"); len(got) != 0 {
		t.Errorf("a test in a week already written: %v", got)
	}
}

func TestAShortGoalComesWithThingsToDo(t *testing.T) {
	e, k := triShortOnTheBike()
	k.block = &TrainingBlock{}
	for i := range 12 {
		k.block.Weeks = append(k.block.Weeks, BlockWeek{Index: i + 1, WeekStart: addDays("2026-03-08", 7*i), Phase: PhaseBuild})
	}
	tests := goalTests(e, k, "2026-03-13")
	legs := func(total float64) *outlook {
		return &outlook{fixed: 360, total: int(total), planned: true,
			legs: map[string]float64{"swim": (total - 360) * 0.2, "bike": (total - 360) * 0.5, "run": (total - 360) * 0.3}}
	}
	find := func(o *outlook, do string) *GoalFix {
		for _, f := range goalFixes(e, tests, o, k, "2026-03-13") {
			if f.Do == do {
				return &f
			}
		}
		return nil
	}
	if f := find(legs(9900), "test"); f == nil || f.TestKind != TestFTP20 {
		t.Errorf("no bike test offered: %+v", f)
	}
	for _, c := range []struct {
		total float64
		want  int
		label string
	}{{9870, 9900, "Set the goal to"}, {9000, 9360, "Share out"}} {
		f := find(legs(c.total), "goal")
		if f == nil {
			t.Fatal("no goal offered")
		}
		says(t, f.Label, c.label)
		sum := 360
		for _, leg := range f.Targets[1:] {
			sum += leg.TargetTimeS
		}
		if f.Targets[0].TargetTimeS != c.want || sum != c.want {
			t.Errorf("heading for %.0f: goal %d, legs %d", c.total, f.Targets[0].TargetTimeS, sum)
		}
	}
	o := legs(9000)
	o.planned = false
	if f := find(o, "goal"); f != nil {
		t.Errorf("offered to change a goal the plan doesn't reach yet: %+v", f)
	}
}
