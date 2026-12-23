package db

import (
	"testing"

	"workout-tracker/internal"
)

func TestPRsAreKeptPerAthlete(t *testing.T) {
	_, s := accessFixture(t)
	st := &PRs{DB: s.conn}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	tr := internal.PRTracker{ID: 11, Label: "Open water mile", Sport: "swim", ValueType: "time",
		Parts: []internal.PRPart{{Key: "p1", Name: "Out"}}, Link: &internal.PRLink{Kind: "custom_4"}}
	must(st.SavePRTracker(1, tr))
	must(st.SavePRTracker(1, internal.PRTracker{ID: 12, Label: "Total", ValueType: "weight", Unit: "lb", HigherIsBetter: true}))
	must(st.SavePRResult(1, internal.PRResult{ID: 21, Tracker: "pr_11", Date: "2026-05-04", Value: 1850,
		Parts: map[string]float64{"p1": 900}, Name: "Reservoir", Notes: "Choppy", Applied: true}))
	must(st.SavePRResult(1, internal.PRResult{ID: 22, Tracker: "run_5k", Date: "2026-06-04", Value: 1290}))
	must(st.SetPRHidden(1, "pr_11", true))
	must(st.SetPRHidden(1, "pr_11", true)) // twice is not an error

	trs, err := st.ListPRTrackers(1)
	must(err)
	if len(trs) != 2 || trs[0].Key != "pr_11" || !trs[0].Custom || trs[0].Link == nil || trs[0].Link.Kind != "custom_4" ||
		trs[0].Parts[0].Name != "Out" || trs[1].Link != nil || !trs[1].HigherIsBetter || trs[1].Unit != "lb" {
		t.Fatalf("%+v", trs)
	}
	rs, err := st.ListPRResults(1)
	must(err)
	if len(rs) != 2 || rs[0].ID != 22 || rs[1].Parts["p1"] != 900 || rs[1].Notes != "Choppy" || !rs[1].Applied {
		t.Fatalf("%+v", rs)
	}

	tr.Label, tr.Link = "Renamed", nil
	must(st.SavePRTracker(1, tr))
	if trs, _ = st.ListPRTrackers(1); trs[0].Label != "Renamed" || trs[0].Link != nil {
		t.Errorf("after the edit: %+v", trs[0])
	}

	// Another athlete sees none of it and can delete none of it.
	must(st.DeletePRResult(2, 21))
	must(st.DeletePRTracker(2, 11))
	if x, _ := st.ListPRTrackers(2); len(x) != 0 {
		t.Errorf("another athlete sees %+v", x)
	}
	if rs, _ = st.ListPRResults(1); len(rs) != 2 {
		t.Errorf("another athlete deleted a result")
	}

	must(st.DeletePRTracker(1, 11))
	rs, _ = st.ListPRResults(1)
	hidden, _ := st.HiddenPRs(1)
	if len(rs) != 1 || rs[0].ID != 22 || len(hidden) != 0 {
		t.Errorf("deleting a PR should take its results only: %+v %v", rs, hidden)
	}
	must(st.DeletePRResult(1, 22))

	// The next id clears both tables, or a new result would reuse one.
	must(st.SavePRTracker(1, internal.PRTracker{ID: 90001, Label: "High", ValueType: "time"}))
	s.SeedIDCounter()
	if id := s.NextID(); id <= 90001 {
		t.Errorf("next id %d would collide", id)
	}
}
