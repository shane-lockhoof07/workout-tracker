package internal

import (
	"fmt"
	"math"
	"strings"
	"time"
)

// GoalLift is a weight to lift at a strength event.
type GoalLift struct {
	Lift     string  `json:"lift"`
	WeightKg float64 `json:"weight_kg"`
}

// LiftProgress is where a goal lift stands. CurrentKg is 0 until there is a
// max for it.
type LiftProgress struct {
	Lift        string  `json:"lift"`
	GoalKg      float64 `json:"goal_kg"`
	CurrentKg   float64 `json:"current_kg,omitempty"`
	Tested      string  `json:"tested,omitempty"`
	ProjectedKg float64 `json:"projected_kg,omitempty"`
}

const (
	// maxLiftGain is as much as a max is projected to grow however far off the
	// event is: gains slow down, and a year at a novice's rate is a fantasy.
	maxLiftGain = 0.25
	// liftFloor is the share of a goal that counts as no progress. Nobody
	// starts from zero, so 70% of a goal lift is a long way from 70% ready.
	liftFloor = 0.5

	maxGoalLifts  = 12
	maxGoalLiftKg = 700
)

func validateGoalLifts(lifts []GoalLift) string {
	if len(lifts) > maxGoalLifts {
		return fmt.Sprintf("goal_lifts: at most %d lifts", maxGoalLifts)
	}
	for _, l := range lifts {
		switch {
		case strings.TrimSpace(l.Lift) == "":
			return "goal_lifts: each lift needs a name"
		case len(l.Lift) > 80:
			return "goal_lifts: a lift's name is at most 80 characters"
		case l.WeightKg <= 0 || l.WeightKg > maxGoalLiftKg:
			return "goal_lifts: " + l.Lift + " needs a weight"
		}
	}
	return ""
}

// sameLiftName matches the ways one lift is written, so a goal for "Squat"
// finds a max logged as "Barbell back squat".
func sameLiftName(a, b string) bool {
	if exerciseKey(a) == exerciseKey(b) {
		return true
	}
	for _, t := range PRDefaults {
		if t.Link != nil && t.Link.Kind == TestOneRM && t.sameLift(a) && t.sameLift(b) {
			return true
		}
	}
	return false
}

// liftProgress puts the athlete's latest max next to each goal, and projects
// it to the event at the rate benchmarks use. lifting is how much of a
// strength athlete's training they are doing, 0 to 1: a max does not grow by
// waiting for it.
func liftProgress(ev Event, tests []TestResult, experience string, lifting float64, now time.Time) []LiftProgress {
	if ev.Kind != "strength" {
		return nil
	}
	rate := benchmarkRate[TestOneRM] * math.Max(0, math.Min(1, lifting))
	if m, ok := experienceRate[experience]; ok {
		rate *= m
	}
	weeks := math.Max(0, float64(daysBetween(now.Format("2006-01-02"), ev.Date))/7)
	var out []LiftProgress
	for _, g := range ev.GoalLifts {
		p := LiftProgress{Lift: g.Lift, GoalKg: g.WeightKg}
		for _, t := range tests {
			lb := t.Derived["one_rm_lb"]
			if t.Kind == TestOneRM && !t.Archived && lb > 0 && t.Date >= p.Tested && sameLiftName(g.Lift, t.Notes) {
				p.CurrentKg, p.Tested = PoundsToKg(lb), t.Date
			}
		}
		p.ProjectedKg = p.CurrentKg * (1 + maxLiftGain*(1-math.Exp(-rate*weeks/maxLiftGain)))
		out = append(out, p)
	}
	return out
}

// scoreLifts scores a strength event on its goal lifts rather than on how much
// lifting there has been. Lifts with no max yet are left out of the score; with
// none at all, the training is the only thing to go by and the score stands.
func (er *EventReadiness) scoreLifts(lifts []LiftProgress) {
	er.Lifts = lifts
	progress := func(kg, goal float64) float64 {
		return math.Max(0, math.Min(1, (kg/goal-liftFloor)/(1-liftFloor)))
	}
	now, then, measured, weakest := 0.0, 0.0, 0.0, math.Inf(1)
	for _, l := range lifts {
		if l.CurrentKg <= 0 {
			continue
		}
		measured++
		now += progress(l.CurrentKg, l.GoalKg)
		then += progress(l.ProjectedKg, l.GoalKg)
		weakest = math.Min(weakest, l.ProjectedKg/l.GoalKg)
	}
	if measured == 0 {
		return
	}
	o := &er.Overall
	o.Components["fitness_ratio"] = round2(now / measured)
	o.Components["trajectory"] = round2(then / measured)
	o.Score = readinessScore(o.Components)
	o.Limiter = weakestComponent(o.Components)
	// The weakest lift decides the label: every one of them is a goal.
	o.Trajectory = trajectoryLabel((1 - weakest) * 100)
}
