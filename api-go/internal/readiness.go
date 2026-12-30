package internal

import (
	"fmt"
	"math"
	"strings"
	"time"
)

// Readiness scoring and finish-time prediction. See docs/training-model.md §2.
//
// Every constant here is an opinion with a citation, not a fact. They are
// grouped at the top so it is obvious which one to look at when a prediction
// turns out wrong.

const (
	// riegelExponent: T2 = T1 · (D2/D1)^1.06. Well calibrated to the half
	// marathon, underestimates the marathon. Fitted per athlete when there
	// are enough efforts; this is the fallback.
	riegelExponent = 1.06

	// marathonM is where Riegel stops: it was fitted to efforts under four
	// hours. Rounded up, so a marathon saved as 42.2 km is still one.
	marathonM = 42200.0
	// ultraExponent replaces it beyond the marathon. 591 amateurs averaged
	// 3:52 for a marathon and 12:17 for 100 km in the same year (Coquart
	// 2023), and ln(737/232)/ln(100/42.195) is 1.34. An exponent fitted to an
	// athlete's shorter trials says nothing about this part.
	ultraExponent = 1.34
	// ultraFromM is where a run is an ultra and not a marathon measured long.
	ultraFromM = 45000.0
	// The range at 100 km, as shares of the prediction. That study's standard
	// error of 14% makes 80% of runners about 18% either way; the slow side is
	// wider because terrain is often not known. The extra is an opinion.
	ultraLow, ultraHigh = 0.82, 1.25

	// Readiness component weights.
	wFitness     = 0.40
	wSpecificity = 0.25
	wTrajectory  = 0.20
	wFreshness   = 0.15

	// imbalancePenalty scales how much a lopsided athlete is marked down.
	imbalancePenalty = 0.25

	// altitudeDecrementPerKft is the endurance performance loss per 1000 ft
	// of *relative* gain above the threshold. Literature says 1-2%.
	altitudeDecrementPerKft = 1.5

	// altitudeThresholdFt is where decrements begin, measured from home
	// altitude. Living high raises this.
	altitudeThresholdFt = 3000.0
)

// runOffBikeFactor is the fatigue multiplier applied to a triathlon run leg.
// Predicting the run as a standalone run is the most common way these
// estimates go wrong.
func runOffBikeFactor(kind string) float64 {
	switch kind {
	case "triathlon_sprint":
		return 1.04
	case "triathlon_olympic":
		return 1.06
	case "triathlon_70.3":
		return 1.09
	case "triathlon_140.6":
		return 1.12
	default:
		return 1.07
	}
}

// AltitudeAdjustment returns the percentage performance decrement for an event,
// measured relative to where the athlete lives, after acclimatization credit.
//
// Returns the decrement and a human-readable note when something notable
// applies (a big relative gain, or the descent case below).
func AltitudeAdjustment(homeM, eventM, arriveDaysBefore int) (float64, string) {
	relGainM := float64(eventM - homeM)
	relGainFt := relGainM * 3.28084

	// Descending is not automatically free: living 300-1000m HIGHER than the
	// event has been found to worsen acute performance, needing up to 19 days
	// to resolve. Flag it rather than assuming lower is easier.
	if relGainM < -300 && relGainM > -1200 {
		return 0.4, fmt.Sprintf(
			"You live %.0fm above this event. Descending isn't automatically free — "+
				"acute performance can dip. Arriving a few days early helps.", -relGainM)
	}

	if relGainFt <= altitudeThresholdFt {
		if eventM > homeM+200 {
			return 0, fmt.Sprintf("Event sits %.0fm above home — within your adapted range.", relGainM)
		}
		return 0, ""
	}

	raw := altitudeDecrementPerKft * (relGainFt - altitudeThresholdFt) / 1000.0

	// Acclimatization saturates: ~6 days is the practical minimum for
	// meaningful benefit, ~14 days covers most of it, full chronic adaptation
	// nearer 3 weeks.
	acc := 0.0
	if arriveDaysBefore > 0 {
		acc = 1 - math.Exp(-float64(arriveDaysBefore)/7.0)
		if acc > 0.85 {
			acc = 0.85 // arriving early never fully erases the deficit
		}
	}
	adj := raw * (1 - acc)

	note := ""
	switch {
	case arriveDaysBefore == 0 && adj > 1.0:
		note = fmt.Sprintf(
			"%.0fm above home with no acclimatization: expect ~%.1f%% slower. "+
				"Arriving 6+ days early would recover roughly half of that.", relGainM, adj)
	case adj > 0.5:
		note = fmt.Sprintf(
			"%.0fm above home; %d days early recovers most of the deficit (~%.1f%% remains).",
			relGainM, arriveDaysBefore, adj)
	}
	return round1(adj), note
}

