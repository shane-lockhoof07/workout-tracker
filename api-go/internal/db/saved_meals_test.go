package db

import (
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"workout-tracker/internal"
	"workout-tracker/internal/nutrition"
)

type doer func(tok, method, path, body string) *httptest.ResponseRecorder

func mealFixture(t *testing.T) (doer, *cooked) {
	t.Helper()
	a, s := accessFixture(t)
	source := &cooked{}
	a.Nutrition, a.Meals = &Nutrition{DB: s.conn}, source
	h := a.Routes()
	return func(tok, method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set(internal.CSRFHeader, internal.CSRFValue)
		r.AddCookie(&http.Cookie{Name: "wt_session", Value: tok})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}, source
}

func ok[T any](t *testing.T, w *httptest.ResponseRecorder) (v T) {
	t.Helper()
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil || w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	return v
}

func near(a, b float64) bool { return math.Abs(a-b) < 0.01 }

// A whey of 400 kcal and a syrup of 100 kcal in 100 g, whose maker does not
// say how much protein is in it.
func twoFoods(do doer) {
	do("tok-member", "PUT", "/api/nutrition/foods/whey-0001", `{"name":"Whey","grams":100,"facts":{"energy":400,"protein":80}}`)
	do("tok-member", "PUT", "/api/nutrition/foods/syrup-001", `{"name":"Syrup","grams":100,"facts":{"energy":100}}`)
}

const smoothie = `{"name":"Smoothie","servings":2,"items":[
	{"food":"food:2:whey-0001","name":"Whey","amount":50,"measure":"g","grams":50,"per_100g":{"energy":9999}},
	{"food":"food:2:syrup-001","name":"Syrup","amount":2,"measure":"spoon","grams":40},
	{"food":"quick","name":"Something","amount":1,"measure":"serving","grams":100,"per_100g":{"energy":60}}]}`

func TestASavedMealIsMadeOnceAndLoggedLikeAnyFood(t *testing.T) {
	do, _ := mealFixture(t)
	twoFoods(do)
	hit := ok[internal.FoodHit](t, do("tok-member", "PUT", "/api/nutrition/meals/smoothie-1", smoothie))
	// 200 + 40 + 60 kcal in 190 g, for two. The phone's own figure for the whey is not taken.
	if !hit.Saved || !hit.Mine || len(hit.Portions) != 1 || hit.Portions[0].Label != "servings" || !near(hit.Portions[0].Grams, 95) || !near(hit.Per100g["energy"]*0.95, 150) {
		t.Fatalf("%+v", hit)
	}
	if strings.Join(hit.Partial, ",") != "protein" {
		t.Errorf("partly known: %v, want the protein only", hit.Partial)
	}
	find := func(tok, q string) []internal.FoodHit {
		return ok[struct{ Foods []internal.FoodHit }](t, do(tok, "GET", "/api/nutrition/foods?q="+q, "")).Foods
	}
	if got := find("tok-member", ""); len(got) != 1 || !got[0].Saved {
		t.Errorf("a new meal is not offered before it was ever eaten: %+v", got)
	}
	if got := find("tok-admin", ""); len(got) != 0 {
		t.Errorf("someone else's meals are among one's own: %+v", got)
	}
	if got := find("tok-admin", "smoothie"); len(got) == 0 || !got[0].Saved || got[0].Mine {
		t.Errorf("the household cannot find it: %+v", got)
	}
	log := `{"rev":1,"date":"2026-10-05","meal":"breakfast","food":"food:2:smoothie-1","amount":1,"measure":"servings","grams":95}`
	if w := do("tok-member", "PUT", "/api/nutrition/diary/entry-0001", log); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	d := readDay(t, do("tok-member", "GET", "/api/nutrition/diary?date="+day, ""))
	if !near(d.Total.Facts["energy"], 150) || !near(d.Total.Facts["protein"], 20) || d.Total.Unknown["protein"] == 0 {
		t.Errorf("%+v", d.Total)
	}

	// Changing the meal is for next time.
	do("tok-member", "PUT", "/api/nutrition/meals/smoothie-1", strings.Replace(smoothie, `"servings":2`, `"servings":1`, 1))
	if got := find("tok-member", "smoothie"); !near(got[0].Portions[0].Grams, 190) {
		t.Errorf("%+v", got[0])
	}
	if d := readDay(t, do("tok-member", "GET", "/api/nutrition/diary?date="+day, "")); !near(d.Total.Facts["energy"], 150) {
		t.Errorf("what was eaten changed: %v", d.Total.Facts["energy"])
	}
}

