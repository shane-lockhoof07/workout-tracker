package internal

import (
	"testing"
	"time"
)

// The rules are advisory, so the thing worth testing is that violations are
// *detected and scored* — not that anything is refused. A week that scores 1.0
// while containing a collision is the failure mode these tests guard against.

func sess(id int, date, start, sport, intensity string, dur int, key bool) PlannedSession {
	return PlannedSession{
		ID: id, Date: date, StartTime: start, Sport: sport,
		Intensity: intensity, DurationMin: dur, Key: key,
		Title: sport + " session", Status: "planned",
	}
}

func hasRule(ws []Warning, rule string) bool {
	for _, w := range ws {
		if w.Rule == rule {
			return true
		}
	}
	return false
}

func TestCleanWeekScoresPerfect(t *testing.T) {
	week := []PlannedSession{
		sess(1, "2026-09-14", "06:00", "run", "easy", 50, false),
		sess(2, "2026-09-15", "06:00", "strength", "moderate", 45, false),
		sess(3, "2026-09-16", "06:00", "swim", "easy", 40, false),
		sess(4, "2026-09-17", "06:00", "bike", "hard", 60, true),
		sess(5, "2026-09-19", "08:00", "run", "hard", 75, true),
	}
	score, warnings := EvaluateWeek(week, RuleContext{})
	if score < 1.0 {
		t.Errorf("clean week scored %.2f, want 1.0; warnings: %v", score, warnings)
	}
}

func TestOverlapIsDetected(t *testing.T) {
	// Two sessions in the same slot. This must never score as a clean week.
	week := []PlannedSession{
		sess(1, "2026-09-14", "05:15", "strength", "moderate", 45, false),
		sess(2, "2026-09-14", "05:15", "run", "hard", 75, true),
	}
	score, warnings := EvaluateWeek(week, RuleContext{})
	if !hasRule(warnings, "session_overlap") {
		t.Fatalf("overlap not detected; warnings: %v", warnings)
	}
	if score >= 1.0 {
		t.Errorf("overlapping week scored %.2f, want < 1.0", score)
	}
}

func TestPartialOverlapIsDetected(t *testing.T) {
	// A 60-minute session starting 30 minutes into a 45-minute one.
	week := []PlannedSession{
		sess(1, "2026-09-14", "06:00", "strength", "moderate", 45, false),
		sess(2, "2026-09-14", "06:30", "run", "easy", 60, false),
	}
	_, warnings := EvaluateWeek(week, RuleContext{})
	if !hasRule(warnings, "session_overlap") {
		t.Errorf("partial overlap not detected; warnings: %v", warnings)
	}
}

func TestQualitySessionsTooClose(t *testing.T) {
	week := []PlannedSession{
		sess(1, "2026-09-14", "06:00", "run", "hard", 60, true),
		sess(2, "2026-09-15", "06:00", "bike", "hard", 60, true),
	}
	_, warnings := EvaluateWeek(week, RuleContext{})
	if !hasRule(warnings, "48h_between_quality") {
		t.Errorf("back-to-back quality sessions not flagged; warnings: %v", warnings)
	}
}

func TestLiftBeforeKeySessionFlagged(t *testing.T) {
	week := []PlannedSession{
		sess(1, "2026-09-14", "06:00", "strength", "hard", 60, false),
		sess(2, "2026-09-14", "18:00", "run", "hard", 90, true),
	}
	_, warnings := EvaluateWeek(week, RuleContext{})
	if !hasRule(warnings, "lift_after_key_run") {
		t.Errorf("lifting before a key session not flagged; warnings: %v", warnings)
	}
}

func TestKeySessionAfterNightShiftFlagged(t *testing.T) {
	ctx := RuleContext{Shifts: map[string]Shift{
		"2026-09-14": {Date: "2026-09-14", ShiftType: "night12", EndTime: "07:30"},
	}}
	week := []PlannedSession{
		sess(1, "2026-09-15", "08:00", "run", "hard", 75, true),
	}
	_, warnings := EvaluateWeek(week, ctx)
	if !hasRule(warnings, "post_night_shift_recovery") {
		t.Errorf("key session after night shift not flagged; warnings: %v", warnings)
	}
}

