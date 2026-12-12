package internal

import (
	"strings"
	"testing"
	"time"
)

var seasonNow = time.Date(2026, 12, 13, 9, 0, 0, 0, time.UTC) // a Sunday

func seasonPlan(objs []Objective, endKey string, start, peak float64) blockPlan {
	ws, _ := WeekBounds(seasonNow)
	legs := seasonLegs(objs, ws, nil, endKey)
	return blockPlan{Start: ws, Legs: legs, StartingHours: start, PeakHours: peak, Busy: busyWeeks(objs, legs)}
}

func mustBlock(t *testing.T, p blockPlan) TrainingBlock {
	t.Helper()
	b, err := seasonBlock(User{ID: 1}, p, seasonNow)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// A deadlift in March and a half Ironman at the end of August: the block
// peaks and tapers for the lift, then builds on toward the race, and stops at
// six months still building.
func TestBlockBuildsTowardEachObjectiveInTurn(t *testing.T) {
	events, goals := deadliftAndHalf()
	b := mustBlock(t, seasonPlan(BuildObjectives(events, goals, PlanPreferences{}), "", 6, 10))

	if len(b.Weeks) != MaxBlockWeeks {
		t.Fatalf("%d weeks, want %d", len(b.Weeks), MaxBlockWeeks)
	}
	lift := b.CurrentWeek("2027-03-31")
	if lift == nil || lift.TowardKey != "goal:2" || lift.Phase != PhaseTaper {
		t.Errorf("the week of the attempt: %+v", lift)
	}
	after := b.CurrentWeek("2027-04-07")
	if after.TowardKey != "event:1" || after.Phase != PhaseBase {
		t.Errorf("the week after it: %+v", after)
	}
	// A lift is not recovered from like a race.
	if countPhase(b.Weeks, "event:1", PhaseRecovery) != 0 {
		t.Error("an easy week was given after a goal's test day")
	}
	if last := b.Weeks[len(b.Weeks)-1]; last.Phase == PhaseTaper {
		t.Errorf("the block tapers ten weeks before the race: %+v", last)
	}
	if b.EventID == nil || *b.EventID != 1 || !strings.HasPrefix(b.Name, "Toward Half Ironman") {
		t.Errorf("name %q, event %v", b.Name, b.EventID)
	}
	if ws := ValidateBlock(b, &events[0], User{}); len(ws) != 0 {
		t.Errorf("warnings on the block Go laid out: %+v", ws)
	}
}

func twoRaces() []Objective {
	return BuildObjectives([]Event{
		{ID: 1, Name: "Spring 10k", Kind: "run", Date: "2027-02-27", Priority: "A",
			SubEvents: []SubEvent{{Discipline: "run", DistanceM: 10000}}},
		{ID: 2, Name: "Marathon", Kind: "run", Date: "2027-05-30", Priority: "A",
			SubEvents: []SubEvent{{Discipline: "run", DistanceM: 42195}}},
	}, nil, PlanPreferences{})
}

func TestARaceOnTheWayIsTaperedIntoAndRecoveredFrom(t *testing.T) {
	b := mustBlock(t, seasonPlan(twoRaces(), "", 5, 9))

	race := b.CurrentWeek("2027-02-27")
	if race.Phase != PhaseTaper || race.TowardKey != "event:1" {
		t.Errorf("race week: %+v", race)
	}
	next := b.Weeks[race.Index]
	if next.Phase != PhaseRecovery || !next.Recovery || next.Hours >= race.Hours ||
		!strings.Contains(next.Focus, "Spring 10k") {
		t.Errorf("the week after the race: %+v", next)
	}
	// 30 May is a Sunday: the block ends the day before, in the taper.
	last := b.Weeks[len(b.Weeks)-1]
	if last.WeekStart != "2027-05-23" || last.Phase != PhaseTaper {
		t.Errorf("last week: %+v", last)
	}
	ev := &Event{ID: 2, Name: "Marathon", Kind: "run", Date: "2027-05-30"}
	if ws := ValidateBlock(b, ev, User{}); len(ws) != 0 {
		t.Errorf("warnings: %+v", ws)
	}
	// Naming the first race ends the block there.
	one := mustBlock(t, seasonPlan(twoRaces(), "event:1", 5, 9))
	if one.EndDate != "2027-02-27" || len(blockKeys(one)) != 1 {
		t.Errorf("ends %s, toward %v", one.EndDate, blockKeys(one))
	}
}

func TestTheEasyWeekAfterARaceIsNotRevised(t *testing.T) {
	b := mustBlock(t, seasonPlan(twoRaces(), "", 5, 9))
	after := b.Weeks[b.CurrentWeek("2027-02-27").Index]
	rev := &PlanRevision{NeedsRevision: true, Revisions: []WeekRevision{{WeekStart: after.WeekStart, Focus: "Swim base"}}}
	if got := ValidateRevision(rev, &b, "2026-12-13", nil); len(got) != 1 || len(rev.Revisions) != 0 {
		t.Errorf("rejected %v, kept %+v", got, rev.Revisions)
	}
}

// The peak the athlete typed is reached in the last build; the one before it
// only climbs as far as its weeks allow.
func TestLegsPeakAtWhatTheyCanReach(t *testing.T) {
	p := seasonPlan(twoRaces(), "", 4, 12)
	p.PeakSet = true
	b := mustBlock(t, p)
	best := map[string]float64{}
	for _, w := range b.Weeks {
		best[w.TowardKey] = max(best[w.TowardKey], w.Hours)
	}
	if best["event:2"] != 12 {
		t.Errorf("last build peaks at %.1fh, want the 12h asked for", best["event:2"])
	}
	if best["event:1"] >= 9 || best["event:1"] <= 4 {
		t.Errorf("first build peaks at %.1fh from 4h in ten weeks", best["event:1"])
	}
}

// A C race does not end the block, taper it or lead a week of it.
func TestASmallRaceDoesNotBreakTheBuild(t *testing.T) {
	objs := twoRaces()[1:]
	objs = append(objs, BuildObjectives([]Event{{ID: 3, Name: "Club 5k", Kind: "run",
		Date: "2027-04-10", Priority: "C"}}, nil, PlanPreferences{})...)
	b := mustBlock(t, seasonPlan(objs, "", 5, 9))
	if keys := blockKeys(b); len(keys) != 1 || keys[0] != "event:2" {
		t.Errorf("builds toward %v", keys)
	}
	w := b.CurrentWeek("2027-04-10")
	if w.Phase == PhaseTaper || !strings.Contains(w.Note, "Club 5k") {
		t.Errorf("the small race's week: %+v", w)
	}
}

func TestRecoveryWeeksGoWhereTimeIsShort(t *testing.T) {
	p := seasonPlan(twoRaces()[1:], "", 5, 9)
	plain := mustBlock(t, p)
	if !plain.Weeks[3].Recovery || plain.Weeks[4].Recovery {
		t.Fatalf("weeks 4 and 5: %+v %+v", plain.Weeks[3], plain.Weeks[4])
	}
	p.Free = map[string]float64{plain.Weeks[4].WeekStart: 4}
	b := mustBlock(t, p)
	if b.Weeks[3].Recovery || !b.Weeks[4].Recovery {
		t.Errorf("the recovery week did not move to the week with no time: %+v %+v", b.Weeks[3], b.Weeks[4])
	}
	if b.Weeks[4].Hours > 4 {
		t.Errorf("%.1fh planned in a week with 4 free", b.Weeks[4].Hours)
	}
	run := 0
	for _, w := range b.Weeks {
		if w.Recovery || w.Phase == PhaseTaper {
			run = 0
		} else if run++; run > 4 {
			t.Errorf("week %d is the fifth in a row without a recovery", w.Index)
		}
	}
}

// Twenty-seven weeks out, stopping at twenty-six would drop race week.
func TestABlockDoesNotStopJustShortOfTheRace(t *testing.T) {
	ev := &Event{ID: 1, Name: "Race", Kind: "run", Date: "2027-06-17"}
	b, err := BuildBlock(User{}, ev, 5, 9, seasonNow)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(b.Weeks); n != 27 || b.Weeks[n-1].Phase != PhaseTaper || b.EndDate != ev.Date {
		t.Errorf("%d weeks ending %s in %s", n, b.EndDate, b.Weeks[n-1].Phase)
	}
}

// A hunt ten months out must not cut short the race just past the limit.
func TestAFarObjectiveDoesNotCutShortTheOneBeforeIt(t *testing.T) {
	objs := BuildObjectives([]Event{
		{ID: 1, Name: "Race", Kind: "triathlon_70.3", Date: "2027-06-20", Priority: "A"},
		{ID: 2, Name: "Hunt", Kind: "hunt", Date: "2027-10-12", Priority: "A"},
	}, nil, PlanPreferences{})
	b := mustBlock(t, seasonPlan(objs, "", 5, 9))
	if keys := blockKeys(b); len(keys) != 1 || keys[0] != "event:1" || b.EndDate != "2027-06-20" {
		t.Errorf("toward %v, ends %s", keys, b.EndDate)
	}
}

func TestNothingDatedIsAShortBlock(t *testing.T) {
	b := mustBlock(t, seasonPlan(BuildObjectives(nil, []Goal{{ID: 1, Name: "Stronger",
		Discipline: "strength", Priority: "A", Active: true}}, PlanPreferences{}), "", 5, 6))
	if len(b.Weeks) != 4 || b.EventID != nil {
		t.Errorf("%d weeks, event %v", len(b.Weeks), b.EventID)
	}
}

// A goal alone gives a block, with no event to judge it by.
func TestADatedGoalAloneLeadsABlock(t *testing.T) {
	_, goals := deadliftAndHalf()
	b := mustBlock(t, seasonPlan(BuildObjectives(nil, goals, PlanPreferences{}), "", 5, 6))
	if b.EventID != nil || b.EndDate != "2027-03-31" || len(b.Weeks) != 16 {
		t.Errorf("event %v, ends %s, %d weeks", b.EventID, b.EndDate, len(b.Weeks))
	}
}

func TestWeekAndTimelineNameTheSamePhase(t *testing.T) {
	f := WeekFocus{Objectives: []FocusEntry{{Key: "event:1", Role: "primary", Phase: ObjBuild}}}
	shared := f.Objectives
	agreePhases(&f, &BlockWeek{TowardKey: "event:1", Phase: PhaseBase})
	if f.Objectives[0].Phase != "base" || shared[0].Phase != ObjBuild {
		t.Errorf("focus %+v, original %+v", f.Objectives[0], shared[0])
	}
	agreePhases(&f, &BlockWeek{TowardKey: "event:2", Phase: PhasePeak})
	if f.Objectives[0].Phase != "base" {
		t.Error("another objective's block week changed the phase")
	}
}
