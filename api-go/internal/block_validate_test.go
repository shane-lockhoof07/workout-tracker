package internal

import "testing"

func weeks(hours ...float64) []BlockWeek {
	out := make([]BlockWeek, len(hours))
	for i, h := range hours {
		out[i] = BlockWeek{Index: i + 1, Hours: h, Phase: PhaseBuild,
			WeekStart: addDays("2026-09-07", i*7)}
	}
	return out
}

func hasBlockRule(ws []BlockWarning, rule string) bool {
	for _, w := range ws {
		if w.Rule == rule {
			return true
		}
	}
	return false
}

func TestRampRateIsFlagged(t *testing.T) {
	b := TrainingBlock{Weeks: weeks(8, 8.4, 12, 12.5)}
	got := ValidateBlock(b, nil, User{})
	if !hasBlockRule(got, "ramp_rate") {
		t.Fatalf("a 43%% jump was not flagged: %+v", got)
	}
	// 8 -> 8.4 is 5%, under the limit, so only one warning should fire.
	n := 0
	for _, w := range got {
		if w.Rule == "ramp_rate" {
			n++
			if w.Week != 3 {
				t.Errorf("flagged week %d, want 3", w.Week)
			}
		}
	}
	if n != 1 {
		t.Errorf("%d ramp warnings, want 1 — a 5%% rise is fine", n)
	}
}

func TestRecoveryWeekIsNotAFalseRamp(t *testing.T) {
	// A normal build cycle: three weeks up, a down week, then resume above
	// where the down week sat. Measuring the rise out of recovery as a ramp
	// would flag every well-formed block.
	b := TrainingBlock{Weeks: []BlockWeek{
		{Index: 1, Hours: 10, Phase: PhaseBuild, WeekStart: "2026-09-07"},
		{Index: 2, Hours: 10.5, Phase: PhaseBuild, WeekStart: "2026-09-14"},
		{Index: 3, Hours: 11, Phase: PhaseBuild, WeekStart: "2026-09-21"},
		{Index: 4, Hours: 7, Phase: PhaseBuild, Recovery: true, WeekStart: "2026-09-28"},
		{Index: 5, Hours: 11.5, Phase: PhaseBuild, WeekStart: "2026-10-05"},
	}}
	if got := ValidateBlock(b, nil, User{}); hasBlockRule(got, "ramp_rate") {
		t.Errorf("resuming after a recovery week was flagged as a ramp: %+v", got)
	}
}

func TestFiveStraightBuildWeeksIsFlagged(t *testing.T) {
	b := TrainingBlock{Weeks: weeks(10, 10, 10, 10, 10)}
	if got := ValidateBlock(b, nil, User{}); !hasBlockRule(got, "recovery_spacing") {
		t.Errorf("five unbroken build weeks not flagged: %+v", got)
	}
}

func TestFourBuildWeeksIsFine(t *testing.T) {
	b := TrainingBlock{Weeks: weeks(10, 10, 10, 10)}
	if got := ValidateBlock(b, nil, User{}); hasBlockRule(got, "recovery_spacing") {
		t.Errorf("four build weeks should not warn: %+v", got)
	}
}

func TestMissingTaperIsFlagged(t *testing.T) {
	ev := &Event{Name: "A 70.3", Kind: "triathlon_70.3"}
	b := TrainingBlock{Weeks: weeks(10, 11, 12)}
	got := ValidateBlock(b, ev, User{})
	if !hasBlockRule(got, "taper_missing") {
		t.Fatalf("no taper before a 70.3 was not flagged: %+v", got)
	}
	for _, w := range got {
		if w.Rule == "taper_missing" && w.Severity != "strong" {
			t.Errorf("severity = %s, want strong", w.Severity)
		}
	}
}

func TestTaperThatDoesNotReduceVolumeIsFlagged(t *testing.T) {
	ev := &Event{Name: "A 70.3", Kind: "triathlon_70.3"}
	b := TrainingBlock{Weeks: []BlockWeek{
		{Index: 1, Hours: 12, Phase: PhaseBuild, WeekStart: "2026-09-07"},
		{Index: 2, Hours: 12, Phase: PhasePeak, WeekStart: "2026-09-14"},
		{Index: 3, Hours: 11.8, Phase: PhaseTaper, WeekStart: "2026-09-21"},
		{Index: 4, Hours: 11.5, Phase: PhaseTaper, WeekStart: "2026-09-28"},
	}}
	if got := ValidateBlock(b, ev, User{}); !hasBlockRule(got, "taper_volume") {
		t.Errorf("a taper holding 98%% of peak was not flagged: %+v", got)
	}
}

