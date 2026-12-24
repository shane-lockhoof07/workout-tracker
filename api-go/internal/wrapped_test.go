package internal_test

import (
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"workout-tracker/demo"
	"workout-tracker/internal"
)

// did is an activity at noon on a day, local time.
func did(sport, day string, minutes int) internal.Activity {
	t, err := time.ParseInLocation("2006-01-02 15:04", day+" 12:00", time.Local)
	if err != nil {
		panic(err)
	}
	return internal.Activity{Sport: sport, Name: sport + " " + day, StartTime: t, DurationS: minutes * 60}
}

func noonOn(day string) time.Time { return did("", day, 0).StartTime }

func getWrapped(t *testing.T, now string, query string, fill func(*demo.Store)) (int, internal.WrappedReport) {
	t.Helper()
	s := demo.Generate(noonOn(now), map[int]bool{1: true, 2: true})
	fill(s)
	a := &internal.API{S: demo.NewStoreFrom(noonOn(now), s)}
	w := httptest.NewRecorder()
	a.Wrapped(w, internal.WithUser(httptest.NewRequest("GET", "/api/wrapped"+query, nil), 1))
	var out internal.WrappedReport
	if w.Code == http.StatusOK {
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
	}
	return w.Code, out
}

func TestWrappedCountsWalksApartFromWorkouts(t *testing.T) {
	run, walk := did("run", "2025-03-04", 90), did("walk", "2025-03-05", 200)
	run.DistanceM, walk.DistanceM = 15000, 4000
	r := internal.BuildWrapped([]internal.Activity{
		run, walk, did("strength", "2025-03-04", 60), did("walk", "2025-07-01", 40),
		did("run", "2024-12-31", 500), did("run", "2026-01-01", 500), // other years
	}, 2025, noonOn("2026-02-01"))

	want := internal.WrappedTotals{Workouts: 2, Hours: 2.5, Walks: 2, WalkHours: 4,
		DistanceM: 15000, WalkM: 4000, ActiveDays: 1}
	if r.Totals != want {
		t.Errorf("totals: %+v, want %+v", r.Totals, want)
	}
	if m := r.Months[2]; len(r.Months) != 12 || m.Month != "2025-03" || m.Workouts != 2 || m.Hours != 2.5 || m.Walks != 1 || m.WalkHours != 3.3 {
		t.Errorf("months: %+v", r.Months)
	}
	if len(r.Sports) != 2 || r.Sports[0].Sport != "run" || r.Sports[1].Sport != "strength" {
		t.Errorf("sports: %+v", r.Sports)
	}
	if r.Longest == nil || r.Longest.Sport != "run" {
		t.Errorf("the longest workout is a walk: %+v", r.Longest)
	}
	if r.InProgress || r.Through != "2025-12-31" || !slices.Equal(r.Years, []int{2026, 2025, 2024}) {
		t.Errorf("year: in progress %v, through %s, years %v", r.InProgress, r.Through, r.Years)
	}
}

func TestWrappedPutsALateEveningWorkoutInTheYearItHappened(t *testing.T) {
	old := time.Local
	time.Local = time.FixedZone("MST", -7*3600)
	defer func() { time.Local = old }()
	eve := did("run", "2025-12-31", 60)
	eve.StartTime = eve.StartTime.Add(7 * time.Hour).UTC() // 19:00, already January in UTC
	if r := internal.BuildWrapped([]internal.Activity{eve}, 2025, noonOn("2026-01-10")); r.Totals.Workouts != 1 || r.Months[11].Workouts != 1 {
		t.Errorf("totals %+v, December %+v", r.Totals, r.Months[11])
	}
}

func TestWrappedComparesAYearStillRunningWithTheSamePartOfTheLast(t *testing.T) {
	acts := []internal.Activity{
		did("run", "2024-01-05", 60), did("run", "2024-06-10", 60), did("run", "2024-06-11", 600), did("walk", "2024-02-01", 60),
		did("run", "2025-01-05", 90), did("run", "2025-06-10", 90), did("run", "2025-05-01", 90),
	}
	r := internal.BuildWrapped(acts, 2025, noonOn("2025-06-10"))
	want := internal.WrappedVersus{Year: 2024, WorkoutDiff: 1, HoursDiff: 2.5}
	if !r.InProgress || r.Previous == nil || *r.Previous != want {
		t.Errorf("in progress %v, previous %+v, want %+v", r.InProgress, r.Previous, want)
	}
	if r := internal.BuildWrapped(acts, 2024, noonOn("2025-06-10")); r.Previous != nil {
		t.Errorf("compared with a year without records: %+v", r.Previous)
	}
	// Without January's run, 2024's records begin in February.
	if r := internal.BuildWrapped(acts[1:], 2025, noonOn("2025-06-10")); r.Previous != nil {
		t.Errorf("compared with a year whose records begin partway: %+v", r.Previous)
	}
}