// Nothing may be refused: a violating arrangement is still returned in full.
func TestReflowAlwaysReturnsEverySession(t *testing.T) {
	week := []PlannedSession{
		sess(1, "2026-09-14", "06:00", "run", "hard", 60, true),
		sess(2, "2026-09-15", "06:00", "bike", "hard", 60, true),
		sess(3, "2026-09-16", "06:00", "swim", "easy", 40, false),
	}
	// Deliberately starve the solver of windows.
	windows := []AvailabilityWindow{{Date: "2026-09-14", Start: "06:00", End: "07:30"}}
	res := Reflow(week, windows, RuleContext{})
	if len(res.Sessions) != len(week) {
		t.Errorf("Reflow returned %d sessions, want %d — nothing may be dropped",
			len(res.Sessions), len(week))
	}
	if res.Explanation == "" {
		t.Error("Reflow returned no explanation")
	}
}

func TestPackWeightRaisesStructuralLoad(t *testing.T) {
	unloaded := ScoreVectors("ruck", "easy", 60, 0, 78, 0)
	loaded := ScoreVectors("ruck", "easy", 60, 25, 78, 0)
	if loaded.StructuralLower <= unloaded.StructuralLower {
		t.Errorf("pack weight did not raise structural load: %.1f vs %.1f",
			loaded.StructuralLower, unloaded.StructuralLower)
	}
}

// A hunt should credit ruck fitness heavily and swim fitness barely — that
// asymmetry is the whole point of the transfer matrix.
func TestTransferCreditsNonSpecificWork(t *testing.T) {
	v := ScoreVectors("hunt", "moderate", 480, 20, 78, 900)
	c := ScoreContrib("hunt", v)
	if c["ruck"] <= c["swim"] {
		t.Errorf("hunt credited swim (%.1f) >= ruck (%.1f)", c["swim"], c["ruck"])
	}
	if c["run"] <= 0 {
		t.Error("hunt gave no run credit; non-specific aerobic work should transfer")
	}
	if c["run"] >= c["ruck"] {
		t.Errorf("hunt credited run (%.1f) >= ruck (%.1f); specificity should win",
			c["run"], c["ruck"])
	}
}

func TestAltitudeUsesHomeAsBaseline(t *testing.T) {
	// Same event, two athletes: the one living higher should be penalised less.
	sealevel, _ := AltitudeAdjustment(0, 3000, 0)
	denver, _ := AltitudeAdjustment(1650, 3000, 0)
	if denver >= sealevel {
		t.Errorf("living at altitude gave no benefit: %.2f vs %.2f", denver, sealevel)
	}
}

func TestAcclimatizationReducesDecrement(t *testing.T) {
	none, _ := AltitudeAdjustment(1650, 3300, 0)
	week, _ := AltitudeAdjustment(1650, 3300, 7)
	if week >= none {
		t.Errorf("arriving early gave no benefit: %.2f vs %.2f", week, none)
	}
	if week <= 0 {
		t.Error("acclimatization fully erased the decrement; it should not")
	}
}

// Living meaningfully higher than the event is not automatically free.
func TestDescentCaseIsFlagged(t *testing.T) {
	adj, note := AltitudeAdjustment(2500, 1800, 0)
	if adj <= 0 || note == "" {
		t.Errorf("descending from altitude was treated as free: adj=%.2f note=%q", adj, note)
	}
}

func TestRiegelPredictsSlowerOverLongerDistance(t *testing.T) {
	// 43:30 10k -> half marathon should be slower than 2x the 10k pace.
	half := PredictRun(10000, 2610, 21100, 1.06)
	linear := 2610 * 2.11
	if half <= linear {
		t.Errorf("Riegel predicted %.0fs for the half, not slower than linear %.0fs", half, linear)
	}
}

// --- Availability -------------------------------------------------------
//
// The busy window is wider than the shift itself, because getting ready and
// commuting are real. A plan that schedules into them is a plan nobody follows.

func windowsOn(ws []AvailabilityWindow, date string) []AvailabilityWindow {
	var out []AvailabilityWindow
	for _, w := range ws {
		if w.Date == date {
			out = append(out, w)
		}
	}
	return out
}

func day(s string) time.Time {
	t, _ := time.Parse("2006-01-02", s)
	return t
}

