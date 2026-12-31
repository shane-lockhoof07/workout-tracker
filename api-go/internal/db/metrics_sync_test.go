package db

import (
	"cmp"
	"slices"
	"testing"

	"workout-tracker/internal"
)

func TestOnlyDaysThatChangedAreWritten(t *testing.T) {
	s := testStore(t)
	day := func(d string, hrv int, kg float64) internal.DailyMetric {
		return internal.DailyMetric{UserID: 1, Date: d, HRVMs: hrv, SleepH: 7.3, WeightKg: kg}
	}
	sync := func(ms ...internal.DailyMetric) int {
		t.Helper()
		tx, err := s.conn.Begin()
		if err != nil {
			t.Fatal(err)
		}
		n, err := syncMetrics(tx, 1, ms)
		if err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
		return n
	}
	a, b := day("2026-01-01", 60, 78.4), day("2026-01-02", 61, 0)
	if n := sync(a, b); n != 2 {
		t.Errorf("two new days: wrote %d", n)
	}
	if n := sync(s.Metrics(1)...); n != 0 {
		t.Errorf("the days as stored: wrote %d, want none", n)
	}
	b.HRVMs = 70
	if n := sync(a, b, day("2026-01-03", 0, 0)); n != 2 {
		t.Errorf("one changed and one new: wrote %d, want 2", n)
	}
	// A day read without its weight still does not blank it.
	sync(day("2026-01-01", 60, 0))
	got := s.Metrics(1)
	slices.SortFunc(got, func(a, b internal.DailyMetric) int { return cmp.Compare(a.Date, b.Date) })
	if len(got) != 3 || got[0].WeightKg != 78.4 || got[1].HRVMs != 70 {
		t.Errorf("stored: %+v", got)
	}
}