func TestGoodBlockProducesNoWarnings(t *testing.T) {
	ev := &Event{Name: "A 70.3", Kind: "triathlon_70.3"}
	b := TrainingBlock{Weeks: []BlockWeek{
		{Index: 1, Hours: 9, Phase: PhaseBase, WeekStart: "2026-09-07"},
		{Index: 2, Hours: 9.6, Phase: PhaseBase, WeekStart: "2026-09-14"},
		{Index: 3, Hours: 10.3, Phase: PhaseBase, WeekStart: "2026-09-21"},
		{Index: 4, Hours: 7, Phase: PhaseBase, Recovery: true, WeekStart: "2026-09-28"},
		{Index: 5, Hours: 11, Phase: PhaseBuild, WeekStart: "2026-10-05"},
		{Index: 6, Hours: 11.7, Phase: PhaseBuild, WeekStart: "2026-10-12"},
		{Index: 7, Hours: 12, Phase: PhasePeak, WeekStart: "2026-10-19"},
		{Index: 8, Hours: 9, Phase: PhaseTaper, WeekStart: "2026-10-26"},
		{Index: 9, Hours: 6, Phase: PhaseTaper, WeekStart: "2026-11-02"},
	}}
	user := User{TypicalWeeklyHours: 10}
	if got := ValidateBlock(b, ev, user); len(got) != 0 {
		t.Errorf("a well-formed block produced warnings: %+v", got)
	}
}

func TestVolumeFarAboveHistoryIsFlagged(t *testing.T) {
	b := TrainingBlock{Weeks: weeks(16, 16, 16, 16)}
	user := User{TypicalWeeklyHours: 8}
	if got := ValidateBlock(b, nil, user); !hasBlockRule(got, "volume_vs_history") {
		t.Errorf("doubling typical volume was not flagged: %+v", got)
	}
}

func TestEmptyBlockIsFlagged(t *testing.T) {
	if got := ValidateBlock(TrainingBlock{}, nil, User{}); !hasBlockRule(got, "empty_block") {
		t.Errorf("empty block not flagged: %+v", got)
	}
}

func TestRepairRenumbersAndDatesWeeks(t *testing.T) {
	b := TrainingBlock{Weeks: []BlockWeek{
		{Index: 3, Hours: 11, Phase: PhaseBuild},
		{Index: 1, Hours: 9, Phase: PhaseBase},
		{Index: 7, Hours: -2, Phase: ""},
	}}
	n := RepairBlock(&b, "2026-09-07", 0)
	if n == 0 {
		t.Fatal("repair reported no fixes on a clearly malformed block")
	}
	for i, w := range b.Weeks {
		if w.Index != i+1 {
			t.Errorf("week %d has index %d", i, w.Index)
		}
	}
	// Sorted by original index, so 9h (index 1) must now be first.
	if b.Weeks[0].Hours != 9 {
		t.Errorf("weeks were not ordered by index: %+v", b.Weeks)
	}
	if b.Weeks[0].WeekStart != "2026-09-07" || b.Weeks[1].WeekStart != "2026-09-14" {
		t.Errorf("dates not assigned sequentially: %+v", b.Weeks)
	}
	if b.Weeks[2].Hours != 0 {
		t.Errorf("negative hours survived: %v", b.Weeks[2].Hours)
	}
	if b.Weeks[2].Phase != PhaseBase {
		t.Errorf("blank phase not defaulted: %q", b.Weeks[2].Phase)
	}
	if b.PeakHours != 11 {
		t.Errorf("peak hours = %v, want 11", b.PeakHours)
	}
}

func TestRepairTruncatesPastTheEvent(t *testing.T) {
	b := TrainingBlock{Weeks: weeks(9, 10, 11, 12, 13)}
	RepairBlock(&b, "2026-09-07", 3)
	if len(b.Weeks) != 3 {
		t.Errorf("%d weeks after truncation, want 3", len(b.Weeks))
	}
}

func TestAddDaysLeavesBadDatesAlone(t *testing.T) {
	// Returning the zero date here would silently move a whole block to year 1.
	if got := addDays("not-a-date", 7); got != "not-a-date" {
		t.Errorf("addDays mangled an unparseable date into %q", got)
	}
}