func TestASavedMealIsChangedByWhoMadeItAndCopiedByOthers(t *testing.T) {
	do, _ := mealFixture(t)
	twoFoods(do)
	do("tok-member", "PUT", "/api/nutrition/meals/smoothie-1", smoothie)
	const path = "/api/nutrition/meals?food=food:2:smoothie-1"
	m := ok[internal.SavedMeal](t, do("tok-admin", "GET", path, ""))
	if m.Mine || m.Servings != 2 || len(m.Items) != 3 || m.Items[0].Per100g["energy"] != 400 {
		t.Errorf("%+v", m)
	}
	// The same id from someone else is a meal of their own.
	do("tok-admin", "PUT", "/api/nutrition/meals/smoothie-1", strings.Replace(smoothie, "Smoothie", "Mine now", 1))
	if m := ok[internal.SavedMeal](t, do("tok-member", "GET", path, "")); m.Name != "Smoothie" || !m.Mine {
		t.Errorf("%+v", m)
	}
	// A food deleted since is still what it was in the meal.
	do("tok-member", "DELETE", "/api/nutrition/foods/whey-0001", "")
	if w := do("tok-member", "PUT", "/api/nutrition/meals/smoothie-1", smoothie); w.Code != 200 {
		t.Errorf("%d %s", w.Code, w.Body)
	}
	do("tok-member", "DELETE", "/api/nutrition/foods/smoothie-1", "")
	if w := do("tok-member", "GET", path, ""); w.Code != 404 {
		t.Errorf("deleted, but still there: %d", w.Code)
	}
}

func TestAMealThatMakesNoSenseIsRefusedByName(t *testing.T) {
	do, _ := mealFixture(t)
	twoFoods(do)
	item := func(s string) string { return `{"name":"X","servings":1,"items":[` + s + `]}` }
	for body, want := range map[string]string{
		item(``): "items",
		strings.Replace(smoothie, `"servings":2`, `"servings":0`, 1):            "servings",
		strings.Replace(smoothie, "Smoothie", " ", 1):                           "name",
		item(`{"food":"food:2:nothing-1","name":"Ghost","amount":1,"grams":5}`): "Ghost",
		item(`{"food":"food:2:whey-0001","name":"Whey","amount":1,"grams":0}`):  "Whey",
		item(`{"food":"food:2:smoothie-1","name":"Self","amount":1,"grams":5}`): "itself",
		item(`{"food":"meal:2026-10-05:7","name":"Dinner","amount":1}`):         "planned",
		item(`{"food":"quick","name":"Air","amount":1,"grams":100}`):            "Energy",
		item(`{"food":"recipe:rice-and-paste","name":"Rice","amount":0}`):       "Rice",
	} {
		if w := do("tok-member", "PUT", "/api/nutrition/meals/smoothie-1", body); w.Code != 400 || !strings.Contains(w.Body.String(), want) {
			t.Errorf("%s: %d %s, want it to name %q", body, w.Code, w.Body, want)
		}
	}
}

