package internal

import (
	"testing"
	"time"
)

func TestManualCompletionSurvivesReconcile(t *testing.T) {
	// The sessions most likely to be marked by hand are exactly the ones the
	// watch never recorded. Letting reconcile match one to an unrelated
	// activity would overwrite the athlete's own statement about what
	// happened.
	now := time.Date(2026, 9, 5, 12, 0, 0, 0, time.UTC)
	sessions := []PlannedSession{{
		ID: 1, Date: "2026-09-03", Sport: "strength", DurationMin: 60,
		Intensity: "moderate", Status: "completed", // marked by hand
	}}
	// An activity on the same day that would otherwise match.
	acts := []Activity{{
		ID: 100, Sport: "strength", DurationS: 3600, Intensity: "moderate",
		StartTime: time.Date(2026, 9, 3, 17, 0, 0, 0, time.UTC),
	}}

	res := Reconcile(acts, sessions, now)
	for _, m := range res.Linked {
		if m.PlannedSessionID == 1 {
			t.Errorf("a manually completed session was re-matched: %+v", m)
		}
	}
}

func TestManualCompletionIsNotMarkedMissed(t *testing.T) {
	now := time.Date(2026, 9, 20, 12, 0, 0, 0, time.UTC)
	sessions := []PlannedSession{{
		ID: 1, Date: "2026-09-01", Sport: "swim", DurationMin: 45,
		Status: "completed",
	}}
	res := Reconcile(nil, sessions, now)
	for _, id := range res.Missed {
		if id == 1 {
			t.Error("a session marked done by hand was reported missed")
		}
	}
}

func TestAnUnmarkedSessionIsStillMatched(t *testing.T) {
	// The guard must not stop ordinary reconciliation working.
	now := time.Date(2026, 9, 5, 12, 0, 0, 0, time.UTC)
	sessions := []PlannedSession{{
		ID: 1, Date: "2026-09-03", Sport: "run", DurationMin: 60,
		Intensity: "easy", Status: "planned",
		Vectors: Vectors{AerobicLoad: 40},
	}}
	acts := []Activity{{
		ID: 100, Sport: "run", DurationS: 3600, Intensity: "easy",
		StartTime: time.Date(2026, 9, 3, 6, 0, 0, 0, time.UTC),
		Vectors:   Vectors{AerobicLoad: 40},
	}}
	res := Reconcile(acts, sessions, now)
	if len(res.Linked) == 0 {
		t.Error("an ordinary planned session was not matched")
	}
}

func TestStatusValidation(t *testing.T) {
	// Status drives compliance, which drives the weekly assessment. A typo'd
	// value would count as neither done nor missed and skew everything after.
	for _, ok := range []string{"planned", "completed", "missed", "modified", "substituted"} {
		if !validSessionStatus(ok) {
			t.Errorf("%q should be valid", ok)
		}
	}
	for _, bad := range []string{"", "done", "COMPLETED", "complete", "skipped"} {
		if validSessionStatus(bad) {
			t.Errorf("%q should be rejected", bad)
		}
	}
}

func TestDoneStatusesCountAsAccountedFor(t *testing.T) {
	for _, s := range []string{"completed", "modified", "substituted"} {
		if !isDoneStatus(s) {
			t.Errorf("%q should count as done", s)
		}
	}
	for _, s := range []string{"planned", "missed", ""} {
		if isDoneStatus(s) {
			t.Errorf("%q should not count as done", s)
		}
	}
}