// PredictRun applies Riegel from a reference effort, and the steeper ultra
// exponent to whatever part of the target is beyond both the marathon and the
// reference.
func PredictRun(refDistanceM, refTimeS, targetDistanceM float64, exponent float64) float64 {
	if refDistanceM <= 0 || refTimeS <= 0 || targetDistanceM <= 0 {
		return 0
	}
	if exponent <= 0 {
		exponent = riegelExponent
	}
	riegelTo := math.Min(targetDistanceM, math.Max(marathonM, refDistanceM))
	return refTimeS * math.Pow(riegelTo/refDistanceM, exponent) *
		math.Pow(targetDistanceM/riegelTo, ultraExponent)
}

// isUltra says whether an event is a run well beyond the marathon.
func isUltra(ev Event) bool {
	return len(ev.SubEvents) == 1 && ev.SubEvents[0].Discipline == "run" &&
		ev.SubEvents[0].DistanceM > ultraFromM
}

// predictionRange turns the usual low and high shares of a prediction into
// this event's: they widen from the marathon to the ultra range at 100 km.
func predictionRange(ev Event, low, high float64) (float64, float64) {
	if !isUltra(ev) {
		return low, high
	}
	w := math.Min(1, math.Log(ev.SubEvents[0].DistanceM/marathonM)/math.Log(100000/marathonM))
	return low + w*(ultraLow-low), high + w*(ultraHigh-high)
}

// ultraNote says what an ultra's time rests on, or nothing for other events.
func ultraNote(ev Event) string {
	if !isUltra(ev) {
		return ""
	}
	note := " Beyond the marathon, times vary a lot between runners, so the range is wide."
	if ev.SubEvents[0].ElevGainM <= 0 {
		note += " No climb is saved for this event: hills or trail would make it slower."
	}
	return note
}

// PredictBike solves a simple power/speed model for time.
// Deliberately coarse: CdA and Crr are estimated, not measured.
func PredictBike(distanceM, elevGainM, sustainableW, riderKg float64) float64 {
	if sustainableW <= 0 || distanceM <= 0 {
		return 0
	}
	const (
		cda  = 0.30 // road bike, hoods
		crr  = 0.005
		rho  = 1.18
		grav = 9.81
	)
	totalKg := riderKg + 9.0 // bike + kit
	grade := 0.0
	if distanceM > 0 {
		grade = elevGainM / distanceM
	}
	// Solve cubic for v: P = 0.5·ρ·CdA·v³ + (Crr + grade)·m·g·v
	lo, hi := 1.0, 25.0
	for i := 0; i < 60; i++ {
		v := (lo + hi) / 2
		p := 0.5*rho*cda*v*v*v + (crr+grade)*totalKg*grav*v
		if p < sustainableW {
			lo = v
		} else {
			hi = v
		}
	}
	return distanceM / ((lo + hi) / 2)
}

// PredictSwim applies CSS with distance degradation and an open-water penalty.
func PredictSwim(distanceM, cssPer100S float64, openWater bool) float64 {
	if cssPer100S <= 0 || distanceM <= 0 {
		return 0
	}
	base := distanceM / 100.0 * cssPer100S
	// Pace degrades slightly with distance beyond CSS test range.
	base *= math.Pow(distanceM/1000.0, 0.02)
	if openWater {
		base *= 1.045 // sighting, chop, no push-offs; wetsuit offsets some
	}
	return base
}

// AthleteRefs holds the reference performances predictions are built from.
type AthleteRefs struct {
	RunRefDistanceM float64
	RunRefTimeS     float64
	RunExponent     float64 // 0 = use default
	FTPWatts        float64
	SwimCSSPer100S  float64
	WeightKg        float64

	// BikeSpeedMS is a sustainable bike speed from recorded rides, used only
	// when there is no FTP to predict from. Runtime only; never stored.
	BikeSpeedMS float64
	// Estimated names the references filled from training history rather
	// than a test, with where each came from. Runtime only; never stored.
	Estimated map[string]string
}

