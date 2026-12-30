package internal

import (
	"context"

	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"workout-tracker/internal/auth"
)

// The coaster retries from an NVS queue and cannot tell "never arrived" from
// "reply lost", so the same session is posted more than once. Everything here
// is about that: a duplicate must be a no-op that still reads as success, or
// the device queues it forever and the day's total doubles.

// fluidStore is the smallest store the intake handler needs.
func (f *fluidStore) Users() []User { return []User{{ID: 1, Username: "jordan"}} }

// unusedStore puts the rest of Store one level down, so that what fluidStore
// embeds beside it wins.
type unusedStore struct{ Store }

type fluidStore struct {
	unusedStore
	now    time.Time
	saved  []FluidIntake
	garmin map[string]GarminHydrationDay
	MemDeletedDrinks
}

func (f *fluidStore) Now() time.Time { return f.now }

func (f *fluidStore) SaveFluidIntake(in FluidIntake) (FluidIntake, bool) {
	for _, e := range f.saved {
		if e.SessionID == in.SessionID {
			return e, false
		}
	}
	if f.DrinkDeleted(in.UserID, in.SessionID) {
		return in, false
	}
	in.ID = int64(len(f.saved) + 1)
	f.saved = append(f.saved, in)
	return in, true
}

func (f *fluidStore) FluidIntake(uid int, since string) []FluidIntake {
	out := []FluidIntake{}
	for _, e := range f.saved {
		if e.UserID == uid && e.LocalDate >= since {
			out = append(out, e)
		}
	}
	return out
}

func (f *fluidStore) PendingGarminPush(uid int) []FluidIntake {
	out := []FluidIntake{}
	for _, e := range f.saved {
		if e.UserID == uid && e.Kind == "water" && e.ClockSynced &&
			e.GarminPushedAt == "" {
			out = append(out, e)
		}
	}
	return out
}

func (f *fluidStore) MarkGarminPushed(id int64, at string) {
	for i := range f.saved {
		if f.saved[i].ID == id {
			f.saved[i].GarminPushedAt = at
		}
	}
}

func (f *fluidStore) DeleteDrink(uid int, id int64, garminML float64) error {
	for i, e := range f.saved {
		if e.UserID == uid && e.ID == id {
			f.Remember(e, garminML)
			f.saved = append(f.saved[:i:i], f.saved[i+1:]...)
			return nil
		}
	}
	return ErrNotFound
}

func (f *fluidStore) SetGarminBefore(id int64, ml float64) error {
	for i := range f.saved {
		if f.saved[i].ID == id {
			f.saved[i].GarminBeforeML = &ml
		}
	}
	return nil
}

func (f *fluidStore) SaveGarminHydration(uid int, date string, ml float64, at string) {
	if f.garmin == nil {
		f.garmin = map[string]GarminHydrationDay{}
	}
	f.garmin[date] = GarminHydrationDay{Date: date, TotalML: ml, SyncedAt: at}
}

func (f *fluidStore) GarminHydration(uid int, since string) map[string]GarminHydrationDay {
	out := map[string]GarminHydrationDay{}
	for d, v := range f.garmin {
		if d >= since {
			out[d] = v
		}
	}
	return out
}

func postIntake(t *testing.T, a *API, body map[string]any, token string) *httptest.ResponseRecorder {
	t.Helper()
	b, _ := json.Marshal(body)
	r := httptest.NewRequest("POST", "/api/intake", bytes.NewReader(b))
	r.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	a.IntakeHandler().ServeHTTP(w, r)
	return w
}

// deviceAuth knows one device token, owned by user 1.
type deviceAuth struct {
	AuthStore
	token string
}

func (d deviceAuth) DeviceByToken(_ context.Context, h string) (int, int, error) {
	if h == auth.HashToken(d.token) {
		return 1, 7, nil
	}
	return 0, 0, ErrNotFound
}
func (d deviceAuth) TouchDevice(context.Context, int, time.Time) error { return nil }

const testDeviceToken = "wtd_test-device-token-0000000000"

