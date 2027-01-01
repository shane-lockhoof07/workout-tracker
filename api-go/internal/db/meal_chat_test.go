package db

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"workout-tracker/internal"
)

type adjusted struct {
	Name   string
	Amount float64
	Items  []internal.MealItem
	Said   string
	Chat   bool
}

func TestAMealEatenDifferentlyIsReadThenSavedForThatEntryOnly(t *testing.T) {
	a, s := accessFixture(t)
	source := &cooked{}
	a.Nutrition, a.Meals = &Nutrition{DB: s.conn}, source
	var asked internal.MealRequest
	down := false
	planner := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Brief internal.MealRequest }
		_ = json.NewDecoder(r.Body).Decode(&in)
		if down || r.URL.Path != "/meal" {
			w.WriteHeader(503)
			return
		}
		asked = in.Brief
		_, _ = w.Write([]byte(`{"changes":[{"action":"remove","line":2,"food":"","quantity":0,"unit":"piece"},
			{"action":"add","line":0,"food":"avocado","quantity":50,"unit":"g"}],"portion":1,"question":""}`))
	}))
	defer planner.Close()
	a.Planner = internal.NewPlannerClient(planner.URL)
	h := a.Routes()
	do := func(tok, method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set(internal.CSRFHeader, internal.CSRFValue)
		r.AddCookie(&http.Cookie{Name: "wt_session", Value: tok})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	const ref = "meal:" + day + ":7"
	total := func() dayAnswer { return readDay(t, do("tok-member", "GET", "/api/nutrition/diary?date="+day, "")) }

	start := ok[adjusted](t, do("tok-member", "POST", "/api/nutrition/adjust", `{"food":"`+ref+`","amount":1}`))
	if start.Name != "Rice and paste" || len(start.Items) != 2 || !near(start.Items[0].Grams, 100) || start.Items[1].State != "missing" || !start.Chat || asked.Message != "" {
		t.Fatalf("to start from: %+v", start)
	}
	items, _ := json.Marshal(start.Items)
	got := ok[adjusted](t, do("tok-member", "POST", "/api/nutrition/adjust", `{"food":"`+ref+`","name":"Rice and paste","amount":1,"items":`+string(items)+`,"message":"no paste, half an avocado"}`))
	if asked.Message != "no paste, half an avocado" || len(asked.Lines) != 2 || asked.Lines[0].Amount != "100 g" || asked.Meal != "Rice and paste" {
		t.Errorf("the model was asked %+v", asked)
	}
	if len(got.Items) != 2 || got.Items[1].Name != "avocado" || got.Items[1].Grams != 50 || total().Total.Facts["energy"] != 0 {
		t.Fatalf("shown, and not saved: %+v", got)
	}
	down = true
	if w := do("tok-member", "POST", "/api/nutrition/adjust", `{"food":"`+ref+`","amount":1,"message":"no rice"}`); w.Code != 502 || !strings.Contains(w.Body.String(), "by hand") {
		t.Errorf("with the model down: %d %s", w.Code, w.Body)
	}

	// Saving needs neither the model nor the planner, and takes no figure from the phone.
	source.down = true
	for i := range got.Items {
		got.Items[i].Per100g = map[string]float64{"energy": 9999}
	}
	items, _ = json.Marshal(got.Items)
	save := func(rev, more string) *httptest.ResponseRecorder {
		return do("tok-member", "PUT", "/api/nutrition/diary/entry-0001", `{"rev":`+rev+`,"date":"`+day+`","meal":"dinner","food":"`+ref+`","name":"Rice and paste",`+more+`}`)
	}
	e := ok[internal.DiaryEntry](t, save("1", `"amount":1,"adjusted":true,"items":`+string(items)))
	one := total().Total
	if len(e.Items) != 2 || e.Adjusted || !near(e.Grams, 150) || one.Facts["energy"] < 400 || one.Facts["energy"] > 480 || one.Unknown["energy"] != 0 {
		t.Fatalf("%v kcal, %+v", one.Facts["energy"], e)
	}
	// Another number of servings later: the same meal, more of it.
	e = ok[internal.DiaryEntry](t, save("2", `"amount":2`))
	if two := total().Total; !near(two.Facts["energy"], 2*one.Facts["energy"]) || len(e.Items) != 2 || !near(e.Items[1].Grams, 100) {
		t.Errorf("%v kcal, %+v", two.Facts["energy"], e.Items)
	}
	source.down = false
	e = ok[internal.DiaryEntry](t, save("3", `"amount":1,"refresh":true`))
	if again := total().Total; !near(again.Facts["energy"], one.Facts["energy"]) || len(e.Items) != 2 {
		t.Errorf("a correction undid what was changed: %v kcal", again.Facts["energy"])
	}
	// The recipe is what it was.
	if fresh := ok[adjusted](t, do("tok-member", "POST", "/api/nutrition/adjust", `{"food":"`+ref+`","amount":1}`)); len(fresh.Items) != 2 || fresh.Items[1].State != "missing" {
		t.Errorf("%+v", fresh.Items)
	}
}

