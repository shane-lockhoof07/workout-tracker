package internal

import (
	"testing"
	"time"
)

// Auto-linking failed for real athletes while every test passed, because the
// tests built activities and plans in the same zone (UTC) and so never saw
// the planned wall-clock time read as UTC against a Denver activity. Nothing
// auto-linked for one athlete for five weeks; every session aged into
// "missed", and the weekly revision cut her block to three hours a week while
// she trained ten.

// inDenver runs a test with the server's zone set as it is in production.
func inDenver(t *testing.T) {
	t.Helper()
	loc, err := time.LoadLocation("America/Denver")
	if err != nil {
		t.Skipf("no tzdata: %v", err)
	}
	prev := time.Local
	time.Local = loc
	t.Cleanup(func() { time.Local = prev })
}

// The case taken from production: a 45-minute easy run planned for 08:00,
// done as a 47-minute run at 15:02 the same afternoon.
func TestSameDayRunAtADifferentTimeAutoLinks(t *testing.T) {
	inDenver(t)
	start := time.Date(2026, 9, 24, 21, 2, 0, 0, time.UTC) // 15:02 MDT
	a := Activity{ID: 1, Sport: "run", StartTime: start, DurationS: 47 * 60,
		Intensity: "easy", LinkSource: "none"}
	a.Vectors = ScoreVectors("run", "easy", 47, 0, 60, 0)
	p := plan(1, "2026-09-24", "08:00", "run", 45, "easy", false)

	res := Reconcile([]Activity{a}, []PlannedSession{p},
		time.Date(2026, 10, 5, 12, 0, 0, 0, time.UTC))
	if len(res.Linked) != 1 {
		t.Fatalf("a same-day, same-sport, same-length run should auto-link; "+
			"score %.2f, %d suggestion(s)", LinkScore(a, p), len(res.Suggestions))
	}
	if len(res.Missed) != 0 {
		t.Errorf("the session was done and must not be marked missed")
	}
}

// An evening workout in Denver is the next day in UTC. It belongs to the
// local day, and must score as same-day against that day's plan.
func TestEveningActivityMatchesItsLocalDay(t *testing.T) {
	inDenver(t)
	start := time.Date(2026, 10, 2, 2, 36, 0, 0, time.UTC) // 20:36 MDT, Oct 1
	a := Activity{ID: 1, Sport: "swim", StartTime: start, DurationS: 28 * 60}
	same := plan(1, "2026-10-01", "18:00", "swim", 25, "easy", false)
	next := plan(2, "2026-10-02", "18:00", "swim", 25, "easy", false)

	if linkTimeScore(a, same) <= linkTimeScore(a, next) {
		t.Errorf("an Oct 1 evening swim should fit Oct 1's plan better than Oct 2's "+
			"(%.2f vs %.2f)", linkTimeScore(a, same), linkTimeScore(a, next))
	}
}

// The planned time is wall-clock in the athlete's zone. Read that way, a
// session done exactly on time scores a perfect fit.
func TestPlannedTimeIsReadInLocalZone(t *testing.T) {
	inDenver(t)
	start := time.Date(2026, 9, 24, 14, 0, 0, 0, time.UTC) // 08:00 MDT
	a := Activity{ID: 1, Sport: "run", StartTime: start, DurationS: 45 * 60}
	p := plan(1, "2026-09-24", "08:00", "run", 45, "easy", false)
	if got := linkTimeScore(a, p); got < 0.99 {
		t.Errorf("on-time session scored %.2f on time, want ~1", got)
	}
}

// The day still matters: the further apart, the weaker the fit, and beyond
// two days it is not the same session.
func TestTimeScoreFallsWithDays(t *testing.T) {
	inDenver(t)
	p := plan(1, "2026-09-24", "08:00", "run", 45, "easy", false)
	at := func(day int) float64 {
		a := Activity{Sport: "run",
			StartTime: time.Date(2026, 9, day, 14, 0, 0, 0, time.UTC)}
		return linkTimeScore(a, p)
	}
	if !(at(24) > at(25) && at(25) > at(26) && at(26) > at(27)) {
		t.Errorf("time fit should fall with each day away: %.2f %.2f %.2f %.2f",
			at(24), at(25), at(26), at(27))
	}
	if at(27) != 0 {
		t.Errorf("three days away is not the same session, scored %.2f", at(27))
	}
}
