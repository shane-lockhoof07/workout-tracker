package db

import (
	"testing"

	"workout-tracker/internal"
)

func TestRaceResultsAreKeptPerAthlete(t *testing.T) {
	_, s := accessFixture(t)
	st := &Races{DB: s.conn}
	older := internal.RaceResult{ID: 11, Event: "run_5k", Date: "2024-05-04", TimeS: 1350, Name: "Park run"}
	newer := internal.RaceResult{ID: 12, Event: "triathlon_70.3", Date: "2026-06-01", TimeS: 21000, Notes: "Hot"}
	for _, r := range []internal.RaceResult{older, newer} {
		if err := st.SaveRaceResult(1, r); err != nil {
			t.Fatal(err)
		}
	}
	got, err := st.ListRaceResults(1)
	if err != nil || len(got) != 2 || got[0].ID != 12 || got[0].Notes != "Hot" ||
		got[1].TimeS != 1350 || got[1].Name != "Park run" || got[1].UserID != 1 {
		t.Fatalf("%+v %v", got, err)
	}
	if other, _ := st.ListRaceResults(2); len(other) != 0 {
		t.Errorf("another athlete sees them: %+v", other)
	}
	if ok, _ := st.DeleteRaceResult(2, 11); ok {
		t.Errorf("another athlete deleted one")
	}
	if ok, err := st.DeleteRaceResult(1, 11); !ok || err != nil {
		t.Errorf("delete: %v %v", ok, err)
	}
	if got, _ := st.ListRaceResults(1); len(got) != 1 {
		t.Errorf("%d left, want 1", len(got))
	}
}