func coasterAPI(t *testing.T) (*API, *fluidStore) {
	t.Helper()
	st := &fluidStore{now: time.Date(2026, 9, 22, 9, 0, 0, 0, time.Local)}
	return &API{S: st, Auth: &AuthConfig{Store: deviceAuth{token: testDeviceToken}}}, st
}

func waterBody(session string) map[string]any {
	return map[string]any{
		"session_id":   session,
		"user_id":      1,
		"kind":         "water",
		"total_ml":     250.0,
		"total_grams":  250.0,
		"clock_synced": true,
		"ended_at":     "2026-09-22T08:30:00Z",
		"sips":         []float64{120, 130},
	}
}

func TestCoasterRetryDoesNotDoubleCount(t *testing.T) {
	a, st := coasterAPI(t)

	if code := postIntake(t, a, waterBody("S1"), testDeviceToken).Code; code != 201 {
		t.Fatalf("first POST should create the row, got %d", code)
	}
	// The device never saw the reply and sends it again.
	w := postIntake(t, a, waterBody("S1"), testDeviceToken)
	if w.Code != 200 {
		t.Errorf("a retry must read as success or the device queues it forever, got %d", w.Code)
	}

	var resp map[string]any
	json.Unmarshal(w.Body.Bytes(), &resp)
	if resp["duplicate"] != true {
		t.Errorf("the retry should be reported as a duplicate, got %v", resp)
	}
	if len(st.saved) != 1 {
		t.Errorf("the same session stored %d times — the day's total is now wrong", len(st.saved))
	}
}

func TestCoasterRejectsBadSecret(t *testing.T) {
	a, st := coasterAPI(t)
	if code := postIntake(t, a, waterBody("S2"), "wrong").Code; code != 401 {
		t.Errorf("a bad device secret should be refused, got %d", code)
	}
	if len(st.saved) != 0 {
		t.Error("nothing should have been written")
	}
}

// No token, a token from another app, or a payload naming someone else: the
// device can only ever log for its owner.
func TestCoasterLogsOnlyForItsOwner(t *testing.T) {
	a, st := coasterAPI(t)
	if code := postIntake(t, a, waterBody("S3"), "").Code; code != 401 {
		t.Errorf("no token: %d", code)
	}
	if code := postIntake(t, a, waterBody("S3"), "sk-not-a-device-token").Code; code != 401 {
		t.Errorf("a non-device token: %d", code)
	}
	body := waterBody("S4")
	body["user_id"] = 2
	if code := postIntake(t, a, body, testDeviceToken).Code; code != 403 {
		t.Errorf("a payload naming another user: %d", code)
	}
	delete(body, "user_id")
	if code := postIntake(t, a, body, testDeviceToken).Code; code != 201 {
		t.Errorf("no user_id: %d", code)
	}
	if len(st.saved) != 1 || st.saved[0].UserID != 1 {
		t.Errorf("stored %+v, want one row for the device's owner", st.saved)
	}
	// The intake port serves nothing else.
	w := httptest.NewRecorder()
	a.IntakeHandler().ServeHTTP(w, httptest.NewRequest("GET", "/api/dashboard", nil))
	if w.Code != 404 {
		t.Errorf("the intake port served another route: %d", w.Code)
	}
}

// Older firmware sends only the profile name in `mode`.
func TestCoasterMapsLegacyModeToKind(t *testing.T) {
	for mode, want := range map[string]string{
		"coffee": "caffeine", "water": "water", "tea": "caffeine",
	} {
		got := normaliseKind(coasterPayload{Mode: mode})
		if got != want {
			t.Errorf("mode %q should map to %q, got %q", mode, want, got)
		}
	}
	if normaliseKind(coasterPayload{Mode: "juice"}) != "" {
		t.Error("an unknown mode should be rejected rather than guessed at")
	}
}