func TestDayShiftLeavesOnlyEarlyMorning(t *testing.T) {
	// Wednesday. Works 07:00-19:00, unavailable 06:00-20:00.
	u := User{ID: 2, ShiftWorker: true}
	shifts := map[string]Shift{
		"2026-09-16": {Date: "2026-09-16", ShiftType: "day12"},
	}
	got := windowsOn(Availability(day("2026-09-16"), day("2026-09-16"), u, shifts, nil), "2026-09-16")
	// Early morning before 06:00, and a late window after 20:00 — both real,
	// both short. Nothing may land inside the busy block.
	if len(got) == 0 {
		t.Fatal("no windows on a day shift")
	}
	for _, w := range got {
		if w.Start < "06:00" && w.End > "06:00" {
			t.Errorf("window %s-%s runs into the busy period", w.Start, w.End)
		}
		if w.Start >= "06:00" && w.Start < "20:00" {
			t.Errorf("window %s-%s falls inside the busy period", w.Start, w.End)
		}
	}
}

func TestNightShiftLeavesMiddayOnly(t *testing.T) {
	// Works 19:00-07:00, unavailable 18:00-08:00 — so only the middle of the
	// day is free, and it is not a good day for a key session.
	u := User{ID: 2, ShiftWorker: true}
	shifts := map[string]Shift{
		"2026-09-16": {Date: "2026-09-16", ShiftType: "night12"},
	}
	got := windowsOn(Availability(day("2026-09-16"), day("2026-09-16"), u, shifts, nil), "2026-09-16")
	if len(got) != 1 {
		t.Fatalf("expected 1 midday window, got %d: %+v", len(got), got)
	}
	if got[0].Start < "08:00" || got[0].End > "18:00" {
		t.Errorf("midday window wrong: %s-%s, want within 08:00-18:00", got[0].Start, got[0].End)
	}
}

// The morning after a night shift belongs to the shift, not to training.
func TestMorningAfterNightShiftIsBusy(t *testing.T) {
	u := User{ID: 2, ShiftWorker: true}
	shifts := map[string]Shift{
		"2026-09-16": {Date: "2026-09-16", ShiftType: "night12"},
	}
	got := windowsOn(Availability(day("2026-09-17"), day("2026-09-17"), u, shifts, nil), "2026-09-17")
	for _, w := range got {
		if w.Start < "08:00" {
			t.Errorf("window at %s the morning after a night shift", w.Start)
		}
	}
}

func TestDeskJobLeavesBeforeAndAfterWork(t *testing.T) {
	// Weekday, 09:00-17:00 desk job: early morning and evening are free.
	u := User{ID: 1, WorkStart: "09:00", WorkEnd: "17:00"}
	got := windowsOn(Availability(day("2026-09-16"), day("2026-09-16"), u, nil, nil), "2026-09-16")
	if len(got) != 2 {
		t.Fatalf("expected morning and evening windows, got %d: %+v", len(got), got)
	}
	if got[0].End > "09:00" {
		t.Errorf("morning window overruns work: ends %s", got[0].End)
	}
	if got[1].Start < "17:00" {
		t.Errorf("evening window starts before work ends: %s", got[1].Start)
	}
}

func TestWeekendIsOpenForDeskJob(t *testing.T) {
	u := User{ID: 1, WorkStart: "09:00", WorkEnd: "17:00"}
	// 2026-09-19 is a Saturday.
	got := windowsOn(Availability(day("2026-09-19"), day("2026-09-19"), u, nil, nil), "2026-09-19")
	if len(got) != 1 {
		t.Fatalf("weekend should be one open window, got %d: %+v", len(got), got)
	}
	if minutesBetween(got[0].Start, got[0].End) < 600 {
		t.Errorf("weekend window too short: %s-%s", got[0].Start, got[0].End)
	}
}

func TestCalendarBlocksAreSubtracted(t *testing.T) {
	u := User{ID: 1, WorkStart: "09:00", WorkEnd: "17:00"}
	blocks := []CalendarBlock{
		{Date: "2026-09-16", StartTime: "17:30", EndTime: "19:00", Busy: true},
	}
	got := windowsOn(Availability(day("2026-09-16"), day("2026-09-16"), u, nil, blocks), "2026-09-16")
	for _, w := range got {
		if w.Start < "19:00" && w.End > "17:30" {
			t.Errorf("window %s-%s overlaps a busy block", w.Start, w.End)
		}
	}
}

