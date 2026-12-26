package internal

import (
	"strings"
	"testing"
	"time"
)

// A Friday, in the week of Sunday the 8th.
var storyNow = time.Date(2026, 3, 13, 12, 0, 0, 0, time.UTC)

func dashSession(date, sport, status, title string, min int, key bool) PlannedSession {
	return PlannedSession{Date: date, StartTime: "07:00", Sport: sport, Status: status, Title: title, DurationMin: min, Key: key}
}

func dashActivity(date, sport string, min int) Activity {
	d, _ := time.Parse("2006-01-02", date)
	return Activity{Sport: sport, StartTime: d.Add(12 * time.Hour), DurationS: min * 60}
}

func says(t *testing.T, text string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(text, w) {
			t.Errorf("%q does not say %q", text, w)
		}
	}
}

func TestTheWeekSaysWhatIsDoneMissedAndMattersNext(t *testing.T) {
	week := []PlannedSession{
		dashSession("2026-03-08", "bike", "missed", "Endurance ride", 60, true),
		dashSession("2026-03-09", "strength", "completed", "Lift", 45, false),
		dashSession("2026-03-10", "run", "modified", "Easy run", 40, false),
		dashSession("2026-03-11", "swim", "completed", "Swim", 30, false),
		dashSession("2026-03-14", "bike", "planned", "Recovery spin", 20, false),
		dashSession("2026-03-14", "run", "planned", "Long run", 70, true),
		dashSession("2026-03-15", "run", "planned", "Next week", 70, true),
	}
	acts := []Activity{dashActivity("2026-03-09", "strength", 45), dashActivity("2026-03-10", "run", 35),
		dashActivity("2026-03-11", "swim", 30), dashActivity("2026-03-11", "walk", 50), dashActivity("2026-03-07", "run", 99)}
	w := dashboardWeek(week, acts, storyNow)
	if w.Planned != 6 || w.Done != 3 || w.Missed != 1 || w.Left != 2 || w.DoneMin != 110 || w.LeftMin != 90 ||
		w.PlannedMin != 265 || w.KeySessions != 2 || w.KeyDone != 0 {
		t.Errorf("%+v", w)
	}
	if w.Tone != toneGood || w.Headline != "Mostly on track" {
		t.Errorf("%s: %s", w.Tone, w.Headline)
	}
	says(t, w.Detail, "Endurance ride (Sunday)", "Long run, tomorrow")
}

func TestTheWeekIsJudgedOnlyOnWhatWasDue(t *testing.T) {
	miss, done := dashSession("2026-03-09", "run", "missed", "Run", 40, false), dashSession("2026-03-10", "run", "completed", "Run", 40, false)
	later, unmarked := dashSession("2026-03-14", "run", "planned", "Run", 40, false), dashSession("2026-03-10", "run", "planned", "Run", 40, false)
	for _, c := range []struct {
		name, want string
		week       []PlannedSession
	}{
		{"nothing planned", "Nothing planned this week", nil},
		{"all to come", "The week is just starting", []PlannedSession{later}},
		{"a day gone by with no word yet", "Nothing marked done yet", []PlannedSession{unmarked, later}},
		{"none missed", "On track", []PlannedSession{done, later}},
		{"all done", "Week complete", []PlannedSession{done, done}},
		{"half missed", "Behind this week's plan", []PlannedSession{done, miss, later}},
		{"most missed", "Well behind this week's plan", []PlannedSession{done, miss, miss, miss}},
	} {
		if got := dashboardWeek(c.week, nil, storyNow); got.Headline != c.want {
			t.Errorf("%s: %q, want %q", c.name, got.Headline, c.want)
		}
	}
}

func TestTheTrendTellsTooLittleTrainingFromOffPlanTraining(t *testing.T) {
	weeks := func(done, doneMin int) ([]Compliance, []Activity) {
		var cs []Compliance
		var acts []Activity
		for _, ws := range []string{"2026-02-15", "2026-02-22", "2026-03-01"} {
			cs = append(cs, Compliance{WeekStart: ws, Planned: 8, Completed: done, Missed: 8 - done, PlannedMinutes: 360})
			acts = append(acts, dashActivity(ws, "run", doneMin))
		}
		return cs, acts
	}
	better := DashboardWeek{Done: 5, Missed: 1, PlannedMin: 400}
	for _, c := range []struct {
		done, min int
		tone      string
	}{{7, 350, toneGood}, {5, 240, toneWatch}, {3, 350, toneWatch}, {2, 120, toneAct}} {
		cs, acts := weeks(c.done, c.min)
		got := dashboardTrend(cs, acts, better, storyNow)
		if got.Tone != c.tone {
			t.Errorf("%d of 8, %d min: %s, want %s: %s", c.done, c.min, got.Tone, c.tone, got.Detail)
		}
		if strings.Contains(got.Detail, "This week is better") != (c.done < 6) {
			t.Errorf("%d of 8 against 5 of 6 this week: %s", c.done, got.Detail)
		}
		if n := len(got.Weeks); n != trendWeeks || !got.Weeks[n-1].Current || got.Weeks[n-1].PlannedMin != 400 {
			t.Errorf("weeks: %+v", got.Weeks)
		}
	}
	cs, acts := weeks(2, 120)
	if got := dashboardTrend(cs[:1], acts, better, storyNow); got.Tone != toneInfo {
		t.Errorf("judged on one week: %s", got.Headline)
	}
}

