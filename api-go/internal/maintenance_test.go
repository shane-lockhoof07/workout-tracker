package internal_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"workout-tracker/demo"
	"workout-tracker/internal"
)

// garage is an athlete with only the activities given.
type garage struct {
	t  *testing.T
	st *demo.MemStore
	a  *internal.API
	m  *internal.MemMaintenance
}

func newGarage(t *testing.T, acts ...internal.Activity) *garage {
	st := demo.NewStore(time.Date(2026, 5, 20, 12, 0, 0, 0, time.Local), nil)
	m := internal.NewMemMaintenance()
	g := &garage{t, st, &internal.API{S: st, Maintenance: m}, m}
	g.did(acts...)
	return g
}

func (g *garage) did(acts ...internal.Activity) {
	for i := range acts {
		acts[i].ID, acts[i].UserID = 500+i, 1
	}
	g.st.OnlyActivities(1, acts)
}

func ride(day int, miles float64, garminID int64) internal.Activity {
	return internal.Activity{Sport: "bike", SubSport: "road_biking", DistanceM: internal.MilesToMetres(miles), DurationS: 3600,
		StartTime: time.Date(2026, 5, day, 8, 0, 0, 0, time.Local), GarminActivityID: garminID}
}

func (g *garage) send(h http.HandlerFunc, id int, body string) (int, string, []internal.MaintenanceView) {
	g.t.Helper()
	w, r := httptest.NewRecorder(), httptest.NewRequest("POST", "/", strings.NewReader(body))
	if id != 0 {
		r.SetPathValue("id", fmt.Sprint(id))
	}
	h(w, internal.WithUser(r, 1))
	var out struct {
		Items []internal.MaintenanceView `json:"items"`
	}
	json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, w.Body.String(), out.Items
}

// add makes a job and returns it.
func (g *garage) add(body string) internal.MaintenanceView {
	g.t.Helper()
	code, text, items := g.send(g.a.MaintenanceSave, 0, body)
	if code != 200 || len(items) != 1 {
		g.t.Fatalf("%d %s", code, text)
	}
	return items[0]
}

const chain = `{"name":"Grease the chain","measure":"distance","every":241401.6,"sport":"bike","last_done":"2026-05-10"}`

func TestAChainIsDueAfterItsMilesAndStartsAgainWhenDone(t *testing.T) {
	g := newGarage(t, ride(10, 500, 1), ride(12, 70, 2), ride(14, 60, 3))
	m := g.add(chain)
	if m.Progress != "130 of 150 mi" || m.Status != "soon" {
		t.Errorf("the ride on the day it was last done must not count: %s, %s", m.Progress, m.Status)
	}
	g.did(ride(12, 70, 2), ride(14, 60, 3), ride(16, 20, 4))
	if _, _, items := g.send(g.a.MaintenanceList, 0, ""); items[0].Status != "due" || items[0].Progress != "150 of 150 mi" {
		t.Errorf("at exactly its miles: %+v", items[0])
	}
	_, _, items := g.send(g.a.MaintenanceDone, m.ID, `{}`)
	if m := items[0]; m.Status != "ok" || m.Used != 0 || m.LastDone != "2026-05-20" || len(m.History) != 1 || m.History[0].Used != "150 mi" {
		t.Errorf("after doing it: %+v", m)
	}
	// Ridden before the job was done, and synced after it.
	g.did(ride(12, 70, 2), ride(14, 60, 3), ride(16, 20, 4), ride(20, 40, 5))
	if _, _, items = g.send(g.a.MaintenanceList, 0, ""); items[0].Used != 0 {
		t.Errorf("a late sync counted: %s", items[0].Progress)
	}
	if _, _, items = g.send(g.a.MaintenanceUndo, m.ID, ""); items[0].Progress != "190 of 150 mi" || len(items[0].History) != 0 {
		t.Errorf("after undoing it: %+v", items[0])
	}
	if code, _, _ := g.send(g.a.MaintenanceUndo, m.ID, ""); code != http.StatusConflict {
		t.Errorf("nothing left to undo: %d", code)
	}
}

