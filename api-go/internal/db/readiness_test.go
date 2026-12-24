package db

import (
	"slices"
	"testing"
	"time"

	"workout-tracker/internal"
)

func TestAnEventKeepsItsGoalLifts(t *testing.T) {
	s := testStore(t)
	goals := []internal.GoalLift{{Lift: "Deadlift", WeightKg: 200}}
	ev := s.SaveEvent(1, internal.Event{Name: "Meet", Kind: "strength", Date: "2027-04-01", GoalLifts: goals})
	find := func() internal.Event {
		for _, e := range s.Events(1) {
			if e.ID == ev.ID {
				return e
			}
		}
		t.Fatal("the event is gone")
		return internal.Event{}
	}
	if got := find().GoalLifts; !slices.Equal(got, goals) {
		t.Errorf("%+v", got)
	}
	ev.GoalLifts = nil
	s.SaveEvent(1, ev)
	if got := find().GoalLifts; len(got) != 0 {
		t.Errorf("still there: %+v", got)
	}
}

func TestAPredictionReviewIsKeptForItsOwnerUntilTheEventGoes(t *testing.T) {
	s := testStore(t)
	mine := s.SaveEvent(1, internal.Event{Name: "Race", Kind: "run", Date: "2027-04-01"})
	theirs := mine
	theirs.UserID = 2
	s.SaveEvent(2, theirs)
	at := time.Date(2027, 1, 3, 4, 0, 0, 0, time.UTC)
	save := func(summary string) {
		s.SavePredictionReview(1, internal.StoredReview{EventID: mine.ID, ReviewedAt: at,
			Review: internal.PredictionReview{Summary: summary},
			Inputs: internal.PredictionInputs{Goal: "g", Times: map[string]int{"": 6000}, Scores: map[string]int{"": 60}}})
	}
	save("first")
	save("second")
	got := s.PredictionReviews(1)
	if len(got) != 1 || got[0].Review.Summary != "second" || got[0].Inputs.Times[""] != 6000 ||
		got[0].Inputs.Goal != "g" || !got[0].ReviewedAt.Equal(at) {
		t.Errorf("%+v", got)
	}
	if other := s.PredictionReviews(2); len(other) != 0 {
		t.Errorf("someone else's review: %+v", other)
	}
	s.DeleteEvent(1, mine.ID)
	if left := s.PredictionReviews(1); len(left) != 0 {
		t.Errorf("left behind: %+v", left)
	}
}