// legTime predicts one leg of an event from the reference performances alone,
// before altitude and missing endurance.
func legTime(ev Event, se SubEvent, refs AthleteRefs) float64 {
	var p float64
	switch se.Discipline {
	case "run":
		dist := se.DistanceM
		if isUltra(ev) {
			dist = effortM(se)
		}
		p = PredictRun(refs.RunRefDistanceM, refs.RunRefTimeS, dist, refs.RunExponent)
		if len(ev.SubEvents) > 1 {
			p *= runOffBikeFactor(ev.Kind)
		}
	case "bike":
		// Sustainable power for the duration, as a fraction of FTP.
		frac := 0.80
		if ev.Kind == "triathlon_70.3" {
			frac = 0.76
		} else if ev.Kind == "triathlon_140.6" {
			frac = 0.70
		}
		p = PredictBike(se.DistanceM, se.ElevGainM, refs.FTPWatts*frac, refs.WeightKg)
		if p == 0 && refs.BikeSpeedMS > 0 {
			// No FTP: ride the distance at the speed recent rides were
			// held, a little quicker on race day.
			p = se.DistanceM / refs.BikeSpeedMS * 0.95
		}
	case "swim":
		p = PredictSwim(se.DistanceM, refs.SwimCSSPer100S, true)
	}
	return p
}

// enduranceCost is how much slower a race goes with this share of the fitness it
// asks for.
func enduranceCost(share float64) float64 {
	if share > 0 && share < 1 {
		return 1 + (1-share)*0.18
	}
	return 1
}

