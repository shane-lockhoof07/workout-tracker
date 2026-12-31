package internal_test

import (
	"encoding/json"
	"testing"
	"time"

	"workout-tracker/internal"
)

func race() internal.GarminActivity {
	leg := func(id int64, sport, start string, secs int) internal.GarminActivity {
		return internal.GarminActivity{GarminActivityID: id, Sport: sport, StartTime: start, DurationS: secs, Intensity: "hard"}
	}
	return internal.GarminActivity{GarminActivityID: 900, Sport: "other", SubSport: "multi_sport",
		StartTime: "2026-12-06 07:00:00", DurationS: 19920, Intensity: "hard",
		Legs: []internal.GarminActivity{
			leg(901, "swim", "2026-12-06T07:00:00", 2100),
			leg(903, "bike", "2026-12-06T07:39:00", 10200),
			leg(905, "run", "2026-12-06T10:32:00", 7200)}}
}

// onWatch is an activity as the Garmin service sends it.
func onWatch(a internal.GarminActivity) (out []map[string]any) {
	b, _ := json.Marshal([]internal.GarminActivity{a})
	json.Unmarshal(b, &out)
	return out
}

func bySport(acts []internal.Activity) (map[string]internal.Activity, int) {
	out, live := map[string]internal.Activity{}, 0
	for _, a := range acts {
		out[a.Sport] = a
		if !a.Archived {
			live++
		}
	}
	return out, live
}

func syncOrFail(t *testing.T, g *gym) {
	t.Helper()
	if _, _, _, _, err := g.a.SyncGarmin(1, 30); err != nil {
		t.Fatal(err)
	}
}

// A race stored whole before the app could split one is split by the next
// sync, and its hours are not counted twice.
func TestARaceAlreadyStoredWholeIsSplitByTheNextSync(t *testing.T) {
	g := newGym(t)
	whole := race()
	whole.Legs = nil
	g.watch = onWatch(whole)
	syncOrFail(t, g)
	if got, live := bySport(g.st.Activities(1)); live != 1 || got["other"].Archived {
		t.Fatalf("%+v", got)
	}
	g.watch = onWatch(race())
	for range 2 { // and a second sync adds nothing
		syncOrFail(t, g)
		got, live := bySport(g.st.Activities(1))
		if len(g.st.Activities(1)) != 4 || live != 3 || !got["other"].Archived {
			t.Fatalf("%d activities, %d live: %+v", len(g.st.Activities(1)), live, got)
		}
		if got["bike"].Contrib["bike"] <= got["other"].Contrib["bike"] {
			t.Error("the ride builds no more bike fitness than the whole did")
		}
	}
}

func TestAWholeRaceBroughtBackByTheAthleteStaysBack(t *testing.T) {
	g := newGym(t)
	g.watch = onWatch(race())
	syncOrFail(t, g)
	acts := g.st.Activities(1)
	for i := range acts {
		acts[i].Archived = acts[i].Sport != "other"
	}
	g.st.OnlyActivities(1, acts)
	syncOrFail(t, g)
	if got, live := bySport(g.st.Activities(1)); live != 1 || got["other"].Archived {
		t.Errorf("%+v", got)
	}
}

// The file fallback writes the instant with its zone, which used to be refused.
func TestAnActivityFromAFitFileCanBeRead(t *testing.T) {
	a, err := internal.ConvertActivity(internal.GarminActivity{Sport: "run", StartTime: "2026-12-06T14:00:00+00:00",
		DurationS: 1800}, 1, internal.AthleteRefs{})
	if err != nil || !a.StartTime.Equal(time.Date(2026, 12, 6, 14, 0, 0, 0, time.UTC)) {
		t.Errorf("%v %v", a.StartTime, err)
	}
}

func TestAWalkIsNotTraining(t *testing.T) {
	day := time.Date(2026, 12, 8, 12, 0, 0, 0, time.Local)
	at := func(id int, sport string) internal.Activity {
		v := internal.ScoreVectors(sport, "easy", 60, 0, 80, 0)
		return internal.Activity{ID: id, Sport: sport, StartTime: day, DurationS: 3600, Intensity: "easy",
			Vectors: v, Contrib: internal.ScoreContrib(sport, v)}
	}
	walk, hike := at(1, "walk"), at(2, "hike")
	if walk.Vectors.StructuralLower <= 0 || walk.Vectors.StructuralLower > hike.Vectors.StructuralLower/3 ||
		walk.Vectors.AerobicLoad > hike.Vectors.AerobicLoad/2 {
		t.Errorf("walk %+v, hike %+v", walk.Vectors, hike.Vectors)
	}
	week := time.Date(2026, 12, 13, 0, 0, 0, 0, time.Local)
	for _, sports := range [][]string{nil, {"swim", "bike", "run"}} {
		if h := internal.TrainingBaselineHours([]internal.Activity{walk}, sports, week, 1); h != 0 {
			t.Errorf("a walk counts as %.1f training hours toward %v", h, sports)
		}
	}
	// The same day and length as a planned run, it still is not that run.
	run := internal.PlannedSession{ID: 9, Sport: "run", Date: "2026-12-08", StartTime: "12:00", DurationMin: 60,
		Status: "planned", Vectors: walk.Vectors}
	if r := internal.Reconcile([]internal.Activity{walk}, []internal.PlannedSession{run}, day); len(r.Linked)+len(r.Suggestions) != 0 {
		t.Errorf("a walk was offered for a run: %+v", r)
	}
}
