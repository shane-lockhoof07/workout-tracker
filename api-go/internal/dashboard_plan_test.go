package internal

import (
	"testing"
	"time"
)

func TestTheDaysAheadIncludeRestDaysAndLeaveOutWhatWasMissed(t *testing.T) {
	days := dashboardDays([]PlannedSession{
		dashSession("2026-03-13", "run", "completed", "Done today", 40, false),
		dashSession("2026-03-15", "bike", "planned", "Ride", 60, false),
		dashSession("2026-03-15", "swim", "missed", "Called off", 30, false),
		dashSession("2026-03-16", "run", "planned", "Past the strip", 60, false),
	}, nil, "2026-03-13", 3)
	if len(days) != 3 || days[2].Date != "2026-03-15" {
		t.Fatalf("%+v", days)
	}
	if len(days[0].Sessions) != 1 || days[1].Sessions == nil || len(days[1].Sessions) != 0 {
		t.Errorf("today %+v, tomorrow %+v", days[0], days[1])
	}
	if s := days[2].Sessions; len(s) != 1 || s[0].Title != "Ride" {
		t.Errorf("Sunday: %+v", s)
	}
}

func timelineBlock() *TrainingBlock {
	w := func(start string, p BlockPhase, hours float64, easy bool, toward string) BlockWeek {
		return BlockWeek{WeekStart: start, Phase: p, Hours: hours, Recovery: easy, Toward: toward}
	}
	return &TrainingBlock{Weeks: []BlockWeek{
		w("2026-03-01", PhaseBase, 5, false, "Tri"), w("2026-03-08", PhaseBase, 4, true, "Tri"),
		w("2026-03-15", PhaseBase, 6, false, "Tri"), w("2026-03-22", PhaseBuild, 7, false, "Tri"),
		w("2026-03-29", PhaseBase, 5, false, "100k"),
	}}
}

func TestThePlanSaysWhichPhaseThisIsAndWhatComesNext(t *testing.T) {
	trend := DashboardTrend{Weeks: []WeekBar{{WeekStart: "2026-03-01", PlannedMin: 280}}}
	acts := []Activity{dashActivity("2026-03-03", "run", 50), dashActivity("2026-03-09", "bike", 90)}
	events := []Event{{Name: "Tri", Date: "2026-03-28", Priority: "A"}, {Name: "Past", Date: "2026-03-01"}}
	p := dashboardPlan(timelineBlock(), events, acts, trend, storyNow)
	if p == nil {
		t.Fatal("no plan for a week inside the block")
	}
	// The base weeks toward the next goal are another phase, not this one.
	if p.Phase != "base" || p.PhaseWeek != 2 || p.PhaseWeeks != 3 || p.Week != 2 || p.Total != 5 ||
		p.Next != "build" || p.NextFrom != "2026-03-22" {
		t.Errorf("%+v", p)
	}
	says(t, p.ThisWeek, "lighter week")
	if len(p.Events) != 1 || p.Events[0].Name != "Tri" {
		t.Errorf("events %+v", p.Events)
	}
	if len(p.Weeks) != planHistory+4 {
		t.Fatalf("%d weeks", len(p.Weeks))
	}
	last, now, next := p.Weeks[planHistory-1], p.Weeks[planHistory], p.Weeks[planHistory+1]
	if last.PlannedMin != 280 || last.DoneMin != 50 || last.Phase != "base" {
		t.Errorf("last week should show what was really planned: %+v", last)
	}
	if !now.Current || now.PlannedMin != 240 || now.DoneMin != 90 {
		t.Errorf("this week: %+v", now)
	}
	if next.Current || next.PlannedMin != 360 || next.DoneMin != 0 {
		t.Errorf("next week: %+v", next)
	}
	if p.Weeks[0].Phase != "" {
		t.Errorf("a week from before the plan has a phase: %+v", p.Weeks[0])
	}
}

func TestThereIsNoTimelineWithoutAPlanCoveringToday(t *testing.T) {
	if dashboardPlan(nil, nil, nil, DashboardTrend{}, storyNow) != nil {
		t.Error("made a timeline from no plan")
	}
	if dashboardPlan(timelineBlock(), nil, nil, DashboardTrend{}, storyNow.AddDate(1, 0, 0)) != nil {
		t.Error("made a timeline from a plan that has ended")
	}
}

func gauge(t *testing.T, gs []Gauge, key string) Gauge {
	t.Helper()
	for _, g := range gs {
		if g.Key == key {
			return g
		}
	}
	t.Fatalf("no %s in %+v", key, gs)
	return Gauge{}
}

