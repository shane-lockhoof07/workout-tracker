package db

import (
	"testing"
	"time"

	"workout-tracker/internal"
)

// Two users share one database and one browser session. A query that forgets
// its user id shows one person the other's training, which is both a privacy
// problem and — worse for a training app — silently wrong numbers.

func TestUsersNeverSeeEachOthersData(t *testing.T) {
	s := testStore(t)
	s.SeedUsers()
	now := time.Date(2026, 9, 5, 6, 0, 0, 0, time.UTC)

	s.SetActivities(1, []internal.Activity{
		{ID: 100, UserID: 1, Sport: "run", StartTime: now, DurationS: 3600},
		{ID: 101, UserID: 1, Sport: "bike", StartTime: now.AddDate(0, 0, -1), DurationS: 7200},
	})
	s.SetActivities(2, []internal.Activity{
		{ID: 200, UserID: 2, Sport: "swim", StartTime: now, DurationS: 1800},
	})

	first := s.Activities(1)
	second := s.Activities(2)

	if len(first) != 2 || len(second) != 1 {
		t.Fatalf("counts leaked: first=%d second=%d", len(first), len(second))
	}
	for _, a := range first {
		if a.UserID != 1 {
			t.Errorf("user 1 was shown an activity belonging to user %d", a.UserID)
		}
	}
	for _, a := range second {
		if a.UserID != 2 {
			t.Errorf("user 2 was shown an activity belonging to user %d", a.UserID)
		}
		if a.Sport != "swim" {
			t.Errorf("user 2 saw a %s — that is user 1's data", a.Sport)
		}
	}
}

func TestWritingOneUserDoesNotDisturbTheOther(t *testing.T) {
	// These write and delete by id, and ids are not unique across people. A
	// missing WHERE would reach into the other person's history.
	s := testStore(t)
	s.SeedUsers()
	now := time.Now().UTC()

	s.SetActivities(1, []internal.Activity{
		{ID: 100, UserID: 1, Sport: "run", StartTime: now, DurationS: 3600}})
	s.SetActivities(2, []internal.Activity{
		{ID: 200, UserID: 2, Sport: "swim", StartTime: now, DurationS: 1800}})

	// Rewrite user 1 entirely.
	s.ReplaceActivities(1, []internal.Activity{
		{ID: 102, UserID: 1, Sport: "ruck", StartTime: now, DurationS: 5400}}, []int{100, 200})

	if n := len(s.Activities(2)); n != 1 {
		t.Errorf("rewriting user 1 left user 2 with %d activities, want 1", n)
	}
	if got := s.Activities(2)[0].Sport; got != "swim" {
		t.Errorf("user 2's activity became %q", got)
	}
}

func TestEveryEntityIsScopedPerUser(t *testing.T) {
	s := testStore(t)
	s.SeedUsers()
	now := time.Now().UTC()

	// Give each user one of everything.
	for _, uid := range []int{1, 2} {
		s.SaveEvent(uid, internal.Event{Name: "event", Kind: "run", Date: "2027-01-01"})
		s.SaveGoal(uid, internal.Goal{Name: "goal", Active: true})
		s.SaveTest(uid, internal.TestResult{Kind: "cooper", Date: "2026-09-01",
			Inputs: map[string]float64{"distance_mi": 1.5}})
		s.SetSessions(uid, []internal.PlannedSession{
			{ID: uid * 10, UserID: uid, Date: "2026-09-07", Sport: "run", DurationMin: 45}})
		s.SetMetrics(uid, []internal.DailyMetric{
			{UserID: uid, Date: "2026-09-01", SleepH: float64(6 + uid)}})
		s.SetRefs(uid, internal.AthleteRefs{WeightKg: float64(70 + uid)})
		s.SetShift(uid, internal.Shift{Date: "2026-09-07", ShiftType: "day12"})
		s.SetTestPinned(uid, "cooper", true)
		s.SaveTrainingBlock(uid, internal.TrainingBlock{
			Name: "block", Weeks: []internal.BlockWeek{{Index: 1, WeekStart: "2026-09-07"}}})
		s.SaveAssessment(uid, internal.ReadinessAssessment{
			EventID: uid, GeneratedAt: now.Format(time.RFC3339), Headline: "h"})
	}

	for _, uid := range []int{1, 2} {
		if n := len(s.Events(uid)); n != 1 {
			t.Errorf("user %d sees %d events, want 1", uid, n)
		}
		if n := len(s.Goals(uid)); n != 1 {
			t.Errorf("user %d sees %d goals, want 1", uid, n)
		}
		if n := len(s.Tests(uid)); n != 1 {
			t.Errorf("user %d sees %d tests, want 1", uid, n)
		}
		if n := len(s.Sessions(uid)); n != 1 {
			t.Errorf("user %d sees %d sessions, want 1", uid, n)
		}
		if n := len(s.Metrics(uid)); n != 1 {
			t.Errorf("user %d sees %d metrics, want 1", uid, n)
		}
		if n := len(s.TrainingBlocks(uid)); n != 1 {
			t.Errorf("user %d sees %d blocks, want 1", uid, n)
		}
		if n := len(s.Assessments(uid)); n != 1 {
			t.Errorf("user %d sees %d assessments, want 1", uid, n)
		}
		if n := len(s.Shifts(uid)); n != 1 {
			t.Errorf("user %d sees %d shifts, want 1", uid, n)
		}
		// Refs are a singleton per user and easy to get wrong.
		if got := s.Refs(uid).WeightKg; got != float64(70+uid) {
			t.Errorf("user %d has weight %v, want %v", uid, got, 70+uid)
		}
		if got := s.Metrics(uid)[0].SleepH; got != float64(6+uid) {
			t.Errorf("user %d has sleep %v, want %v", uid, got, 6+uid)
		}
	}
}

func TestDeletingForOneUserLeavesTheOther(t *testing.T) {
	s := testStore(t)
	s.SeedUsers()

	e1 := s.SaveEvent(1, internal.Event{Name: "first race", Kind: "run", Date: "2027-01-01"})
	e2 := s.SaveEvent(2, internal.Event{Name: "second race", Kind: "run", Date: "2027-01-01"})

	// Deleting user 1's event by id must not touch user 2's.
	s.DeleteEvent(1, e1.ID)
	if n := len(s.Events(2)); n != 1 {
		t.Fatalf("user 2 lost their event when user 1 deleted theirs")
	}
	if s.Events(2)[0].ID != e2.ID {
		t.Error("the surviving event is not user 2's")
	}
	// And a cross-user delete must fail rather than succeed silently.
	if s.DeleteEvent(1, e2.ID) {
		t.Error("user 1 deleted user 2's event")
	}
	if n := len(s.Events(2)); n != 1 {
		t.Error("user 2's event was removed by a cross-user delete")
	}
}