func TestWrappedFindsTheBiggestWeekAndTheLongestRunOfWeeks(t *testing.T) {
	r := internal.BuildWrapped([]internal.Activity{
		did("run", "2025-03-02", 30), did("run", "2025-03-08", 30), // one week, Sunday to Saturday
		did("run", "2025-03-09", 45), did("run", "2025-03-17", 50),
		did("walk", "2025-03-24", 600), // a walk neither keeps a streak nor makes a big week
		did("run", "2025-04-02", 55),
	}, 2025, noonOn("2026-02-01"))
	if r.WeekStreak != 3 {
		t.Errorf("streak: %d, want 3", r.WeekStreak)
	}
	if w := r.BestWeek; w == nil || w.WeekStart != "2025-03-02" || w.Workouts != 2 || w.Hours != 1 {
		t.Errorf("biggest week: %+v", r.BestWeek)
	}
}

func TestWrappedAddsUpTheSetsThatWereNotDeleted(t *testing.T) {
	lift := did("strength", "2025-03-04", 60)
	lift.StrengthSets = []internal.StrengthSet{{Reps: 5, WeightKg: 100}, {Reps: 10, WeightKg: 50}, {Reps: 50, WeightKg: 500, Deleted: true}}
	r := internal.BuildWrapped([]internal.Activity{lift}, 2025, noonOn("2026-02-01"))
	if r.Lifting != (internal.WrappedLifting{Sets: 2, Reps: 15, VolumeKg: 1000}) {
		t.Errorf("lifting: %+v", r.Lifting)
	}
}

func TestWrappedHealthComparesTheYearsFirstAndLastThirtyDays(t *testing.T) {
	_, r := getWrapped(t, "2026-02-01", "?year=2025", func(s *demo.Store) {
		for d := noonOn("2024-12-01"); d.Before(noonOn("2026-02-01")); d = d.AddDate(0, 0, 1) {
			m := internal.DailyMetric{Date: d.Format("2006-01-02"), RestingHR: 55, HRVMs: 60, StressAvg: 80}
			switch {
			case m.Date < "2025-01-01" || m.Date > "2025-12-31":
				m.RestingHR = 99 // another year
			case m.Date > "2025-12-01":
				m.RestingHR, m.HRVMs, m.StressAvg = 50, 52, 79
			}
			if m.Date == "2025-02-10" {
				m.WeightKg = internal.PoundsToKg(180)
			}
			if m.Date == "2025-11-20" {
				m.WeightKg = internal.PoundsToKg(172.5)
			}
			if m.Date >= "2025-12-10" {
				m.SleepH = 8 // too few days to have a start and an end
			}
			s.Metrics[1] = append(s.Metrics[1], m)
		}
	})
	got := map[string]internal.WrappedHealth{}
	for _, h := range r.Health {
		got[h.Key] = h
	}
	if h := got["resting_hr"]; h.From != 55 || h.To != 50 || h.Change != -5 || h.Verdict != "better" {
		t.Errorf("resting heart rate: %+v", h)
	}
	if h := got["hrv_ms"]; h.Change != -8 || h.Verdict != "worse" {
		t.Errorf("HRV: %+v", h)
	}
	if h := got["weight_kg"]; math.Abs(internal.KgToPounds(h.Change)+7.5) > 0.001 || h.Verdict != "" {
		t.Errorf("weight: %+v", h)
	}
	if h := got["stress_avg"]; h.Change != -1 || h.Verdict != "" {
		t.Errorf("a change too small to judge: %+v", h)
	}
	if len(r.Health) != 4 {
		t.Errorf("metrics without two ends of readings were listed: %+v", r.Health)
	}
}

func TestWrappedOpensOnTheLastFullYearUntilDecember(t *testing.T) {
	both := func(s *demo.Store) {
		dog := did("run", "2023-05-01", 30)
		dog.Archived = true
		s.Activities[1] = []internal.Activity{did("run", "2026-01-02", 30), did("run", "2025-05-01", 30), dog}
	}
	for now, want := range map[string]int{"2026-01-03": 2025, "2026-11-30": 2025, "2026-12-01": 2026, "2027-01-01": 2026, "2029-01-01": 2026} {
		if _, r := getWrapped(t, now, "", both); r.Year != want || !slices.Equal(r.Years, []int{2026, 2025}) {
			t.Errorf("on %s: opened %d of %v, want %d", now, r.Year, r.Years, want)
		}
	}
}

func TestWrappedForAnAthleteWithNothingIsEmptyListsRatherThanNull(t *testing.T) {
	code, r := getWrapped(t, "2026-02-01", "", func(*demo.Store) {})
	if code != http.StatusOK || r.Years == nil || r.Sports == nil || r.Health == nil || len(r.Months) != 12 {
		t.Errorf("%d %+v", code, r)
	}
	for _, q := range []string{"?year=2027", "?year=last", "?year=-1"} {
		if code, _ := getWrapped(t, "2026-02-01", q, func(*demo.Store) {}); code != http.StatusBadRequest {
			t.Errorf("%s: %d, want 400", q, code)
		}
	}
}