// A payload from a device whose clock never synced has no trustworthy time.
// It is stored, but flagged, so the daily totals can leave it out instead of
// attributing a late-night coffee to the wrong day.
func TestCoasterFlagsUnsyncedClock(t *testing.T) {
	a, st := coasterAPI(t)
	body := waterBody("S4")
	body["clock_synced"] = false
	delete(body, "ended_at")

	if code := postIntake(t, a, body, testDeviceToken).Code; code != 201 {
		t.Fatalf("an unsynced payload should still be recorded, got %d", code)
	}
	if st.saved[0].ClockSynced {
		t.Error("the row must carry the unsynced flag so totals can exclude it")
	}
}

// A load cell that loses calibration reports nonsense, and one stored 40-litre
// "drink" is a wrong number on the page forever.
func TestCoasterRejectsImplausibleVolume(t *testing.T) {
	a, st := coasterAPI(t)
	body := waterBody("S5")
	body["total_ml"] = 40000.0
	if code := postIntake(t, a, body, testDeviceToken).Code; code != 400 {
		t.Errorf("an implausible volume should be refused, got %d", code)
	}
	if len(st.saved) != 0 {
		t.Error("nothing should have been written")
	}
}

func TestCoasterRequiresSessionID(t *testing.T) {
	a, _ := coasterAPI(t)
	body := waterBody("")
	delete(body, "session_id")
	if code := postIntake(t, a, body, testDeviceToken).Code; code != 400 {
		t.Error("without a session id there is no idempotency key, so it must be refused")
	}
}

// Unsynced rows are recorded but must not reach the totals the page shows.
func TestUnsyncedRowsAreExcludedFromTotals(t *testing.T) {
	a, st := coasterAPI(t)
	today := st.now.Format("2006-01-02")
	st.saved = []FluidIntake{
		{UserID: 1, SessionID: "a", Kind: "water", VolumeML: 250,
			LocalDate: today, ClockSynced: true},
		{UserID: 1, SessionID: "b", Kind: "water", VolumeML: 999,
			LocalDate: today, ClockSynced: false},
	}

	r := WithUser(httptest.NewRequest("GET", "/api/fluid?user=1", nil), 1)
	w := httptest.NewRecorder()
	a.fluidIntake(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("got %d", w.Code)
	}

	var resp struct {
		Today    FluidDay `json:"today"`
		Unsynced int      `json:"unsynced"`
	}
	json.Unmarshal(w.Body.Bytes(), &resp)

	if resp.Today.WaterML != 250 {
		t.Errorf("only the synced 250ml should count, got %v", resp.Today.WaterML)
	}
	if resp.Unsynced != 1 {
		t.Errorf("the excluded row should still be reported, got %d", resp.Unsynced)
	}
}

// Garmin's total was read before the last drink, and holds 800 ml logged in
// the Garmin app. Both count, and the page can say what is still on its way.
func TestWaterNotYetInGarminIsAddedToItsTotal(t *testing.T) {
	a, st := coasterAPI(t)
	today := st.now.Format("2006-01-02")
	st.saved = []FluidIntake{
		{UserID: 1, SessionID: "a", Kind: "water", VolumeML: 500,
			LocalDate: today, ClockSynced: true, GarminPushedAt: "2026-09-22T07:00:00Z"},
		{UserID: 1, SessionID: "b", Kind: "water", VolumeML: 250,
			LocalDate: today, ClockSynced: true, GarminPushedAt: "2026-09-22T08:10:00Z"},
		{UserID: 1, SessionID: "c", Kind: "water", VolumeML: 150,
			LocalDate: today, ClockSynced: true, GarminPushedAt: ""},
	}
	st.garmin = map[string]GarminHydrationDay{
		today: {Date: today, TotalML: 1300, SyncedAt: "2026-09-22T08:00:00Z"},
	}

	r := WithUser(httptest.NewRequest("GET", "/api/fluid?user=1", nil), 1)
	w := httptest.NewRecorder()
	a.fluidIntake(w, r)

	var resp struct {
		Today FluidDay `json:"today"`
	}
	json.Unmarshal(w.Body.Bytes(), &resp)

	if resp.Today.WaterML != 1700 {
		t.Errorf("1300 in Garmin and 400 on the way; got %v", resp.Today.WaterML)
	}
	if !resp.Today.WaterFromGarmin || resp.Today.WaterWaitingML != 400 {
		t.Errorf("the page must say 400 ml is on its way: %+v", resp.Today)
	}
}

