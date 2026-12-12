package internal

import (
	"math"
	"strings"
	"testing"
)

func checkNamed(cs []EvalCheck, name string) (EvalCheck, bool) {
	for _, c := range cs {
		if c.Name == name {
			return c, true
		}
	}
	return EvalCheck{}, false
}

func TestEvalScoreIsZeroWithoutSessions(t *testing.T) {
	cs := gradeWeek(WeekBrief{TargetHours: 5}, nil, nil, 0, 0, nil, nil, EvalExpect{})
	if len(cs) != 1 || evalScore(cs) != 0 {
		t.Errorf("checks %+v score %.1f", cs, evalScore(cs))
	}
	if s := evalScore([]EvalCheck{{Name: "a", Weight: 1, Value: 1}, {Name: "b", Weight: 3, Value: 0.5}}); s != 62.5 {
		t.Errorf("weighted mean %.1f, want 62.5", s)
	}
}

func TestGraded(t *testing.T) {
	for _, c := range []struct{ err, want float64 }{{0, 1}, {0.15, 1}, {0.325, 0.5}, {0.5, 0}, {2, 0}} {
		if got := graded(c.err, 0.15, 0.5); math.Abs(got-c.want) > 1e-9 {
			t.Errorf("graded(%.3f) = %.3f, want %.3f", c.err, got, c.want)
		}
	}
}

func TestStartsInWindow(t *testing.T) {
	w := []string{"06:00–08:00", "18:00–20:00"}
	for start, want := range map[string]bool{"06:00": true, "07:59": true, "08:00": false, "19:00": true, "12:00": false, "": true} {
		if got := startsInWindow(PlannedSession{StartTime: start}, w); got != want {
			t.Errorf("%q: %v", start, got)
		}
	}
	if startsInWindow(PlannedSession{StartTime: "06:00"}, nil) {
		t.Error("a day with no windows accepted a session")
	}
}

func TestShareDistance(t *testing.T) {
	week := []PlannedSession{{Sport: "run", DurationMin: 60}, {Sport: "bike", DurationMin: 60}}
	if d := shareDistance(week, map[string]float64{"run": 0.5, "bike": 0.5}); d != 0 {
		t.Errorf("matching split: %.2f", d)
	}
	if d := shareDistance(week, map[string]float64{"swim": 1}); d != 1 {
		t.Errorf("disjoint split: %.2f", d)
	}
	if d := shareDistance(week, map[string]float64{"run": 0.7, "bike": 0.3}); math.Abs(d-0.2) > 1e-9 {
		t.Errorf("20%% off: %.2f", d)
	}
}

func TestGradeWeekChecks(t *testing.T) {
	long := "Warm up 15 min easy, then 4 × 8 min at threshold with 2 min easy between, cool down 10 min."
	b := WeekBrief{
		TargetHours: 4,
		Availability: []DayAvailability{
			{Date: "2026-12-14", Windows: []string{"06:00–09:00"}},
			{Date: "2026-12-16", Windows: []string{"06:00–09:00"}},
			{Date: "2026-12-19", Windows: []string{"07:00–12:00"}},
		},
		Priorities: &WeekFocus{
			Objectives:  []FocusEntry{{Name: "Marathon", Role: "primary", Phase: ObjBuild, Sports: []string{"run"}, main: "run"}},
			SportShares: map[string]float64{"run": 1},
		},
	}
	ss := []PlannedSession{
		{Date: "2026-12-14", StartTime: "06:00", Sport: "run", DurationMin: 50, Intensity: "hard", Description: long},
		{Date: "2026-12-16", StartTime: "06:00", Sport: "run", DurationMin: 50, Intensity: "easy", Description: "easy"},
		{Date: "2026-12-19", StartTime: "07:00", Sport: "run", DurationMin: 140, Intensity: "easy", Description: long},
		{Date: "2026-12-18", StartTime: "06:00", Sport: "run", DurationMin: 0, Intensity: "easy"},
	}[:3]
	cs := gradeWeek(b, nil, ss, 3, 1, nil, nil, EvalExpect{
		SportsPresent: []string{"run"}, SportsAbsent: []string{"swim"}, MaxHard: 1,
		FreeDays: []string{"2026-12-15"}, Primary: "Marathon",
	})
	for _, name := range []string{"produced", "valid", "availability", "sequence", "hours",
		"focus_split", "justified", "key_session", "long_session", "has_run", "no_swim",
		"max_hard", "free_2026-12-15", "primary"} {
		c, ok := checkNamed(cs, name)
		if !ok {
			t.Errorf("no %s check", name)
		} else if c.Value != 1 {
			t.Errorf("%s = %.2f (%s)", name, c.Value, c.Detail)
		}
	}
	if c, _ := checkNamed(cs, "written_out"); math.Abs(c.Value-0.67) > 0.01 {
		t.Errorf("written_out %.2f, want 2 of 3", c.Value)
	}

	// Moved off its window, too long, and an even spread with no long run.
	bad := []PlannedSession{
		{Date: "2026-12-14", StartTime: "12:00", Sport: "run", DurationMin: 120, Intensity: "easy"},
		{Date: "2026-12-16", StartTime: "06:00", Sport: "run", DurationMin: 120, Intensity: "easy"},
		{Date: "2026-12-19", StartTime: "07:00", Sport: "run", DurationMin: 120, Intensity: "easy"},
	}
	cs = gradeWeek(b, nil, bad, 4, 1, nil, []string{"dropped a session on 2026-12-20"}, EvalExpect{})
	for name, want := range map[string]float64{"availability": 0.67, "hours": 0, "key_session": 0,
		"long_session": 0, "valid": 0.75} {
		if c, _ := checkNamed(cs, name); math.Abs(c.Value-want) > 0.01 {
			t.Errorf("%s = %.2f, want %.2f (%s)", name, c.Value, want, c.Detail)
		}
	}
}

func TestUnjustifiedSessionsCountAgainstJustifiedNotValid(t *testing.T) {
	ss := []PlannedSession{{Date: "2026-12-14", Sport: "ruck", DurationMin: 60}}
	probs := []string{"plan includes ruck, which no upcoming event or goal calls for"}
	cs := gradeWeek(WeekBrief{}, nil, ss, 1, 1, nil, probs, EvalExpect{})
	if c, _ := checkNamed(cs, "justified"); c.Value != 0 {
		t.Errorf("justified %.2f", c.Value)
	}
	if c, _ := checkNamed(cs, "valid"); c.Value != 1 {
		t.Errorf("valid %.2f: an unjustified sport is not an invalid session", c.Value)
	}
	if !strings.Contains(probs[0], "no upcoming event or goal") {
		t.Fatal("message changed; update gradeWeek's match")
	}
}
