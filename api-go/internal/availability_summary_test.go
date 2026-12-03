package internal

import (
	"testing"
	"time"
)

// weekStartOf returns the start of the week containing a date — Sunday, per
// WeekBounds. Named for the concept rather than the day so it does not lie if
// the convention changes again.
func weekStartOf(s string) time.Time {
	t, _ := time.Parse("2006-01-02", s)
	ws, _ := WeekBounds(t)
	return ws
}

func TestDeskWorkerWeekIsNotNineHoursADay(t *testing.T) {
	// A 9-5 leaves 04:30-09:00 and 17:00-21:30 free every weekday. Summed
	// that is 9 hours a day, which is true and useless — nobody trains it.
	u := User{WorkStart: "09:00", WorkEnd: "17:00"}
	start := weekStartOf("2026-09-07")
	got := SummariseAvailability(start, start.AddDate(0, 0, 6), u, nil, nil)

	if len(got) != 1 {
		t.Fatalf("got %d weeks, want 1", len(got))
	}
	w := got[0]
	// Five weekdays capped at 3h, plus two weekend days capped at 3h = 21.
	if w.TrainableHours > 21.5 {
		t.Errorf("trainable = %.1fh — the per-day cap is not being applied", w.TrainableHours)
	}
	if w.TrainableHours < 10 {
		t.Errorf("trainable = %.1fh, implausibly low for a desk job", w.TrainableHours)
	}
	// The weekend, and only the weekend. A weekday's 4.5-hour morning window
	// exists but is not where a long ride goes for someone at work by nine.
	if w.LongSessionDays != 2 {
		t.Errorf("long_session_days = %d, want 2 (the weekend)", w.LongSessionDays)
	}
}

func TestNightShiftWeekIsConstrained(t *testing.T) {
	u := User{ShiftWorker: true}
	start := weekStartOf("2026-09-07")
	shifts := map[string]Shift{}
	for i := 0; i < 4; i++ {
		d := start.AddDate(0, 0, i).Format("2006-01-02")
		shifts[d] = Shift{Date: d, ShiftType: "night12"}
	}
	got := SummariseAvailability(start, start.AddDate(0, 0, 6), u, shifts, nil)
	w := got[0]

	if w.NightShifts != 4 {
		t.Errorf("night shifts = %d, want 4", w.NightShifts)
	}
	found := false
	for _, n := range w.Notes {
		if n == "4 night shifts" {
			found = true
		}
	}
	if !found {
		t.Errorf("a 4-night week was not noted: %v", w.Notes)
	}
	// Compare against a free week: the shift week must be meaningfully tighter.
	free := SummariseAvailability(start, start.AddDate(0, 0, 6), u, nil, nil)[0]
	if w.TrainableHours >= free.TrainableHours {
		t.Errorf("4 night shifts (%.1fh) not tighter than a free week (%.1fh)",
			w.TrainableHours, free.TrainableHours)
	}
}

func TestWeekWithNoLongWindowIsFlagged(t *testing.T) {
	// Every day fragmented: no unbroken 3-hour block anywhere.
	u := User{WorkStart: "09:00", WorkEnd: "17:00"}
	start := weekStartOf("2026-09-07")
	var blocks []CalendarBlock
	for i := 0; i < 7; i++ {
		d := start.AddDate(0, 0, i).Format("2006-01-02")
		// Leave only two short gaps: early morning and evening, nothing
		// unbroken long enough for a long ride.
		blocks = append(blocks,
			CalendarBlock{Date: d, StartTime: "07:00", EndTime: "18:00", Busy: true},
			CalendarBlock{Date: d, StartTime: "20:00", EndTime: "21:30", Busy: true},
		)
	}
	got := SummariseAvailability(start, start.AddDate(0, 0, 6), u, nil, blocks)
	w := got[0]
	if w.LongSessionDays != 0 {
		t.Fatalf("long_session_days = %d, want 0", w.LongSessionDays)
	}
	found := false
	for _, n := range w.Notes {
		if n == "no day with a 3-hour window — no room for a long ride or brick" {
			found = true
		}
	}
	if !found {
		t.Errorf("missing long-window note: %v", w.Notes)
	}
}

