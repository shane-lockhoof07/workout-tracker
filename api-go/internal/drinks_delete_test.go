package internal

import (
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

func deleteDrinkOf(a *API, uid int, id int64) *httptest.ResponseRecorder {
	r := WithUser(httptest.NewRequest("DELETE", "/api/fluid/drinks/x", nil), uid)
	r.SetPathValue("id", strconv.FormatInt(id, 10))
	w := httptest.NewRecorder()
	a.deleteDrink(w, r)
	return w
}

func TestADeletedDrinkStaysDeletedWhenThePhoneSendsItAgain(t *testing.T) {
	a, st := coasterAPI(t)
	line := st.now.Format(time.RFC3339) + " | Water 16 oz"
	postDrinks(a, line, testDeviceToken)
	if w := deleteDrinkOf(a, 2, st.saved[0].ID); w.Code != 404 || len(st.saved) != 1 {
		t.Fatalf("someone else deleted it: %d", w.Code)
	}
	if w := deleteDrinkOf(a, 1, st.saved[0].ID); w.Code != 200 || len(st.saved) != 0 {
		t.Fatalf("%d %s, %d rows", w.Code, w.Body, len(st.saved))
	}
	w := postDrinks(a, line, testDeviceToken)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Logged") || len(st.saved) != 0 {
		t.Errorf("the phone must forget it and the app must not bring it back: %d %s, %d rows",
			w.Code, w.Body, len(st.saved))
	}
}

func TestADeletedDrinkLeavesGarminAndWaterLoggedThereStays(t *testing.T) {
	stub := &garminStub{total: 950} // 250 of ours and 700 from the watch
	a, st := pushAPI(t, stub, []FluidIntake{waterRow(1, 250, "2026-09-22T08:05:00Z")})
	if w := deleteDrinkOf(a, 1, 1); w.Code != 200 || !strings.Contains(w.Body.String(), `"garmin_waiting":false`) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	a.PushHydration(1, false)
	if stub.total != 700 || len(stub.writes) != 1 || len(st.saved) != 0 {
		t.Errorf("Garmin has %v after %v", stub.total, stub.writes)
	}
}

func TestADrinkNeverSentIsDeletedWithoutGarmin(t *testing.T) {
	stub := &garminStub{readErr: true}
	a, st := pushAPI(t, stub, []FluidIntake{waterRow(1, 250, "")})
	if w := deleteDrinkOf(a, 1, 1); w.Code != 200 || len(st.saved) != 0 || len(stub.writes) != 0 {
		t.Errorf("%d %s, writes %v", w.Code, w.Body, stub.writes)
	}
}

// Garmin is down when a drink is deleted: the page is right at once, and
// Garmin is put right later, once.
func TestTakingADrinkOutOfGarminIsRetried(t *testing.T) {
	stub := &garminStub{total: 950, readErr: true}
	a, st := pushAPI(t, stub, []FluidIntake{waterRow(1, 250, "2026-09-22T08:05:00Z")})
	st.SaveGarminHydration(1, "2026-09-22", 950, "2026-09-22T09:00:00Z")
	if w := deleteDrinkOf(a, 1, 1); !strings.Contains(w.Body.String(), `"garmin_waiting":true`) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if got := waterOf(nil, st.DrinkRemovals(1, "2026-09-22"), st.garmin["2026-09-22"], true); got.TotalML != 700 {
		t.Errorf("the page shows %v, want 700", got.TotalML)
	}
	stub.readErr = false
	a.PushHydration(1, false)
	a.PushHydration(1, false)
	if stub.total != 700 {
		t.Errorf("Garmin has %v, want 700", stub.total)
	}
}

// The answer to a removal was lost. A new drink waits its turn, so that the
// day's total still tells whether the removal landed.
func TestALostAnswerDoesNotTakeADrinkOutTwice(t *testing.T) {
	stub := &garminStub{total: 700}
	a, st := pushAPI(t, stub, []FluidIntake{waterRow(2, 250, "")})
	st.Remember(waterRow(1, 250, ""), 250)
	st.SetRemovalBefore(1, "S1", 950)
	a.PushHydration(1, false)
	if stub.total != 950 || len(stub.writes) != 1 || stub.writes[0] != 250 {
		t.Errorf("Garmin has %v after %v, want only the new drink added", stub.total, stub.writes)
	}
}

func TestADrinkSentWithoutAnAnswerIsCheckedBeforeItIsDeleted(t *testing.T) {
	for _, c := range []struct {
		name  string
		total float64
		want  float64
	}{{"it landed", 950, 700}, {"it did not", 700, 700}} {
		stub := &garminStub{total: c.total}
		row := waterRow(1, 250, "")
		before := 700.0
		row.GarminBeforeML = &before
		a, _ := pushAPI(t, stub, []FluidIntake{row})
		stub.readErr = true
		if w := deleteDrinkOf(a, 1, 1); w.Code != 502 {
			t.Errorf("%s, Garmin down: %d", c.name, w.Code)
		}
		stub.readErr = false
		if w := deleteDrinkOf(a, 1, 1); w.Code != 200 || stub.total != c.want {
			t.Errorf("%s: %d, Garmin has %v, want %v", c.name, w.Code, stub.total, c.want)
		}
	}
}

func TestGarminIsNeverTakenBelowNothing(t *testing.T) {
	stub := &garminStub{total: 100} // lowered by hand in Garmin Connect
	a, _ := pushAPI(t, stub, []FluidIntake{waterRow(1, 250, "2026-09-22T08:05:00Z")})
	deleteDrinkOf(a, 1, 1)
	a.PushHydration(1, false)
	if stub.total != 0 {
		t.Errorf("Garmin has %v, want 0", stub.total)
	}
}
