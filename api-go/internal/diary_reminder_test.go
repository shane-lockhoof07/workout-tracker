package internal_test

import (
	"context"
	"testing"
	"time"

	"workout-tracker/internal"
	"workout-tracker/internal/nutrition"
)

type oneDinner struct{ internal.DemoMeals }

func (oneDinner) PlannedMeals(_ context.Context, date string) ([]internal.PlannedMeal, error) {
	return []internal.PlannedMeal{{ID: 7, Date: date, Type: "dinner", Name: "Curry", Servings: 2}}, nil
}

func TestTheEveningReminderComesOnceAndOnlyWhenSomethingIsMissing(t *testing.T) {
	status := 200
	a, _, calls := notifier(t, time.Now(), &status)
	call(a.NotifyCreate, `{"timezone":"Asia/Tokyo"}`)
	food := internal.NewMemNutrition()
	a.Nutrition, a.Meals = food, oneDinner{}
	tokyo, _ := time.LoadLocation("Asia/Tokyo")
	u := internal.User{ID: 1, Timezone: "Asia/Tokyo"}
	evening := time.Date(2026, 10, 5, 20, 45, 0, 0, tokyo).UTC()
	send := func(at time.Time) bool {
		t.Helper()
		sent, err := a.SendDiaryReminder(u, at)
		if err != nil {
			t.Fatal(err)
		}
		return sent
	}
	log := func(id, meal, ref string) {
		t.Helper()
		if err := food.SaveDiaryEntry(1, internal.DiaryEntry{ID: id, Rev: 1, Date: "2026-10-05", Meal: meal, Food: ref, Name: "x", Amount: 1, Grams: 1, Per100g: nutrition.Facts{"energy": 1}}); err != nil {
			t.Fatal(err)
		}
	}

	profile := internal.NutritionProfile{Sex: "male", BirthDay: "1990-01-01", HeightCm: 180, WeightKg: 80, Daily: "sitting"}
	if err := food.SaveNutritionProfile(1, profile); err != nil {
		t.Fatal(err)
	}
	if send(evening) {
		t.Fatal("sent without being asked for")
	}
	profile.RemindAt = "20:30"
	if err := food.SaveNutritionProfile(1, profile); err != nil {
		t.Fatal(err)
	}
	if send(evening.Add(-30 * time.Minute)) {
		t.Error("sent before its time where the athlete is")
	}
	// Every meal has something, but the planned dinner has no answer.
	log("entry-0001", "breakfast", "quick")
	log("entry-0002", "lunch", "quick")
	log("entry-0003", "dinner", "quick")
	if !send(evening) || len(*calls) != 1 {
		t.Fatalf("not sent for the planned dinner: %v", *calls)
	}
	if m := (*calls)[0]["message"]; m != "Something is left to fill in for today." {
		t.Errorf("the message says too much: %q", m)
	}
	if send(evening.Add(10 * time.Minute)) {
		t.Error("sent twice in an evening")
	}
	// The next evening nothing is logged; the day after, everything is.
	if !send(evening.AddDate(0, 0, 1)) {
		t.Error("not sent the next evening")
	}
	if err := food.MarkReminded(1, ""); err != nil {
		t.Fatal(err)
	}
	log("entry-0004", "dinner", "meal:2026-10-05:7")
	if send(evening) {
		t.Error("sent with everything filled in")
	}
}
