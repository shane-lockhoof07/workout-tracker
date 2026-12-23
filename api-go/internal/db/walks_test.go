package db

import (
	"math"
	"testing"
	"time"

	"workout-tracker/internal"
)

// The migration works the numbers out in SQL, so they are held to the ones
// the app would have given.
func TestStoredWalksAreScoredAsTheAppScoresWalks(t *testing.T) {
	s := testStore(t)
	day := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	hike := func(id int, sub string, pack, climb float64) internal.Activity {
		v := internal.ScoreVectors("hike", "easy", 41, pack, 80, climb)
		return internal.Activity{ID: id, UserID: 1, Sport: "hike", SubSport: sub, StartTime: day.AddDate(0, 0, -id),
			DurationS: 41 * 60, ElevGainM: climb, PackWeightK: pack, Intensity: "easy",
			Vectors: v, Contrib: internal.ScoreContrib("hike", v)}
	}
	syncActs(t, s, 1, []internal.Activity{hike(1, "walking", 0, 0), hike(2, "indoor_walking", 0, 300),
		hike(3, "hiking", 0, 300), hike(4, "walking", 20, 0)})
	sql, err := migrationFS.ReadFile("migrations/026_walks.sql")
	if err != nil {
		t.Fatal(err)
	}
	for range 2 { // running it again changes nothing
		if _, err := s.conn.Exec(string(sql)); err != nil {
			t.Fatal(err)
		}
	}
	for _, a := range s.Activities(1) {
		want := map[int]string{1: "walk", 2: "walk", 3: "hike", 4: "hike"}[a.ID]
		v := internal.ScoreVectors(want, "easy", 41, a.PackWeightK, 80, a.ElevGainM)
		if a.Sport != want {
			t.Errorf("%d is a %s, not a %s", a.ID, a.Sport, want)
		}
		near := func(what string, got, exp float64) {
			if math.Abs(got-exp) > 1e-6 {
				t.Errorf("%d %s: %v, not %v", a.ID, what, got, exp)
			}
		}
		near("aerobic", a.Vectors.AerobicLoad, v.AerobicLoad)
		near("neuromuscular", a.Vectors.Neuromuscular, v.Neuromuscular)
		near("lower", a.Vectors.StructuralLower, v.StructuralLower)
		near("upper", a.Vectors.StructuralUpper, v.StructuralUpper)
		near("metabolic", a.Vectors.MetabolicStrain, v.MetabolicStrain)
		c := internal.ScoreContrib(want, v)
		if len(a.Contrib) != len(c) {
			t.Errorf("%d contributes to %v, not %v", a.ID, a.Contrib, c)
		}
		for d, x := range c {
			near("contrib "+d, a.Contrib[d], x)
		}
	}
}
