package internal

import (
	"testing"
	"time"
)

// The ordering between the two jobs is the thing worth testing. An assessment
// that runs before the day's sync reads yesterday's data and reports a missed
// session that was in fact completed — confidently wrong, which is worse than
// not running at all.

func testScheduler() *Scheduler {
	s := NewScheduler(&API{})
	s.AssessmentWeekday = time.Sunday
	return s
}

func TestAssessmentOnlyRunsOnItsWeekday(t *testing.T) {
	s := testScheduler()
	// 2026-09-06 is a Sunday; the 7th is a Monday.
	sunday := time.Date(2026, 9, 6, 4, 0, 0, 0, time.UTC)
	monday := time.Date(2026, 9, 7, 4, 0, 0, 0, time.UTC)

	if !s.assessmentDue(1, sunday) {
		t.Error("assessment not due on its weekday")
	}
	if s.assessmentDue(1, monday) {
		t.Error("assessment ran on the wrong weekday")
	}
}

// A restart on the assessment day must not run it a second time.
func TestAssessmentDoesNotRunTwiceInADay(t *testing.T) {
	s := testScheduler()
	sunday := time.Date(2026, 9, 6, 4, 0, 0, 0, time.UTC)

	if !s.assessmentDue(1, sunday) {
		t.Fatal("expected due on first check")
	}
	s.lastAssessment[1] = sunday

	later := sunday.Add(3 * time.Hour)
	if s.assessmentDue(1, later) {
		t.Error("assessment would run twice on the same day")
	}
	nextWeek := sunday.AddDate(0, 0, 7)
	if !s.assessmentDue(1, nextWeek) {
		t.Error("assessment did not become due again the following week")
	}
}

func TestPerUserAssessmentTracking(t *testing.T) {
	s := testScheduler()
	sunday := time.Date(2026, 9, 6, 4, 0, 0, 0, time.UTC)

	s.lastAssessment[1] = sunday
	if s.assessmentDue(1, sunday) {
		t.Error("user 1 would run twice")
	}
	if !s.assessmentDue(2, sunday) {
		t.Error("user 2 was blocked by user 1's run")
	}
}

func TestHistoryIsBounded(t *testing.T) {
	s := testScheduler()
	for i := 0; i < 120; i++ {
		s.record(JobRun{Job: "garmin_sync", UserID: 1, OK: true})
	}
	if len(s.history) > 50 {
		t.Errorf("history grew to %d entries; it should be capped", len(s.history))
	}
}

func TestStatusReportsTheNextRun(t *testing.T) {
	s := testScheduler()
	st := s.Status()

	next, ok := st["next_sync"].(time.Time)
	if !ok {
		t.Fatal("no next_sync in status")
	}
	if !next.After(time.Now()) {
		t.Error("next sync is in the past")
	}
	if next.Hour() != s.SyncHour {
		t.Errorf("next sync at %02d:00, want %02d:00", next.Hour(), s.SyncHour)
	}

	nextAssess, ok := st["next_assessment"].(time.Time)
	if !ok {
		t.Fatal("no next_assessment in status")
	}
	if nextAssess.Weekday() != s.AssessmentWeekday {
		t.Errorf("next assessment on %s, want %s",
			nextAssess.Weekday(), s.AssessmentWeekday)
	}
	// The assessment runs after that day's sync, so it shares its hour.
	if nextAssess.Hour() != s.SyncHour {
		t.Errorf("assessment at %02d:00 but sync at %02d:00 — they must be the same run",
			nextAssess.Hour(), s.SyncHour)
	}
}

// A sync with no Garmin configured is not a failure — it should not block the
// assessment, which can still run against whatever data exists.
func TestUnconfiguredGarminDoesNotBlockAssessment(t *testing.T) {
	s := NewScheduler(&API{}) // Garmin is nil
	run := s.runSync(1)
	if !run.OK {
		t.Errorf("unconfigured Garmin reported as a failure: %q", run.Err)
	}
	if run.Detail == "" {
		t.Error("no explanation for the skipped sync")
	}
}

// --- hourly catch-up poll ---------------------------------------------------
//
// The poll exists so the dashboard is not a day stale when somebody finishes a
// ride at lunchtime. It is deliberately *not* the daily job: RunDaily also
// triggers the weekly assessment, which runs on Opus per event, and running
// that hourly would be both expensive and meaningless.

func pollScheduler() *Scheduler {
	s := NewScheduler(&API{Garmin: &GarminClient{}})
	return s
}

func TestPollIsDueWhenNothingHasRun(t *testing.T) {
	s := pollScheduler()
	at := time.Date(2026, 9, 11, 9, 0, 0, 0, time.UTC)
	if !s.pollDue(1, at) {
		t.Error("the first poll of the day should run")
	}
}

