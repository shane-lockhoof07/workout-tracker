package internal

import (
	"strings"
	"testing"
	"time"
)

var reqNow = time.Date(2027, 1, 4, 12, 0, 0, 0, time.UTC)

func runEvent(metres float64) Event {
	return Event{ID: 1, Kind: "run", Date: "2027-06-20",
		SubEvents: []SubEvent{{Discipline: "run", DistanceM: metres}}}
}

func scoreRun(metres float64, targets ...Target) EventReadiness {
	ev := runEvent(metres)
	refs := AthleteRefs{RunRefDistanceM: 10000, RunRefTimeS: 2880, WeightKg: 75}
	return ComputeReadiness(ev, targets, refs, map[string]float64{"run": 22}, requiredFitness(ev),
		nil, 0, map[string]float64{"run": 0.8}, 0, reqNow)
}

func finish(s int) Target { return Target{EventID: 1, TargetTimeS: s, Active: true} }

func TestAFasterTargetAsksForMoreFitness(t *testing.T) {
	easy, near, fast := scoreRun(21100, finish(9000)), scoreRun(21100, finish(6600)), scoreRun(21100, finish(5000))
	if !(easy.Overall.Score > near.Overall.Score && near.Overall.Score > fast.Overall.Score) {
		t.Errorf("scores %d, %d, %d for 2:30, 1:50 and 1:23", easy.Overall.Score, near.Overall.Score, fast.Overall.Score)
	}
	// What the athlete would run today does not depend on what they hope for.
	if easy.Overall.PredictedTimeS != fast.Overall.PredictedTimeS {
		t.Errorf("the target moved the prediction: %d and %d", easy.Overall.PredictedTimeS, fast.Overall.PredictedTimeS)
	}
}

func TestALongerRaceAsksForMoreWithNoTarget(t *testing.T) {
	half, ultra := scoreRun(21100), scoreRun(100000)
	if half.Overall.Score <= ultra.Overall.Score {
		t.Errorf("half %d, 100 km %d", half.Overall.Score, ultra.Overall.Score)
	}
	if d := half.Disciplines[0].TargetDemand; d != 0 {
		t.Errorf("no target, yet it asks for %v", d)
	}
}

func TestATargetEqualToThePredictionAsksForTheDistanceOnly(t *testing.T) {
	p := scoreRun(21100).Overall.PredictedTimeS
	if d := scoreRun(21100, finish(p)).Disciplines[0].TargetDemand; d != 1 {
		t.Errorf("demand %v, want 1", d)
	}
}

func TestASingleLegRaceReadsItsFinishTimeNotAnOldCopy(t *testing.T) {
	got := scoreRun(21100, Target{EventID: 1, Discipline: "run", TargetTimeS: 6300, Active: true},
		Target{EventID: 1, Discipline: "run", TargetTimeS: 6240, Active: true}, finish(6240))
	if got.Overall.TargetTimeS != 6240 || got.Disciplines[0].TargetTimeS != 6240 {
		t.Errorf("targets %d and %d, want 6240", got.Overall.TargetTimeS, got.Disciplines[0].TargetTimeS)
	}
	only := scoreRun(21100, Target{EventID: 1, Discipline: "run", TargetTimeS: 6300, Active: true})
	if only.Overall.TargetTimeS != 6300 {
		t.Errorf("a time filed under the leg was not the race's: %d", only.Overall.TargetTimeS)
	}
}

func TestAFinishTimeWithoutLegTimesAsksTheSameOfEveryLeg(t *testing.T) {
	refs := AthleteRefs{RunRefDistanceM: 10000, RunRefTimeS: 2880, FTPWatts: 220, SwimCSSPer100S: 110, WeightKg: 75}
	fit := map[string]float64{"swim": 9, "bike": 24, "run": 22}
	score := func(ts ...Target) EventReadiness {
		return ComputeReadiness(seventyThree, ts, refs, fit, requiredFitness(seventyThree), nil, 0, nil, 0,
			time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC))
	}
	free := score()
	got := score(finish(free.Overall.PredictedTimeS * 95 / 100))
	for i, d := range got.Disciplines {
		if d.TargetDemand != got.Disciplines[0].TargetDemand || d.TargetDemand <= 1 || d.Score >= free.Disciplines[i].Score {
			t.Errorf("%s: demand %v, score %d (was %d)", d.Discipline, d.TargetDemand, d.Score, free.Disciplines[i].Score)
		}
	}
}

func TestLongerTriathlonsAskForMoreOfEveryLeg(t *testing.T) {
	full := seventyThree
	full.SubEvents = []SubEvent{{Discipline: "swim", DistanceM: 3800}, {Discipline: "bike", DistanceM: 180000},
		{Discipline: "run", DistanceM: 42200}}
	half, whole := requiredFitness(seventyThree), requiredFitness(full)
	for _, d := range []string{"swim", "bike", "run"} {
		// In reach of an amateur's training: 45 is over 7 hours a week of running.
		if half[d] <= 0 || whole[d] <= half[d] || whole[d] > 60 {
			t.Errorf("%s: %.0f for a 70.3, %.0f for a 140.6", d, half[d], whole[d])
		}
	}
}

