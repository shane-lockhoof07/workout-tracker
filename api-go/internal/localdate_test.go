package internal

import (
	"testing"
	"time"
)

// The reported bug: "If I record a workout late enough in the day, it actually
// shows up in the app as having occurred the day after."
//
// Activity start times are TIMESTAMPTZ, and lib/pq hands them back in UTC. A
// 19:41 session in Denver comes back as 01:41 the next day, so formatting the
// value directly reported tomorrow's date — which put the session on the wrong
// calendar day and, on a Saturday, in the wrong training week entirely.
func TestLocalDateUsesTheAthletesDayNotUTC(t *testing.T) {
	denver, err := time.LoadLocation("America/Denver")
	if err != nil {
		t.Skip("tzdata unavailable")
	}
	orig := time.Local
	time.Local = denver
	defer func() { time.Local = orig }()

	// 19:41 on 8 September in Denver — what Postgres returns for it.
	asStored := time.Date(2026, 9, 9, 1, 41, 0, 0, time.UTC)

	if got := LocalDate(asStored); got != "2026-09-08" {
		t.Errorf("evening workout landed on the wrong day: got %s, want 2026-09-08", got)
	}
	// The unguarded formatting this replaced, kept as the contrast: it is the
	// behaviour that produced the bug.
	if naive := asStored.Format("2006-01-02"); naive != "2026-09-09" {
		t.Errorf("precondition: UTC value should format as the 9th, got %s", naive)
	}
}

// A Saturday evening session is the damaging case: the wrong date also moves
// it into the following training week, so compliance counts it against a week
// it was never planned in.
func TestLocalDateKeepsSaturdayEveningInItsOwnWeek(t *testing.T) {
	denver, err := time.LoadLocation("America/Denver")
	if err != nil {
		t.Skip("tzdata unavailable")
	}
	orig := time.Local
	time.Local = denver
	defer func() { time.Local = orig }()

	// Saturday 12 September 2026, 20:15 Denver = Sunday 03:15 UTC.
	asStored := time.Date(2026, 9, 13, 2, 15, 0, 0, time.UTC)

	day := LocalDate(asStored)
	if day != "2026-09-12" {
		t.Fatalf("got %s, want 2026-09-12", day)
	}

	parsed, _ := time.ParseInLocation("2006-01-02", day, denver)
	ws, _ := WeekBounds(parsed)
	if got := ws.Format("2006-01-02"); got != "2026-09-06" {
		t.Errorf("Saturday session belongs to the week starting 2026-09-06, got %s", got)
	}
}

// Already-local values must pass through unchanged, since most callers hand
// this a time that never went through the database.
func TestLocalDateIsIdempotentOnLocalTimes(t *testing.T) {
	local := time.Date(2026, 9, 8, 19, 41, 0, 0, time.Local)
	if got := LocalDate(local); got != "2026-09-08" {
		t.Errorf("got %s, want 2026-09-08", got)
	}
}
