package nutrition

import (
	"math"
	"testing"
)

var someone = Body{Sex: "male", Age: 35, HeightCm: 180, WeightKg: 80, Daily: "sitting"}

func TestTheMacrosAddUpToTheEnergy(t *testing.T) {
	for _, weekly := range []float64{-1.5, -0.4, 0, 0.3} {
		for _, min := range []float64{0, 45, 120, 400} {
			b := someone
			b.WeeklyKg = weekly
			d := Targets(b, []Work{{"run", "moderate", min}})
			if got := 4*d.Protein + 4*d.Carbs + 9*d.Fat; math.Abs(got-d.Energy) > 15 {
				t.Errorf("%v kg a week, %v min: macros make %v kcal of %v", weekly, min, got, d.Energy)
			}
			if d.Fat < 0.65*b.WeightKg {
				t.Errorf("%v kg a week, %v min: only %v g fat", weekly, min, d.Fat)
			}
		}
	}
}

func TestALongDayGetsMoreEnergyAndMostlyCarbs(t *testing.T) {
	rest, long := Targets(someone, nil), Targets(someone, []Work{{"bike", "moderate", 180}})
	if long.Energy-rest.Energy < 1000 || long.Carbs-rest.Carbs < 150 || long.Protein != rest.Protein {
		t.Errorf("rest %+v\nlong %+v", rest, long)
	}
}

func TestLosingWeightNeverTakesTheFuelForTraining(t *testing.T) {
	b := someone
	b.WeeklyKg = -5
	d := Targets(b, []Work{{"run", "easy", 60}})
	if d.Energy < d.Resting+d.Training-10 {
		t.Errorf("%+v", d)
	}
	if d.Change < -maxWeeklyLoss*80*kcalPerKg/7-10 {
		t.Errorf("a cut of %v kcal a day is too fast", d.Change)
	}
}

func TestAWalkIsNotTraining(t *testing.T) {
	if d := Targets(someone, []Work{{"walk", "easy", 90}}); d.Training != 0 {
		t.Errorf("%v kcal", d.Training)
	}
}

func TestReferencesAreForNutrientsTheAppTracks(t *testing.T) {
	known := map[string]bool{}
	for _, n := range Nutrients {
		known[n.Key] = true
	}
	for _, sex := range []string{"male", "female"} {
		for _, age := range []int{20, 40, 60, 80} {
			for k, r := range References(sex, age) {
				if !known[k] || r.Most > 0 && r.Most < r.Need {
					t.Errorf("%s %d: %s %+v", sex, age, k, r)
				}
			}
		}
	}
}