// ComputeReadiness scores an event and predicts finish times.
//
// fitness is the current per-discipline fitness; required is what the event's
// distance asks for (requiredFitness), which the targets then scale. Both are
// in the load model's units.
func ComputeReadiness(
	ev Event, targets []Target, refs AthleteRefs,
	fitness map[string]float64, required map[string]float64,
	trend map[string]float64, projectedTSB float64,
	specificity map[string]float64, homeAltitudeM int, now time.Time,
) EventReadiness {

	evDate, _ := time.Parse("2006-01-02", ev.Date)
	daysOut := int(evDate.Sub(now).Hours() / 24)

	altAdj, altNote := AltitudeAdjustment(homeAltitudeM, ev.AltitudeM.Int(), ev.ArriveDaysBefore)

	targetFor := func(disc string) int {
		// A single-leg race has one time however it was filed. Old copies of
		// it can be left under the leg, so the finish time is the one to read.
		single := ""
		if len(ev.SubEvents) == 1 {
			disc, single = "", ev.SubEvents[0].Discipline
		}
		for _, t := range targets {
			if t.Active && t.Discipline == disc {
				return t.TargetTimeS
			}
		}
		for _, t := range targets {
			if single != "" && t.Active && t.Discipline == single {
				return t.TargetTimeS
			}
		}
		return 0
	}

	scoreOne := func(disc string, demand float64) Readiness {
		fit, req := fitness[disc], required[disc]*demand
		fitRatio := 1.0
		if req > 0 {
			fitRatio = math.Min(fit/req, 1.0)
		}

		spec := specificity[disc]

		// Trajectory: extrapolate the current trend to race day and ask
		// whether it arrives in time. This is what separates "behind but
		// climbing" from "behind and flat". Fitness settles towards what the
		// training holds rather than moving in a straight line, so a trend
		// runs out: carried on for ten months, a slow fortnight read as zero.
		traj := 1.0
		if req > 0 && daysOut > 0 {
			projected := fit
			if tau := decayDays[disc]; tau > 0 {
				projected += trend[disc] * tau * (1 - math.Exp(-float64(daysOut)/tau))
			}
			traj = math.Min(projected/req, 1.0)
		}
		if traj < 0 {
			traj = 0
		}

		// Freshness: projected TSB on race day. Positive is rested.
		fresh := math.Max(0, math.Min(1, (projectedTSB+20)/35))

		r := Readiness{
			Discipline: disc,
			Components: map[string]float64{
				"fitness_ratio": round2(fitRatio), "specificity": round2(spec),
				"trajectory": round2(traj), "freshness": round2(fresh),
			},
			AltitudeAdjPct: altAdj,
		}
		r.Score = readinessScore(r.Components)

		switch {
		case traj >= 0.98 && fitRatio >= 0.9:
			r.Trajectory = "ahead"
		case traj >= 0.9:
			r.Trajectory = "on_track"
		case traj >= 0.7:
			r.Trajectory = "behind"
		default:
			r.Trajectory = "at_risk"
		}

		r.Limiter = weakestComponent(r.Components)
		return r
	}

	var discs []Readiness
	predicted := map[string]float64{}

	// Times first: how much a target asks for depends on how far it is from
	// what the athlete would do today.
	for _, se := range ev.SubEvents {
		p := legTime(ev, se, refs)

		// Apply altitude and the athlete's current fitness gap: being under
		// the required fitness costs time, roughly linearly.
		p *= 1 + altAdj/100
		p *= enduranceCost(fitness[se.Discipline] / timeFitness(ev))
		predicted[se.Discipline] = p
	}

	// Transitions: T1+T2 add real time to a triathlon.
	transitions := 0.0
	if len(ev.SubEvents) > 1 {
		transitions = 360
	}
	// A finish time with no leg times asks the same of every leg.
	overallDemand, hasOverall := 1.0, false
	if t := targetFor(""); t > 0 && len(ev.SubEvents) > 0 {
		total := transitions
		hasOverall = true
		for _, se := range ev.SubEvents {
			total += predicted[se.Discipline]
			hasOverall = hasOverall && predicted[se.Discipline] > 0
		}
		if hasOverall {
			overallDemand = targetDemand(total, float64(t))
		}
	}

	for _, se := range ev.SubEvents {
		p := predicted[se.Discipline]
		target := targetFor(se.Discipline)
		demand, compared := overallDemand, hasOverall
		if target > 0 {
			demand, compared = targetDemand(p, float64(target)), p > 0
		}
		r := scoreOne(se.Discipline, demand)
		if compared {
			r.TargetDemand = round2(demand)
		}
		r.TargetTimeS = target

		r.PredictedTimeS = int(math.Round(p))
		// ~80% of these predictions land close; show an interval rather than
		// false precision.
		low, high := predictionRange(ev, 0.96, 1.09)
		// From training rather than a test: say so, and widen the range.
		if src, ok := refs.Estimated[se.Discipline]; ok && p > 0 {
			r.Note = "Estimated from your training (" + src + ") — a test would sharpen it."
			low, high = predictionRange(ev, 0.92, 1.15)
		}
		r.CILowS = int(math.Round(p * low))
		r.CIHighS = int(math.Round(p * high))
		if p > 0 {
			r.Note = strings.TrimSpace(r.Note + ultraNote(ev))
		}
		if r.TargetTimeS > 0 {
			r.DeltaPct = round1((p - float64(r.TargetTimeS)) / float64(r.TargetTimeS) * 100)
		}
		discs = append(discs, r)
	}

	overall := Readiness{AltitudeAdjPct: altAdj, Components: map[string]float64{}}

	if len(discs) > 0 {
		// Weight each discipline by its share of predicted finish time, then
		// penalise imbalance: in practice the weakest discipline tends to
		// wreck the ones that follow it.
		total := 0.0
		complete := true
		for _, r := range discs {
			total += predicted[r.Discipline]
			if predicted[r.Discipline] <= 0 {
				complete = false
			}
		}
		weighted, best, worst := 0.0, 0.0, 1.0
		for _, r := range discs {
			// Weight by share of finish time — or equally when a leg has no
			// prediction. A leg predicted at zero weighed nothing, which is
			// how an athlete with no tests scored 0% ready.
			share := 1.0 / float64(len(discs))
			if complete && total > 0 {
				share = predicted[r.Discipline] / total
			}
			f := float64(r.Score) / 100
			weighted += f * share
			if f > best {
				best = f
			}
			if f < worst {
				worst = f
			}
			for k, v := range r.Components {
				overall.Components[k] += v * share
			}
		}
		spread := best - worst
		overall.Score = int(math.Round(weighted * (1 - imbalancePenalty*spread) * 100))

		// Only a complete prediction is a finish time. A swim plus
		// transitions shown as "42:38, 88% under target" is not a partial
		// answer, it is a wrong one.
		if complete {
			overall.PredictedTimeS = int(math.Round(total + transitions))
			low, high := predictionRange(ev, 0.96, 1.09)
			if len(refs.Estimated) > 0 {
				low, high = predictionRange(ev, 0.92, 1.15)
				overall.Note = "Partly estimated from your training rather than tests."
			}
			overall.CILowS = int(math.Round((total + transitions) * low))
			overall.CIHighS = int(math.Round((total + transitions) * high))
			overall.Note = strings.TrimSpace(overall.Note + ultraNote(ev))
		}

		for k := range overall.Components {
			overall.Components[k] = round2(overall.Components[k])
		}
	} else if ev.Kind == "hunt" {
		// Mostly rucking, and the strength to carry the pack out.
		ruck, lift := scoreOne("ruck", 1), scoreOne("strength", 1)
		overall = ruck
		overall.Discipline = ""
		for k, v := range ruck.Components {
			overall.Components[k] = round2(huntRuckShare*v + (1-huntRuckShare)*lift.Components[k])
		}
		overall.Score = readinessScore(overall.Components)
		overall.Limiter = weakestComponent(overall.Components)
	} else {
		// Single-discipline or non-endurance event (a strength goal).
		disc := ev.Kind
		if _, ok := transferMatrix[disc]; !ok {
			disc = "ruck"
		}
		overall = scoreOne(disc, 1)
		overall.Discipline = ""
	}

	overall.TargetTimeS = targetFor("")
	// Derive the overall target from the legs when none was given explicitly.
	//
	// Setting a time for each discipline and no total is a normal way to
	// think about a triathlon — "1:40 on the bike, 2:00 off it" — and it
	// left the overall with no target at all: no delta, and a trajectory that
	// defaulted to "ahead" regardless of how the athlete was actually going.
	//
	// Same arithmetic as the prediction above: the legs plus transitions.
	if overall.TargetTimeS == 0 && len(discs) > 1 {
		legSum, haveAll := 0, true
		for _, d := range discs {
			t := targetFor(d.Discipline)
			if t <= 0 {
				haveAll = false
				break
			}
			legSum += t
		}
		// Only when every leg has one. A partial sum would understate the
		// goal and flatter the athlete against it.
		if haveAll && legSum > 0 {
			overall.TargetTimeS = legSum + 360
			// Appended, not assigned: an "estimated from training" note set
			// above was being overwritten, so the estimate went unlabelled.
			overall.Note = strings.TrimSpace(overall.Note +
				" Target is the sum of your per-discipline times plus transitions.")
		}
	}
	if overall.TargetTimeS > 0 && overall.PredictedTimeS > 0 {
		overall.DeltaPct = round1(
			float64(overall.PredictedTimeS-overall.TargetTimeS) / float64(overall.TargetTimeS) * 100)
	}
	switch {
	case overall.PredictedTimeS == 0 || overall.TargetTimeS == 0:
		// Nothing to compare. The zero delta this left read as "ahead of
		// schedule" on every hunt and every untested athlete's race.
		overall.Trajectory = "unknown"
	default:
		overall.Trajectory = trajectoryLabel(overall.DeltaPct)
	}

	// The biggest lever is where a marginal training hour buys the most
	// predicted-time improvement — not simply the lowest score.
	lever := ""
	bestGain := 0.0
	for _, r := range discs {
		share := 0.0
		if overall.PredictedTimeS > 0 {
			share = predicted[r.Discipline] / float64(overall.PredictedTimeS)
		}
		gain := (1 - float64(r.Score)/100) * share
		if gain > bestGain {
			lever, bestGain = r.Discipline, gain
		}
	}

	return EventReadiness{
		Event: ev, DaysOut: daysOut, Overall: overall,
		Disciplines: discs, BiggestLever: lever, AltitudeNote: altNote,
	}
}

