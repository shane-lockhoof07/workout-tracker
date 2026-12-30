package db

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"workout-tracker/internal"
	"workout-tracker/internal/auth"
)

func TestAPhoneLogsDrinksWithItsTokenAlone(t *testing.T) {
	a, s := accessFixture(t)
	a.Drinks = &Drinks{DB: s.conn}
	tok := internal.DeviceTokenPrefix + "phone-token-for-the-test"
	if _, err := a.Auth.Store.CreateDevice(t.Context(), 2, "Phone", auth.HashToken(tok)); err != nil {
		t.Fatal(err)
	}
	if err := a.Drinks.SaveDrinkStrengths(2, internal.DrinkStrengths{DripMgPerCup: 100, EspressoMgPerShot: 75}); err != nil {
		t.Fatal(err)
	}
	if d, err := a.Drinks.DrinkStrengths(1); err != nil || d != internal.DefaultDrinkStrengths {
		t.Errorf("someone else's strengths changed: %+v %v", d, err)
	}
	post := func(path, token, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set(internal.CSRFHeader, internal.CSRFValue)
		w := httptest.NewRecorder()
		a.Routes().ServeHTTP(w, r)
		return w
	}
	at := s.Now().Add(-time.Minute).Truncate(time.Second)
	line := at.Format(time.RFC3339) + " | "
	body := line + "Espresso double\n" + line + "Water 16 oz"
	for range 2 {
		if w := post("/api/drinks", tok, body); w.Code != 200 || !strings.Contains(w.Body.String(), "Logged") {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
	}
	if w := post("/api/drinks?user=1", "wtd_other", body); w.Code != 401 {
		t.Errorf("an unknown token: %d", w.Code)
	}
	// The token is good for drinks and nothing else.
	if w := post("/api/fluid/manual", tok, `{"kind":"water","volume_ml":250}`); w.Code != 401 {
		t.Errorf("the token opened another route: %d", w.Code)
	}
	since := at.AddDate(0, 0, -2).Format("2006-01-02")
	if rows := s.FluidIntake(1, since); len(rows) != 0 {
		t.Errorf("logged for someone else: %+v", rows)
	}
	rows := s.FluidIntake(2, since)
	if len(rows) != 2 {
		t.Fatalf("rows: %+v", rows)
	}
	for _, f := range rows {
		if f.Label == "Espresso double" && f.CaffeineMG != 150 {
			t.Errorf("caffeine %v, want this person's 150", f.CaffeineMG)
		}
	}

	// The time must survive with its zone: Garmin files a drink by local day.
	p := s.PendingGarminPush(2)
	if len(p) != 1 || p[0].GarminBeforeML != nil {
		t.Fatalf("pending: %+v", p)
	}
	if got, err := time.Parse(time.RFC3339, p[0].EndedAt); err != nil || !got.Equal(at) {
		t.Errorf("time %q, want %v (%v)", p[0].EndedAt, at, err)
	}
	if err := s.SetGarminBefore(p[0].ID, 700); err != nil {
		t.Fatal(err)
	}
	if p = s.PendingGarminPush(2); p[0].GarminBeforeML == nil || *p[0].GarminBeforeML != 700 {
		t.Errorf("the total before sending was not kept: %+v", p[0])
	}
}

func TestADeletedDrinkCannotBeLoggedAgain(t *testing.T) {
	_, s := accessFixture(t)
	drink := func(uid int, session string) internal.FluidIntake {
		return internal.FluidIntake{UserID: uid, SessionID: session, Kind: "water", Source: "manual",
			VolumeML: 250, EndedAt: "2026-12-01T20:00:00Z", LocalDate: "2026-12-01", ClockSynced: true}
	}
	f, ok := s.SaveFluidIntake(drink(1, "one"))
	if !ok {
		t.Fatal("not saved")
	}
	if err := s.DeleteDrink(2, f.ID, 250); err != internal.ErrNotFound {
		t.Errorf("someone else's drink: %v", err)
	}
	if err := s.DeleteDrink(1, f.ID, 250); err != nil {
		t.Fatal(err)
	}
	if _, again := s.SaveFluidIntake(drink(1, "one")); again || !s.DrinkDeleted(1, "one") {
		t.Error("a deleted drink came back")
	}
	if len(s.FluidIntake(1, "2026-12-01")) != 0 || len(s.PendingGarminPush(1)) != 0 {
		t.Error("a deleted drink still counts")
	}
	if err := s.SetRemovalBefore(1, "one", 900); err != nil {
		t.Fatal(err)
	}
	r := s.DrinkRemovals(1, "2026-12-01")
	if len(r) != 1 || r[0].VolumeML != 250 || r[0].RemovedAt != "" || r[0].BeforeML == nil || *r[0].BeforeML != 900 {
		t.Fatalf("removals: %+v", r)
	}
	s.MarkRemoved(1, "one", "2026-12-01T21:00:00Z")
	if r = s.DrinkRemovals(1, "2026-12-01"); r[0].RemovedAt == "" {
		t.Error("not marked as removed")
	}
	if len(s.DrinkRemovals(2, "2026-12-01")) != 0 {
		t.Error("someone else sees the removal")
	}
}

func TestEachPersonHasTheirOwnFluidUnit(t *testing.T) {
	_, s := accessFixture(t)
	d := &Drinks{DB: s.conn}
	for _, unit := range []string{"ml", "oz"} {
		if err := d.SaveFluidUnit(1, unit); err != nil {
			t.Fatal(err)
		}
	}
	if u, err := d.FluidUnit(1); err != nil || u != "oz" {
		t.Errorf("chosen: %q %v", u, err)
	}
	if u, err := d.FluidUnit(2); err != nil || u != "ml" {
		t.Errorf("someone who never chose: %q %v", u, err)
	}
}
