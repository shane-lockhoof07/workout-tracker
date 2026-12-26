package db

import (
	"reflect"
	"testing"
	"time"

	"workout-tracker/internal"
)

func TestAPowerEditIsOneAthletesAndSurvivesASync(t *testing.T) {
	s := testStore(t)
	ride := func(uid int) internal.Activity {
		return internal.Activity{ID: 7, UserID: uid, Sport: "bike", StartTime: time.Now(), DurationS: 600, Name: "Ride"}
	}
	s.SetActivities(1, []internal.Activity{ride(1)})
	s.SetActivities(2, []internal.Activity{ride(2)})
	for _, e := range []internal.RideEdit{{Level: 3}, {Level: 4, Watts: 180}} {
		if err := s.SaveRideEdit(1, 7, e); err != nil {
			t.Fatal(err)
		}
	}
	changed := ride(1)
	changed.Name = "Evening ride"
	s.SetActivities(1, []internal.Activity{changed})
	if got := s.RideEdits(1)[7]; got != (internal.RideEdit{Level: 4, Watts: 180}) {
		t.Errorf("after a sync: %+v", got)
	}
	if got := s.RideEdits(2); len(got) != 0 {
		t.Errorf("someone else's: %+v", got)
	}
}

func TestATrainerSetupIsKeptPerAthlete(t *testing.T) {
	s := testStore(t)
	if _, err := s.conn.Exec(`INSERT INTO users (id, username, name) VALUES (1, 'one', 'One'), (2, 'two', 'Two') ON CONFLICT DO NOTHING`); err != nil {
		t.Fatal(err)
	}
	b := internal.BikeSetup{Trainer: "tacx_boost", Level: 2, Known: internal.KnownPower{Level: 2, KmH: 36, Watts: 250},
		Levels: []internal.LevelSince{{From: "2026-03-10", Level: 2}}}
	if err := s.SaveBikeSetup(1, internal.BikeSetup{}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveBikeSetup(1, b); err != nil {
		t.Fatal(err)
	}
	if got := s.BikeSetup(1); !reflect.DeepEqual(got, b) {
		t.Errorf("%+v", got)
	}
	if got := s.BikeSetup(2); !reflect.DeepEqual(got, internal.BikeSetup{}) {
		t.Errorf("someone else's: %+v", got)
	}
}