// huntRuckShare is how much of a hunt's readiness is rucking; the rest is strength.
const huntRuckShare = 0.7

// readinessScore weighs the four components into a score out of 100.
func readinessScore(c map[string]float64) int {
	return int(math.Round(100 * (wFitness*c["fitness_ratio"] + wSpecificity*c["specificity"] +
		wTrajectory*c["trajectory"] + wFreshness*c["freshness"])))
}

// weakestComponent names what holds a score back, which is the actionable
// part, or nothing when no component is low.
func weakestComponent(c map[string]float64) string {
	lim, low := "", 0.85
	for _, x := range [][2]string{{"fitness", "fitness_ratio"}, {"specificity", "specificity"}, {"durability", "trajectory"}} {
		if v := c[x[1]]; v < low {
			lim, low = x[0], v
		}
	}
	return lim
}

// trajectoryLabel says how a gap to the goal reads, in percent of the goal.
func trajectoryLabel(gapPct float64) string {
	switch {
	case gapPct <= 0:
		return "ahead"
	case gapPct < 4:
		return "on_track"
	case gapPct < 10:
		return "behind"
	}
	return "at_risk"
}

// FormatDuration renders seconds as H:MM:SS, which is how race times read.
func FormatDuration(s int) string {
	if s <= 0 {
		return ""
	}
	h, m, sec := s/3600, (s%3600)/60, s%60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, sec)
	}
	return fmt.Sprintf("%d:%02d", m, sec)
}