func TestAHuntIsScoredOnRuckingAndStrength(t *testing.T) {
	ev := Event{ID: 1, Kind: "hunt", Date: "2027-10-01"}
	score := func(ruck, lift float64) Readiness {
		return ComputeReadiness(ev, nil, AthleteRefs{}, map[string]float64{"ruck": ruck, "strength": lift},
			requiredFitness(ev), nil, 0, map[string]float64{"ruck": 0.5, "strength": 0.5}, 0, reqNow).Overall
	}
	none, some, ready := score(0, 0), score(10, 5), score(40, 20)
	if !(none.Score < some.Score && some.Score < ready.Score) || none.Components["fitness_ratio"] != 0 ||
		ready.Components["fitness_ratio"] != 1 {
		t.Errorf("none %+v, some %+v, ready %+v", none, some, ready)
	}
}

func oneRM(lift, date string, lb float64) TestResult {
	return TestResult{Kind: TestOneRM, Date: date, Notes: lift, Derived: map[string]float64{"one_rm_lb": lb}}
}

func strengthScore(goals []GoalLift, tests []TestResult, lifting float64) EventReadiness {
	ev := Event{ID: 1, Kind: "strength", Date: "2027-04-01", GoalLifts: goals}
	r := ComputeReadiness(ev, nil, AthleteRefs{}, map[string]float64{"strength": 15}, requiredFitness(ev),
		nil, 0, map[string]float64{"strength": 1}, 0, reqNow)
	r.scoreLifts(liftProgress(ev, tests, "recreational", lifting, reqNow))
	return r
}

func TestAStrengthEventIsScoredOnMaxesAgainstGoals(t *testing.T) {
	tests := []TestResult{oneRM("Barbell back squat", "2026-12-01", 300), oneRM("Barbell back squat", "2026-06-01", 330),
		oneRM("Deadlift", "2026-12-01", 400)}
	goals := func(squat, dead float64) []GoalLift {
		return []GoalLift{{"Squat", PoundsToKg(squat)}, {"Deadlift", PoundsToKg(dead)}}
	}
	near, far := strengthScore(goals(305, 405), tests, 1), strengthScore(goals(405, 600), tests, 1)
	if near.Overall.Score <= far.Overall.Score+15 {
		t.Errorf("close goals %d, far ones %d", near.Overall.Score, far.Overall.Score)
	}
	if near.Overall.Trajectory != "ahead" || far.Overall.Trajectory != "at_risk" {
		t.Errorf("trajectories %q and %q", near.Overall.Trajectory, far.Overall.Trajectory)
	}
	// The latest max, under any of the lift's names.
	if l := near.Lifts[0]; l.Tested != "2026-12-01" || round1(KgToPounds(l.CurrentKg)) != 300 {
		t.Errorf("squat: %+v", l)
	}
}

func TestAMaxIsNotProjectedToGrowWithoutLifting(t *testing.T) {
	goals := []GoalLift{{"Deadlift", 200}}
	tests := []TestResult{oneRM("Deadlift", "2026-12-01", 400)}
	idle, busy := strengthScore(goals, tests, 0).Lifts[0], strengthScore(goals, tests, 1).Lifts[0]
	if idle.ProjectedKg != idle.CurrentKg || busy.ProjectedKg <= busy.CurrentKg || busy.ProjectedKg > busy.CurrentKg*(1+maxLiftGain) {
		t.Errorf("idle %+v, busy %+v", idle, busy)
	}
}

func TestGoalLiftsWithNoMaxYetLeaveTheTrainingScore(t *testing.T) {
	r := strengthScore([]GoalLift{{"Overhead press", 80}}, nil, 1)
	if len(r.Lifts) != 1 || r.Lifts[0].CurrentKg != 0 || r.Overall.Trajectory != "unknown" ||
		r.Overall.Components["fitness_ratio"] <= 0 {
		t.Errorf("%+v", r)
	}
}

func TestABadGoalLiftIsRefusedByName(t *testing.T) {
	for want, l := range map[string]GoalLift{"needs a name": {"  ", 100}, "Bench needs a weight": {"Bench", 0}} {
		msg := validateEvent(Event{Name: "Meet", Date: "2027-04-01", GoalLifts: []GoalLift{l}})
		if !strings.HasPrefix(msg, "goal_lifts: ") || !strings.Contains(msg, want) {
			t.Errorf("%q, want %q", msg, want)
		}
	}
}

func TestASmallDipMonthsOutIsNotAZeroTrajectory(t *testing.T) {
	ev := runEvent(21100)
	score := func(trend float64) float64 {
		return ComputeReadiness(ev, nil, AthleteRefs{}, map[string]float64{"run": 22}, requiredFitness(ev),
			map[string]float64{"run": trend}, 0, nil, 0, reqNow).Overall.Components["trajectory"]
	}
	// Two points down in six weeks, with 24 weeks to go.
	dip, flat, climb := score(-2.0/42), score(0), score(2.0/42)
	if !(dip < flat && flat < climb) || dip < flat-0.15 {
		t.Errorf("dip %v, flat %v, climb %v", dip, flat, climb)
	}
}