func TestLoadIsSaidAsMoreOrLessThanUsual(t *testing.T) {
	at := func(aer, legs, power float64) map[string]LoadPoint {
		return map[string]LoadPoint{"aerobic_load": {ACWR: aer}, "structural_lower": {ACWR: legs}, "neuromuscular": {ACWR: power}}
	}
	for _, c := range []struct {
		latest map[string]LoadPoint
		easy   bool
		tone   string
		say    string
	}{
		{at(1, 1.05, 0.9), false, toneGood, "about as hard as usual"},
		{at(1.2, 1, 1), false, toneWatch, "building"},
		{at(1.2, 1.4, 1.35), false, toneAct, "much more"},
		{at(0.6, 0.5, 0.7), false, toneInfo, "Lighter"},
		{at(0.6, 0.5, 0.7), true, toneGood, "as planned"},
		{at(0, 0, 0), false, toneInfo, "Not enough"},
	} {
		got := dashboardLoad(c.latest, c.easy)
		if got.Tone != c.tone {
			t.Errorf("%+v: %s", c.latest, got.Tone)
		}
		says(t, got.Headline, c.say)
	}
	got := dashboardLoad(at(1.2, 1.4, 1.35), false)
	says(t, got.Detail, "legs & joints and strength & speed")
	if got.Areas[1].Percent != 40 {
		t.Errorf("%+v", got.Areas[1])
	}
}

func TestAGoalSaysHowFarOffItIsAndWhatHelps(t *testing.T) {
	race := EventReadiness{Event: Event{ID: 3, SubEvents: []SubEvent{{Discipline: "bike"}, {Discipline: "run"}}}, DaysOut: 40,
		Overall: Readiness{Score: 76, TargetTimeS: 9000, PredictedTimeS: 9700, Trajectory: "behind"},
		Disciplines: []Readiness{{Discipline: "run", TargetTimeS: 3000, PredictedTimeS: 3180},
			{Discipline: "bike", TargetTimeS: 4000, PredictedTimeS: 4520, Limiter: "specificity"}},
		BiggestLever: "bike"}
	week := []PlannedSession{dashSession("2026-03-14", "run", "planned", "Run", 40, false),
		dashSession("2026-03-14", "bike", "planned", "Intervals", 40, true)}
	n := goalNotes([]EventReadiness{race}, week, nil, "2026-03-13")[0]
	if n.EventID != 3 || n.Tone != toneWatch || n.Status != "12 min to find" {
		t.Errorf("%+v", n)
	}
	says(t, n.Gap, "about 2:42", "2:30:00", "bike 9 min, run 3 min")
	says(t, n.Help, "Cycling", "last 8 weeks", "Intervals, tomorrow")

	race.DaysOut, race.Overall.Trajectory = 200, "at_risk"
	if n := goalNotes([]EventReadiness{race}, nil, nil, "2026-03-13")[0]; n.Tone != toneInfo {
		t.Errorf("a gap with 200 days to go is %s", n.Tone)
	}
	race.DaysOut = 40
	if n := goalNotes([]EventReadiness{race}, nil, nil, "2026-03-13")[0]; n.Tone != toneAct {
		t.Errorf("a big gap with 40 days to go is %s", n.Tone)
	}
	race.Overall.PredictedTimeS = 8900
	if n := goalNotes([]EventReadiness{race}, nil, nil, "2026-03-13")[0]; n.Tone != toneGood || n.Status != "At goal pace" {
		t.Errorf("%+v", n)
	}
	race.Insufficient = true
	if got := goalNotes([]EventReadiness{race}, nil, nil, "2026-03-13"); got == nil || len(got) != 0 {
		t.Errorf("explained an event with too little data: %+v", got)
	}
}