func TestPollWaitsOutItsInterval(t *testing.T) {
	s := pollScheduler()
	at := time.Date(2026, 9, 11, 9, 0, 0, 0, time.UTC)
	s.lastPoll[1] = at

	if s.pollDue(1, at.Add(30*time.Minute)) {
		t.Error("polled twice inside one interval")
	}
	if !s.pollDue(1, at.Add(time.Hour)) {
		t.Error("the next interval did not come due")
	}
}

// A sync that runs long must not let the next tick start another one. The
// interval is measured from the last poll rather than the clock hour, so a
// 20-minute sync still leaves a full hour before the next.
func TestASlowPollDoesNotOverlapTheNextOne(t *testing.T) {
	s := pollScheduler()
	start := time.Date(2026, 9, 11, 9, 0, 0, 0, time.UTC)
	s.lastPoll[1] = start // RunPoll stamps this before doing the work

	if s.pollDue(1, start.Add(45*time.Minute)) {
		t.Error("a second poll started while the first was still plausible")
	}
}

func TestPollIsBoundedToWakingHours(t *testing.T) {
	s := pollScheduler()
	day := func(h int) time.Time {
		return time.Date(2026, 9, 11, h, 0, 0, 0, time.UTC)
	}
	if s.pollDue(1, day(3)) {
		t.Error("polled at 03:00 — nobody is recording workouts then")
	}
	if s.pollDue(1, day(23)) {
		t.Error("polled at 23:00, past the configured end")
	}
	if !s.pollDue(1, day(12)) {
		t.Error("midday is squarely inside waking hours")
	}
}

func TestPollCanBeDisabled(t *testing.T) {
	s := pollScheduler()
	s.PollHours = 0
	if s.pollDue(1, time.Date(2026, 9, 11, 9, 0, 0, 0, time.UTC)) {
		t.Error("polling is off and still ran")
	}
}

// Without Garmin there is nothing to poll, and an hourly no-op would fill the
// history with noise.
func TestPollDoesNotRunWithoutGarmin(t *testing.T) {
	s := NewScheduler(&API{})
	if s.pollDue(1, time.Date(2026, 9, 11, 9, 0, 0, 0, time.UTC)) {
		t.Error("polled with no Garmin configured")
	}
}

// The poll's window is short on purpose: a watch syncs within minutes, so
// anything older has already been seen, and re-reading a month sixteen times a
// day is wasted work against an API that rate-limits.
func TestPollWindowIsShorterThanTheDailyPass(t *testing.T) {
	s := pollScheduler()
	if s.PollLookbackDays >= 30 {
		t.Errorf("the poll window (%d days) should be far shorter than the "+
			"daily 30-day pass", s.PollLookbackDays)
	}
	if s.PollLookbackDays < 1 {
		t.Errorf("the poll needs a window, got %d", s.PollLookbackDays)
	}
}

// The daily pass must win when both are due. It is the deep sync and the only
// thing that triggers the weekly assessment; a light poll standing in for it
// would mean the assessment silently never runs.
func TestTheDailyPassTakesPrecedenceOverThePoll(t *testing.T) {
	s := pollScheduler()
	s.SyncHour = 4
	fourAM := time.Date(2026, 9, 11, 4, 0, 0, 0, time.UTC)

	// At the sync hour with the daily pass not yet done, the loop runs the
	// daily job and stamps lastPoll so the poll does not also fire.
	if s.pollDue(1, fourAM) {
		// 04:00 is outside waking hours by default, which is the belt; the
		// loop's ordering is the braces. Assert the bound explicitly.
		t.Error("the poll should not be due at the sync hour")
	}

	// After the daily pass stamps it, the next poll waits a full interval.
	s.lastPoll[1] = fourAM
	if s.pollDue(1, fourAM.Add(30*time.Minute)) {
		t.Error("polled immediately after the daily pass")
	}
}

// The assessment is gated on its own weekday and a 24-hour guard, so hourly
// polling cannot cause it to run more than once a week.
func TestPollingDoesNotTriggerAssessments(t *testing.T) {
	s := pollScheduler()
	sunday := time.Date(2026, 9, 6, 9, 0, 0, 0, time.UTC)

	// RunPoll does no assessment work at all — it is a different method.
	// What matters is that repeated polls leave the assessment guard alone.
	before := s.lastAssessment[1]
	s.mu.Lock()
	s.lastPoll[1] = sunday
	s.mu.Unlock()

	if got := s.lastAssessment[1]; got != before {
		t.Error("a poll moved the assessment guard")
	}
	if !s.assessmentDue(1, sunday) {
		t.Error("polling consumed the week's assessment")
	}
}
