package internal

import (
	"strings"
	"testing"
)

func structureBrief() WeekBrief {
	b := WeekBrief{WeekStart: "2026-12-13", Phase: "build", TargetHours: 7, Experience: "experienced",
		Priorities: &WeekFocus{
			Objectives:  []FocusEntry{{Name: "Half", Role: "primary", Phase: ObjBuild, Sports: []string{"run"}, main: "run"}},
			SportShares: map[string]float64{"run": 0.6, "bike": 0.25, "strength": 0.15},
		}}
	names := []string{"Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"}
	for i, n := range names {
		w := []string{"04:30–09:00", "17:00–21:30"}
		if i == 0 || i == 6 {
			w = []string{"04:30–21:30"}
		}
		b.Availability = append(b.Availability, DayAvailability{Date: addDays(b.WeekStart, i), Weekday: n, Windows: w})
	}
	return b
}

func TestStructureHoldsTheHoursSplitAndRules(t *testing.T) {
	b := structureBrief()
	week := StructureWeek(b, nil, nil)
	if h := sessionHours(week); h < 6.5 || h > 7.5 {
		t.Errorf("hours = %.1f, want about 7", h)
	}
	if d := shareDistance(week, b.Priorities.SportShares); d > 0.1 {
		t.Errorf("split off by %.2f", d)
	}
	if _, ws := EvaluateWeek(week, RuleContext{}); len(ws) > 0 {
		t.Errorf("rule warnings: %+v", ws)
	}
	days := map[string]bool{}
	for _, s := range week {
		days[s.Date] = true
		if s.Title == "" || s.Description == "" {
			t.Errorf("session with no text: %+v", s)
		}
	}
	if len(days) == 7 {
		t.Error("no rest day")
	}
}

func TestStructureIsTheSameEveryTime(t *testing.T) {
	a, b := StructureWeek(structureBrief(), nil, nil), StructureWeek(structureBrief(), nil, nil)
	for i := range a {
		if a[i].Date != b[i].Date || a[i].StartTime != b[i].StartTime || a[i].Title != b[i].Title {
			t.Fatalf("session %d differs: %+v / %+v", i, a[i], b[i])
		}
	}
}

func TestStructureKeepsRaceDayFree(t *testing.T) {
	b := structureBrief()
	b.Phase = "taper"
	b.UpcomingEvents = []map[string]any{{"date": "2026-12-19", "name": "Half"}}
	for _, s := range StructureWeek(b, nil, nil) {
		if s.Date == "2026-12-19" {
			t.Errorf("%s on race day", s.Title)
		}
		if isQuality(s) && s.Date >= "2026-12-15" {
			t.Errorf("hard %s on %s, %d days before the race", s.Title, s.Date, daysBetween(s.Date, "2026-12-19"))
		}
	}
}

func TestAdjustOnlyTouchesWhatWasAsked(t *testing.T) {
	b := structureBrief()
	week := StructureWeek(b, nil, nil)
	var day string
	for _, s := range week {
		if !s.Key {
			day = s.Date
		}
	}
	ch := ApplyAdjust(b, week, WeekAdjust{FreeDays: []string{day}}, nil, nil)
	if len(ch.Sessions) != len(week) {
		t.Fatalf("%d sessions, had %d", len(ch.Sessions), len(week))
	}
	for _, s := range ch.Sessions {
		if s.Date == day {
			t.Errorf("%s still on %s", s.Title, day)
		}
	}
	if len(ch.Rewrite) != 0 {
		t.Errorf("a moved day should need no rewriting, got %v", ch.Rewrite)
	}

	none := ApplyAdjust(b, week, WeekAdjust{Volume: "same"}, nil, nil)
	for i := range week {
		if none.Sessions[i].Date != week[i].Date || none.Sessions[i].Title != week[i].Title {
			t.Errorf("no change asked, but session %d moved", i)
		}
	}
}

func TestAdjustReplacesAnInjuredSport(t *testing.T) {
	b := structureBrief()
	ch := ApplyAdjust(b, StructureWeek(b, nil, nil), WeekAdjust{AvoidSports: []string{"run"}}, nil, nil)
	for _, s := range ch.Sessions {
		if s.Sport == "run" || strings.Contains(strings.ToLower(s.Title), "run") {
			t.Errorf("still running: %s", s.Title)
		}
	}
	if len(ch.Rewrite) == 0 {
		t.Error("replaced sessions need new text")
	}
}

func TestWrittenSessionMustFillEveryPart(t *testing.T) {
	b := structureBrief()
	s := PlannedSession{Sport: "run", Intensity: "easy", Title: "Easy run", Description: "template", DurationMin: 60}
	if applyWritten(b, &s, WrittenSession{Title: "Long", Parts: []string{"warm up"}}) {
		t.Error("a session with parts missing was accepted")
	}
	if want := partsText(sessionParts(b, s), nil); s.Description != want || s.Title != "Long" {
		t.Errorf("cues for the wrong parts, or the work lost: %s", s.Description)
	}
	// Then one that answers for all of them.
	if !applyWritten(b, &s, WrittenSession{Title: "Easy hour", Parts: []string{"jog", "steady", "walk"}}) {
		t.Error("a complete session was refused")
	}
	// An empty cue too many at the end is harmless; one with words is not.
	short := PlannedSession{Sport: "bike", Intensity: "easy", Title: "Easy ride", DurationMin: 25}
	if !applyWritten(b, &short, WrittenSession{Title: "Recovery spin", Parts: []string{"Keep the legs light.", " "}}) ||
		!strings.Contains(short.Description, "Keep the legs light.") {
		t.Errorf("the cue was lost: %s", short.Description)
	}
	if applyWritten(b, &short, WrittenSession{Title: "Recovery spin", Parts: []string{"Keep the legs light.", "Then stop."}}) ||
		strings.Contains(short.Description, "legs light") {
		t.Errorf("cues that cannot be told apart were kept: %s", short.Description)
	}
	for _, d := range []int{20, 25, 30, 45, 60, 100} {
		for _, sport := range []string{"run", "strength"} {
			sum := 0
			for _, p := range sessionParts(b, PlannedSession{Sport: sport, DurationMin: d, Intensity: "hard"}) {
				sum += p.Minutes
			}
			if sum != d {
				t.Errorf("%d min %s: parts add up to %d", d, sport, sum)
			}
		}
	}
}

// A bigger week grows the days already in use. The rest day may be one the
// athlete asked for.
func TestAdjustLeavesRestDaysEmpty(t *testing.T) {
	b := structureBrief()
	week := StructureWeek(b, nil, nil)
	week = ApplyAdjust(b, week, WeekAdjust{FreeDays: []string{"2026-12-16"}}, nil, nil).Sessions
	for _, v := range []string{"more", "less"} {
		for _, s := range ApplyAdjust(b, week, WeekAdjust{Volume: v}, nil, nil).Sessions {
			if s.Date == "2026-12-16" {
				t.Errorf("%s: %s landed on the free day", v, s.Title)
			}
		}
	}
}