func TestGoalsWithoutAFinishTimeAreNotAskedForOne(t *testing.T) {
	hunt := EventReadiness{Event: Event{Kind: "hunt"}, DaysOut: 200, Overall: Readiness{Score: 60, Trajectory: "unknown"}}
	maxes := EventReadiness{Event: Event{Kind: "strength"}, DaysOut: 60, Overall: Readiness{Trajectory: "behind"},
		Lifts: []LiftProgress{{Lift: "Bench press", GoalKg: PoundsToKg(200), CurrentKg: PoundsToKg(180)},
			{Lift: "Deadlift", GoalKg: PoundsToKg(300), CurrentKg: PoundsToKg(300)}}}
	n := goalNotes([]EventReadiness{hunt, maxes}, nil, nil, "2026-03-13")
	if n[0].Status != "Building" || strings.Contains(n[0].Gap, "goal time") {
		t.Errorf("%+v", n[0])
	}
	if n[1].Status != "1 lift to go" || n[1].Tone != toneWatch {
		t.Errorf("%+v", n[1])
	}
	says(t, n[1].Gap, "bench press 180 of 200 lb")
}

func TestRecoveryIsOnlyRaisedWhenItChangesTheDay(t *testing.T) {
	nights := func(last DailyMetric, week float64) []DailyMetric {
		var ms []DailyMetric
		for i := 40; i > 0; i-- {
			m := DailyMetric{Date: storyNow.AddDate(0, 0, -i).Format("2006-01-02"), HRVMs: 70, SleepH: 8}
			if i < 7 {
				m.SleepH = week
			}
			ms = append(ms, m)
		}
		last.Date = "2026-03-13"
		return append(ms, last)
	}
	hard := []PlannedSession{dashSession("2026-03-13", "run", "planned", "Threshold run", 45, true)}
	for _, c := range []struct {
		name     string
		metrics  []DailyMetric
		headline string
	}{
		{"a normal night", nights(DailyMetric{HRVMs: 68, SleepH: 7.6}, 8), "Recovered"},
		{"a short night", nights(DailyMetric{HRVMs: 68, SleepH: 5.2}, 8), "Short night"},
		{"low HRV", nights(DailyMetric{HRVMs: 50, SleepH: 8}, 8), "Not fully recovered"},
		{"both", nights(DailyMetric{HRVMs: 50, SleepH: 5}, 8), "Poor recovery last night"},
		{"a short week", nights(DailyMetric{HRVMs: 70, SleepH: 6.5}, 6.5), "Run down this week"},
	} {
		got := recoveryNote(c.metrics, hard, "2026-03-13")
		if got == nil || got.Headline != c.headline {
			t.Errorf("%s: %+v", c.name, got)
			continue
		}
		if (got.Tone != toneGood) != strings.Contains(got.Detail, "Threshold run") {
			t.Errorf("%s: %s", c.name, got.Detail)
		}
	}
	if got := recoveryNote(nights(DailyMetric{}, 8), hard, "2026-03-13"); got != nil {
		t.Errorf("no reading last night, but said %+v", got)
	}
	if got := recoveryNote(nights(DailyMetric{SleepH: 4}, 8)[35:], hard, "2026-03-13"); got != nil {
		t.Errorf("a week of nights is no baseline, but said %+v", got)
	}
}

func TestAGoalSetsYourWeeklyHoursBesideWhatItNeeds(t *testing.T) {
	race := EventReadiness{Event: Event{SubEvents: []SubEvent{{Discipline: "swim", DistanceM: 750}, {Discipline: "bike", DistanceM: 20000}}},
		Disciplines: []Readiness{{Discipline: "swim", TargetDemand: 1.5}, {Discipline: "bike"}}}
	acts := []Activity{dashActivity("2026-03-13", "swim", 60), dashActivity("2026-02-10", "swim", 120),
		dashActivity("2026-01-30", "swim", 600), dashActivity("2026-03-12", "run", 90)}
	got := map[string]SportNeed{}
	for _, n := range sportNeeds(race, acts, "2026-03-13") {
		got[n.Sport] = n
	}
	// The third swim is more than six weeks back.
	if len(got) != 2 || got["swim"] != (SportNeed{"swim", 30, 90, 60}) || got["bike"] != (SportNeed{"bike", 0, 105, 105}) {
		t.Errorf("%+v", got)
	}
	if n := sportNeeds(EventReadiness{Lifts: []LiftProgress{{}}}, acts, "2026-03-13"); n == nil || len(n) != 0 {
		t.Errorf("hours for a lifting event: %+v", n)
	}
}
