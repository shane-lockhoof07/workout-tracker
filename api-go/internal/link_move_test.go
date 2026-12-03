package internal

import (
	"testing"
	"time"
)

// Linking an activity that happened on a different day moves the planned
// session onto that day, so the calendar shows one piece of training where it
// actually happened rather than a completed plan on Saturday and the activity
// on Sunday.

func sessionOn(id int, date, sport string, min int) PlannedSession {
	return PlannedSession{
		ID: id, UserID: 1, Date: date, StartTime: "07:00", Sport: sport,
		DurationMin: min, Intensity: "easy", Title: "Long ride",
		Status:  "planned",
		Vectors: ScoreVectors(sport, "easy", min, 0, 75, 0),
	}
}

func activityAt(id int, ts, sport string, min int) Activity {
	t, err := time.ParseInLocation("2006-01-02T15:04:05", ts, time.Local)
	if err != nil {
		panic(err)
	}
	return Activity{
		ID: id, UserID: 1, Sport: sport, StartTime: t,
		DurationS: min * 60, Name: "Ride", Intensity: "easy",
		Vectors: ScoreVectors(sport, "easy", min, 0, 75, 0),
	}
}

func TestLinkMovesSessionToTheDayItHappened(t *testing.T) {
	p := sessionOn(1, "2026-09-12", "bike", 120)           // planned Saturday
	a := activityAt(9, "2026-09-13T08:00:00", "bike", 120) // ridden Sunday

	moveSessionToActivity(&p, a)

	if p.Date != "2026-09-13" {
		t.Errorf("session should move to the day it was done, got %s", p.Date)
	}
	if p.PlannedDate != "2026-09-12" {
		t.Errorf("original date should be remembered, got %q", p.PlannedDate)
	}
}

// A session done on the day it was planned is not a move, and must not be
// labelled as one.
func TestSameDayLinkDoesNotMarkAMove(t *testing.T) {
	p := sessionOn(1, "2026-09-12", "bike", 120)
	a := activityAt(9, "2026-09-12T18:30:00", "bike", 120)

	moveSessionToActivity(&p, a)

	if p.Date != "2026-09-12" {
		t.Errorf("date changed unexpectedly: %s", p.Date)
	}
	if p.PlannedDate != "" {
		t.Errorf("no move happened, planned_date should stay empty, got %q", p.PlannedDate)
	}
}

// The original date must survive a second move. Re-running reconciliation, or
// re-linking to a different day, previously risked overwriting the intent with
// an already-moved date — after which "planned for" would be a lie.
func TestOriginalDateSurvivesASecondMove(t *testing.T) {
	p := sessionOn(1, "2026-09-12", "bike", 120)

	moveSessionToActivity(&p, activityAt(9, "2026-09-13T08:00:00", "bike", 120))
	moveSessionToActivity(&p, activityAt(10, "2026-09-14T08:00:00", "bike", 120))

	if p.Date != "2026-09-14" {
		t.Errorf("should follow the latest activity, got %s", p.Date)
	}
	if p.PlannedDate != "2026-09-12" {
		t.Errorf("original planned date lost: got %q, want 2026-09-12", p.PlannedDate)
	}
}

// Moving back onto the planned day means the session is home; there is no
// longer a move to describe.
func TestMovingBackHomeClearsTheNote(t *testing.T) {
	p := sessionOn(1, "2026-09-12", "bike", 120)
	moveSessionToActivity(&p, activityAt(9, "2026-09-13T08:00:00", "bike", 120))
	moveSessionToActivity(&p, activityAt(9, "2026-09-12T09:00:00", "bike", 120))

	if p.Date != "2026-09-12" || p.PlannedDate != "" {
		t.Errorf("session back on its planned day should carry no move: date=%s planned=%q",
			p.Date, p.PlannedDate)
	}
}

func TestUnlinkRestoresThePlannedDay(t *testing.T) {
	p := sessionOn(1, "2026-09-12", "bike", 120)
	moveSessionToActivity(&p, activityAt(9, "2026-09-13T08:00:00", "bike", 120))

	restoreSessionDate(&p)

	if p.Date != "2026-09-12" {
		t.Errorf("unlink should put the session back, got %s", p.Date)
	}
	if p.PlannedDate != "" {
		t.Errorf("nothing to restore any more, got %q", p.PlannedDate)
	}
}

// A session that never moved must not be disturbed by an unlink.
func TestRestoreIsANoOpForAnUnmovedSession(t *testing.T) {
	p := sessionOn(1, "2026-09-12", "bike", 120)
	restoreSessionDate(&p)
	if p.Date != "2026-09-12" || p.PlannedDate != "" {
		t.Errorf("unmoved session changed: date=%s planned=%q", p.Date, p.PlannedDate)
	}
}

// The whole point: after reconciliation the session and its activity are on
// the same day, so the calendar renders them as one entry.
func TestReconcileLandsSessionAndActivityOnTheSameDay(t *testing.T) {
	now := time.Date(2026, 9, 15, 12, 0, 0, 0, time.Local)
	sessions := []PlannedSession{sessionOn(1, "2026-09-12", "bike", 120)}
	acts := []Activity{activityAt(9, "2026-09-13T08:00:00", "bike", 120)}

	res := Reconcile(acts, sessions, now)
	if len(res.Linked) != 1 {
		t.Fatalf("expected the cross-day pair to link, got %d linked, %d suggestions",
			len(res.Linked), len(res.Suggestions))
	}

	acts, sessions = ApplyReconcile(res, acts, sessions)

	if got := LocalDate(acts[0].StartTime); sessions[0].Date != got {
		t.Errorf("session on %s, activity on %s — they should share a day",
			sessions[0].Date, got)
	}
	if sessions[0].PlannedDate != "2026-09-12" {
		t.Errorf("plan's intent lost: %q", sessions[0].PlannedDate)
	}
	if !isDoneStatus(sessions[0].Status) {
		t.Errorf("status should be a done status, got %q", sessions[0].Status)
	}
}

// A session completed a day late still counts toward the week that planned
// it. Scoring it in the week it landed in would mean a week's compliance
// improves when the athlete is late — the session simply leaves.
func TestLateSessionStillCountsInItsPlannedWeek(t *testing.T) {
	p := sessionOn(1, "2026-09-12", "bike", 120)           // Sat, week of Sep 6
	a := activityAt(9, "2026-09-13T08:00:00", "bike", 120) // Sun, week of Sep 13
	moveSessionToActivity(&p, a)

	if p.Date != "2026-09-13" {
		t.Fatalf("precondition: session should have moved, got %s", p.Date)
	}
	if got := p.ComplianceDate(); got != "2026-09-12" {
		t.Errorf("compliance should follow the plan's week, got %s", got)
	}

	ws, _ := WeekBounds(mustLocalDay(t, p.ComplianceDate()))
	if got := ws.Format("2006-01-02"); got != "2026-09-06" {
		t.Errorf("should score in the week of Sep 6, got %s", got)
	}
}

// A session that never moved is scored on its own date, unchanged.
func TestComplianceDateIsTheSessionDateWhenNothingMoved(t *testing.T) {
	p := sessionOn(1, "2026-09-12", "bike", 120)
	if got := p.ComplianceDate(); got != "2026-09-12" {
		t.Errorf("got %s, want the session's own date", got)
	}
}

func mustLocalDay(t *testing.T, s string) time.Time {
	t.Helper()
	d, err := time.ParseInLocation("2006-01-02", s, time.Local)
	if err != nil {
		t.Fatal(err)
	}
	return d
}
