package db

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"workout-tracker/internal"
	"workout-tracker/internal/nutrition"
)

const day = "2026-10-05"

// diaryFixture is user 2 (a member) and user 1 (an admin), through the real
// handler.
func diaryFixture(t *testing.T) (func(tok, method, path, body string) *httptest.ResponseRecorder, *Store) {
	t.Helper()
	a, s := accessFixture(t)
	a.Nutrition = &Nutrition{DB: s.conn}
	h := a.Routes()
	return func(tok, method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set(internal.CSRFHeader, internal.CSRFValue)
		r.AddCookie(&http.Cookie{Name: "wt_session", Value: tok})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}, s
}

type dayAnswer struct {
	Entries []internal.DiaryLine
	Total   nutrition.Total
	Target  *internal.NutritionTarget
}

func readDay(t *testing.T, w *httptest.ResponseRecorder) dayAnswer {
	t.Helper()
	var d dayAnswer
	if err := json.Unmarshal(w.Body.Bytes(), &d); err != nil || w.Code != 200 {
		t.Fatalf("day: %d %s", w.Code, w.Body)
	}
	return d
}

const quick = `{"rev":%REV,"date":"2026-10-05","meal":"lunch","food":"quick","name":"Soup","amount":1,"grams":100,"per_100g":{"energy":300}}`
const profile = `{"sex":"female","birth_day":"1990-05-01","height_cm":170,"weight_kg":65,"daily":"sitting","shared":%SHARED}`

func rev(n string) string { return strings.ReplaceAll(quick, "%REV", n) }

func TestADiaryIsPrivateUntilItsOwnerSharesIt(t *testing.T) {
	do, _ := diaryFixture(t)
	path := "/api/nutrition/diary?date=" + day + "&user=2"
	if w := do("tok-member", "PUT", "/api/nutrition/diary/entry-0001", rev("1")); w.Code != 200 {
		t.Fatalf("save: %d %s", w.Code, w.Body)
	}
	if w := do("tok-admin", "GET", path, ""); w.Code != 403 {
		t.Errorf("an admin read a private diary: %d", w.Code)
	}
	if w := do("tok-member", "PUT", "/api/nutrition/profile", strings.ReplaceAll(profile, "%SHARED", "true")); w.Code != 200 {
		t.Fatalf("profile: %d %s", w.Code, w.Body)
	}
	if got := readDay(t, do("tok-admin", "GET", path, "")); len(got.Entries) != 1 {
		t.Errorf("a shared diary shows %d entries", len(got.Entries))
	}
	if w := do("tok-admin", "PUT", "/api/nutrition/diary/entry-0002?user=2", rev("1")); w.Code != 403 {
		t.Errorf("an admin wrote in someone's diary: %d", w.Code)
	}
	if w := do("tok-admin", "GET", "/api/nutrition/profile?user=2", ""); w.Code != 403 {
		t.Errorf("sharing the diary gave away the profile: %d", w.Code)
	}
	do("tok-member", "PUT", "/api/nutrition/profile", strings.ReplaceAll(profile, "%SHARED", "false"))
	if w := do("tok-admin", "GET", path, ""); w.Code != 403 {
		t.Errorf("still readable after sharing was turned off: %d", w.Code)
	}
}

