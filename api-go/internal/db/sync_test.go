package db

import (
	"testing"
	"time"

	"workout-tracker/internal"
)

func syncActs(t *testing.T, s *Store, uid int, acts []internal.Activity, gone ...int) syncResult {
	t.Helper()
	var res syncResult
	tx, err := s.conn.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if res, err = syncActivities(tx, uid, acts, gone); err != nil {
		tx.Rollback()
		t.Fatalf("sync: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	return res
}

func sampleActivities(uid int) []internal.Activity {
	sess := 77
	// Nanoseconds and a non-UTC zone on purpose: the column keeps
	// microseconds in UTC, and that must not read as a change.
	denver, _ := time.LoadLocation("America/Denver")
	start := time.Date(2026, 11, 30, 18, 41, 7, 123456789, denver)
	return []internal.Activity{
		{ID: 1, UserID: uid, Sport: "run", StartTime: start, DurationS: 3600,
			DistanceM: 10012.5, AvgHR: 151, Name: "Evening run", Intensity: "moderate",
			Vectors:          internal.Vectors{},
			Contrib:          map[string]float64{"run": 1, "bike": 0.35},
			GarminActivityID: 1001, PlannedSessionID: &sess, LinkConfidence: 0.91, LinkSource: "auto"},
		{ID: 2, UserID: uid, Sport: "strength", StartTime: start.Add(-48 * time.Hour), DurationS: 2700,
			Name: "Lift", Intensity: "hard", Contrib: map[string]float64{},
			StrengthSets:     []internal.StrengthSet{{ID: 1, Exercise: "squat", SetNum: 1, Reps: 5, WeightKg: 100, Source: "user", Edited: true}},
			GarminActivityID: 1002},
		{ID: 3, UserID: uid, Sport: "ruck", StartTime: start.Add(-72 * time.Hour), DurationS: 5400,
			PackWeightK: 18.1, Name: "Ruck", Intensity: "easy", Archived: true},
	}
}

func TestSyncActivitiesWritesOnlyChanges(t *testing.T) {
	s := testStore(t)
	acts := sampleActivities(1)

	if r := syncActs(t, s, 1, acts); r.Inserted != 3 || r.Updated+r.Deleted+r.Unchanged != 0 {
		t.Fatalf("first sync: %+v", r)
	}
	// The same list again, and the list as read back: nothing to write.
	if r := syncActs(t, s, 1, acts); r.Unchanged != 3 || r.Inserted+r.Updated+r.Deleted != 0 {
		t.Fatalf("identical sync wrote: %+v", r)
	}
	if r := syncActs(t, s, 1, s.Activities(1)); r.Unchanged != 3 || r.Inserted+r.Updated+r.Deleted != 0 {
		t.Fatalf("read-back sync wrote: %+v", r)
	}

	// One field changed: one row written.
	acts[0].AvgHR = 152
	if r := syncActs(t, s, 1, acts); r.Updated != 1 || r.Unchanged != 2 {
		t.Fatalf("one change: %+v", r)
	}

	// Drop activity 2 and add activity 4 carrying 2's Garmin id (a re-upload
	// with a new local id). The unique (user, garmin id) index must not trip.
	repl := acts[1]
	repl.ID = 4
	acts = []internal.Activity{acts[0], acts[2], repl}
	if r := syncActs(t, s, 1, acts, 2); r.Deleted != 1 || r.Inserted != 1 || r.Unchanged != 2 {
		t.Fatalf("replace: %+v", r)
	}

	got := s.Activities(1)
	if len(got) != 3 {
		t.Fatalf("stored %d activities, want 3", len(got))
	}
	byID := map[int]internal.Activity{}
	for _, a := range got {
		byID[a.ID] = a
	}
	if byID[1].AvgHR != 152 || byID[4].GarminActivityID != 1002 || !byID[3].Archived ||
		byID[1].PlannedSessionID == nil || *byID[1].PlannedSessionID != 77 ||
		len(byID[4].StrengthSets) != 1 || !byID[4].StrengthSets[0].Edited {
		t.Fatalf("stored rows wrong: %+v", got)
	}

	// Another user's rows are never touched.
	other := sampleActivities(2)
	syncActs(t, s, 2, other)
	if r := syncActs(t, s, 1, nil); r.Deleted != 0 {
		t.Fatalf("an empty list deleted: %+v", r)
	}
	if r := syncActs(t, s, 1, nil, 1, 3, 4); r.Deleted != 3 {
		t.Fatalf("clearing user 1: %+v", r)
	}
	if len(s.Activities(2)) != 3 {
		t.Fatal("clearing user 1 touched user 2")
	}
}

func TestSyncSessionsWritesOnlyChanges(t *testing.T) {
	s := testStore(t)
	other := 2
	ss := []internal.PlannedSession{
		{ID: 10, UserID: 1, Date: "2026-12-02", StartTime: "06:00", Sport: "swim", DurationMin: 45,
			Intensity: "easy", Title: "Pool", Status: "planned", SharedWithUser: &other},
		{ID: 11, UserID: 1, Date: "2026-12-03", Sport: "bike", DurationMin: 90, Status: "planned", Key: true},
	}
	s.SetSessions(1, ss)
	run := func() syncResult {
		tx, err := s.conn.Begin()
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		r, err := syncSessions(tx, 1, s.Sessions(1), nil)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	if r := run(); r.Unchanged != 2 || r.Inserted+r.Updated+r.Deleted != 0 {
		t.Fatalf("read-back sync wrote: %+v", r)
	}
	ss[1].Status = "completed"
	s.SetSessions(1, ss[1:])
	if n := len(s.Sessions(1)); n != 2 {
		t.Fatalf("a session left out of the list was deleted: %d stored", n)
	}
	s.ReplaceSessions(1, ss[1:], []int{10})
	got := s.Sessions(1)
	if len(got) != 1 || got[0].ID != 11 || got[0].Status != "completed" {
		t.Fatalf("sessions after replace: %+v", got)
	}
}
