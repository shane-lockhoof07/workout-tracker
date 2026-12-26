package internal

import (
	"strings"
	"testing"
)

// steadyPaths is an athlete who has run and ridden an hour each every week, and
// a plan that has them do this many times as much.
func steadyPaths(times float64, planEnds, last string) (fitnessPaths, []Activity) {
	var acts []Activity
	for i := 0; i < 280; i += 7 {
		for _, sport := range []string{"run", "bike"} {
			a := dashActivity(addDays("2026-03-12", -i), sport, 60)
			a.Contrib = ScoreContrib(sport, ScoreVectors(sport, "easy", 60, 0, 0, 0))
			acts = append(acts, a)
		}
	}
	plan := func(string) map[string]float64 { return map[string]float64{"run": 60 * times, "bike": 60 * times} }
	return projectFitness(acts, plan, planEnds, last, storyNow), acts
}

func duathlon(date string, goalS int) EventReadiness {
	return EventReadiness{Event: Event{ID: 3, Date: date, SubEvents: []SubEvent{{Discipline: "bike", DistanceM: 40000}, {Discipline: "run", DistanceM: 10000}}},
		DaysOut: daysBetween("2026-03-13", date), BiggestLever: "bike",
		Overall:     Readiness{TargetTimeS: goalS, PredictedTimeS: 7560},
		Disciplines: []Readiness{{Discipline: "bike", PredictedTimeS: 4500, TargetTimeS: 4300, Limiter: "specificity"}, {Discipline: "run", PredictedTimeS: 3000}}}
}

func TestSteadyTrainingHoldsTheSameFinishTimeAndMoreTrainingImprovesIt(t *testing.T) {
	p, acts := steadyPaths(3, "2026-07-01", "2026-06-05")
	g := goalTrend(duathlon("2026-06-05", 7200), acts, p)
	if g == nil {
		t.Fatal("no trend for a race with a predicted time")
	}
	if off := g.SameS - g.TodayS; off < -30 || off > 30 {
		t.Errorf("training as before moves the time by %d s", off)
	}
	if g.PlanS >= g.SameS-120 || g.Direction != "flat" {
		t.Errorf("three times the training: %d s against %d s, %s", g.PlanS, g.SameS, g.Direction)
	}
	first, last := g.Points[0], g.Points[len(g.Points)-1]
	if first.PastS == 0 || first.SameS != 0 || last.Date != "2026-06-05" || last.PastS != 0 || last.SameS != g.SameS || last.PlanS != g.PlanS {
		t.Errorf("first %+v, last %+v", first, last)
	}
	if l := g.Legs[0]; l.NowMin != 60 || l.PlanMin != 180 {
		t.Errorf("hours now and planned: %+v", l)
	}
	sum := 60 // the transition
	for _, l := range g.Legs {
		sum += l.DayS
	}
	if d := sum - g.PlanS; d < -2 || d > 2 {
		t.Errorf("the sports add up to %d s, the race is %d s", sum, g.PlanS)
	}
}

func TestATaperDoesNotReadAsGettingSlower(t *testing.T) {
	plan := func(ws string) map[string]float64 {
		if ws >= "2026-05-24" {
			return map[string]float64{}
		}
		return map[string]float64{"run": 200, "bike": 200}
	}
	_, acts := steadyPaths(1, "", "2026-06-05")
	p := projectFitness(acts, plan, "2026-07-01", "2026-06-05", storyNow)
	g := goalTrend(duathlon("2026-06-05", 7200), acts, p)
	before := 0
	for _, pt := range g.Points {
		if pt.Date <= "2026-05-23" {
			before = pt.PlanS
		}
	}
	if g.PlanS > before {
		t.Errorf("two easy weeks took the time from %d to %d s", before, g.PlanS)
	}
}

func TestAGoalSaysWhereItIsHeading(t *testing.T) {
	p, acts := steadyPaths(3, "2026-07-01", "2027-03-01")
	note := func(date string, goal int) GoalNote {
		return goalNotes([]EventReadiness{duathlon(date, goal)}, []PlannedSession{dashSession("2026-03-14", "bike", "planned", "Intervals", 40, true)},
			acts, p, "2026-03-13")[0]
	}
	plan := goalTrend(duathlon("2026-05-15", 1), acts, p).PlanS
	for _, c := range []struct {
		name, date   string
		goal         int
		tone, status string
	}{
		{"an easy goal", "2026-05-15", 7600, toneGood, "On track"},
		{"one the plan reaches", "2026-05-15", plan, toneGood, "On track with the plan"},
		{"one it doesn't", "2026-05-15", plan - 1200, toneWatch, "Heading 20 min short"},
		{"one it doesn't, months away", "2026-06-25", plan - 2400, toneInfo, ""},
		{"past the plan", "2026-12-01", 6000, toneInfo, "Not planned yet"},
		{"no goal", "2026-05-15", 0, toneInfo, "Heading for " + aboutTime(plan)},
	} {
		n := note(c.date, c.goal)
		if n.Tone != c.tone || !strings.Contains(n.Status, c.status) {
			t.Errorf("%s: %s, %q", c.name, n.Tone, n.Status)
		}
	}
	n := note("2026-05-15", 7200)
	says(t, n.Gap, "Follow the plan", "Keep training as you have been")
	says(t, n.Help, "Cycling", "Intervals, tomorrow")
	if n := note("2026-12-01", 6000); n.Trend.PlanS != 0 || strings.Contains(n.Gap, "Follow the plan") {
		t.Errorf("a plan time past the end of the plan: %+v", n)
	}
	e := duathlon("2026-05-15", 7200)
	e.Insufficient = true
	if got := goalNotes([]EventReadiness{e}, nil, nil, p, "2026-03-13"); got == nil || len(got) != 0 {
		t.Errorf("explained an event with too little data: %+v", got)
	}
}

func TestNoAmountOfTrainingPromisesTheWorld(t *testing.T) {
	p, acts := steadyPaths(20, "2027-07-01", "2027-03-01")
	g := goalTrend(duathlon("2027-03-01", 5000), acts, p)
	for _, l := range g.Legs {
		if float64(l.DayS) < float64(l.TodayS)*(1-maxTimeGain)-1 {
			t.Errorf("%s goes from %d to %d s", l.Sport, l.TodayS, l.DayS)
		}
	}
}
