package db

import (
	"reflect"
	"testing"
	"time"

	"workout-tracker/demo"
	"workout-tracker/internal"
)

// history gives an athlete n activities from the demo's generator.
func history(tb testing.TB, s *Store, uid, n int) []internal.Activity {
	tb.Helper()
	made := demo.Generate(time.Now(), nil).Activities[1]
	acts := make([]internal.Activity, n)
	for i := range acts {
		acts[i] = made[i%len(made)]
		acts[i].ID, acts[i].UserID = i+1, uid
		acts[i].StartTime = time.Now().Truncate(time.Second).Add(-time.Duration(i) * 20 * time.Hour)
		acts[i].Archived = i%9 == 4
		acts[i].PlannedSessionID = nil
	}
	s.SetActivities(uid, acts)
	return acts
}

func TestAFilterFindsWhatPickingFromTheWholeListWould(t *testing.T) {
	s := testStore(t)
	history(t, s, 1, 120)
	history(t, s, 2, 5)
	for name, f := range map[string]internal.ActivityFilter{
		"everything":     {},
		"one":            {ID: 17},
		"one archived":   {ID: 5},
		"none":           {ID: 9999},
		"a sport":        {Sport: "run"},
		"recent":         {Since: time.Now().AddDate(0, 0, -30)},
		"live":           {Archived: new(false)},
		"archived":       {Archived: new(true)},
		"newest":         {Limit: 10},
		"brief":          {Brief: true, Archived: new(false)},
		"all of it":      {Sport: "strength", Since: time.Now().AddDate(0, 0, -90), Archived: new(false), Limit: 3},
		"more than all":  {Limit: 5000},
		"another season": {Since: time.Now().AddDate(1, 0, 0)},
	} {
		want := []internal.Activity{}
		for _, x := range s.Activities(1) {
			if !f.Match(x) || f.Limit > 0 && len(want) == f.Limit {
				continue
			}
			if f.Brief {
				x.Vectors, x.Contrib, x.StrengthSets = internal.Vectors{}, nil, nil
			}
			want = append(want, x)
		}
		got, err := s.FindActivities(1, f)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %d activities, want %d the same", name, len(got), len(want))
		}
	}
}

func TestAFailedFindIsAnErrorAndNotAnEmptyList(t *testing.T) {
	s := testStore(t)
	history(t, s, 1, 3)
	s.conn.Close()
	if got, err := s.FindActivities(1, internal.ActivityFilter{}); err == nil {
		t.Errorf("got %d activities and no error from a closed database", len(got))
	}
}