func TestAnAdjustedMealThatMakesNoSenseIsRefused(t *testing.T) {
	do, _ := mealFixture(t)
	for body, want := range map[string]string{
		`"food":"usda:171287","amount":1,"grams":5,"adjusted":true,"items":[{"food":"usda:171287","name":"x","amount":1,"grams":1}]`:    "adjusted",
		`"food":"recipe:rice-and-paste","amount":1,"adjusted":true,"items":[]`:                                                          "items",
		`"food":"recipe:rice-and-paste","amount":1,"adjusted":true,"items":[{"food":"","name":"Paste","state":"missing"}]`:              "none of these",
		`"food":"recipe:rice-and-paste","amount":1,"adjusted":true,"items":[{"food":"usda:171287","name":"Egg","amount":1,"grams":-5}]`: "Egg",
		`"food":"recipe:rice-and-paste","amount":1,"adjusted":true,"items":[{"food":"usda:1","name":"Nothing","amount":1,"grams":5}]`:   "Nothing",
		`"food":"recipe:rice-and-paste","amount":1,"adjusted":true,"items":[{"food":"meal:x:1","name":"Itself","amount":1,"grams":5}]`:  "Itself",
	} {
		w := do("tok-member", "PUT", "/api/nutrition/diary/entry-0001", `{"rev":1,"date":"`+day+`","meal":"dinner","name":"x",`+body+`}`)
		if w.Code != 400 || !strings.Contains(w.Body.String(), want) {
			t.Errorf("%s: %d %s", body, w.Code, w.Body)
		}
	}
}

func TestAPrivateDiaryIsNotInTheCallLog(t *testing.T) {
	a, s := accessFixture(t)
	calls := &Calls{DB: s.conn}
	a.Nutrition, a.Calls = &Nutrition{DB: s.conn}, calls
	log := func() internal.ModelCall {
		t.Helper()
		a.RecordCalls([]internal.ModelCall{{UserID: 2, Route: "meal", Status: internal.CallOK, Prompt: "two tortillas", Response: "{}", LatencyMs: 9}})
		all, err := calls.Calls(context.Background(), internal.CallFilter{UserID: 2, Route: "meal", Limit: 1})
		if err != nil || len(all) != 1 {
			t.Fatalf("%v %v", all, err)
		}
		c, _, err := calls.Call(context.Background(), all[0].ID)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	if c := log(); c.Prompt != "" || c.Response != "" || c.LatencyMs != 9 {
		t.Errorf("an admin could read it: %+v", c)
	}
	p := internal.NutritionProfile{Shared: true, Sex: "male", BirthDay: "1990-01-01", HeightCm: 180, WeightKg: 80, Daily: "sitting"}
	if err := a.Nutrition.SaveNutritionProfile(2, p); err != nil {
		t.Fatal(err)
	}
	if c := log(); c.Prompt == "" {
		t.Error("a shared diary's calls are kept in full, to look into a bad answer")
	}
}