func TestAJobDoneOnAnEarlierDayCountsWhatCameAfter(t *testing.T) {
	g := newGarage(t, ride(12, 70, 2), ride(14, 60, 3), ride(16, 20, 4))
	m := g.add(chain)
	_, _, items := g.send(g.a.MaintenanceDone, m.ID, `{"date":"2026-05-14"}`)
	if m := items[0]; m.Progress != "20 of 150 mi" || m.History[0].Used != "130 mi" || m.LastDone != "2026-05-14" {
		t.Errorf("%+v", m)
	}
	for _, d := range []string{"2026-05-13", "2026-05-21", "soon"} {
		if code, body, _ := g.send(g.a.MaintenanceDone, m.ID, `{"date":"`+d+`"}`); code != 400 || !strings.Contains(body, "date:") {
			t.Errorf("%s: %d %s", d, code, body)
		}
	}
}

func TestGogglesAreDueAfterEverySecondSwim(t *testing.T) {
	swim := func(day int) internal.Activity {
		return internal.Activity{Sport: "swim", StartTime: time.Date(2026, 5, day, 6, 0, 0, 0, time.Local)}
	}
	g := newGarage(t, swim(12), ride(13, 20, 1))
	m := g.add(`{"name":"Defog","measure":"sessions","every":2,"sport":"swim","last_done":"2026-05-10"}`)
	if m.Progress != "1 of 2 sessions" || m.Status != "ok" {
		t.Errorf("after one: %+v", m)
	}
	g.did(swim(12), ride(13, 20, 1), swim(14))
	if _, _, items := g.send(g.a.MaintenanceList, 0, ""); items[0].Status != "due" {
		t.Errorf("after two: %+v", items[0])
	}
}

func TestAJobOnOneBikeLeavesTheOtherBikesMilesOut(t *testing.T) {
	trainer := ride(15, 25, 4)
	trainer.SubSport = "indoor_cycling"
	g := newGarage(t, ride(12, 70, 2), ride(14, 60, 3), trainer, ride(16, 90, 0))
	g.m.SaveGear(1, []internal.Gear{{ID: "road", Name: "Road bike", Kind: "Bike", Activities: []int64{2, 4, 0}}, {ID: "tt", Name: "TT bike", Kind: "Bike", Activities: []int64{3}}})
	on := strings.Replace(chain, `"sport":"bike"`, `"gear_id":"road"`, 1)
	m := g.add(on)
	if m.Progress != "95 of 150 mi" || m.GearName != "Road bike" {
		t.Errorf("%+v", m)
	}
	_, _, items := g.send(g.a.MaintenanceSave, m.ID, strings.Replace(on, `{`, `{"indoor":false,`, 1))
	if items[0].Progress != "95 of 150 mi" {
		t.Errorf("the bike's own trainer rides wear it too: %s", items[0].Progress)
	}
	other := newGarage(t, ride(12, 70, 2), trainer)
	if m := other.add(strings.Replace(chain, `{`, `{"indoor":false,`, 1)); m.Progress != "70 of 150 mi" {
		t.Errorf("a whole sport without the trainer: %s", m.Progress)
	}
	// Retired gear comes without its activities, and keeps those it had.
	g.m.SaveGear(1, []internal.Gear{{ID: "road", Name: "Road bike", Retired: true}})
	if _, _, items = g.send(g.a.MaintenanceList, 0, ""); items[0].Progress != "95 of 150 mi" {
		t.Errorf("retired: %s", items[0].Progress)
	}
	g.m.SaveGear(1, nil)
	if _, _, items = g.send(g.a.MaintenanceList, 0, ""); !items[0].GearMissing {
		t.Errorf("gone from Garmin: %+v", items[0])
	}
	if code, body, _ := g.send(g.a.MaintenanceSave, m.ID, on); code != 200 {
		t.Errorf("a job must stay editable after its gear is gone: %d %s", code, body)
	}
	if code, body, _ := g.send(g.a.MaintenanceSave, 0, on); code != 400 || !strings.Contains(body, "gear_id:") {
		t.Errorf("a new job on unknown gear: %d %s", code, body)
	}
}