func TestFitnessIsReadAgainstTheAthletesOwnSixMonths(t *testing.T) {
	at := func(daysAgo int, ctl, tsb float64) LoadPoint {
		return LoadPoint{Date: storyNow.AddDate(0, 0, -daysAgo).Format("2006-01-02"), Vector: "aerobic_load", CTL: ctl, TSB: tsb}
	}
	// 200 days ago is outside the six months, which average 32.
	gs := dashboardGauges([]LoadPoint{at(200, 90, 0), at(100, 18, 0), at(60, 40, 0), at(28, 30, 0), at(0, 40, -8)},
		DashboardLoad{}, nil, storyNow)
	f := gauge(t, gs, "fitness")
	if f.At != 0.75 || f.Tone != toneGood || f.Value != "+25%" {
		t.Errorf("%+v", f)
	}
	says(t, f.Level, "Rising")
	says(t, f.Note, "6-month average", "fitter than usual")
}

func TestFreshnessIsJudgedAsAShareOfFitness(t *testing.T) {
	for _, c := range []struct {
		ctl, tsb float64
		tone     string
		level    string
	}{
		{40, -16, toneAct, "Very tired"},
		{100, -16, toneGood, "Tired from good work"},
		{40, 0, toneGood, "Balanced"},
		{40, 6, toneInfo, "Fresh"},
		{40, 20, toneInfo, "Very rested"},
	} {
		p := LoadPoint{Date: "2026-03-13", Vector: "aerobic_load", CTL: c.ctl, TSB: c.tsb}
		if g := gauge(t, dashboardGauges([]LoadPoint{p}, DashboardLoad{}, nil, storyNow), "freshness"); g.Tone != c.tone || g.Level != c.level {
			t.Errorf("TSB %v on CTL %v: %s, %q", c.tsb, c.ctl, g.Tone, g.Level)
		}
	}
}

func TestSleepAndHRVAreReadAgainstYourOwnNormal(t *testing.T) {
	var ms []DailyMetric
	for i := 60; i > 0; i-- {
		m := DailyMetric{Date: storyNow.AddDate(0, 0, -i).Format("2006-01-02"), HRVMs: 60, SleepH: 8}
		if i <= 7 {
			m.HRVMs, m.SleepH = 45, 6.5
		}
		ms = append(ms, m)
	}
	gs := dashboardGauges(nil, DashboardLoad{}, ms, storyNow)
	if g := gauge(t, gs, "hrv"); g.Tone != toneAct || g.At >= g.GoodFrom {
		t.Errorf("a week of low HRV: %+v", g)
	}
	if g := gauge(t, gs, "sleep"); g.Tone != toneAct || g.At >= g.GoodFrom {
		t.Errorf("a week of short nights: %+v", g)
	}
	if g := gauge(t, dashboardGauges(nil, DashboardLoad{}, ms[:50], storyNow), "sleep"); g.At != 0.5 || g.Value != "0 min" {
		t.Errorf("an average week is not in the middle: %+v", g)
	}
	if gs := dashboardGauges(nil, DashboardLoad{}, ms[:5], storyNow); len(gs) != 0 {
		t.Errorf("judged on five nights: %+v", gs)
	}
}

func TestTheWeekIsSplitBySportWithUnplannedTrainingLast(t *testing.T) {
	week := []PlannedSession{dashSession("2026-03-09", "run", "completed", "Run", 40, false),
		dashSession("2026-03-10", "bike", "planned", "Ride", 60, false)}
	acts := []Activity{dashActivity("2026-03-09", "run", 45), dashActivity("2026-03-10", "swim", 30), dashActivity("2026-03-10", "walk", 90)}
	got := dashboardWeek(week, acts, time.Date(2026, 3, 13, 12, 0, 0, 0, time.UTC)).Sports
	want := []SportTime{{"bike", 0, 60}, {"run", 45, 40}, {"swim", 30, 0}}
	if len(got) != len(want) {
		t.Fatalf("%+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("%d: %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestTodaysFinishedWorkoutComesWithItsRecording(t *testing.T) {
	id := 7
	done := dashSession("2026-03-13", "run", "completed", "Run", 40, false)
	done.LinkedActivity = &id
	run, other := dashActivity("2026-03-13", "run", 41), dashActivity("2026-03-13", "bike", 20)
	run.ID, other.ID = 7, 8
	day := dashboardDays([]PlannedSession{done}, []Activity{other, run}, "2026-03-13", 1)[0]
	if len(day.Activities) != 1 || day.Activities[0].ID != 7 {
		t.Errorf("%+v", day.Activities)
	}
}

func TestWalksAndSnowboardingAreNotTrainingHours(t *testing.T) {
	board := dashActivity("2026-03-10", "other", 150)
	board.SubSport = "resort_snowboarding"
	acts := []Activity{board, dashActivity("2026-03-10", "walk", 60), dashActivity("2026-03-11", "run", 45), dashActivity("2026-03-11", "other", 30)}
	if got := trainedMinutes(acts, "2026-03-08", "2026-03-14"); got != 75 {
		t.Errorf("%d minutes", got)
	}
	for _, s := range sportTimes(nil, acts, "2026-03-08", "2026-03-14") {
		if s.Sport == "walk" || s.Sport == "other" && s.DoneMin != 30 {
			t.Errorf("%+v", s)
		}
	}
}
