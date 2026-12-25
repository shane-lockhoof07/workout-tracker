package internal

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
)

func startsOn(b WeekBrief, date string) string {
	var out []string
	for _, s := range weekStarts(b) {
		if s.date == date {
			out = append(out, s.start)
		}
	}
	return strings.Join(out, " ")
}

func withTimes(b WeekBrief, weekday, weekend []string) WeekBrief {
	b.Preferences = &PlanPreferences{TrainingTimes: &TrainingTimes{Weekday: weekday, Weekend: weekend}}
	return b
}

func TestWithNoUsualTimesThePlannerKeepsItsOwn(t *testing.T) {
	b := structureBrief()
	b.Availability[2].Windows = []string{"04:30–21:30"}                // a weekday off
	b.Availability[3].Windows = []string{"04:30–06:00", "20:00–21:30"} // a day shift
	for i, want := range []string{"07:00 16:00", "06:00 17:30", "06:00 12:00 17:30", "04:30 20:00", "06:00 17:30", "06:00 17:30", "07:00 16:00"} {
		if got := startsOn(b, addDays(b.WeekStart, i)); got != want {
			t.Errorf("day %d starts = %q, want %q", i, got, want)
		}
	}
	// Other preferences, or times cleared again, are not usual times.
	want := StructureWeek(b, nil, nil)
	for _, p := range []*PlanPreferences{{Notes: "x"}, {TrainingTimes: &TrainingTimes{}}} {
		b.Preferences = p
		if got := StructureWeek(b, nil, nil); fmt.Sprint(times(got)) != fmt.Sprint(times(want)) {
			t.Errorf("with %+v the week is %v, want %v", p, times(got), times(want))
		}
	}
}

func times(week []PlannedSession) []string {
	var out []string
	for _, s := range week {
		out = append(out, s.Date+" "+s.StartTime+" "+s.Sport)
	}
	return out
}

func TestSessionsGoToTheAthletesUsualTimes(t *testing.T) {
	b := withTimes(structureBrief(), []string{"18:00"}, []string{"10:00", "15:00"})
	week := StructureWeek(b, nil, nil)
	usual := 0
	for _, s := range week {
		if s.StartTime == "18:00" || s.StartTime == "10:00" || s.StartTime == "15:00" {
			usual++
		}
	}
	if usual < len(week)-1 {
		t.Errorf("%d of %d sessions at a usual time: %v", usual, len(week), times(week))
	}
	if _, ws := EvaluateWeek(week, RuleContext{}); len(ws) > 0 {
		t.Errorf("rule warnings: %+v", ws)
	}
}

func TestTheBuiltInPlannerFollowsUsualTimesToo(t *testing.T) {
	for _, s := range StubWeek(structureBrief()).Sessions {
		if s.StartTime != "04:30" && s.StartTime != "17:00" {
			t.Errorf("with no usual times %s starts at %s, want when a window opens", s.Sport, s.StartTime)
		}
	}
	for _, s := range StubWeek(withTimes(structureBrief(), []string{"18:00"}, []string{"10:00"})).Sessions {
		if s.StartTime != "18:00" && s.StartTime != "10:00" {
			t.Errorf("%s on %s starts at %s", s.Sport, s.Date, s.StartTime)
		}
	}
}

func TestOneSideOfTheWeekCanBeLeftToThePlanner(t *testing.T) {
	b := withTimes(structureBrief(), []string{"18:00"}, nil)
	if got := startsOn(b, b.WeekStart); got != "07:00 16:00" {
		t.Errorf("Sunday starts = %q, want the planner's own", got)
	}
	for _, s := range weekStarts(b) {
		if s.date == b.WeekStart && s.off != 0 {
			t.Error("the planner's own weekend times cost extra with none given")
		}
	}
}

