package internal

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// Garmin's hydration log is additive with no de-duplication, so a push that
// writes twice inflates the day permanently and only a compensating negative
// undoes it. These cover the cases where that could happen.

// garminStub stands in for the Garmin service.
type garminStub struct {
	total float64
	// writes records every value sent, so a double-write is visible.
	writes  []float64
	failOn  int // fail the Nth write (1-based); 0 never fails
	readErr bool
}

func (g *garminStub) server(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			if g.readErr {
				w.WriteHeader(500)
				json.NewEncoder(w).Encode(map[string]any{"detail": "garmin down"})
				return
			}
			json.NewEncoder(w).Encode(map[string]any{"total_ml": g.total})
			return
		}
		var body struct {
			ValueML float64 `json:"value_ml"`
		}
		json.NewDecoder(r.Body).Decode(&body)
		if g.failOn > 0 && len(g.writes)+1 == g.failOn {
			w.WriteHeader(500)
			json.NewEncoder(w).Encode(map[string]any{"detail": "write failed"})
			return
		}
		g.writes = append(g.writes, body.ValueML)
		g.total += body.ValueML
		json.NewEncoder(w).Encode(map[string]any{"ok": true})
	}))
}

func pushAPI(t *testing.T, stub *garminStub, rows []FluidIntake) (*API, *fluidStore) {
	t.Helper()
	srv := stub.server(t)
	t.Cleanup(srv.Close)
	st := &fluidStore{
		now:   time.Date(2026, 9, 22, 12, 0, 0, 0, time.Local),
		saved: rows,
	}
	return &API{S: st, Garmin: &GarminClient{BaseURL: srv.URL, HTTP: srv.Client()}}, st
}

func waterRow(id int64, ml float64, pushed string) FluidIntake {
	return FluidIntake{
		ID: id, UserID: 1, SessionID: "S" + string(rune('0'+id)),
		Kind: "water", Source: "coaster", VolumeML: ml,
		EndedAt: "2026-09-22T08:00:00Z", LocalDate: "2026-09-22",
		ClockSynced: true, GarminPushedAt: pushed,
	}
}

func TestPushWritesPendingWater(t *testing.T) {
	stub := &garminStub{}
	a, st := pushAPI(t, stub, []FluidIntake{waterRow(1, 250, ""), waterRow(2, 400, "")})

	res := a.PushHydration(1, false)
	if res.Pushed != 2 {
		t.Errorf("expected 2 pushed, got %d (err %q)", res.Pushed, res.Err)
	}
	if len(stub.writes) != 2 {
		t.Errorf("expected 2 Garmin writes, got %v", stub.writes)
	}
	for _, r := range st.saved {
		if r.GarminPushedAt == "" {
			t.Errorf("row %d was pushed but not marked; it will be sent again", r.ID)
		}
	}
}

// The case the read-back exists for: Garmin already holds the drink because
// an earlier write landed and only its response was lost. Writing again
// would double the day, and Garmin would never tell us.
func TestPushReconcilesAWriteWhoseResponseWasLost(t *testing.T) {
	stub := &garminStub{total: 950} // 700 before it was sent, and it landed
	row := waterRow(1, 250, "")
	before := 700.0
	row.GarminBeforeML = &before
	a, st := pushAPI(t, stub, []FluidIntake{row})

	res := a.PushHydration(1, false)
	if res.Reconciled != 1 {
		t.Errorf("expected the row to reconcile, got %+v", res)
	}
	if len(stub.writes) != 0 {
		t.Errorf("nothing should have been written again, got %v", stub.writes)
	}
	if st.saved[0].GarminPushedAt == "" {
		t.Error("the reconciled row must be marked, or it retries forever")
	}
}

// Water logged in the Garmin app looks like a drink that already landed, if all
// one has is the day's total. It must not swallow a drink never sent.
func TestWaterLoggedInGarminDoesNotSwallowANewDrink(t *testing.T) {
	stub := &garminStub{total: 1000}
	a, st := pushAPI(t, stub, []FluidIntake{waterRow(1, 250, "")})
	if res := a.PushHydration(1, false); res.Pushed != 1 || stub.total != 1250 {
		t.Errorf("the drink was not sent: %+v, Garmin has %v", res, stub.total)
	}
	if st.saved[0].GarminPushedAt == "" {
		t.Error("the drink should be marked as sent")
	}
}

