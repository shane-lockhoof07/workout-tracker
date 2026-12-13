package internal

import (
	"log"
	"math"
	"sort"
	"time"
)

// Turning Garmin's daily measurements into tracked test results.
//
// Body composition and resting heart rate are both defined as manual test
// protocols — you weigh yourself, you enter the number. But a smart scale and
// a watch already record exactly those, every day, and that data was landing
// in daily_metrics and going no further. The Testing page showed empty cards
// for two of the measurements the athlete has the most of.
//
// So the sync creates test results from them. The point is not the card: a
// test result feeds AthleteRefs and the trend history, which is what makes a
// weight change actually move the ruck load curve and the bike prediction.
//
// Deliberately sparse. A daily weigh-in is noise at the resolution anyone
// makes decisions on, and 90 days of them would bury the manual entries a
// person actually thought about.

// garminTestIntervalDays is how far apart auto-created results are spaced.
//
// Weekly. Frequent enough that a real trend appears within a block, sparse
// enough that the history reads as a series of measurements rather than a
// data dump — and it matches the fortnightly retest cadence both protocols
// already recommend.
const garminTestIntervalDays = 7

// SyncTestsFromMetrics creates test results from Garmin daily measurements.
//
// Returns the results to add. Existing results are never modified: a manual
// entry represents a deliberate measurement and outranks anything inferred.
func SyncTestsFromMetrics(metrics []DailyMetric, existing []TestResult,
	nextID func() int) []TestResult {

	// Dates that already have a result of each kind, manual or otherwise.
	have := map[TestKind]map[string]bool{
		TestBodyComp:  {},
		TestRestingHR: {},
	}
	// The most recent date per kind, so spacing is measured from real history
	// rather than from the start of the window.
	last := map[TestKind]string{}
	for _, t := range existing {
		if _, tracked := have[t.Kind]; !tracked {
			continue
		}
		have[t.Kind][t.Date] = true
		if t.Date > last[t.Kind] {
			last[t.Kind] = t.Date
		}
	}

	var out []TestResult

	// Oldest first, so spacing accumulates forwards through the window.
	sorted := append([]DailyMetric(nil), metrics...)
	sortMetricsByDate(sorted)

	for _, m := range sorted {
		if m.WeightKg > 0 {
			if r, ok := maybeTest(TestBodyComp, m, have, last, nextID); ok {
				out = append(out, r)
			}
		}
		if m.RestingHR > 0 {
			if r, ok := maybeTest(TestRestingHR, m, have, last, nextID); ok {
				out = append(out, r)
			}
		}
	}

	if len(out) > 0 {
		log.Printf("tests: created %d result(s) from Garmin measurements", len(out))
	}
	return out
}

// maybeTest builds one result if the date is far enough from the last.
func maybeTest(kind TestKind, m DailyMetric, have map[TestKind]map[string]bool,
	last map[TestKind]string, nextID func() int) (TestResult, bool) {

	if have[kind][m.Date] {
		return TestResult{}, false
	}
	if prev := last[kind]; prev != "" && daysBetweenDates(prev, m.Date) < garminTestIntervalDays {
		return TestResult{}, false
	}

	inputs := map[string]float64{}
	switch kind {
	case TestBodyComp:
		// The protocol takes pounds; the metric is stored in kilograms.
		inputs["weight_lb"] = math.Round(KgToPounds(m.WeightKg)*10) / 10
		if m.BodyFatPct > 0 {
			inputs["body_fat_pct"] = m.BodyFatPct
		}
	case TestRestingHR:
		inputs["bpm"] = float64(m.RestingHR)
	default:
		return TestResult{}, false
	}

	// Through the same formulas as a manual entry, so an auto result and a
	// typed one are the same kind of thing downstream.
	derived, display := ComputeTest(kind, inputs)

	last[kind] = m.Date
	have[kind][m.Date] = true

	from, notes := "From Garmin", "Recorded automatically from your Garmin data."
	if kind == TestBodyComp { // Garmin's, or a Withings scale's (withings.go)
		from, notes = "From your scale", "Recorded automatically from your weigh-ins."
	}

	return TestResult{
		ID: nextID(), Kind: kind, Date: m.Date,
		Inputs: inputs, Derived: derived, Display: display,
		// Said plainly: a measurement the watch took is not the same as one
		// the athlete stood still for, and the caveat on each protocol about
		// consistency of conditions does not apply to it.
		Conditions: from,
		Notes:      notes,
	}, true
}

// sortMetricsByDate orders oldest first, in place.
func sortMetricsByDate(m []DailyMetric) {
	sort.SliceStable(m, func(i, j int) bool { return m[i].Date < m[j].Date })
}

// daysBetweenDates returns the whole days between two YYYY-MM-DD dates.
//
// Returns a large number for an unparseable date rather than 0: treating a bad
// date as "no gap" would suppress every result after it, which fails silently
// and in the wrong direction.
func daysBetweenDates(from, to string) int {
	a, err1 := time.Parse("2006-01-02", from)
	b, err2 := time.Parse("2006-01-02", to)
	if err1 != nil || err2 != nil {
		return 1 << 30
	}
	return int(b.Sub(a).Hours() / 24)
}
