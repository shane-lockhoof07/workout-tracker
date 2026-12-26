package internal

import (
	"math"
	"strings"
	"testing"
)

func bikeTest(date string, w float64) TestResult {
	return TestResult{Kind: TestFTP20, Date: date, Derived: map[string]float64{"ftp_w": w}}
}

func TestTheNeededResultPredictsTheGoalTime(t *testing.T) {
	refs := AthleteRefs{WeightKg: 80}
	tri := Event{Kind: "triathlon", SubEvents: []SubEvent{{Discipline: "swim", DistanceM: 1500}, {Discipline: "bike", DistanceM: 40000}, {Discipline: "run", DistanceM: 10000}}}
	ultra := Event{SubEvents: []SubEvent{{Discipline: "run", DistanceM: 80000, ElevGainM: 1500}}}
	for _, c := range []struct {
		ev   Event
		leg  int
		goal float64
	}{{tri, 0, 1620}, {tri, 1, 4200}, {tri, 2, 2900}, {ultra, 0, 40000}} {
		se := c.ev.SubEvents[c.leg]
		kind := benchmarkTest[se.Discipline]
		need := testNeeded(kind, c.ev, se, refs, 0, c.goal)
		if got := legTime(c.ev, se, refs.withTest(kind, need)); need == 0 || math.Abs(got-c.goal) > c.goal*0.01 {
			t.Errorf("%s: a result of %.0f predicts %.0f s for a goal of %.0f", se.Discipline, need, got, c.goal)
		}
	}
	if need := testNeeded(TestFTP20, tri, tri.SubEvents[1], refs, 0, 1200); need != 0 {
		t.Errorf("40 km in 20 minutes asks for %.0f W", need)
	}
}

func TestAGoalIsJudgedByItsTests(t *testing.T) {
	p, acts := steadyPaths(3, "2026-07-01", "2026-06-05")
	e := duathlon("2026-05-15", 7560)
	e.Disciplines[0].TargetTimeS = 4300
	need := testNeeded(TestFTP20, e.Event, e.Event.SubEvents[0], AthleteRefs{WeightKg: 80}, 0, 4300)
	run := TestResult{Kind: TestRunThresh, Date: "2026-03-01", Derived: map[string]float64{"threshold_pace_s_per_mi": 300}}
	block := &TrainingBlock{Weeks: []BlockWeek{{WeekStart: "2026-04-05", Tests: []TestKind{TestFTP20}}}}
	note := func(b *TrainingBlock, tests ...TestResult) GoalNote {
		return goalNotes([]EventReadiness{e}, nil, acts, p, testRecord{results: tests, refs: AthleteRefs{WeightKg: 80}, block: b}, "2026-03-13")[0]
	}

	quick := run
	run.Derived = map[string]float64{"threshold_pace_s_per_mi": 455}
	if n := note(block, quick, bikeTest("2026-03-06", need*0.8)); n.Status != "On track overall" {
		t.Errorf("a run fast enough to make up for the bike: %q", n.Status)
	}

	far := note(block, run, bikeTest("2026-03-06", need*0.8))
	if far.Status != "Bike short" || far.Tone != toneWatch {
		t.Errorf("a fifth short: %s, %q", far.Tone, far.Status)
	}
	says(t, far.Gap, "bike")
	says(t, far.Estimate, "Rough finish time")
	bike := far.Tests[0]
	if bike.Met || bike.Next == nil || bike.Next.Value <= need*0.8 || bike.Next.Value >= need || !far.Tests[1].Met {
		t.Errorf("tests %+v", far.Tests)
	}
	says(t, bike.Note, "week of Apr 5", "aim for")
	says(t, note(nil, run, bikeTest("2026-03-06", need*0.8)).Tests[0].Note, "No test is planned")

	if n := note(block, run, bikeTest("2026-03-06", need*0.97)); n.Status != "On track" {
		t.Errorf("3%% short with nine weeks to go: %q", n.Status)
	}
	if n := note(block, run); n.Status != "Test your bike" {
		t.Errorf("no bike test: %q", n.Status)
	}
	if n := note(block); n.Estimate != "" || !strings.Contains(n.Gap, "Follow the plan") {
		t.Errorf("no tests at all should fall back on training: %+v", n)
	}
	// Fast enough, and slower on the day than the goal all the same.
	e.Overall.TargetTimeS = 6000
	if n := note(block, quick, bikeTest("2026-03-06", need)); n.Status != "Needs endurance" {
		t.Errorf("fast but unfit: %q", n.Status)
	}
}

func TestAnAthletesOwnRateCountsForMoreAsTestsAddUp(t *testing.T) {
	typical := weeklyGain(TestFTP20, "", nil, true)
	fast := []BenchmarkPoint{{Date: "2026-01-01", Value: 200}, {Date: "2026-02-12", Value: 215}, {Date: "2026-03-12", Value: 230}}
	two, three := weeklyGain(TestFTP20, "", fast[:2], true), weeklyGain(TestFTP20, "", fast, true)
	if !(typical < two && two < three && three <= fitHigh*typical) {
		t.Errorf("typical %.4f, two tests %.4f, three %.4f", typical, two, three)
	}
	if got := weeklyGain(TestFTP20, "", []BenchmarkPoint{{Date: "2026-03-01", Value: 200}, {Date: "2026-03-08", Value: 230}}, true); got != typical {
		t.Errorf("a week apart measures the day, not the training: %.4f", got)
	}
}
