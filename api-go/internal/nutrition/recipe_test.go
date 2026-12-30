package nutrition

import (
	"slices"
	"strings"
	"testing"
)

func TestIngredientsBecomeTheRightFoodAndWeight(t *testing.T) {
	for _, x := range []struct {
		in        Ingredient
		food      string
		low, high float64
	}{
		{Ingredient{Food: "garlic cloves, minced", Kind: "count", N: 3}, "Garlic, raw", 8, 10},
		{Ingredient{Food: "extra virgin olive oil", Kind: "ml", N: 30}, "Oil, olive", 26, 28},
		{Ingredient{Food: "eggs", Kind: "count", N: 2}, "Egg, whole, raw", 100, 100},
		{Ingredient{Food: "boneless skinless chicken breasts", Kind: "g", N: 680}, "Chicken, broiler", 680, 680},
		{Ingredient{Food: "quinoa", Kind: "ml", N: 355}, "Quinoa, uncooked", 240, 270},
		{Ingredient{Food: "brown rice", Kind: "ml", N: 355}, "Rice, brown", 260, 300},
		{Ingredient{Food: "tomato", Kind: "count", N: 1, Unit: "can"}, "Tomatoes, canned", 390, 440},
		{Ingredient{Food: "chickpea", Kind: "count", N: 2, Unit: "can"}, "Chickpeas", 500, 520},
		{Ingredient{Food: "bun", Kind: "count", N: 4}, "Rolls, hamburger", 160, 220},
		{Ingredient{Food: "avocado", Kind: "count", N: 2}, "Avocados, raw", 260, 420},
		{Ingredient{Food: "salmon", Kind: "count", N: 1.5, Unit: "pound"}, "Fish, salmon", 680, 681},
		{Ingredient{Food: "farro", Kind: "count", N: 1.5, Unit: "Cups"}, "Farro", 250, 290},
		{Ingredient{Food: "turkey", Kind: "count", N: 1, Unit: "lb"}, "Turkey, ", 453, 454},
		{Ingredient{Food: "smoked paprika", Kind: "ml", N: 5}, "Spices, paprika", 2, 3},
	} {
		f, _, ok := usda(t).Guess(x.in)
		g, _, weighed := GramsOf(x.in, f)
		if !ok || !weighed || !strings.HasPrefix(f.Name, x.food) || g < x.low || g > x.high {
			t.Errorf("%s: %.0f g of %q, want %v-%v g of %q", x.in.Food, g, f.Name, x.low, x.high, x.food)
		}
	}
}

func TestAnUnknownPasteIsNotJustAnyPaste(t *testing.T) {
	if f, _, ok := usda(t).Guess(Ingredient{Food: "red curry paste"}); ok {
		t.Errorf("taken for %q", f.Name)
	}
}

func TestWhatARecipeLeavesOutIsSaid(t *testing.T) {
	none := func(string) (string, Facts, bool) { return "", nil, false }
	rice := Ingredient{Food: "brown rice", Kind: "g", N: 200}
	whole := usda(t).Cook([]Ingredient{rice}, nil, none)
	if whole.Grams != 200 || slices.Contains(whole.Partial, "energy") {
		t.Errorf("%+v", whole)
	}
	salted := usda(t).Cook([]Ingredient{rice, {Food: "salt"}}, nil, none)
	if !slices.Contains(salted.Partial, "sodium") || slices.Contains(salted.Partial, "energy") || salted.Lines[1].State != "none" {
		t.Errorf("salt to taste: %v %+v", salted.Partial, salted.Lines)
	}
	odd := usda(t).Cook([]Ingredient{rice, {Text: "1 jar mystery zorb", Food: "zorb", Kind: "count", N: 1, Unit: "jar"}}, nil, none)
	if !slices.Contains(odd.Partial, "energy") || odd.Lines[1].State != "missing" {
		t.Errorf("an unknown ingredient: %v %+v", odd.Partial, odd.Lines)
	}
}

func TestACorrectionIsUsedInEveryRecipe(t *testing.T) {
	curry := []Ingredient{{Food: "Red curry paste", Kind: "ml", N: 30}}
	got := usda(t).Cook(curry, map[string]Match{"red curry paste": {Key: "red curry paste", Food: "food:2:x", Grams: map[string]float64{"ml": 1.1}}},
		func(ref string) (string, Facts, bool) { return "Curry paste", Facts{"energy": 100}, ref == "food:2:x" })
	if l := got.Lines[0]; l.State != "sure" || l.Name != "Curry paste" || l.Grams < 32.9 || l.Grams > 33.1 {
		t.Errorf("%+v", l)
	}
	out := usda(t).Cook(curry, map[string]Match{"red curry paste": {Food: "none"}}, nil)
	if out.Lines[0].State != "none" || len(out.Partial) != 0 {
		t.Errorf("left out on purpose: %+v", out)
	}
}