// --- Units --------------------------------------------------------------

func TestImperialConversions(t *testing.T) {
	if got := FormatDistance(1609.344, "run"); got != "1.0 mi" {
		t.Errorf("1609m as run distance = %q, want 1.0 mi", got)
	}
	// Swimmers count yards, not miles, however far they go.
	if got := FormatDistance(1600, "swim"); got != "1750 yd" {
		t.Errorf("1600m as swim distance = %q, want 1750 yd", got)
	}
	if got := FormatElevation(1000); got != "3281 ft" {
		t.Errorf("1000m elevation = %q, want 3281 ft", got)
	}
	if got := FormatWeight(100); got != "220 lb" {
		t.Errorf("100kg = %q, want 220 lb", got)
	}
}

// --- Supersets ----------------------------------------------------------

// The whole point of supersetting is shared rest, so the same volume must come
// out shorter than it would as straight sets.
func TestSupersetsAreFasterThanStraightSets(t *testing.T) {
	exercises := []BlockExercise{
		{Name: "Bench", Reps: "8"}, {Name: "Row", Reps: "8"},
	}
	superset := []StrengthBlock{{Kind: "superset", Rounds: 3, RestS: 90, Exercises: exercises}}
	straight := []StrengthBlock{{Kind: "straight", Rounds: 3, RestS: 90, Exercises: exercises}}

	if EstimateBlockMinutes(superset) >= EstimateBlockMinutes(straight) {
		t.Errorf("superset (%dmin) not faster than straight sets (%dmin)",
			EstimateBlockMinutes(superset), EstimateBlockMinutes(straight))
	}
}

func TestBlockEstimateHandlesNonNumericReps(t *testing.T) {
	blocks := []StrengthBlock{{Kind: "superset", Rounds: 3, RestS: 90,
		Exercises: []BlockExercise{{Name: "Pull-up", Reps: "AMRAP"}, {Name: "Carry", Reps: "40 yd"}}}}
	if got := EstimateBlockMinutes(blocks); got <= 0 || got > 60 {
		t.Errorf("implausible estimate for non-numeric reps: %dmin", got)
	}
}

// --- Venues -------------------------------------------------------------

func TestPoolIsDefaultForSwim(t *testing.T) {
	if got := DefaultVenue("swim", "moderate", 45, false); got != "pool" {
		t.Errorf("swim default venue = %q, want pool", got)
	}
}

func TestTrainerChosenForRecoveryRides(t *testing.T) {
	if got := DefaultVenue("bike", "easy", 45, false); got != "trainer" {
		t.Errorf("recovery ride venue = %q, want trainer", got)
	}
	if got := DefaultVenue("bike", "hard", 75, true); got != "road" {
		t.Errorf("hard ride venue = %q, want road", got)
	}
}

func TestTrailChosenForLongRuns(t *testing.T) {
	if got := DefaultVenue("run", "easy", 120, true); got != "trail" {
		t.Errorf("long run venue = %q, want trail", got)
	}
	if got := DefaultVenue("run", "hard", 60, true); got != "track" {
		t.Errorf("interval run venue = %q, want track", got)
	}
}

func TestVenueAdviceFlagsPoorFit(t *testing.T) {
	if VenueAdvice("treadmill", "easy", 150) == "" {
		t.Error("no advice for a long treadmill run")
	}
	if VenueAdvice("reservoir", "hard", 45) == "" {
		t.Error("no advice for intervals in open water")
	}
}

// A venue that is fine for one session can be wrong for another; the advice
// has to track the session, not just the place.
func TestTrainerFlaggedForHardIntervals(t *testing.T) {
	easy := VenueAdvice("trainer", "easy", 45)
	hard := VenueAdvice("trainer", "hard", 75)
	if easy == hard {
		t.Errorf("trainer advice identical for easy and hard sessions: %q", easy)
	}
	if hard == "" {
		t.Error("no advice for hard intervals on a trainer")
	}
}

func TestTrackFlaggedForLongRuns(t *testing.T) {
	if VenueAdvice("track", "easy", 150) == "" {
		t.Error("no advice for a 2.5h run on a track")
	}
}
