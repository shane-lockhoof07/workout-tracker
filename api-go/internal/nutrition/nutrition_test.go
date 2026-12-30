package nutrition

import (
	"math"
	"strings"
	"testing"
)

func usda(t *testing.T) *Foods {
	t.Helper()
	fs, err := USDA()
	if err != nil {
		t.Fatal(err)
	}
	return fs
}

func TestTheBuiltInFoodsAreAllThere(t *testing.T) {
	fs := usda(t)
	if fs.Len() < 7793 {
		t.Errorf("%d foods, fewer than SR Legacy alone", fs.Len())
	}
	for _, f := range fs.list {
		if _, ok := f.Per100g["energy"]; !ok {
			t.Errorf("%s has no energy", f.Name)
		}
	}
}

func TestEveryNutrientHasAFigureSomewhere(t *testing.T) {
	seen := map[string]int{}
	for _, f := range usda(t).list {
		for k := range f.Per100g {
			seen[k]++
		}
	}
	for _, n := range Nutrients {
		if len(n.USDA) > 0 && seen[n.Key] == 0 {
			t.Errorf("no food has a figure for %s: wrong USDA id?", n.Key)
		}
	}
}

func TestSearchFindsThePlainFoodFirst(t *testing.T) {
	for query, want := range map[string]string{
		"banana": "Bananas, raw", "eggs": "Egg, whole", "chicken breast": "Chicken",
		"brown rice": "Rice, brown", "broccoli": "Broccoli", "salmon": "Fish, salmon",
		"olive oil": "Oil, olive", "potatoes": "Potato", "oats": "Oats", "almonds": "Nuts, almonds",
	} {
		got := usda(t).Search(query, 5)
		if len(got) == 0 || !strings.HasPrefix(got[0].Name, want) {
			var names []string
			for _, f := range got {
				names = append(names, f.Name)
			}
			t.Errorf("%q: want %s first, got %s", query, want, strings.Join(names, " | "))
		}
	}
}

func TestAHalfTypedWordStillFinds(t *testing.T) {
	if len(usda(t).Search("chicken bre", 5)) == 0 {
		t.Error("nothing for \"chicken bre\"")
	}
	if got := usda(t).Search("", 5); got != nil {
		t.Errorf("an empty search found %d foods", len(got))
	}
}

func TestAMissingFigureIsUnknownNotZero(t *testing.T) {
	got := Sum([]Part{
		{Per100g: Facts{"energy": 100, "iron": 2, "zinc": 0}, Grams: 50},
		{Per100g: Facts{"energy": 200}, Grams: 100},
	})
	if math.Abs(got.Facts["energy"]-250) > 1e-9 || got.Facts["iron"] != 1 {
		t.Errorf("got %v", got.Facts)
	}
	if got.Unknown["iron"] != 1 || got.Unknown["energy"] != 0 {
		t.Errorf("iron is known for one of two foods: %v", got.Unknown)
	}
	if v, ok := got.Facts["zinc"]; !ok || v != 0 {
		t.Error("a measured zero is a figure")
	}
	if _, ok := got.Facts["selenium"]; ok {
		t.Error("no food has a figure for selenium, so the total has none either")
	}
}