func TestMultipleWeeksAreSeparated(t *testing.T) {
	u := User{WorkStart: "09:00", WorkEnd: "17:00"}
	start := weekStartOf("2026-09-07")
	got := SummariseAvailability(start, start.AddDate(0, 0, 27), u, nil, nil)
	if len(got) != 4 {
		t.Fatalf("got %d weeks over 28 days, want 4", len(got))
	}
	for i := 1; i < len(got); i++ {
		if got[i].WeekStart <= got[i-1].WeekStart {
			t.Errorf("weeks are not in order: %v", got)
		}
	}
}

func TestMaintenanceHoursTrackRecentVolume(t *testing.T) {
	now := time.Date(2026, 9, 7, 12, 0, 0, 0, time.UTC)
	var acts []Activity
	// 6 hours a week for 8 weeks.
	for w := 0; w < 8; w++ {
		for d := 0; d < 3; d++ {
			acts = append(acts, Activity{
				StartTime: now.AddDate(0, 0, -(w*7 + d)),
				DurationS: 120 * 60,
			})
		}
	}
	got := maintenanceHours(acts, User{TypicalWeeklyHours: 6}, now)
	if got < 5.5 || got > 6.5 {
		t.Errorf("maintenance = %.1fh, want about 6", got)
	}
}

func TestMaintenanceDoesNotLockInADip(t *testing.T) {
	now := time.Date(2026, 9, 7, 12, 0, 0, 0, time.UTC)
	// Barely trained for two months, but normally does 10h.
	acts := []Activity{{StartTime: now.AddDate(0, 0, -3), DurationS: 60 * 60}}
	got := maintenanceHours(acts, User{TypicalWeeklyHours: 10}, now)

	if got <= 0.2 {
		t.Errorf("maintenance = %.1fh — a layoff should not permanently reset normal", got)
	}
	if got >= 10 {
		t.Errorf("maintenance = %.1fh — should not jump straight back to full volume", got)
	}
}

func TestMaintenanceFallsBackWithNoHistory(t *testing.T) {
	now := time.Date(2026, 9, 7, 12, 0, 0, 0, time.UTC)
	if got := maintenanceHours(nil, User{TypicalWeeklyHours: 8}, now); got != 8 {
		t.Errorf("no history with a stated typical week = %.1f, want 8", got)
	}
	if got := maintenanceHours(nil, User{}, now); got <= 0 {
		t.Errorf("no history and nothing stated = %.1f, want a usable default", got)
	}
}

func TestValidateWeekDropsSessionsOutsideTheWeek(t *testing.T) {
	sessions := []PlannedSession{
		{Date: "2026-09-07", DurationMin: 60, Title: "in"},
		{Date: "2026-09-13", DurationMin: 45, Title: "last day"},
		{Date: "2026-09-14", DurationMin: 45, Title: "next week"},
		{Date: "2026-09-06", DurationMin: 45, Title: "last week"},
		{Date: "2026-09-09", DurationMin: 0, Title: "no duration"},
	}
	got, problems := ValidateWeekSessions(sessions, "2026-09-07")
	if len(got) != 2 {
		t.Fatalf("kept %d sessions, want 2: %+v", len(got), got)
	}
	if len(problems) != 3 {
		t.Errorf("reported %d problems, want 3: %v", len(problems), problems)
	}
	for _, s := range got {
		if s.StartTime == "" {
			t.Error("a missing start time was not defaulted")
		}
	}
}

func TestNightShiftsMakeAWeekVisiblyTighter(t *testing.T) {
	// The number the model plans against. If four nights look the same as a
	// free week, it will plan a full week into one where the athlete is
	// sleeping days — the exact failure this summary exists to prevent.
	u := User{ShiftWorker: true}
	start := weekStartOf("2026-09-07")
	shifts := map[string]Shift{}
	for i := 0; i < 4; i++ {
		d := start.AddDate(0, 0, i).Format("2006-01-02")
		shifts[d] = Shift{Date: d, ShiftType: "night12"}
	}
	busy := SummariseAvailability(start, start.AddDate(0, 0, 6), u, shifts, nil)[0]
	free := SummariseAvailability(start, start.AddDate(0, 0, 6), u, nil, nil)[0]

	if busy.TrainableHours > free.TrainableHours*0.65 {
		t.Errorf("4 nights = %.1fh vs free %.1fh — not tight enough to plan against",
			busy.TrainableHours, free.TrainableHours)
	}
	// Only the three non-shift days can hold a long session.
	if busy.LongSessionDays > 3 {
		t.Errorf("long_session_days = %d; a night-shift day is not one", busy.LongSessionDays)
	}
}
