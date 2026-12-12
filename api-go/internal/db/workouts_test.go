package db

import (
	"testing"
	"time"

	"workout-tracker/internal"
)

func TestWorkoutLogsAreKeptPerAthlete(t *testing.T) {
	_, s := accessFixture(t)
	w := &Workouts{DB: s.conn}
	start := time.Now().Truncate(time.Second)
	l := internal.WorkoutLog{ID: "phone-0001", SessionID: 5, Title: "Heavy deadlift", StartedAt: start, Rev: 1,
		Exercises: []internal.LogExercise{{Name: "Deadlift", Sets: []internal.LogSet{{Reps: 5, WeightKg: 102.06, Planned: true}}}}}
	older := l
	older.ID, older.StartedAt = "phone-0000", start.Add(-time.Hour)
	for _, x := range []internal.WorkoutLog{l, older} {
		if err := w.SaveWorkoutLog(1, x); err != nil {
			t.Fatal(err)
		}
	}
	l.Rev, l.ActivityID, l.Exercises[0].Sets[0].Done = 2, 77, true
	if err := w.SaveWorkoutLog(1, l); err != nil {
		t.Fatal(err)
	}
	got, err := w.ListWorkoutLogs(1)
	if err != nil || len(got) != 2 || got[0].ID != l.ID || got[0].ActivityID != 77 || got[0].Rev != 2 ||
		!got[0].Exercises[0].Sets[0].Done || !got[0].StartedAt.Equal(start) {
		t.Fatalf("%+v %v", got, err)
	}
	if other, _ := w.ListWorkoutLogs(2); len(other) != 0 {
		t.Errorf("another athlete sees them: %+v", other)
	}
	w.DeleteWorkoutLog(2, l.ID)
	w.DeleteWorkoutLog(1, older.ID)
	if got, _ := w.ListWorkoutLogs(1); len(got) != 1 {
		t.Errorf("%d left, want 1", len(got))
	}
}