func TestARecipeIsFoundAndLoggedByTheServing(t *testing.T) {
	do, source := mealFixture(t)
	type found struct {
		Connected bool
		Error     string
		Recipes   []struct{ Food, Name string }
	}
	find := func(q string) found { return ok[found](t, do("tok-member", "GET", "/api/nutrition/recipes?q="+q, "")) }
	if got := find("ric"); len(got.Recipes) != 1 || got.Recipes[0].Food != "recipe:rice-and-paste" {
		t.Errorf("%+v", got)
	}
	if got := find("dinner"); len(got.Recipes) != 1 || got.Recipes[0].Name != "Rice and paste" {
		t.Errorf("by its tag: %+v", got)
	}
	if got := find(""); len(got.Recipes) != 0 {
		t.Errorf("everything, without a question: %+v", got)
	}
	r := ok[struct {
		Food    string
		Facts   nutrition.Facts
		Per100g nutrition.Facts `json:"per_100g"`
		Lines   []nutrition.Line
		Grams   float64 `json:"serving_grams"`
	}](t, do("tok-member", "GET", "/api/nutrition/recipes/rice-and-paste", ""))
	if r.Food != "recipe:rice-and-paste" || len(r.Lines) != 2 || !near(r.Per100g["energy"]*r.Grams/100, r.Facts["energy"]) || r.Facts["energy"] < 300 {
		t.Errorf("%+v", r)
	}
	if w := do("tok-member", "GET", "/api/nutrition/recipes/not-there", ""); w.Code != 404 {
		t.Errorf("%d", w.Code)
	}

	entry := func(rev, amount string) *httptest.ResponseRecorder {
		return do("tok-member", "PUT", "/api/nutrition/diary/entry-0001", `{"rev":`+rev+`,"date":"`+day+`","meal":"dinner","food":"recipe:rice-and-paste","name":"Rice and paste","measure":"servings","amount":`+amount+`}`)
	}
	kcal := func() float64 {
		return readDay(t, do("tok-member", "GET", "/api/nutrition/diary?date="+day, "")).Total.Facts["energy"]
	}
	if w := entry("1", "0"); w.Code != 400 {
		t.Errorf("no servings at all: %d", w.Code)
	}
	source.down = true
	if w := entry("1", "1.5"); w.Code < 500 {
		t.Errorf("with the planner down the phone must keep it and try again: %d", w.Code)
	}
	if got := find("rice"); got.Error == "" {
		t.Errorf("nothing says why there are no recipes: %+v", got)
	}
	source.down = false
	if w := entry("1", "1.5"); w.Code != 200 || !near(kcal(), 1.5*r.Facts["energy"]) {
		t.Errorf("%d, %v kcal of %v a serving", w.Code, kcal(), r.Facts["energy"])
	}
	source.down = true // another amount of the same needs no planner
	if w := entry("2", "3"); w.Code != 200 || !near(kcal(), 3*r.Facts["energy"]) {
		t.Errorf("%d, %v kcal", w.Code, kcal())
	}
	source.down = false

	// It can be part of a saved meal, which can then be changed without the planner.
	meal := func(amount string) *httptest.ResponseRecorder {
		return do("tok-member", "PUT", "/api/nutrition/meals/plate-0001", `{"name":"Plate","servings":1,"items":[{"food":"recipe:rice-and-paste","name":"Rice and paste","measure":"servings","amount":`+amount+`}]}`)
	}
	ok[internal.FoodHit](t, meal("1"))
	source.down = true
	if hit := ok[internal.FoodHit](t, meal("2")); !near(hit.Portions[0].Grams, 2*r.Grams) {
		t.Errorf("%+v", hit.Portions)
	}

	// An ingredient that stood for a recipe with that ingredient would never end.
	if w := do("tok-member", "PUT", "/api/nutrition/matches", `{"key":"brown rice","food":"recipe:rice-and-paste"}`); w.Code != 400 {
		t.Errorf("%d", w.Code)
	}
}

func TestARecipeEatenLatelyIsOfferedWithoutThePlanner(t *testing.T) {
	do, source := mealFixture(t)
	today := time.Now().Format("2006-01-02")
	do("tok-member", "PUT", "/api/nutrition/diary/entry-0001", `{"rev":1,"date":"`+today+`","meal":"dinner","food":"recipe:rice-and-paste","name":"Rice and paste","measure":"servings","amount":2}`)
	source.down = true
	got := ok[struct{ Foods []internal.FoodHit }](t, do("tok-member", "GET", "/api/nutrition/foods?q=", "")).Foods
	if len(got) != 1 || got[0].Name != "Rice and paste" || got[0].Last.Amount != 2 || got[0].Portions[0].Label != "servings" || got[0].Portions[0].Grams < 100 {
		t.Errorf("%+v", got)
	}
}
