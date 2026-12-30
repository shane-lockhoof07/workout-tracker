package internal

import (
	"math"
	"testing"
	"time"

	"workout-tracker/internal/nutrition"
)

var eater = NutritionProfile{Sex: "male", BirthDay: "1990-01-01", HeightCm: 180, WeightKg: 80, Daily: "sitting"}

// watched is two weeks before 2026-06-15 that each burned 2,600 kcal apart from
// training, one of them with an hour's run.
func watched() *energyLog {
	l := &energyLog{today: "2026-06-15", metrics: map[string]DailyMetric{}, work: map[string][]loggedWork{}}
	for back := 1; back <= 14; back++ {
		d := time.Date(2026, 6, 15-back, 0, 0, 0, 0, time.UTC).Format("2006-01-02")
		l.metrics[d] = DailyMetric{Date: d, TotalKcal: 2600, ActiveKcal: 800}
	}
	run := nutrition.Work{Sport: "run", Intensity: "easy", Minutes: 60}
	l.work["2026-06-14"] = []loggedWork{{Work: run}}
	l.metrics["2026-06-14"] = DailyMetric{Date: "2026-06-14", TotalKcal: 2600 + nutrition.TrainingKcal(80, []nutrition.Work{run}), ActiveKcal: 1400}
	return l
}

func TestAFinishedDaysTargetIsWhatGarminMeasured(t *testing.T) {
	l := watched()
	got := l.target(eater, "2026-06-14")
	if got.BurnedFrom != burnedGarmin || got.Burned != 3200 || got.Energy != 3200 || got.Training != 600 || got.Living != 2600 {
		t.Errorf("%+v", got)
	}
	p := eater
	p.WeeklyKg = -0.25
	if lose := l.target(p, "2026-06-14"); lose.Burned != 3200 || lose.Energy >= 3000 {
		t.Errorf("losing weight: %+v", lose)
	}
}

func TestTodayFollowsWhatDaysUsuallyBurnAndTheTrainingPlanned(t *testing.T) {
	l := watched()
	l.work[l.today] = []loggedWork{{Work: nutrition.Work{Sport: "run", Intensity: "easy", Minutes: 60}, planned: true}}
	l.metrics[l.today] = DailyMetric{Date: l.today, TotalKcal: 700, ActiveKcal: 100} // the morning
	got := l.target(eater, l.today)
	if got.BurnedFrom != burnedUsual || got.Living != 2600 || got.Training != 600 || got.Energy != 3200 {
		t.Errorf("in the morning: %+v", got)
	}
	// Far more active than usual, with the run still to come.
	l.metrics[l.today] = DailyMetric{Date: l.today, TotalKcal: 3000, ActiveKcal: 1500}
	resting := nutrition.Body{Sex: "male", Age: 36, HeightCm: 180, WeightKg: 80}.Resting()
	if got := l.target(eater, l.today); got.BurnedFrom != burnedSoFar || math.Abs(got.Burned-(resting+1500+600)) > 10 {
		t.Errorf("an active day: %+v", got)
	}
}

func TestADayWithoutTheWatchOrNotSyncedToItsEndIsNotMeasured(t *testing.T) {
	l := watched()
	l.metrics["2026-06-13"] = DailyMetric{Date: "2026-06-13", TotalKcal: 1800}                  // resting only
	l.metrics["2026-06-12"] = DailyMetric{Date: "2026-06-12", TotalKcal: 1500, ActiveKcal: 400} // until the afternoon
	for _, d := range []string{"2026-06-13", "2026-06-12"} {
		if got := l.target(eater, d); got.BurnedFrom != burnedUsual || got.Burned != 2600 {
			t.Errorf("%s: %+v", d, got)
		}
	}
	// Nor does either pull down what is usual.
	if got := l.target(eater, l.today); got.Living != 2600 {
		t.Errorf("today: %+v", got)
	}
}

func TestWithoutGarminTheFormulaDecides(t *testing.T) {
	l := &energyLog{today: "2026-06-15"}
	got := l.target(eater, l.today)
	if got.BurnedFrom != burnedEstimate || got.Burned != got.Living || math.Abs(got.Living-1.3*got.Resting) > 15 {
		t.Errorf("%+v", got)
	}
	// Three days are too few to call usual.
	l = watched()
	for d := range l.metrics {
		if d < "2026-06-12" {
			delete(l.metrics, d)
		}
	}
	if got := l.target(eater, l.today); got.BurnedFrom != burnedEstimate {
		t.Errorf("after three days: %+v", got)
	}
}
