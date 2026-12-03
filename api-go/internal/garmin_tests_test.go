package internal

import "testing"

func idGen() func() int {
	n := 1000
	return func() int { n++; return n }
}

func metricsOver(days int, weight, rhr bool) []DailyMetric {
	var out []DailyMetric
	base := []string{}
	for i := 0; i < days; i++ {
		base = append(base, addDays("2026-06-01", i))
	}
	for i, d := range base {
		m := DailyMetric{UserID: 1, Date: d}
		if weight {
			m.WeightKg = 78.0 + float64(i)*0.01
			m.BodyFatPct = 14.0
		}
		if rhr {
			m.RestingHR = 48 + i%3
		}
		out = append(out, m)
	}
	return out
}

func kinds(ts []TestResult) map[TestKind]int {
	m := map[TestKind]int{}
	for _, t := range ts {
		m[t.Kind]++
	}
	return m
}

func TestGarminMeasurementsBecomeTestResults(t *testing.T) {
	// The gap this closes: a scale and a watch record weight and resting HR
	// daily, that data landed in daily_metrics, and the Testing page showed
	// empty cards for both.
	got := SyncTestsFromMetrics(metricsOver(30, true, true), nil, idGen())
	k := kinds(got)
	if k[TestBodyComp] == 0 {
		t.Error("no body composition results were created from weight data")
	}
	if k[TestRestingHR] == 0 {
		t.Error("no resting HR results were created")
	}
}

func TestResultsAreSpacedNotDaily(t *testing.T) {
	// A daily weigh-in is noise at the resolution anyone decides on, and 90
	// of them would bury the manual entries a person actually thought about.
	got := SyncTestsFromMetrics(metricsOver(28, true, false), nil, idGen())
	n := kinds(got)[TestBodyComp]
	if n > 5 {
		t.Errorf("28 days produced %d results; expected roughly weekly", n)
	}
	if n < 3 {
		t.Errorf("28 days produced only %d results; expected roughly weekly", n)
	}
}

func TestExistingResultsAreNeverDuplicated(t *testing.T) {
	metrics := metricsOver(14, true, false)
	existing := []TestResult{
		{ID: 1, Kind: TestBodyComp, Date: metrics[0].Date,
			Inputs: map[string]float64{"weight_lb": 172}},
	}
	got := SyncTestsFromMetrics(metrics, existing, idGen())
	for _, r := range got {
		if r.Date == metrics[0].Date {
			t.Errorf("created a result on a date that already had one: %s", r.Date)
		}
	}
}

func TestSpacingIsMeasuredFromRealHistory(t *testing.T) {
	// A manual entry two days ago should hold off an auto one, not be
	// ignored because the window happens to start earlier.
	metrics := metricsOver(10, true, false)
	existing := []TestResult{
		{ID: 1, Kind: TestBodyComp, Date: metrics[8].Date},
	}
	got := SyncTestsFromMetrics(metrics[8:], existing, idGen())
	if len(got) != 0 {
		t.Errorf("created %d result(s) within a week of an existing one: %+v",
			len(got), got)
	}
}

func TestValuesGoThroughTheSameFormulas(t *testing.T) {
	got := SyncTestsFromMetrics(
		[]DailyMetric{{UserID: 1, Date: "2026-06-01", WeightKg: 78.0, BodyFatPct: 14.0}},
		nil, idGen())
	if len(got) != 1 {
		t.Fatalf("got %d results", len(got))
	}
	r := got[0]
	// 78 kg is about 172 lb.
	if w := r.Inputs["weight_lb"]; w < 171 || w > 173 {
		t.Errorf("weight_lb = %v, want about 172", w)
	}
	// Lean mass is computed by ComputeTest, not by this file — proving the
	// auto path and the manual path produce the same kind of result.
	if r.Derived["lean_mass_lb"] <= 0 {
		t.Errorf("lean mass was not derived: %+v", r.Derived)
	}
	if r.Display["weight_lb"] == "" {
		t.Error("no display value; the card would render blank")
	}
	if r.Conditions == "" {
		t.Error("an auto-recorded result should say where it came from")
	}
}

func TestNoMeasurementsProducesNothing(t *testing.T) {
	got := SyncTestsFromMetrics(metricsOver(30, false, false), nil, idGen())
	if len(got) != 0 {
		t.Errorf("created %d results from metrics with no weight or RHR", len(got))
	}
}

func TestABadDateDoesNotSuppressEverythingAfterIt(t *testing.T) {
	// Treating an unparseable date as "no gap" would silently stop every
	// later result.
	if got := daysBetweenDates("not-a-date", "2026-06-08"); got < garminTestIntervalDays {
		t.Errorf("a bad date reported a %d-day gap; it must not suppress results", got)
	}
}
