package internal

import (
	"strings"
	"testing"
)

// Sessions prescribed by distance are matched on distance. Elapsed time
// includes rest at the wall and jog recoveries, so it says little about
// whether a swim set or a run workout was actually done.

// The case that prompted this: the full distance swum, with long rests, is
// the swim that was planned — not "more load than planned".
func TestSwimMatchedOnDistanceNotTime(t *testing.T) {
	a := act(1, "2026-09-14", "06:00", "swim", 70, "moderate")
	a.DistanceM = 2000
	p := plan(1, "2026-09-14", "06:00", "swim", 45, "moderate", false)
	p.DistanceM = 2000

	status, reason := deriveStatus(a, p)
	if status != "completed" {
		t.Errorf("status = %q (%s), want completed", status, reason)
	}

	// And the time gap does not cost it the match: an identical distance
	// scores the volume term in full.
	timeOnly := p
	timeOnly.DistanceM = 0
	if LinkScore(a, p) <= LinkScore(a, timeOnly) {
		t.Errorf("distance match %.2f should outscore time-only %.2f",
			LinkScore(a, p), LinkScore(a, timeOnly))
	}
}

// A swim cut short on distance is modified, even when it filled the time.
func TestShortSwimDistanceIsModified(t *testing.T) {
	a := act(1, "2026-09-14", "06:00", "swim", 45, "moderate")
	a.DistanceM = 1500
	p := plan(1, "2026-09-14", "06:00", "swim", 45, "moderate", false)
	p.DistanceM = 2000

	status, reason := deriveStatus(a, p)
	if status != "modified" {
		t.Fatalf("status = %q, want modified", status)
	}
	if !strings.Contains(reason, "short of") || !strings.Contains(reason, "yd") {
		t.Errorf("reason should state the shortfall in yards, got %q", reason)
	}
}

// A hard run is prescribed by distance like anything else.
func TestHardRunMatchedOnDistance(t *testing.T) {
	a := act(1, "2026-09-14", "06:00", "run", 40, "hard")
	a.DistanceM = 8000
	p := plan(1, "2026-09-14", "06:00", "run", 55, "hard", false)
	p.DistanceM = 8000

	if status, reason := deriveStatus(a, p); status != "completed" {
		t.Errorf("status = %q (%s), want completed", status, reason)
	}
}

// Easy runs and rides are held to heart rate, so covering less ground in the
// planned time is the session done right. Time decides, not distance.
func TestEasyRunIgnoresDistance(t *testing.T) {
	for _, sport := range []string{"run", "bike"} {
		a := act(1, "2026-09-14", "06:00", sport, 50, "easy")
		a.DistanceM = 6000
		p := plan(1, "2026-09-14", "06:00", sport, 50, "easy", false)
		p.DistanceM = 10000

		if DistanceTargeted(p) {
			t.Errorf("easy %s should not be distance-targeted", sport)
		}
		if status, reason := deriveStatus(a, p); status != "completed" {
			t.Errorf("easy %s: status = %q (%s), want completed", sport, status, reason)
		}
	}
}

// An easy swim is not exempt — the exception is about heart-rate-governed
// running and riding, not the word "easy".
func TestEasySwimStillTargeted(t *testing.T) {
	p := plan(1, "2026-09-14", "06:00", "swim", 30, "easy", false)
	p.DistanceM = 1200
	if !DistanceTargeted(p) {
		t.Error("easy swim with a distance should be matched on distance")
	}
}

// With no distance recorded — treadmill, watch left in the bag — matching
// falls back to time rather than scoring the volume term as zero.
func TestMissingActivityDistanceFallsBackToTime(t *testing.T) {
	a := act(1, "2026-09-14", "06:00", "run", 50, "moderate")
	p := plan(1, "2026-09-14", "06:00", "run", 50, "moderate", false)
	p.DistanceM = 10000

	timeOnly := p
	timeOnly.DistanceM = 0
	if got, want := LinkScore(a, p), LinkScore(a, timeOnly); got != want {
		t.Errorf("score = %.2f, want the time-only %.2f", got, want)
	}
	if status, _ := deriveStatus(a, p); status != "completed" {
		t.Errorf("status = %q, want completed", status)
	}
}

// Trimming a session's time trims its distance with it; otherwise shortening
// a session quietly asks for it faster.
func TestSetDurationScalesDistance(t *testing.T) {
	p := PlannedSession{DurationMin: 60, DistanceM: 3000}
	setDuration(&p, 45)
	if p.DurationMin != 45 || p.DistanceM != 2250 {
		t.Errorf("got %dmin %.0fm, want 45min 2250m", p.DurationMin, p.DistanceM)
	}

	timeOnly := PlannedSession{DurationMin: 60}
	setDuration(&timeOnly, 30)
	if timeOnly.DistanceM != 0 {
		t.Errorf("time-only session gained a distance: %.0f", timeOnly.DistanceM)
	}
}