func TestASaveThatComesTwiceOrLateChangesNothing(t *testing.T) {
	do, _ := diaryFixture(t)
	const path = "/api/nutrition/diary/entry-0001"
	for i := 0; i < 2; i++ {
		if w := do("tok-member", "PUT", path, rev("2")); w.Code != 200 {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
	}
	do("tok-member", "PUT", path, strings.Replace(rev("1"), "300", "999", 1))
	d := readDay(t, do("tok-member", "GET", "/api/nutrition/diary?date="+day, ""))
	if len(d.Entries) != 1 || d.Total.Facts["energy"] != 300 {
		t.Errorf("%+v", d)
	}
	if w := do("tok-member", "PUT", path, `{"rev":3,"date":"2026-10-05","meal":"lunch","deleted":true}`); w.Code != 200 {
		t.Fatalf("delete: %d %s", w.Code, w.Body)
	}
	do("tok-member", "PUT", path, rev("2"))
	if d := readDay(t, do("tok-member", "GET", "/api/nutrition/diary?date="+day, "")); len(d.Entries) != 0 {
		t.Error("a late save brought a deleted entry back")
	}
}

func TestTheServerFillsInAKnownFoodsNutrients(t *testing.T) {
	do, _ := diaryFixture(t)
	foods, err := nutrition.USDA()
	if err != nil {
		t.Fatal(err)
	}
	banana := foods.Search("banana raw", 1)[0]
	w := do("tok-member", "PUT", "/api/nutrition/diary/entry-0001", `{"rev":1,"date":"2026-10-05","meal":"snack","food":"usda:`+
		itoa(banana.ID)+`","amount":2,"measure":"100 g","grams":200,"per_100g":{"energy":1}}`)
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	d := readDay(t, do("tok-member", "GET", "/api/nutrition/diary?date="+day, ""))
	if got, want := d.Total.Facts["energy"], 2*banana.Per100g["energy"]; got != want || d.Entries[0].Name != banana.Name {
		t.Errorf("%v kcal of %q, want %v of %q", got, d.Entries[0].Name, want, banana.Name)
	}
	if w := do("tok-member", "PUT", "/api/nutrition/diary/entry-0002", `{"rev":1,"date":"2026-10-05","meal":"snack","food":"usda:1","grams":10}`); w.Code != 400 {
		t.Errorf("a food nobody has: %d", w.Code)
	}
}

func TestAFoodIsSharedButOnlyItsOwnerChangesIt(t *testing.T) {
	do, _ := diaryFixture(t)
	const bar = `{"name":"Oat bar","brand":"Acme","serving":"1 bar","grams":40,"facts":{"energy":180,"protein":6}}`
	if w := do("tok-member", "PUT", "/api/nutrition/foods/food-0001", bar); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	log := func(id string) *httptest.ResponseRecorder {
		return do("tok-admin", "PUT", "/api/nutrition/diary/"+id, `{"rev":1,"date":"2026-10-05","meal":"snack","food":"food:2:food-0001","amount":1,"measure":"1 bar","grams":40}`)
	}
	if w := log("entry-0001"); w.Code != 200 {
		t.Fatalf("logging someone else's food: %d %s", w.Code, w.Body)
	}
	// The admin's own food with the same id is another food.
	do("tok-admin", "PUT", "/api/nutrition/foods/food-0001", strings.Replace(bar, "180", "999", 1))
	if w := do("tok-admin", "DELETE", "/api/nutrition/foods/food-0002", ""); w.Code != 404 {
		t.Errorf("deleting what is not there: %d", w.Code)
	}
	// Correcting a food does not rewrite what was eaten.
	do("tok-member", "PUT", "/api/nutrition/foods/food-0001", strings.Replace(bar, "180", "200", 1))
	d := readDay(t, do("tok-admin", "GET", "/api/nutrition/diary?date="+day, ""))
	if got := d.Total.Facts["energy"]; got < 179.9 || got > 180.1 {
		t.Errorf("%v kcal, want 180", got)
	}
	if w := do("tok-member", "DELETE", "/api/nutrition/foods/food-0001", ""); w.Code != 204 {
		t.Fatalf("delete: %d", w.Code)
	}
	if w := do("tok-member", "GET", "/api/nutrition/foods?q=acme+oat", ""); strings.Contains(w.Body.String(), "food:2:") {
		t.Error("a deleted food is still found")
	}
	if w := log("entry-0002"); w.Code != 200 {
		t.Errorf("a phone that logged the food before it was deleted is refused: %d", w.Code)
	}
}

func TestTargetsFollowTheDaysTraining(t *testing.T) {
	do, s := diaryFixture(t)
	do("tok-member", "PUT", "/api/nutrition/profile", strings.ReplaceAll(profile, "%SHARED", "false"))
	today := s.Now().Format("2006-01-02")
	path := "/api/nutrition/diary?date=" + today
	rest := readDay(t, do("tok-member", "GET", path, "")).Target
	s.SetSessions(2, []internal.PlannedSession{
		{ID: 1, UserID: 2, Date: today, Sport: "run", Intensity: "easy", DurationMin: 60, Status: "planned"},
		{ID: 2, UserID: 2, Date: today, Sport: "run", Intensity: "easy", DurationMin: 60, Status: "missed"},
	})
	run := readDay(t, do("tok-member", "GET", path, "")).Target
	if rest == nil || run == nil || rest.Training != 0 || run.Training < 400 || run.Training > 600 {
		t.Errorf("rest %+v\nrun %+v", rest, run)
	}
}

// cooked is a planner with one dinner, and a switch to turn it off.
type cooked struct{ down bool }

func (c *cooked) PlannedMeals(context.Context, string) ([]internal.PlannedMeal, error) {
	if c.down {
		return nil, errors.New("down")
	}
	return []internal.PlannedMeal{{ID: 7, Date: day, Type: "dinner", Name: "Rice and paste", Servings: 2, Ingredients: []nutrition.Ingredient{
		{Text: "200 g brown rice", Food: "brown rice", Kind: "g", N: 200},
		{Text: "2 tbsp red curry paste", Food: "red curry paste", Kind: "ml", N: 30},
	}}}, nil
}

func (c *cooked) Recipes(ctx context.Context) ([]internal.Recipe, error) {
	r, err := c.Recipe(ctx, "rice-and-paste")
	r.Ingredients = nil
	return []internal.Recipe{r, {ID: "banana-bread", Name: "Banana bread", Tags: []string{"Snack"}}}, err
}

func (c *cooked) Recipe(ctx context.Context, id string) (internal.Recipe, error) {
	m, err := c.PlannedMeals(ctx, "")
	if err != nil {
		return internal.Recipe{}, err
	}
	if id != "rice-and-paste" {
		return internal.Recipe{}, internal.ErrNotFound
	}
	return internal.Recipe{ID: id, Name: m[0].Name, Tags: []string{"Dinner"}, Servings: m[0].Servings, Ingredients: m[0].Ingredients}, nil
}

func TestAPlannedMealCountsOnceItIsConfirmed(t *testing.T) {
	a, s := accessFixture(t)
	source := &cooked{}
	a.Nutrition, a.Meals = &Nutrition{DB: s.conn}, source
	h := a.Routes()
	do := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set(internal.CSRFHeader, internal.CSRFValue)
		r.AddCookie(&http.Cookie{Name: "wt_session", Value: "tok-member"})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	type card struct {
		Entry   string
		Skipped bool
		Facts   nutrition.Facts
		Partial []string
		Lines   []nutrition.Line
	}
	waiting := func() card {
		t.Helper()
		var got struct{ Meals []card }
		w := do("GET", "/api/nutrition/planned?date="+day, "")
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || len(got.Meals) != 1 {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		return got.Meals[0]
	}
	total := func() nutrition.Total {
		return readDay(t, do("GET", "/api/nutrition/diary?date="+day, "")).Total
	}
	save := func(rev, more string) *httptest.ResponseRecorder {
		return do("PUT", "/api/nutrition/diary/entry-0001", `{"rev":`+rev+`,"date":"`+day+`","meal":"dinner","food":"meal:`+day+`:7","name":"Rice and paste",`+more+`}`)
	}

	c := waiting()
	if c.Entry != "" || c.Lines[1].State != "missing" || len(c.Partial) == 0 || total().Facts["energy"] != 0 {
		t.Fatalf("before anything is confirmed: %+v", c)
	}
	source.down = true
	if w := save("1", `"amount":1.5`); w.Code < 500 {
		t.Errorf("with the planner down the phone must keep it and try again: %d", w.Code)
	}
	if w := do("GET", "/api/nutrition/planned?date="+day, ""); w.Code != 200 {
		t.Errorf("the page fails with the planner down: %d", w.Code)
	}
	source.down = false
	if w := save("1", `"amount":1.5`); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	got := total()
	if want := 1.5 * c.Facts["energy"]; got.Facts["energy"] < want-1 || got.Facts["energy"] > want+1 || got.Unknown["energy"] != 1 {
		t.Errorf("%v kcal, want %v, and to be told some is not known: %v", got.Facts["energy"], want, got.Unknown["energy"])
	}
	if waiting().Entry != "entry-0001" {
		t.Error("it is still waiting")
	}

	// Saying what the paste is helps the next meal, and this one when asked.
	do("PUT", "/api/nutrition/foods/paste-0001", `{"name":"Curry paste","grams":100,"facts":{"energy":100}}`)
	if w := do("PUT", "/api/nutrition/matches", `{"key":"red curry paste","food":"food:2:paste-0001","grams":{"ml":1}}`); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if now := waiting(); now.Lines[1].State != "sure" || now.Facts["energy"] < c.Facts["energy"]+14 {
		t.Errorf("%+v", now)
	}
	save("2", `"amount":1.5`)
	if total().Facts["energy"] != got.Facts["energy"] {
		t.Error("what was eaten changed by itself")
	}
	save("3", `"amount":1.5,"refresh":true`)
	if total().Facts["energy"] < got.Facts["energy"]+20 {
		t.Error("asking for the corrected figures did nothing")
	}

	if w := save("4", `"skipped":true`); w.Code != 200 {
		t.Fatalf("skip: %d %s", w.Code, w.Body)
	}
	if c := waiting(); !c.Skipped || total().Facts["energy"] != 0 {
		t.Errorf("skipped: %+v, %v kcal", c, total().Facts["energy"])
	}
}

func TestAnAverageIsOfTheDaysWithFoodAndRecentFoodsRememberTheAmount(t *testing.T) {
	a, s := accessFixture(t)
	a.Nutrition = &Nutrition{DB: s.conn}
	h := a.Routes()
	do := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set(internal.CSRFHeader, internal.CSRFValue)
		r.AddCookie(&http.Cookie{Name: "wt_session", Value: "tok-member"})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	today := s.Now()
	for i, kcal := range []string{"100", "300"} { // today, and two days ago
		date := today.AddDate(0, 0, -2*i).Format("2006-01-02")
		if w := do("PUT", "/api/nutrition/diary/quick-000"+kcal, `{"rev":1,"date":"`+date+`","meal":"lunch","food":"quick","name":"Lunch","amount":1,"grams":100,"per_100g":{"energy":`+kcal+`}}`); w.Code != 200 {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
	}
	do("PUT", "/api/nutrition/foods/bar-00001", `{"name":"Bar","serving":"1 bar","grams":50,"facts":{"energy":200}}`)
	do("PUT", "/api/nutrition/diary/entry-bar", `{"rev":1,"date":"`+today.Format("2006-01-02")+`","meal":"snack","food":"food:2:bar-00001","name":"Bar","amount":2,"measure":"1 bar","grams":100}`)
	var week struct {
		Days  int
		Total nutrition.Total
	}
	_ = json.Unmarshal(do("GET", "/api/nutrition/week?date="+today.Format("2006-01-02"), "").Body.Bytes(), &week)
	if week.Days != 2 || math.Abs(week.Total.Facts["energy"]-400) > 0.01 { // (100 + 400 + 300) / 2
		t.Errorf("%+v", week)
	}
	var recent struct{ Foods []internal.FoodHit }
	_ = json.Unmarshal(do("GET", "/api/nutrition/foods?q=", "").Body.Bytes(), &recent)
	if len(recent.Foods) != 1 || recent.Foods[0].Name != "Bar" || recent.Foods[0].Last.Amount != 2 || len(recent.Foods[0].Portions) != 1 {
		t.Errorf("%+v", recent.Foods)
	}
}

func TestCarbohydrateTakesUpWhatOwnTargetsLeave(t *testing.T) {
	a, s := accessFixture(t)
	a.Nutrition = &Nutrition{DB: s.conn}
	h := a.Routes()
	do := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set(internal.CSRFHeader, internal.CSRFValue)
		r.AddCookie(&http.Cookie{Name: "wt_session", Value: "tok-member"})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	if w := do("PUT", "/api/nutrition/profile", `{"sex":"female","birth_day":"1990-01-01","height_cm":170,"weight_kg":65,"daily":"sitting","own":{"energy":2500}}`); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	var got struct{ Target internal.NutritionTarget }
	_ = json.Unmarshal(do("GET", "/api/nutrition/diary?date="+day, "").Body.Bytes(), &got)
	x := got.Target
	if sum := 4*x.Protein + 4*x.Carbs + 9*x.Fat; x.Energy != 2500 || math.Abs(sum-2500) > 10 {
		t.Errorf("%v kcal, parts add up to %v", x.Energy, sum)
	}
}

func TestDrinksFromTheFluidLogCountInTheDay(t *testing.T) {
	a, s := accessFixture(t)
	a.Nutrition = &Nutrition{DB: s.conn}
	h := a.Routes()
	do := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set(internal.CSRFHeader, internal.CSRFValue)
		r.Header.Set("Content-Type", "application/json")
		r.AddCookie(&http.Cookie{Name: "wt_session", Value: "tok-member"})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	for _, body := range []string{`{"kind":"water","volume_ml":500}`, `{"kind":"caffeine","volume_ml":240,"caffeine_mg":95}`} {
		if w := do("POST", "/api/fluid/manual", body); w.Code >= 300 {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
	}
	got := readDay(t, do("GET", "/api/nutrition/diary?date="+s.Now().Format("2006-01-02"), "")).Total.Facts
	if got["water"] != 740 || got["caffeine"] != 95 {
		t.Errorf("water %v, caffeine %v; want 740 and 95", got["water"], got["caffeine"])
	}
}

func TestADeletedDrinkLeavesTheDiaryToo(t *testing.T) {
	do, s := diaryFixture(t)
	f, ok := s.SaveFluidIntake(internal.FluidIntake{UserID: 2, SessionID: "mistake", Kind: "water", Source: "manual",
		VolumeML: 250, EndedAt: day + "T10:00:00Z", LocalDate: day, ClockSynced: true})
	if !ok {
		t.Fatal("not saved")
	}
	// Garmin's total was read while it still held the drink.
	s.SaveGarminHydration(2, day, 750, day+"T11:00:00Z")
	if err := s.DeleteDrink(2, f.ID, 250); err != nil {
		t.Fatal(err)
	}
	got := readDay(t, do("tok-member", "GET", "/api/nutrition/diary?date="+day, ""))
	if w := got.Total.Facts["water"]; math.Abs(w-500) > 0.5 {
		t.Errorf("water after deleting 250 of 750 ml: %v", w)
	}
}

func TestTheTrendHoldsWhatWasEatenAgainstTheGoalAndWhatWasBurned(t *testing.T) {
	do, s := diaryFixture(t)
	do("tok-member", "PUT", "/api/nutrition/profile", strings.ReplaceAll(profile, "%SHARED", "false"))
	if w := do("tok-member", "PUT", "/api/nutrition/diary/entry-0001",
		`{"rev":1,"date":"2026-10-05","meal":"lunch","food":"quick","name":"Soup","amount":1,"grams":100,"per_100g":{"energy":1500,"protein":50,"fat":20}}`); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	s.SetMetrics(2, []internal.DailyMetric{{UserID: 2, Date: day, TotalKcal: 2100, ActiveKcal: 700}})
	if m := s.Metrics(2); len(m) != 1 || m[0].TotalKcal != 2100 || m[0].ActiveKcal != 700 {
		t.Fatalf("stored: %+v", m)
	}
	w := do("tok-member", "GET", "/api/nutrition/trend?days=7&date=2026-10-07", "")
	var got struct {
		From    string
		Days    []internal.IntakeDay
		Counted int
		Average internal.IntakeDay
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if got.From != "2026-10-01" || len(got.Days) != 7 {
		t.Fatalf("%s, %d days", got.From, len(got.Days))
	}
	if d := got.Days[4]; !d.Logged || d.BurnedFrom != "garmin" || *d.Burned.Diff != -600 || d.Macros[0].G.Eaten != 50 || d.Macros[2].G.Eaten != 20 {
		t.Errorf("%+v", d)
	}
	// Days nobody logged are not days of eating nothing.
	if got.Days[3].Logged || got.Counted != 1 || got.Average.Energy.Eaten != 1500 {
		t.Errorf("counted %d, average %+v", got.Counted, got.Average)
	}
	if w := do("tok-admin", "GET", "/api/nutrition/trend?days=7&date=2026-10-07&user=2", ""); w.Code != 403 {
		t.Errorf("an admin read a private trend: %d", w.Code)
	}
	if w := do("tok-member", "GET", "/api/nutrition/trend?days=9&date=2026-10-07", ""); w.Code != 400 {
		t.Errorf("9 days: %d", w.Code)
	}
}
