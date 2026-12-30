package internal

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestDrinksAreReadByName(t *testing.T) {
	s := DefaultDrinkStrengths
	for name, want := range map[string]namedDrink{
		"Water 16 oz":          {"water", "Water 16 oz", 473.176, 0},
		"water 500ml":          {"water", "Water 500 ml", 500, 0},
		"Drip coffee":          {"caffeine", "Drip coffee 1 cup", 236.588, 95},
		"Drip coffee 0.5 cup":  {"caffeine", "Drip coffee 0.5 cup", 118.294, 47.5},
		"Drip coffee 1.5 cups": {"caffeine", "Drip coffee 1.5 cups", 354.882, 142.5},
		"Espresso single":      {"caffeine", "Espresso single", 29.5735, 63},
		" espresso  DOUBLE ":   {"caffeine", "Espresso double", 59.147, 126},
	} {
		got, err := parseDrink(name, s)
		if err != nil {
			t.Errorf("%q: %v", name, err)
			continue
		}
		got.VolumeML, want.VolumeML = round1(got.VolumeML), round1(want.VolumeML)
		if got != want {
			t.Errorf("%q = %+v, want %+v", name, got, want)
		}
	}
	for _, name := range []string{"", "Juice", "Water", "Water 0 oz", "Water 900 oz", "Drip coffee 0.3 cups", "Drip coffee 0 cups", "Espresso triple"} {
		if d, err := parseDrink(name, s); err == nil {
			t.Errorf("%q was read as %+v", name, d)
		}
	}
}

// failingStore loses every write, as a database that is down does.
type failingStore struct{ *fluidStore }

func (failingStore) SaveFluidIntake(f FluidIntake) (FluidIntake, bool) { return f, false }

func postDrinks(a *API, body, token string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", "/api/drinks", strings.NewReader(body))
	r = r.WithContext(context.WithValue(r.Context(), ipKey, "10.0.0.1"))
	r.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	a.phoneDrinks(w, r)
	return w
}

func TestAPhoneCanSendTheSameDrinksTwice(t *testing.T) {
	a, st := coasterAPI(t)
	at := func(h int) string { return st.now.Add(-time.Duration(h) * time.Hour).Format(time.RFC3339) }
	queue := at(2) + " | Drip coffee 1.5 cups\r\n" + at(1) + " | Water 16 oz\n"
	w := postDrinks(a, queue, testDeviceToken)
	if w.Code != 200 || !strings.HasPrefix(w.Body.String(), "Logged Drip coffee 1.5 cups, Water 16 oz. Today: 16 oz water, 142 mg") &&
		!strings.HasPrefix(w.Body.String(), "Logged Drip coffee 1.5 cups, Water 16 oz. Today: 16 oz water, 143 mg") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	// The answer was lost, so the phone sends both again with a new one.
	w = postDrinks(a, queue+at(0)+" | Espresso double\n", testDeviceToken)
	if w.Code != 200 || len(st.saved) != 3 {
		t.Fatalf("%d %s, %d rows", w.Code, w.Body, len(st.saved))
	}
	if w = postDrinks(a, queue, testDeviceToken); w.Code != 200 || !strings.Contains(w.Body.String(), "Logged") {
		t.Errorf("a repeat must let the phone clear its list: %d %s", w.Code, w.Body)
	}
	if d := st.saved[1]; d.UserID != 1 || d.Label != "Water 16 oz" || d.Source != "manual" || !d.ClockSynced {
		t.Errorf("stored %+v", d)
	}
}

// The phone forgets its drinks when the answer says "Logged".
func TestAFailureNeverTellsThePhoneToForget(t *testing.T) {
	a, st := coasterAPI(t)
	good := st.now.Format(time.RFC3339) + " | Water 16 oz"
	check := func(what string, w *httptest.ResponseRecorder, code int) {
		t.Helper()
		if w.Code != code || strings.Contains(w.Body.String(), "Logged") {
			t.Errorf("%s: %d %s", what, w.Code, w.Body)
		}
	}
	check("wrong token", postDrinks(a, good, "wtd_wrong"), 401)
	check("nothing", postDrinks(a, "\n", testDeviceToken), 400)
	check("no time of day", postDrinks(a, "2026-09-22 | Water 16 oz", testDeviceToken), 400)
	check("the future", postDrinks(a, "2027-09-22T08:00:00Z | Water 16 oz", testDeviceToken), 400)
	check("too long", postDrinks(a, strings.Repeat(good+"\n", 3000), testDeviceToken), 400)
	if len(st.saved) != 0 {
		t.Errorf("stored %+v", st.saved)
	}
	a.S = failingStore{st}
	check("a failed write", postDrinks(a, good, testDeviceToken), 500)
}

func TestABadLineDoesNotHoldUpTheOthers(t *testing.T) {
	a, st := coasterAPI(t)
	now := st.now.Format(time.RFC3339)
	w := postDrinks(a, now+" | Juice\n"+now+" | Water 8 oz\n", testDeviceToken)
	if w.Code != 200 || len(st.saved) != 1 || !strings.Contains(w.Body.String(), `Not saved: "Juice"`) {
		t.Errorf("%d %s, %d rows", w.Code, w.Body, len(st.saved))
	}
}

func TestStrengthsChangeLaterCoffees(t *testing.T) {
	a, st := coasterAPI(t)
	a.Drinks = &MemDrinks{}
	put := func(body string) int {
		w := httptest.NewRecorder()
		a.saveDrinkStrengths(w, WithUser(httptest.NewRequest("PUT", "/api/fluid/strengths", strings.NewReader(body)), 1))
		return w.Code
	}
	if c := put(`{"drip_mg_per_cup":0,"espresso_mg_per_shot":63}`); c != 400 {
		t.Errorf("zero strength: %d", c)
	}
	if c := put(`{"drip_mg_per_cup":155,"espresso_mg_per_shot":75}`); c != 200 {
		t.Fatalf("save: %d", c)
	}
	postDrinks(a, st.now.Format(time.RFC3339)+" | Drip coffee 2 cups", testDeviceToken)
	if len(st.saved) != 1 || st.saved[0].CaffeineMG != 310 {
		t.Errorf("stored %+v", st.saved)
	}
}

func TestTheFluidUnitChangesOnlyHowFluidsAreShown(t *testing.T) {
	a, st := coasterAPI(t)
	a.Drinks = &MemDrinks{}
	postDrinks(a, st.now.Format(time.RFC3339)+" | Water 16 oz", testDeviceToken)
	page := func() string {
		w := httptest.NewRecorder()
		a.fluidIntake(w, WithUser(httptest.NewRequest("GET", "/api/fluid", nil), 1))
		return w.Body.String()
	}
	put := func(body string) int {
		w := httptest.NewRecorder()
		a.saveFluidUnit(w, WithUser(httptest.NewRequest("PUT", "/api/fluid/unit", strings.NewReader(body)), 1))
		return w.Code
	}
	before := page()
	if !strings.Contains(before, `"unit":"ml"`) {
		t.Errorf("before choosing: %s", before)
	}
	if c := put(`{"unit":"gallons"}`); c != 400 {
		t.Errorf("an unknown unit: %d", c)
	}
	if c := put(`{"unit":"oz"}`); c != 200 {
		t.Fatalf("save: %d", c)
	}
	if got := page(); got != strings.Replace(before, `"unit":"ml"`, `"unit":"oz"`, 1) {
		t.Errorf("more than the unit changed:\n%s\n%s", before, got)
	}
}
