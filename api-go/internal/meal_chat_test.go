package internal

import (
	"context"
	"math"
	"strings"
	"testing"

	"workout-tracker/internal/nutrition"
)

func bowl(t *testing.T, a *API, servings float64) []MealItem {
	t.Helper()
	c, err := a.cook(PlannedMeal{ID: 1, Name: "Burrito bowl", Servings: 4, Ingredients: []nutrition.Ingredient{
		{Text: "1 1/2 cups white rice", Food: "white rice", Kind: "ml", N: 355},
		{Text: "1 can black beans", Food: "black beans", Kind: "count", N: 1, Unit: "can"},
		{Text: "1 cup pico de gallo", Food: "pico de gallo", Kind: "ml", N: 237},
		{Text: "salt to taste", Food: "salt"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	items := c.eaten(servings)
	if err := a.fillItems(context.Background(), items, nil); err != nil {
		t.Fatal(err)
	}
	return items
}

func change(t *testing.T, a *API, items []MealItem, amount float64, read MealRead) ([]MealItem, float64, string) {
	t.Helper()
	items, amount, said, err := a.changeMeal(items, amount, read, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.fillItems(context.Background(), items, nil); err != nil {
		t.Fatal(err)
	}
	return items, amount, said
}

func TestABurritoInsteadOfTheBowl(t *testing.T) {
	a := &API{Nutrition: NewMemNutrition()}
	was := bowl(t, a, 1.5)
	if len(was) != 4 || was[2].State != itemMissing || was[3].State != itemNone || math.Abs(was[1].Grams-255*1.5/4) > 0.01 {
		t.Fatalf("%+v", was)
	}
	if f, _ := addItems(was); len(f.Partial) == 0 {
		t.Error("the pico de gallo is not counted, so the total is at least that")
	}
	now, amount, said := change(t, a, was, 1.5, MealRead{Portion: 1, Changes: []MealChange{
		{Action: "add", Food: "mission tortillas", Quantity: 2, Unit: "piece"},
		{Action: "remove", Line: 3},
		{Action: "swap", Line: 2, Food: "white kidney beans", Unit: "piece"},
	}})
	if len(now) != 4 || amount != 1.5 || now[1].Name != "white kidney beans" || now[3].Name != "mission tortillas" {
		t.Fatalf("%v %+v", amount, now)
	}
	if now[0].Grams != was[0].Grams || now[1].Grams != was[1].Grams {
		t.Errorf("the rice stays, and there is as much of the new beans as of the old: %+v", now)
	}
	if !strings.HasPrefix(now[1].As, "Beans, white") || now[1].Per100g["energy"] < 80 {
		t.Errorf("white kidney beans are not sprouts: %s", now[1].As)
	}
	if !strings.Contains(now[3].As, "Mission") || now[3].Grams < 80 || now[3].Grams > 160 || now[3].State != itemGuess {
		t.Errorf("two tortillas: %+v", now[3])
	}
	for _, want := range []string{"Added mission tortillas", "Left out pico de gallo", "instead of black beans"} {
		if !strings.Contains(said, want) {
			t.Errorf("not said: %q in %q", want, said)
		}
	}
	f, _ := addItems(now)
	if strings.Join(f.Partial, ",") == "" || strings.Contains(strings.Join(f.Partial, ","), "energy") {
		t.Errorf("only the salt is open now: %v", f.Partial)
	}
}

func TestAHouseholdsOwnTortillaIsUsedOnceScanned(t *testing.T) {
	food := NewMemNutrition()
	a := &API{Nutrition: food}
	if err := food.SaveCustomFood(CustomFood{ID: "tortilla-1", UserID: 1, Name: "Burrito tortillas", Brand: "Mission",
		Per100g: nutrition.Facts{"energy": 300}, Portions: []nutrition.Portion{{Label: "1 wrap", Grams: 70}}}); err != nil {
		t.Fatal(err)
	}
	now, _, _ := change(t, a, bowl(t, a, 1), 1, MealRead{Changes: []MealChange{{Action: "add", Food: "Mission tortillas", Quantity: 2, Unit: "piece"}}})
	if x := now[len(now)-1]; x.Food != "food:1:tortilla-1" || x.Grams != 140 {
		t.Errorf("%+v", x)
	}
}

func TestAnAmountIsAskedForAndTheAnswerTaken(t *testing.T) {
	a := &API{Nutrition: NewMemNutrition()}
	now, _, said := change(t, a, bowl(t, a, 1), 1, MealRead{Changes: []MealChange{{Action: "add", Food: "sour cream", Unit: "piece"}}})
	x := now[len(now)-1]
	if x.State != itemMissing || x.Grams != 0 || !strings.Contains(said, "How much sour cream") {
		t.Fatalf("%q %+v", said, x)
	}
	now, _, said = change(t, a, now, 1, MealRead{Changes: []MealChange{{Action: "amount", Line: len(now), Quantity: 2, Unit: "tbsp"}}})
	if x := now[len(now)-1]; x.uncounted() || x.Grams < 20 || x.Grams > 35 {
		t.Errorf("%q %+v", said, x)
	}
}

func TestAPortionScalesWhatWasThereAndNotWhatIsAdded(t *testing.T) {
	a := &API{Nutrition: NewMemNutrition()}
	was := bowl(t, a, 2)
	now, amount, _ := change(t, a, was, 2, MealRead{Portion: 0.5, Changes: []MealChange{
		{Action: "amount", Line: 1, Quantity: 2, Unit: "times"},
		{Action: "add", Food: "avocado", Quantity: 100, Unit: "g"},
	}})
	if amount != 1 || math.Abs(now[0].Grams-was[0].Grams) > 0.01 || math.Abs(now[1].Grams-was[1].Grams/2) > 0.01 || now[4].Grams != 100 {
		t.Errorf("%v %+v", amount, now)
	}
}

func TestWhatTheModelGetsWrongChangesNothing(t *testing.T) {
	a := &API{Nutrition: NewMemNutrition()}
	was := bowl(t, a, 1)
	now, amount, said := change(t, a, was, 1, MealRead{Portion: -3, Changes: []MealChange{
		{Action: "remove", Line: 9, Food: "olives"}, {Action: "swap", Line: 1}, {Action: "add"}, {Action: "amount", Line: 1, Quantity: math.NaN()}, {Action: "cook", Line: 1},
	}})
	if amount != 1 || len(now) != len(was) || now[0].Grams != was[0].Grams || now[0].Food != was[0].Food || !strings.Contains(said, "could not tell which") {
		t.Errorf("%v %q %+v", amount, said, now)
	}
	if _, _, said := change(t, a, was, 1, MealRead{}); !strings.Contains(said, "nothing to change") {
		t.Errorf("%q", said)
	}
	now, _, said = change(t, a, was, 1, MealRead{Changes: []MealChange{{Action: "add", Food: "zorb", Quantity: 2, Unit: "piece"}}})
	if x := now[len(now)-1]; x.State != itemMissing || !strings.Contains(said, "I don't know zorb") {
		t.Errorf("%q %+v", said, x)
	}
}

func TestAPortionRepeatedOnItsLinesCountsOnce(t *testing.T) {
	a := &API{Nutrition: NewMemNutrition()}
	was := bowl(t, a, 1)
	// Both as gemma4:26b answered them: "I only ate half of it" and "had
	// seconds, the same again, but no pico de gallo".
	now, amount, _ := change(t, a, was, 1, MealRead{Portion: 0.5, Changes: []MealChange{{Action: "amount", Line: 1, Quantity: 0.5, Unit: "times"}}})
	if amount != 0.5 || math.Abs(now[0].Grams-was[0].Grams/2) > 0.01 {
		t.Errorf("half of it: %v %+v", amount, now[0])
	}
	now, amount, said := change(t, a, was, 1, MealRead{Portion: 2, Changes: []MealChange{
		{Action: "remove", Line: 3}, {Action: "amount", Line: 1, Quantity: 2, Unit: "times"},
		{Action: "amount", Line: 2, Quantity: 2, Unit: "times"}, {Action: "amount", Line: 4, Quantity: 2, Unit: "times"},
	}})
	if amount != 2 || len(now) != 3 || math.Abs(now[0].Grams-was[0].Grams*2) > 0.01 || math.Abs(now[1].Grams-was[1].Grams*2) > 0.01 || strings.Contains(said, "salt") {
		t.Errorf("seconds: %v %q %+v", amount, said, now)
	}
}

func TestALineSpokenOfChangesOnTopOfThePortion(t *testing.T) {
	a := &API{Nutrition: NewMemNutrition()}
	for _, x := range []struct {
		message string
		by      float64
		beans   float64 // of what they were
	}{
		{"had seconds, and double the beans", 2, 4},
		{"I ate half, and only half the Black Beans", 0.5, 0.25},
		{"I only ate half of it", 0.5, 0.5},
	} {
		was := bowl(t, a, 1)
		now, _, _, err := a.changeMeal(was, 1, MealRead{Portion: x.by, Changes: []MealChange{{Action: "amount", Line: 2, Quantity: x.by, Unit: "times"}}}, x.message)
		if err != nil || math.Abs(now[1].Grams-was[1].Grams*x.beans) > 0.01 || math.Abs(now[0].Grams-was[0].Grams*x.by) > 0.01 {
			t.Errorf("%s: %v %+v", x.message, err, now)
		}
	}
}

func TestACupOfUnknownWeightIsAskedAbout(t *testing.T) {
	a := &API{Nutrition: NewMemNutrition()}
	for food, counted := range map[string]bool{"shredded lettuce": false, "tortilla chips": false, "spinach": true, "sour cream": true} {
		now, _, said := change(t, a, bowl(t, a, 1), 1, MealRead{Changes: []MealChange{{Action: "add", Food: food, Quantity: 1, Unit: "cup"}}})
		if x := now[len(now)-1]; x.uncounted() == counted || strings.Contains(said, "How many grams") == counted {
			t.Errorf("%s: %q %+v", food, said, x)
		}
	}
}
