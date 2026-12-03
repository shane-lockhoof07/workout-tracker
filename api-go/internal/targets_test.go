package internal

import (
	"testing"
	"time"
)

func TestTargetsAreStampedActive(t *testing.T) {
	// Every read path filters on Active, and clients send a discipline and a
	// time, not bookkeeping. Without stamping, targets saved correctly and
	// then vanished on read — which looks exactly like a save that failed.
	got := activeTargets([]Target{
		{Discipline: "swim", TargetTimeS: 2100},
		{Discipline: "bike", TargetTimeS: 10800},
	})
	if len(got) != 2 {
		t.Fatalf("got %d targets, want 2", len(got))
	}
	for _, x := range got {
		if !x.Active {
			t.Errorf("%s target was not marked active", x.Discipline)
		}
		if x.Version < 1 {
			t.Errorf("%s target has version %d", x.Discipline, x.Version)
		}
	}
}

func TestBlankTargetsAreDropped(t *testing.T) {
	// An empty field is not a goal; storing it would score the athlete
	// against zero seconds.
	got := activeTargets([]Target{
		{Discipline: "swim", TargetTimeS: 2100},
		{Discipline: "bike", TargetTimeS: 0},
		{Discipline: "run", TargetTimeS: -5},
	})
	if len(got) != 1 || got[0].Discipline != "swim" {
		t.Errorf("blank targets were not dropped: %+v", got)
	}
}

func TestExistingVersionIsPreserved(t *testing.T) {
	got := activeTargets([]Target{{Discipline: "run", TargetTimeS: 6600, Version: 3}})
	if got[0].Version != 3 {
		t.Errorf("version = %d, want the supplied 3", got[0].Version)
	}
}

func TestOverallTargetIsDerivedFromTheLegs(t *testing.T) {
	// Setting a time per discipline and no total is a normal way to think
	// about a triathlon. It used to leave the overall with no target: no
	// delta, and a trajectory that defaulted to "ahead" regardless.
	ev := Event{
		ID: 1, Name: "70.3", Kind: "triathlon_70.3", Date: "2027-06-12",
		SubEvents: []SubEvent{
			{Discipline: "swim", DistanceM: 1931},
			{Discipline: "bike", DistanceM: 90000},
			{Discipline: "run", DistanceM: 21097},
		},
	}
	targets := []Target{
		{EventID: 1, Discipline: "swim", TargetTimeS: 2100, Active: true},
		{EventID: 1, Discipline: "bike", TargetTimeS: 10800, Active: true},
		{EventID: 1, Discipline: "run", TargetTimeS: 6600, Active: true},
	}
	refs := AthleteRefs{
		RunRefDistanceM: 10000, RunRefTimeS: 2610, RunExponent: 1.06,
		FTPWatts: 250, SwimCSSPer100S: 105, WeightKg: 78,
	}
	fitness := map[string]float64{"swim": 20, "bike": 30, "run": 30}
	required := map[string]float64{"swim": 25, "bike": 35, "run": 35}
	trend := map[string]float64{}

	spec := map[string]float64{"swim": 0.8, "bike": 0.8, "run": 0.8}
	now := time.Date(2027, 3, 1, 0, 0, 0, 0, time.UTC)
	got := ComputeReadiness(ev, targets, refs, fitness, required, trend, 0,
		spec, 1609, now)

	want := 2100 + 10800 + 6600 + 360 // legs plus transitions
	if got.Overall.TargetTimeS != want {
		t.Errorf("overall target = %d, want %d (sum of legs + transitions)",
			got.Overall.TargetTimeS, want)
	}
	if got.Overall.Note == "" {
		t.Error("a derived target should say it was derived")
	}
}

func TestAnExplicitOverallTargetWins(t *testing.T) {
	ev := Event{
		ID: 1, Kind: "triathlon_70.3", Date: "2027-06-12",
		SubEvents: []SubEvent{
			{Discipline: "swim", DistanceM: 1931},
			{Discipline: "bike", DistanceM: 90000},
			{Discipline: "run", DistanceM: 21097},
		},
	}
	targets := []Target{
		{EventID: 1, Discipline: "", TargetTimeS: 18000, Active: true},
		{EventID: 1, Discipline: "swim", TargetTimeS: 2100, Active: true},
		{EventID: 1, Discipline: "bike", TargetTimeS: 10800, Active: true},
		{EventID: 1, Discipline: "run", TargetTimeS: 6600, Active: true},
	}
	refs := AthleteRefs{RunRefDistanceM: 10000, RunRefTimeS: 2610,
		RunExponent: 1.06, FTPWatts: 250, SwimCSSPer100S: 105, WeightKg: 78}
	got := ComputeReadiness(ev, targets, refs,
		map[string]float64{"swim": 20, "bike": 30, "run": 30},
		map[string]float64{"swim": 25, "bike": 35, "run": 35},
		map[string]float64{}, 0,
		map[string]float64{"swim": 0.8, "bike": 0.8, "run": 0.8}, 1609,
		time.Date(2027, 3, 1, 0, 0, 0, 0, time.UTC))

	if got.Overall.TargetTimeS != 18000 {
		t.Errorf("overall target = %d, want the stated 18000", got.Overall.TargetTimeS)
	}
}

func TestAPartialSetOfLegTargetsDerivesNothing(t *testing.T) {
	// Summing two of three legs would understate the goal and flatter the
	// athlete against it.
	ev := Event{
		ID: 1, Kind: "triathlon_70.3", Date: "2027-06-12",
		SubEvents: []SubEvent{
			{Discipline: "swim", DistanceM: 1931},
			{Discipline: "bike", DistanceM: 90000},
			{Discipline: "run", DistanceM: 21097},
		},
	}
	targets := []Target{
		{EventID: 1, Discipline: "swim", TargetTimeS: 2100, Active: true},
		{EventID: 1, Discipline: "bike", TargetTimeS: 10800, Active: true},
	}
	refs := AthleteRefs{RunRefDistanceM: 10000, RunRefTimeS: 2610,
		RunExponent: 1.06, FTPWatts: 250, SwimCSSPer100S: 105, WeightKg: 78}
	got := ComputeReadiness(ev, targets, refs,
		map[string]float64{"swim": 20, "bike": 30, "run": 30},
		map[string]float64{"swim": 25, "bike": 35, "run": 35},
		map[string]float64{}, 0,
		map[string]float64{"swim": 0.8, "bike": 0.8, "run": 0.8}, 1609,
		time.Date(2027, 3, 1, 0, 0, 0, 0, time.UTC))

	if got.Overall.TargetTimeS != 0 {
		t.Errorf("overall target = %d, want 0 with an incomplete set of legs",
			got.Overall.TargetTimeS)
	}
}
