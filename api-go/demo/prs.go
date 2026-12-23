package demo

import (
	"time"

	"workout-tracker/internal"
)

// NewPRs is Jordan's racing history: a few 70.3s with their splits, a bench
// press, and an open-water mile that shares results with nothing yet. The run
// and lift PRs also pick up the time trials and 1RM tests in generateTests.
func NewPRs(now time.Time, liveUsers map[int]bool) *internal.MemPRs {
	m := internal.NewMemPRs()
	if liveUsers[1] {
		return m
	}
	// Above the demo store's own ids, which count up from 1.
	id := 9_000_000
	add := func(tracker string, daysAgo int, value float64, name string, parts map[string]float64) {
		id++
		m.SavePRResult(1, internal.PRResult{ID: id, Tracker: tracker, Value: value, Name: name, Parts: parts,
			Date: now.AddDate(0, 0, -daysAgo).Format("2006-01-02")})
	}
	splits := func(swim, t1, bike, t2, run float64) (float64, map[string]float64) {
		return swim + t1 + bike + t2 + run,
			map[string]float64{"swim": swim, "t1": t1, "bike": bike, "t2": t2, "run": run}
	}
	total, parts := splits(2460, 312, 10920, 228, 7560)
	add("triathlon_70.3", 890, total, "Boise", parts)
	total, parts = splits(2310, 265, 10150, 201, 7020)
	add("triathlon_70.3", 520, total, "St. George", parts)
	total, parts = splits(2355, 240, 10310, 186, 7140)
	add("triathlon_70.3", 160, total, "Oceanside", parts)
	add("run_marathon", 700, 13260, "City marathon", nil)
	for i, lb := range []float64{185, 205, 215} {
		add("lift_bench", 260-i*90, internal.PoundsToKg(lb), "", nil)
	}

	mile := internal.PRTracker{ID: 9_100_000, Label: "Open water mile", Sport: "swim", ValueType: internal.ValueTime}
	m.SavePRTracker(1, mile)
	add(internal.PRTrackerKey(mile.ID), 400, 1980, "Reservoir", nil)
	add(internal.PRTrackerKey(mile.ID), 120, 1874, "Reservoir", nil)
	return m
}
