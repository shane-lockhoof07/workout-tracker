package internal

import "math"

// What an event asks for: the discipline fitness readiness is measured
// against. It comes in two parts. The distance sets a training week, and the
// load model turns that week into the fitness it would hold, so what is
// required and what the athlete has are in the same units. The target then
// scales it by how far it is from what the athlete would do today.

const (
	// demandPerGap is how much more training a faster target asks for: each 1%
	// between the prediction and the target asks for 7% more. Results move far
	// less than training does. An opinion, like the constants in load.go.
	demandPerGap = 7.0
	// However easy the target, the distance still has to be covered; and past
	// a point a harder one is out of reach rather than more training away.
	minDemand, maxDemand = 0.7, 1.75

	// The run inside a triathlon is trained on less running than the same race
	// alone, because the bike carries part of the endurance.
	triathlonRunShare = 0.7
	// strengthWeekMin is three lifting sessions a week.
	strengthWeekMin = 165
	// A hunt has no distance: rucking most days it can be fitted in, and two
	// short lifting sessions to carry the pack out.
	huntRuckWeekMin, huntStrengthWeekMin = 210, 90
	// A race saved without its distance is taken for a 10k.
	defaultRunM = 10000
)

// legWeekMin is the minutes a week that prepare an athlete for a leg: about 4
// hours of running for a half marathon, 6 for a marathon and 9 for 100 km.
// Hours grow much more slowly than the distance does.
func legWeekMin(leg SubEvent, legs int) float64 {
	if leg.DistanceM <= 0 {
		return 0
	}
	switch leg.Discipline {
	case "swim":
		return 60 * math.Pow(leg.DistanceM/750, 0.565)
	case "bike":
		return 105 * math.Pow(leg.DistanceM/20000, 0.56)
	case "run", "ruck", "hike":
		m := 130 * math.Pow(effortM(leg)/5000, 0.475)
		if legs > 1 {
			m *= triathlonRunShare
		}
		return m
	}
	return 0
}

// effortM is a leg on foot as flat metres: every 100 m climbed counts as
// another kilometre.
func effortM(leg SubEvent) float64 { return leg.DistanceM + 10*leg.ElevGainM }

// requiredFitness is the fitness, per discipline, of someone training as the
// event's distance asks, before any target. Every leg's training counts
// towards the others the way the athlete's own does.
func requiredFitness(ev Event) map[string]float64 {
	return weekFitness(eventWeekMin(ev))
}

// weekFitness is the fitness, per discipline, that training these minutes a
// sport every week would hold.
func weekFitness(week map[string]float64) map[string]float64 {
	out := map[string]float64{}
	for sport, minutes := range week {
		// Endurance weeks are mostly easy with a fifth hard; lifting is moderate.
		mix := map[string]float64{"easy": 0.8, "hard": 0.2}
		if sport == "strength" {
			mix = map[string]float64{"moderate": 1}
		}
		for intensity, share := range mix {
			per100 := ScoreContrib(sport, ScoreVectors(sport, intensity, 100, 0, 0, 0))
			for d, v := range per100 {
				out[d] += v / 100 * minutes * share / 7
			}
		}
	}
	return out
}

// eventWeekMin is the training week, in minutes a sport, that prepares an
// athlete for the event's distance, before any target.
func eventWeekMin(ev Event) map[string]float64 {
	week := map[string]float64{}
	for _, se := range ev.SubEvents {
		week[se.Discipline] += legWeekMin(se, len(ev.SubEvents))
	}
	if len(week) == 0 {
		switch ev.Kind {
		case "run":
			week["run"] = legWeekMin(SubEvent{Discipline: "run", DistanceM: defaultRunM}, 1)
		case "hunt":
			week["ruck"], week["strength"] = huntRuckWeekMin, huntStrengthWeekMin
		case "strength":
			week["strength"] = strengthWeekMin
		}
	}
	return week
}

// targetDemand is how much of the distance's training a target asks for: 1 at
// the time predicted today, more for a faster one. Without a target or a
// prediction there is only the distance to go by.
func targetDemand(predictedS, targetS float64) float64 {
	if predictedS <= 0 || targetS <= 0 {
		return 1
	}
	return math.Max(minDemand, math.Min(maxDemand, 1+demandPerGap*(predictedS-targetS)/targetS))
}

// timeFitness is the fitness at which an athlete races a distance as well as
// their test results say; below it the prediction slows. It is apart from
// requiredFitness because a predicted time must not depend on the time hoped for.
//
// An ultra asks for its own distance's fitness when that is more. One level for
// every run gave a 100 km the same allowance as a 5k.
func timeFitness(ev Event) float64 {
	if isUltra(ev) {
		return math.Max(45, requiredFitness(ev)["run"])
	}
	if f := map[string]float64{
		"triathlon_140.6": 95, "triathlon_70.3": 72, "triathlon_olympic": 52,
		"triathlon_sprint": 38, "hunt": 68, "run": 45,
	}[ev.Kind]; f > 0 {
		return f
	}
	return 45
}
