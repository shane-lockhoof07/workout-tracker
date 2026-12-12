package internal

import (
	"fmt"
	"math"
	"time"
)

// Fitting the benchmark rates to the athlete.
//
// benchmarkRate says how fast a typical athlete improves. Every block leaves
// behind a prediction made from it, frozen on the day it was made, and the
// tests that followed. Where an athlete has gained one and a half times what
// was predicted, twice running, the next prediction should say so.
//
// The fit is one multiplier per test. A test result is worth a couple of
// percent either way on the day, and a block only promises a few, so a single
// result says little: the typical rate counts as two results of its own, and
// the multiplier moves towards the athlete's only as theirs add up.
//
// The load model's constants (load.go) are not fitted the same way. They
// would need daily strain and recovery against how the athlete performed,
// and three or four tests a year cannot tell a 42-day decay from a 35-day one
// — any set of constants would fit them. Learning how much an athlete gains is
// within what the tests can show; learning why is not.

const (
	// fitPriorWeight is how many results the typical rate counts as.
	fitPriorWeight = 2.0
	// fitLow and fitHigh bound the multiplier.
	fitLow, fitHigh = 0.4, 2.0
	// fitMinDays: tests closer than this mostly measure the day.
	fitMinDays = 21
	// fitGraceDays is how late a block's last test may be and still count.
	fitGraceDays = 14
	// fitMinGain: a prediction smaller than this says nothing about a rate.
	fitMinGain = 0.01
)

// RateFit is how an athlete's gains on one test have compared with what was
// predicted.
type RateFit struct {
	Multiplier float64
	// Results is how many predictions it is learned from.
	Results int
}

// FitBenchmarkRates learns a rate per test from the athlete's earlier blocks.
// A test with nothing to learn from is left out.
func FitBenchmarkRates(blocks []TrainingBlock, tests []TestResult, acts []Activity) map[TestKind]RateFit {
	done := map[string]float64{}
	for _, a := range acts {
		ws, _ := WeekBounds(a.StartTime)
		done[ws.Format("2006-01-02")] += float64(a.DurationS) / 3600
	}
	sum := map[TestKind]float64{}
	n := map[TestKind]int{}
	seen := map[string]bool{}
	for _, b := range blocks {
		for _, bm := range b.Benchmarks {
			e := bm.Expected
			if bm.Baseline == nil || bm.Baseline.Value <= 0 || e == nil || e.BuildWeeks < 1 {
				continue
			}
			r, ok := latestResult(tests, bm.Kind, addDays(e.By, fitGraceDays), bm.Lift)
			if !ok || daysBetween(bm.Baseline.Date, r.Date) < fitMinDays {
				continue
			}
			// A plan rebuilt three times is one result, not three.
			key := string(bm.Kind) + bm.Baseline.Date + r.Date
			if seen[key] || !trainedAsPlanned(b, done, bm.Baseline.Date, r.Date) {
				continue
			}
			through, _ := WeekBounds(mustDate(r.Date))
			weeks := buildWeeksBetween(b, bm.Baseline.Date, through.Format("2006-01-02"))
			predicted := e.Gain * math.Min(1, float64(weeks)/float64(e.BuildWeeks))
			if e.Fit > 0 {
				predicted /= e.Fit // against the typical rate, not last time's fit
			}
			if predicted < fitMinGain {
				continue
			}
			seen[key] = true
			gain := r.Derived[bm.Metric]/bm.Baseline.Value - 1
			if !bm.HigherIsBetter {
				gain = -gain
			}
			// One extraordinary day, good or bad, is bounded too.
			sum[bm.Kind] += math.Max(-1, math.Min(3, gain/predicted))
			n[bm.Kind]++
		}
	}
	out := map[TestKind]RateFit{}
	for k, c := range n {
		m := (fitPriorWeight + sum[k]) / (fitPriorWeight + float64(c))
		out[k] = RateFit{Multiplier: round2(math.Max(fitLow, math.Min(fitHigh, m))), Results: c}
	}
	return out
}

// trainedAsPlanned reports whether most of the block's hours between two
// tests were done. What was not trained says nothing about how the athlete
// responds to training.
func trainedAsPlanned(b TrainingBlock, done map[string]float64, after, through string) bool {
	planned, did := 0.0, 0.0
	for _, w := range b.Weeks {
		if w.WeekStart > after && addDays(w.WeekStart, 6) <= through {
			planned += w.Hours
			did += done[w.WeekStart]
		}
	}
	return planned > 0 && did >= planned*adherenceLow
}

// basis says what the fit did to a prediction, for the athlete to read.
func (f RateFit) basis() string {
	if f.Results == 0 {
		return ""
	}
	s := "s"
	if f.Results == 1 {
		s = ""
	}
	return fmt.Sprintf(", at %.0f%% of the usual rate going by your %d earlier result%s",
		f.Multiplier*100, f.Results, s)
}

// benchmarkFits is the athlete's fitted rates as of now.
func (a *API) benchmarkFits(uid int, now time.Time) map[TestKind]RateFit {
	var past []TestResult
	today := now.Format("2006-01-02")
	for _, t := range a.testsLive(uid) {
		if t.Date <= today {
			past = append(past, t)
		}
	}
	return FitBenchmarkRates(a.S.TrainingBlocks(uid), past, a.activitiesLive(uid))
}
