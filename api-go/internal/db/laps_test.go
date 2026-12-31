package db

import (
	"slices"
	"testing"
	"time"

	"workout-tracker/internal"
)

func TestLapsBelongToOneActivityAndGoWithIt(t *testing.T) {
	s := testStore(t)
	act := func(uid int) internal.Activity {
		return internal.Activity{ID: 7, UserID: uid, Sport: "run", StartTime: time.Now(), DurationS: 600, Name: "Run"}
	}
	s.SetActivities(1, []internal.Activity{act(1)})
	s.SetActivities(2, []internal.Activity{act(2)})
	mine := []internal.Lap{{DurationS: 300.4, DistanceM: 1100.5, AvgHR: 160, Kind: "interval"}, {DurationS: 120}}
	s.SaveLaps(1, 7, mine[:1])
	s.SaveLaps(1, 7, mine)
	if got, err := s.Laps(1, 7); err != nil || !slices.Equal(got, mine) {
		t.Errorf("%+v %v", got, err)
	}
	if got, err := s.Laps(2, 7); err != nil || len(got) != 0 {
		t.Errorf("someone else's laps: %+v %v", got, err)
	}
	// A sync rewrites the activities and must not lose the laps.
	changed := act(1)
	changed.Name = "Evening run"
	s.SetActivities(1, []internal.Activity{changed})
	if got, _ := s.Laps(1, 7); len(got) != 2 {
		t.Errorf("lost by a sync: %+v", got)
	}
	rec := internal.Recording{T: []float64{0, 2.5}, D: []float64{0, 8}, HR: []int{0, 120}, W: []int{0, 0}}
	s.SaveRecording(1, 7, rec)
	if got, err := s.Recording(1, 7); err != nil || got == nil || !slices.Equal(got.T, rec.T) || !slices.Equal(got.HR, rec.HR) {
		t.Errorf("recording: %+v %v", got, err)
	}
	if got, err := s.Recording(2, 7); err != nil || got != nil {
		t.Errorf("someone else's recording: %+v %v", got, err)
	}
	s.ReplaceActivities(1, nil, []int{7})
	if got, _ := s.Recording(1, 7); got != nil {
		t.Errorf("recording left behind: %+v", got)
	}
	if got, _ := s.Laps(1, 7); len(got) != 0 {
		t.Errorf("left behind: %+v", got)
	}
}