// A write that failed for real is sent again.
func TestAFailedWriteIsSentAgain(t *testing.T) {
	stub := &garminStub{total: 1000, failOn: 1}
	a, _ := pushAPI(t, stub, []FluidIntake{waterRow(1, 250, "")})
	a.PushHydration(1, false)
	stub.failOn = 0
	if res := a.PushHydration(1, false); res.Pushed != 1 || stub.total != 1250 {
		t.Errorf("%+v, Garmin has %v", res, stub.total)
	}
}

// Nothing of ours is pending, and Garmin's water still reaches the app.
func TestWaterLoggedInGarminIsRead(t *testing.T) {
	stub := &garminStub{total: 900}
	a, st := pushAPI(t, stub, nil)
	st.SaveGarminHydration(1, "2026-09-19", 111, "2026-09-19T20:00:00Z")
	a.syncHydration(1, 2, 5)
	if len(st.garmin) != 5 || st.garmin["2026-09-22"].TotalML != 900 {
		t.Errorf("read %+v, want five days", st.garmin)
	}
	if st.garmin["2026-09-19"].TotalML != 111 {
		t.Error("an older day already known was read again")
	}
}

// Already-pushed water counts toward our side of the comparison, so a second
// genuine drink is still recognised as needing a write.
func TestPushDistinguishesASecondDrinkFromADuplicate(t *testing.T) {
	// Garmin has 250 from a drink we already marked; a new 300 is pending.
	stub := &garminStub{total: 250}
	a, _ := pushAPI(t, stub, []FluidIntake{
		waterRow(1, 250, "2026-09-22T08:05:00Z"),
		waterRow(2, 300, ""),
	})

	res := a.PushHydration(1, false)
	if res.Pushed != 1 {
		t.Errorf("the new drink should be written, got %+v", res)
	}
	if len(stub.writes) != 1 || stub.writes[0] != 300 {
		t.Errorf("expected one 300ml write, got %v", stub.writes)
	}
}

// Without a read-back there is no safe way to write, so a failed read must
// leave the rows pending rather than push blind.
func TestPushSkipsTheDayWhenGarminCannotBeRead(t *testing.T) {
	stub := &garminStub{readErr: true}
	a, st := pushAPI(t, stub, []FluidIntake{waterRow(1, 250, "")})

	res := a.PushHydration(1, false)
	if len(stub.writes) != 0 {
		t.Error("must not write blind when the day cannot be read")
	}
	if st.saved[0].GarminPushedAt != "" {
		t.Error("the row must stay pending so the next pass retries it")
	}
	if res.Err == "" {
		t.Error("the failure should be reported")
	}
}

// A failed write must not mark the row, or the drink is silently lost.
func TestPushLeavesAFailedRowPending(t *testing.T) {
	stub := &garminStub{failOn: 1}
	a, st := pushAPI(t, stub, []FluidIntake{waterRow(1, 250, "")})

	res := a.PushHydration(1, false)
	if res.Pushed != 0 || res.Err == "" {
		t.Errorf("expected a reported failure, got %+v", res)
	}
	if st.saved[0].GarminPushedAt != "" {
		t.Error("a row whose write failed must stay pending")
	}
}

// Dry run reports without touching Garmin or the rows.
func TestPushDryRunWritesNothing(t *testing.T) {
	stub := &garminStub{}
	a, st := pushAPI(t, stub, []FluidIntake{waterRow(1, 250, "")})

	res := a.PushHydration(1, true)
	if !res.DryRun {
		t.Error("the result should say it was a dry run")
	}
	if st.saved[0].GarminPushedAt != "" {
		t.Error("a dry run must not mark rows as pushed")
	}
}

// Caffeine never goes to Garmin: there is nowhere to put it.
func TestPushIgnoresCaffeine(t *testing.T) {
	stub := &garminStub{}
	coffee := waterRow(1, 240, "")
	coffee.Kind = "caffeine"
	a, _ := pushAPI(t, stub, []FluidIntake{coffee})

	res := a.PushHydration(1, false)
	if res.Pushed != 0 || len(stub.writes) != 0 {
		t.Errorf("caffeine must not reach Garmin, got %+v / %v", res, stub.writes)
	}
}

// A row with no trustworthy timestamp would be filed under the wrong day.
func TestPushSkipsUnsyncedRows(t *testing.T) {
	stub := &garminStub{}
	row := waterRow(1, 250, "")
	row.ClockSynced = false
	a, _ := pushAPI(t, stub, []FluidIntake{row})

	if res := a.PushHydration(1, false); res.Pushed != 0 {
		t.Errorf("an unsynced row must not be pushed, got %+v", res)
	}
}