func TestUsualTimesThatNeverFitStillLeaveAFullWeek(t *testing.T) {
	plain := StructureWeek(structureBrief(), nil, nil)
	// Mid-afternoon on a weekday is inside working hours.
	week := StructureWeek(withTimes(structureBrief(), []string{"14:00"}, []string{"21:00"}), nil, nil)
	if len(week) != len(plain) || math.Abs(sessionHours(week)-sessionHours(plain)) > 0.6 {
		t.Errorf("%d sessions, %.1f h; without the times %d, %.1f h", len(week), sessionHours(week), len(plain), sessionHours(plain))
	}
	for _, s := range week {
		if s.StartTime == "14:00" {
			t.Errorf("%s starts during work", s.Sport)
		}
	}
	// And a day with only one other opening keeps it.
	b := withTimes(structureBrief(), []string{"18:00"}, nil)
	b.Availability[1].Windows = []string{"04:30–09:00"}
	if got := startsOn(b, b.Availability[1].Date); got != "06:00" {
		t.Errorf("starts on a busy evening = %q, want 06:00", got)
	}
}

func TestAnAddedSessionTakesAUsualTimeUnlessItIsTaken(t *testing.T) {
	b := withTimes(structureBrief(), []string{"18:00"}, nil)
	mon := addDays(b.WeekStart, 1)
	add := SessionAdd{Sport: "run", Date: mon, Minutes: 40}
	if s, _ := addedSession(b, add, nil, nil); s.StartTime != "18:00" {
		t.Errorf("added at %s, want 18:00", s.StartTime)
	}
	there := []PlannedSession{{Date: mon, StartTime: "18:00", DurationMin: 60, Sport: "bike", Status: "planned"}}
	if s, _ := addedSession(b, add, nil, there); s.StartTime != "06:00" {
		t.Errorf("added at %s beside an 18:00 ride, want 06:00", s.StartTime)
	}
}

func TestABusyUsualTimeGivesWayToTheNearestFreeOne(t *testing.T) {
	b := withTimes(structureBrief(), []string{"18:00"}, []string{"10:00"})
	for i := range b.Availability {
		if b.Availability[i].Weekday != "Sunday" && b.Availability[i].Weekday != "Saturday" {
			b.Availability[i].Windows = []string{"04:30–09:00", "18:30–21:30"}
		}
	}
	early := 0
	for _, s := range StructureWeek(b, nil, nil) {
		if s.StartTime == "06:00" {
			early++
		}
	}
	if early > 1 {
		t.Errorf("%d sessions at 06:00 with every evening free from 18:30", early)
	}
	s, _ := addedSession(b, SessionAdd{Sport: "run", Date: addDays(b.WeekStart, 1), Minutes: 40}, nil, nil)
	if s.StartTime != "18:30" {
		t.Errorf("added at %s, want 18:30", s.StartTime)
	}
}

func TestReflowOffersUsualTimesFirst(t *testing.T) {
	ws := []AvailabilityWindow{{"2026-12-14", "04:30", "09:00"}, {"2026-12-14", "17:00", "21:30"}, {"2026-12-15", "04:30", "09:00"}}
	if got := usualFirst(ws, nil); !slices.Equal(got, ws) {
		t.Errorf("with no usual times the windows changed: %v", got)
	}
	got := usualFirst(ws, &TrainingTimes{Weekday: []string{"18:00"}})
	if len(got) != 4 || got[0] != (AvailabilityWindow{"2026-12-14", "18:00", "21:30"}) {
		t.Errorf("windows = %v", got)
	}
}

func TestTrainingTimeErrorsNameTheField(t *testing.T) {
	for field, f := range map[string]trainingTimesForm{
		"weekday":              {Weekday: []string{"6pm"}},
		"weekend":              {Weekend: []string{"23:00"}},
		"weekday: at most":     {Weekday: []string{"06:00", "12:00", "15:00", "18:00"}},
		"work_start":           {WorkEnd: "17:00"},
		"work_end":             {WorkStart: "09:00"},
		"work_end: must":       {WorkStart: "17:00", WorkEnd: "09:00"},
		"typical_weekly_hours": {TypicalWeeklyHours: 300},
	} {
		if err := f.normalize(); err == nil || !strings.HasPrefix(err.Error(), field) {
			t.Errorf("%+v: error %v, want one starting %q", f, err, field)
		}
	}
	f := trainingTimesForm{Weekday: []string{"18:00", "", "6:30", "18:00"}, WorkStart: "09:00", WorkEnd: "17:00", TypicalWeeklyHours: 7.5}
	if err := f.normalize(); err != nil || !slices.Equal(f.Weekday, []string{"06:30", "18:00"}) {
		t.Errorf("tidied to %+v, %v", f, err)
	}
}