// Garmin's larger total includes water logged in the Garmin app, which is the
// whole reason the page prefers it.
func TestGarminTotalWinsWhenItIsLarger(t *testing.T) {
	a, st := coasterAPI(t)
	today := st.now.Format("2006-01-02")
	st.saved = []FluidIntake{
		{UserID: 1, SessionID: "a", Kind: "water", VolumeML: 500,
			LocalDate: today, ClockSynced: true, GarminPushedAt: "2026-09-22T08:00:00Z"},
	}
	st.garmin = map[string]GarminHydrationDay{
		today: {Date: today, TotalML: 1200}, // 700 logged in the Garmin app
	}

	r := WithUser(httptest.NewRequest("GET", "/api/fluid?user=1", nil), 1)
	w := httptest.NewRecorder()
	a.fluidIntake(w, r)

	var resp struct {
		Today FluidDay `json:"today"`
	}
	json.Unmarshal(w.Body.Bytes(), &resp)

	if resp.Today.WaterML != 1200 {
		t.Errorf("Garmin's total should win when larger; got %v", resp.Today.WaterML)
	}
	if !resp.Today.WaterFromGarmin {
		t.Error("should be reported as Garmin's figure")
	}
}

func TestAnEarlierDayShowsItsOwnDrinksAndNothingLater(t *testing.T) {
	a, st := coasterAPI(t)
	today, before := st.now.Format("2006-01-02"), st.now.AddDate(0, 0, -1).Format("2006-01-02")
	st.saved = []FluidIntake{
		{UserID: 1, SessionID: "a", Kind: "water", VolumeML: 250, LocalDate: today, ClockSynced: true},
		{UserID: 1, SessionID: "b", Kind: "water", VolumeML: 600, LocalDate: before, ClockSynced: true},
	}
	get := func(q string) (int, map[string]json.RawMessage) {
		w := httptest.NewRecorder()
		a.fluidIntake(w, WithUser(httptest.NewRequest("GET", "/api/fluid?"+q, nil), 1))
		var m map[string]json.RawMessage
		json.Unmarshal(w.Body.Bytes(), &m)
		return w.Code, m
	}
	_, m := get("days=7&date=" + before)
	var day FluidDay
	var drinks []FluidIntake
	var series []FluidDay
	json.Unmarshal(m["day"], &day)
	json.Unmarshal(m["drinks"], &drinks)
	json.Unmarshal(m["series"], &series)
	if day.WaterML != 600 || len(drinks) != 1 || drinks[0].SessionID != "b" {
		t.Errorf("day %+v, drinks %+v", day, drinks)
	}
	if len(series) != 7 || series[6].Date != before || series[6].WaterML != 600 {
		t.Errorf("series %+v", series)
	}
	if c, _ := get("date=yesterday"); c != 400 {
		t.Errorf("a date that is none: %d", c)
	}
}

func TestADrinkSentAgainFromThePageIsLoggedOnce(t *testing.T) {
	a, st := coasterAPI(t)
	post := func(body string) int {
		w := httptest.NewRecorder()
		a.manualIntake(w, WithUser(httptest.NewRequest("POST", "/api/fluid/manual", strings.NewReader(body)), 1))
		return w.Code
	}
	at := st.now.AddDate(0, 0, -1)
	body := `{"id":"0f8fad5b-d9cb-469f-a165-70867728950e","drink":"Drip coffee 1 cup","at":"` + at.Format(time.RFC3339) + `"}`
	if c := post(body); c != 201 {
		t.Fatalf("first: %d", c)
	}
	if c := post(body); c != 200 || len(st.saved) != 1 {
		t.Errorf("again: %d, %d rows", c, len(st.saved))
	}
	if got := st.saved[0].LocalDate; got != at.Format("2006-01-02") {
		t.Errorf("filed under %s", got)
	}
	if c := post(`{"id":"No!","drink":"Water 8 oz"}`); c != 400 {
		t.Errorf("a bad id: %d", c)
	}
}