func TestAJobThatCannotWorkIsRefusedByField(t *testing.T) {
	g := newGarage(t)
	for body, field := range map[string]string{
		`{"measure":"days","every":3}`:                                          "name:",
		`{"name":"x","measure":"moons","every":3}`:                              "measure:",
		`{"name":"x","measure":"days","every":0}`:                               "every:",
		`{"name":"x","measure":"sessions","every":1.5}`:                         "every:",
		`{"name":"x","measure":"sessions","every":2,"sport":"chess"}`:           "sport:",
		`{"name":"x","measure":"days","every":3,"last_done":"2027-01-01"}`:      "last_done:",
		`{"name":"` + strings.Repeat("x", 81) + `","measure":"days","every":3}`: "name:",
	} {
		if code, got, _ := g.send(g.a.MaintenanceSave, 0, body); code != 400 || !strings.Contains(got, field) {
			t.Errorf("%s: %d %s", body, code, got)
		}
	}
	if code, _, _ := g.send(g.a.MaintenanceDone, 42, `{}`); code != 404 {
		t.Errorf("a job that isn't there: %d", code)
	}
}

func TestAReminderIsSentOnceUntilTheJobIsDone(t *testing.T) {
	now, status := time.Date(2026, 5, 20, 12, 0, 0, 0, time.Local), 200
	a, st, sent := notifier(t, now, &status)
	m := internal.NewMemMaintenance()
	a.Maintenance = m
	u := internal.User{ID: 1}
	m.SaveMaintenanceItem(1, internal.MaintenanceItem{ID: 7, Name: "Secret squirrel", Measure: "days", Every: 5, Since: now.AddDate(0, 0, -6)})
	remind := func(at time.Time) bool {
		t.Helper()
		ok, err := a.RemindMaintenance(u, at)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	if remind(now) {
		t.Error("sent with notifications off")
	}
	call(a.NotifyCreate, `{"timezone":"","link":"https://pi/workouts/report?mine"}`)
	if st.topic == nil {
		t.Fatal("no topic")
	}
	if remind(now.Add(-8 * time.Hour)) {
		t.Error("sent at four in the morning")
	}
	if !remind(now) || remind(now.Add(time.Hour)) {
		t.Error("it is sent once")
	}
	got := (*sent)[len(*sent)-1]
	if got["message"] != "1 maintenance job is due" || got["click"] != "https://pi/workouts/maintenance?mine" {
		t.Errorf("%v", got)
	}
	// Done, and due again.
	m.AddMaintenanceDone(1, internal.MaintenanceDone{ID: 1, ItemID: 7, At: now})
	if remind(now) {
		t.Error("sent for a job just done")
	}
	m.DeleteMaintenanceDone(1, 1)
	if !remind(now) {
		t.Error("due again, and nothing was sent")
	}
}

func TestTheSyncReadsGearAndSurvivesNotGettingIt(t *testing.T) {
	asked, fail := 0, false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/gear" && fail:
			w.WriteHeader(502)
		case r.URL.Path == "/gear":
			asked++
			fmt.Fprint(w, `{"gear":[{"id":"b","name":"Road","kind":"Bike","activities":[9]},{"id":"s","name":"Old","kind":"Shoes","retired":true,"activities":null}]}`)
		default:
			fmt.Fprint(w, `{}`)
		}
	}))
	defer srv.Close()
	g := newGarage(t)
	g.a.Garmin = &internal.GarminClient{BaseURL: srv.URL, HTTP: srv.Client()}
	for range 2 {
		if _, _, _, _, err := g.a.SyncGarmin(1, 3); err != nil {
			t.Fatal(err)
		}
	}
	if gear, _ := g.m.Gear(1); asked != 1 || len(gear) != 2 || len(gear[0].Activities) != 1 {
		t.Errorf("asked %d times, got %+v", asked, gear)
	}
	fail = true
	other := newGarage(t)
	other.a.Garmin = g.a.Garmin
	if _, _, _, _, err := other.a.SyncGarmin(1, 3); err != nil {
		t.Errorf("the sync failed over gear: %v", err)
	}
}
