package internal

import (
	"strings"
	"testing"
	"time"
)

func shiftCtx(dates map[string]string) RuleContext {
	sh := map[string]Shift{}
	for d, kind := range dates {
		sh[d] = Shift{Date: d, ShiftType: kind}
	}
	return RuleContext{Shifts: sh}
}

func warnRules(ws []Warning) []string {
	var out []string
	for _, w := range ws {
		out = append(out, w.Rule)
	}
	return out
}

func hasWarn(ws []Warning, rule string) bool {
	for _, w := range ws {
		if w.Rule == rule {
			return true
		}
	}
	return false
}

func TestHardSessionOnAShiftDayIsFlagged(t *testing.T) {
	ss := []PlannedSession{
		{ID: 1, Date: "2026-09-07", StartTime: "05:00", Sport: "bike",
			DurationMin: 75, Intensity: "hard", Key: true},
	}
	ctx := shiftCtx(map[string]string{"2026-09-07": "day12"})
	_, warns := EvaluateWeek(ss, ctx)
	if !hasWarn(warns, "hard_session_on_shift_day") {
		t.Errorf("a hard session on a 12-hour shift day was not flagged: %v",
			warnRules(warns))
	}
}

func TestNightShiftCountsToo(t *testing.T) {
	ss := []PlannedSession{
		{ID: 1, Date: "2026-09-07", StartTime: "10:00", Sport: "run",
			DurationMin: 60, Intensity: "max"},
	}
	ctx := shiftCtx(map[string]string{"2026-09-07": "night12"})
	_, warns := EvaluateWeek(ss, ctx)
	if !hasWarn(warns, "hard_session_on_shift_day") {
		t.Error("a max-intensity session on a night-shift day was not flagged")
	}
}

func TestEasyShortWorkOnAShiftDayIsFine(t *testing.T) {
	// The point is not to forbid training on working days — a 40-minute easy
	// run before a shift is exactly the session that should survive.
	ss := []PlannedSession{
		{ID: 1, Date: "2026-09-07", StartTime: "05:00", Sport: "run",
			DurationMin: 40, Intensity: "easy"},
	}
	ctx := shiftCtx(map[string]string{"2026-09-07": "day12"})
	_, warns := EvaluateWeek(ss, ctx)
	for _, r := range warnRules(warns) {
		if strings.Contains(r, "shift_day") || r == "hard_session_on_shift_day" {
			t.Errorf("an easy 40-minute session was flagged: %v", warnRules(warns))
		}
	}
}

func TestLongSessionOnAShiftDayIsFlagged(t *testing.T) {
	ss := []PlannedSession{
		{ID: 1, Date: "2026-09-07", StartTime: "09:00", Sport: "bike",
			DurationMin: 150, Intensity: "easy"},
	}
	ctx := shiftCtx(map[string]string{"2026-09-07": "night12"})
	_, warns := EvaluateWeek(ss, ctx)
	if !hasWarn(warns, "long_session_on_shift_day") {
		t.Errorf("a 150-minute session on a shift day was not flagged: %v",
			warnRules(warns))
	}
}

func TestSeveralEasySessionsCanStillOverloadAShiftDay(t *testing.T) {
	// Three easy hours is a hard day by another name; no single session trips
	// the intensity or duration rules.
	ss := []PlannedSession{
		{ID: 1, Date: "2026-09-07", StartTime: "05:00", Sport: "run",
			DurationMin: 60, Intensity: "easy"},
		{ID: 2, Date: "2026-09-07", StartTime: "06:30", Sport: "swim",
			DurationMin: 60, Intensity: "easy"},
		{ID: 3, Date: "2026-09-07", StartTime: "20:00", Sport: "strength",
			DurationMin: 60, Intensity: "easy"},
	}
	ctx := shiftCtx(map[string]string{"2026-09-07": "day12"})
	_, warns := EvaluateWeek(ss, ctx)
	if !hasWarn(warns, "shift_day_total_load") {
		t.Errorf("180 minutes across a shift day was not flagged: %v",
			warnRules(warns))
	}
}

func TestDaysOffAreNotTreatedAsShifts(t *testing.T) {
	// "off" and "pto" are shift records that mean the person is free.
	// Treating them as work would suppress training on the best days.
	for _, kind := range []string{"off", "pto"} {
		ss := []PlannedSession{
			{ID: 1, Date: "2026-09-07", StartTime: "08:00", Sport: "bike",
				DurationMin: 180, Intensity: "hard", Key: true},
		}
		ctx := shiftCtx(map[string]string{"2026-09-07": kind})
		_, warns := EvaluateWeek(ss, ctx)
		if hasWarn(warns, "hard_session_on_shift_day") ||
			hasWarn(warns, "long_session_on_shift_day") {
			t.Errorf("%q was treated as a working shift: %v", kind, warnRules(warns))
		}
	}
}

func TestReflowMovesHardWorkOffAShiftDay(t *testing.T) {
	// The tradeoff, made concrete: a hard session lands on a shift day, and
	// there is a free day available. It should move, even though staying put
	// would keep it on its original day.
	user := User{ShiftWorker: true}
	shifts := map[string]Shift{
		"2026-09-07": {Date: "2026-09-07", ShiftType: "day12"},
		"2026-09-08": {Date: "2026-09-08", ShiftType: "off"},
	}
	start, _ := time.Parse("2006-01-02", "2026-09-07")
	end := start.AddDate(0, 0, 1)
	windows := Availability(start, end, user, shifts, nil)

	ss := []PlannedSession{
		{ID: 1, Date: "2026-09-07", StartTime: "05:00", Sport: "bike",
			DurationMin: 75, Intensity: "hard", Key: true},
	}
	res := Reflow(ss, windows, RuleContext{Shifts: shifts})
	if len(res.Sessions) != 1 {
		t.Fatalf("got %d sessions back", len(res.Sessions))
	}
	if res.Sessions[0].Date == "2026-09-07" {
		t.Error("a hard session stayed on the shift day despite a free day being available")
	}
}

func TestReflowLeavesEasyWorkWhereItIs(t *testing.T) {
	// Day stickiness should still win for a session that is fine where it is.
	user := User{ShiftWorker: true}
	shifts := map[string]Shift{
		"2026-09-07": {Date: "2026-09-07", ShiftType: "day12"},
		"2026-09-08": {Date: "2026-09-08", ShiftType: "off"},
	}
	start, _ := time.Parse("2006-01-02", "2026-09-07")
	windows := Availability(start, start.AddDate(0, 0, 1), user, shifts, nil)

	ss := []PlannedSession{
		{ID: 1, Date: "2026-09-07", StartTime: "05:00", Sport: "run",
			DurationMin: 35, Intensity: "easy"},
	}
	res := Reflow(ss, windows, RuleContext{Shifts: shifts})
	if res.Sessions[0].Date != "2026-09-07" {
		t.Errorf("an easy 35-minute session was moved off its day unnecessarily")
	}
}
