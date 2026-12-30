package internal

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"workout-tracker/internal/nutrition"
)

// The demo's food diary: five weeks for the first athlete with a few days left
// out, today still open.

// NewDemoNutrition is a diary with something in it.
func NewDemoNutrition(now time.Time) *MemNutrition {
	m := NewMemNutrition()
	foods, err := nutrition.USDA()
	if err != nil {
		return m
	}
	_ = m.SaveNutritionProfile(1, NutritionProfile{Sex: "male", BirthDay: "1990-05-14", HeightCm: 180, WeightKg: 79, Daily: "sitting", WeeklyKg: -0.25})
	for back := range 35 {
		if back == 5 || back == 12 || back == 13 || back == 24 {
			continue // nobody logs every day
		}
		for i, x := range []struct {
			meal, food string
			amount     float64
			portion    int
		}{
			{"breakfast", "oats whole grain rolled old fashioned", 60, -1},
			{"breakfast", "blueberries raw", 1, 0},
			{"breakfast", "yogurt greek plain whole milk", 170, -1},
			{"lunch", "bread whole wheat commercially prepared", 2, 0},
			{"lunch", "turkey breast meat only raw", 90, -1},
			{"lunch", "apples raw with skin", 1, 0},
			{"dinner", "fish salmon atlantic farmed cooked", 170, -1},
			{"dinner", "rice brown long-grain cooked", 1, 0},
			{"dinner", "broccoli cooked boiled", 1, 0},
			{"snack", "nuts almonds", 30, -1},
			{"snack", "bananas raw", 1, 0},
			{"dinner", "oil olive salad or cooking", 14, -1},
			{"dinner", "pasta cooked enriched without added salt", 150, -1},
		} {
			// More on some days than on others.
			x.amount = math.Round(x.amount*(0.85+0.12*float64(back%5)+0.1*float64((back+i)%4))*10) / 10
			hits := foods.Search(x.food, 1)
			if back == 0 && x.meal != "breakfast" || len(hits) == 0 {
				continue
			}
			f := hits[0]
			e := DiaryEntry{ID: fmt.Sprintf("demo-%d-%02d", back, i), Rev: 1, Date: now.AddDate(0, 0, -back).Format("2006-01-02"), Meal: x.meal,
				Food: fmt.Sprintf("usda:%d", f.ID), Name: f.Name, Amount: x.amount, Measure: "g", Grams: x.amount, Per100g: f.Per100g}
			if x.portion >= 0 && len(f.Portions) > x.portion {
				e.Measure, e.Grams = f.Portions[x.portion].Label, x.amount*f.Portions[x.portion].Grams
			} else if x.portion >= 0 {
				e.Measure, e.Grams = "g", x.amount*100
				e.Amount = e.Grams
			}
			_ = m.SaveDiaryEntry(1, e)
		}
	}
	var items []MealItem
	for _, x := range []struct {
		food  string
		grams float64
	}{
		{"beverages protein powder whey based", 32}, {"bananas raw", 118}, {"blueberries raw", 74}, {"spinach raw", 30},
		{"peanut butter smooth style without salt", 16}, {"seeds chia seeds dried", 12}, {"milk reduced fat fluid 2% milkfat", 244},
	} {
		if hits := foods.Search(x.food, 1); len(hits) > 0 {
			items = append(items, MealItem{Food: fmt.Sprintf("usda:%d", hits[0].ID), Name: hits[0].Name, Amount: x.grams, Measure: "g", Grams: x.grams, Per100g: hits[0].Per100g})
		}
	}
	_ = m.SaveCustomFood(mealFood(1, "demo-smoothie", "Protein smoothie", 1, items))
	return m
}

// DemoMeals plans the same lunch and dinner every day.
type DemoMeals struct{}

func (d DemoMeals) Recipes(ctx context.Context) ([]Recipe, error) {
	planned, err := d.PlannedMeals(ctx, "")
	out := []Recipe{{ID: "demo-recipe-0", Name: "Overnight oats", Tags: []string{"Breakfast"}, Servings: 2, Ingredients: []nutrition.Ingredient{
		{Text: "1 cup rolled oats", Food: "rolled oats", Kind: "ml", N: 237},
		{Text: "1 cup milk", Food: "milk", Kind: "ml", N: 237},
		{Text: "1/2 cup Greek yogurt", Food: "Greek yogurt", Kind: "ml", N: 118},
		{Text: "2 tablespoons honey", Food: "honey", Kind: "ml", N: 30},
	}}}
	for _, m := range planned {
		out = append(out, Recipe{ID: fmt.Sprintf("demo-recipe-%d", m.ID), Name: m.Name, Servings: m.Servings, Ingredients: m.Ingredients})
	}
	return out, err
}

func (d DemoMeals) Recipe(ctx context.Context, id string) (Recipe, error) {
	all, err := d.Recipes(ctx)
	for _, r := range all {
		if r.ID == id {
			return r, nil
		}
	}
	return Recipe{}, errors.Join(err, ErrNotFound)
}

func (DemoMeals) PlannedMeals(_ context.Context, date string) ([]PlannedMeal, error) {
	return []PlannedMeal{
		{ID: 1, Date: date, Type: "lunch", Name: "Lentil soup", Leftovers: true, Servings: 6, Ingredients: []nutrition.Ingredient{
			{Text: "1 pound lentils", Food: "lentil", Kind: "g", N: 454},
			{Text: "3 carrots, diced", Food: "carrot", Kind: "count", N: 3},
			{Text: "1 yellow onion", Food: "yellow onion", Kind: "count", N: 1},
			{Text: "8 cups vegetable broth", Food: "vegetable broth", Kind: "ml", N: 1893},
			{Text: "2 tablespoons olive oil", Food: "olive oil", Kind: "ml", N: 30},
			{Text: "salt to taste", Food: "salt"},
		}},
		{ID: 2, Date: date, Type: "dinner", Name: "Chicken red curry", Servings: 4, Ingredients: []nutrition.Ingredient{
			{Text: "1 1/2 pounds chicken breast", Food: "chicken breast", Kind: "g", N: 680},
			{Text: "1 can coconut milk", Food: "coconut milk", Kind: "count", N: 1, Unit: "can"},
			{Text: "3 tablespoons red curry paste", Food: "red curry paste", Kind: "ml", N: 44},
			{Text: "2 bell peppers", Food: "bell pepper", Kind: "count", N: 2},
			{Text: "1 1/2 cups brown rice", Food: "brown rice", Kind: "ml", N: 355},
		}},
	}, nil
}
