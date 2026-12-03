package internal

import (
	"fmt"
	"math"
	"sort"
	"time"
)

// Predicting from training when a test is missing.
//
// Race prediction was built on test references alone: no FTP, no bike leg;
// no run reference, no run leg. An athlete without tests got a 70.3 "finish
// time" of a swim plus transitions, and a readiness of 0%. Tests should
// sharpen a prediction, not be the price of having one — so a missing
// reference is estimated from recorded training, marked as such, and given
// a wider range. A test, when there is one, always wins.

// historyWindowDays is how far back training is read for an estimate.
const historyWindowDays = 84

// EstimateRefsFromHistory fills references that no test has set.
func EstimateRefsFromHistory(refs AthleteRefs, acts []Activity, now time.Time) AthleteRefs {
	since := now.AddDate(0, 0, -historyWindowDays)
	var runs, rides, swims []Activity
	for _, a := range acts {
		if a.StartTime.Before(since) || a.DistanceM <= 0 || a.DurationS <= 0 {
			continue
		}
		switch a.Sport {
		case "run":
			runs = append(runs, a)
		case "bike":
			rides = append(rides, a)
		case "swim":
			swims = append(swims, a)
		}
	}
	est := map[string]string{}
	for k, v := range refs.Estimated {
		est[k] = v
	}

	// Run: the best race-equivalent effort among runs of 3 km and up. A
	// training run is slower than a race, so this errs conservative.
	if refs.RunRefDistanceM <= 0 || refs.RunRefTimeS <= 0 {
		best, bestHM := Activity{}, math.Inf(1)
		for _, a := range runs {
			if a.DistanceM < 3000 {
				continue
			}
			hm := PredictRun(a.DistanceM, float64(a.DurationS), 21097.5, 0)
			if hm > 0 && hm < bestHM {
				best, bestHM = a, hm
			}
		}
		if bestHM < math.Inf(1) {
			refs.RunRefDistanceM = best.DistanceM
			refs.RunRefTimeS = float64(best.DurationS)
			est["run"] = "best recent run, " + FormatDistance(best.DistanceM, "run") +
				" in " + FormatDuration(best.DurationS)
		}
	}

	// Bike: the median speed of the faster half of rides over 45 minutes,
	// within a plausible road range — indoor rides with virtual or no
	// distance fall outside it.
	if refs.FTPWatts <= 0 {
		var speeds []float64
		for _, a := range rides {
			if a.DurationS < 45*60 {
				continue
			}
			v := a.DistanceM / float64(a.DurationS)
			if v >= 15/3.6 && v <= 45/3.6 {
				speeds = append(speeds, v)
			}
		}
		if len(speeds) > 0 {
			sort.Float64s(speeds)
			top := speeds[len(speeds)/2:]
			refs.BikeSpeedMS = top[len(top)/2]
			est["bike"] = "recent rides at " + fmtSpeedMPH(refs.BikeSpeedMS)
		}
	}

	// Swim: the best recorded pace over 400 m and up. Pool swims include
	// rest at the wall, so this is slower than a true CSS.
	if refs.SwimCSSPer100S <= 0 {
		best := math.Inf(1)
		for _, a := range swims {
			if a.DistanceM < 400 {
				continue
			}
			if p := float64(a.DurationS) / a.DistanceM * 100; p < best {
				best = p
			}
		}
		if best < math.Inf(1) {
			refs.SwimCSSPer100S = best
			est["swim"] = "best recent swim pace " + fmtPace(best*metresPerYard) + " /100yd"
		}
	}

	if len(est) > 0 {
		refs.Estimated = est
	}
	return refs
}

func fmtSpeedMPH(ms float64) string {
	return fmt.Sprintf("%.1f mph", ms*3600/metresPerMile)
}
