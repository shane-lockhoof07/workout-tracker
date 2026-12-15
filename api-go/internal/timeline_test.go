package internal

import (
	"strings"
	"testing"
	"time"
)

func monday(s string) time.Time {
	d, _ := time.Parse("2006-01-02", s)
	ws, _ := WeekBounds(d)
	return ws
}

func primaryOf(f WeekFocus) []FocusEntry {
	var out []FocusEntry
	for _, e := range f.Objectives {
		if e.Role == "primary" {
			out = append(out, e)
		}
	}
	return out
}

func entry(f WeekFocus, key string) FocusEntry {
	for _, e := range f.Objectives {
		if e.Key == key {
			return e
		}
	}
	return FocusEntry{}
}

// The example the design is built around: a deadlift goal in March leads,
// a half Ironman in August joins underneath it once it is close enough to
// train for, then takes over.
func deadliftAndHalf() ([]Event, []Goal) {
	events := []Event{{ID: 1, Name: "Half Ironman", Kind: "triathlon_70.3",
		Date: "2027-08-31", Priority: "A"}}
	goals := []Goal{{ID: 2, Name: "Deadlift 500 lb", Kind: "performance",
		Discipline: "strength", TargetDate: "2027-03-31", Priority: "A", Active: true}}
	return events, goals
}

func TestDeadliftLeadsWhileTheHalfIronmanIsStarted(t *testing.T) {
	events, goals := deadliftAndHalf()
	objs := BuildObjectives(events, goals, PlanPreferences{})

	f := FocusForWeek(objs, monday("2026-12-10"), nil)
	p := primaryOf(f)
	if len(p) != 1 || p[0].Key != "goal:2" {
		t.Fatalf("primary = %+v, want the deadlift", p)
	}
	if p[0].Phase != ObjPrep {
		t.Errorf("deadlift 16 weeks out is %s, want prep", p[0].Phase)
	}
	// 38 weeks out, the half Ironman is too far off to take any hours.
	if half := entry(f, "event:1"); half.Key != "" {
		t.Errorf("half Ironman 38 weeks out = %+v, want it left for later", half)
	}
	if len(f.Later) != 1 || f.Later[0].Key != "event:1" || f.Later[0].Starts != "2027-01-17" {
		t.Errorf("later = %+v, want the half Ironman joining the week of 17 Jan", f.Later)
	}
	if f.SportShares["strength"] != 1 {
		t.Errorf("shares %v, want the deadlift alone", f.SportShares)
	}

	// From February it is started underneath the deadlift.
	f = FocusForWeek(objs, monday("2027-02-10"), nil)
	if p := primaryOf(f); len(p) != 1 || p[0].Key != "goal:2" {
		t.Fatalf("February primary = %+v, want the deadlift", p)
	}
	half := entry(f, "event:1")
	if half.Role != "secondary" || half.Phase != ObjPrep || half.Share <= 0 {
		t.Errorf("half Ironman = %+v, want a secondary share in prep", half)
	}
	if f.Conflict != nil {
		t.Errorf("builds do not overlap, but a conflict was raised: %+v", f.Conflict)
	}
	if f.SportShares["strength"] < 0.5 {
		t.Errorf("strength share %.2f, want it to lead", f.SportShares["strength"])
	}
	// Strength leads, so half the half Ironman's running moves to the bike.
	if f.SportShares["run"] >= f.SportShares["bike"]/2 {
		t.Errorf("run %.2f vs bike %.2f: running was not moved off the legs",
			f.SportShares["run"], f.SportShares["bike"])
	}
	if len(f.Guidance) == 0 || !strings.Contains(f.Guidance[0], "Strength leads") {
		t.Errorf("guidance = %v", f.Guidance)
	}

	// The week of the attempt is the deadlift's taper.
	f = FocusForWeek(objs, monday("2027-03-29"), nil)
	if p := primaryOf(f); p[0].Key != "goal:2" || p[0].Phase != ObjTaper {
		t.Errorf("week of the attempt: %+v", p)
	}

	// After it, the half Ironman leads and is inside its build.
	f = FocusForWeek(objs, monday("2027-04-14"), nil)
	p = primaryOf(f)
	if len(p) != 1 || p[0].Key != "event:1" || p[0].Phase != ObjBuild || p[0].Share != 1 {
		t.Errorf("mid-April: %+v", f.Objectives)
	}
	if f.SportShares["bike"] < f.SportShares["swim"] {
		t.Errorf("70.3 shares %v", f.SportShares)
	}
}

// A calendar full of races does not mean training for all of them from
// today: one a year off takes no share of this week, and joins when its
// run-in starts.
func TestFarRacesWaitForTheirRunIn(t *testing.T) {
	events := []Event{
		{ID: 1, Name: "Sprint tri", Kind: "triathlon_sprint", Date: "2027-01-31", Priority: "B"},
		{ID: 2, Name: "Ironman", Kind: "triathlon_140.6", Date: "2027-11-28", Priority: "A"},
		{ID: 3, Name: "Half", Kind: "run", Date: "2027-06-06", Priority: "B",
			SubEvents: []SubEvent{{Discipline: "run", DistanceM: 21097}}},
	}
	objs := BuildObjectives(events, nil, PlanPreferences{})
	f := FocusForWeek(objs, monday("2026-12-14"), nil)
	if p := primaryOf(f); len(p) != 1 || p[0].Key != "event:1" {
		t.Fatalf("primary = %+v, want the sprint tri", p)
	}
	if e := entry(f, "event:2"); e.Key != "" {
		t.Errorf("Ironman 50 weeks out is in this week: %+v", e)
	}
	if e := entry(f, "event:3"); e.Key != "" {
		t.Errorf("half 25 weeks out (lead 12) is in this week: %+v", e)
	}
	if len(f.Later) != 2 || f.Later[0].Key != "event:3" || f.Later[1].Key != "event:2" {
		t.Errorf("later = %+v, want the half then the Ironman", f.Later)
	}
	// 38 weeks out the Ironman joins, as prep.
	f = FocusForWeek(objs, monday("2027-03-07"), nil)
	if e := entry(f, "event:2"); e.Phase != ObjPrep || e.Share <= 0 {
		t.Errorf("Ironman 38 weeks out = %+v, want a prep share", e)
	}
}

// With nothing nearer, the far race still leads: it is what the base is for.
func TestALoneFarRaceStillLeads(t *testing.T) {
	events := []Event{{ID: 1, Name: "Ironman", Kind: "triathlon_140.6", Date: "2027-11-28", Priority: "A"}}
	prefs := PlanPreferences{SportWeights: map[string]int{"run": 2, "strength": 1}}
	f := FocusForWeek(BuildObjectives(events, nil, prefs), monday("2026-12-14"), nil)
	if p := primaryOf(f); len(p) != 1 || p[0].Key != "event:1" || p[0].Phase != ObjPrep {
		t.Errorf("primary = %+v, want the Ironman in prep", p)
	}
	if len(f.Later) != 0 {
		t.Errorf("later = %+v", f.Later)
	}
}

func TestSeasonOutlineCompressesWeeksIntoWindows(t *testing.T) {
	events, goals := deadliftAndHalf()
	objs := BuildObjectives(events, goals, PlanPreferences{})
	out := SeasonOutline(objs, monday("2026-12-10"), nil, nil)
	if len(out) < 4 || len(out) > 12 {
		t.Fatalf("%d windows: %+v", len(out), out)
	}
	if out[0].Primary != "Deadlift 500 lb" || out[0].Phase != ObjPrep {
		t.Errorf("first window %+v", out[0])
	}
	last := out[len(out)-1]
	if last.Primary != "Half Ironman" || last.Phase != ObjTaper {
		t.Errorf("last window %+v", last)
	}
	weeks := 0
	for i, w := range out {
		weeks += w.Weeks
		if w.Conflict {
			t.Errorf("window %d marked as a conflict", i)
		}
		if i > 0 && w.From <= out[i-1].To {
			t.Errorf("windows overlap: %+v then %+v", out[i-1], w)
		}
	}
	if weeks != 39 {
		t.Errorf("outline covers %d weeks, want through the week of 31 Aug (39)", weeks)
	}
}

// A strength meet and a marathon six weeks apart, both A: the dates do not
// say which comes first.
func competingAs() []Objective {
	events := []Event{
		{ID: 1, Name: "Powerlifting meet", Kind: "strength", Date: "2027-04-24", Priority: "A"},
		{ID: 2, Name: "Spring marathon", Kind: "run", Date: "2027-06-05", Priority: "A",
			SubEvents: []SubEvent{{Discipline: "run", DistanceM: 42195}}},
	}
	return BuildObjectives(events, nil, PlanPreferences{})
}

func TestCompetingAObjectivesAreAConflictUntilTheAthleteChooses(t *testing.T) {
	objs := competingAs()
	ws := monday("2027-03-01")

	f := FocusForWeek(objs, ws, nil)
	if f.Conflict == nil {
		t.Fatalf("no conflict: %+v", f.Objectives)
	}
	if f.Conflict.Names[0] != "Powerlifting meet" || primaryOf(f)[0].Key != "event:1" {
		t.Errorf("until answered, the nearer one should lead: %+v", f.Objectives)
	}
	if !strings.Contains(f.Assumption, "sooner") {
		t.Errorf("assumption = %q", f.Assumption)
	}

	choice := []FocusChoice{{Between: []string{"event:2", "event:1"}, Choice: "event:2"}}
	f = FocusForWeek(objs, ws, choice)
	if f.Conflict != nil {
		t.Errorf("answered conflict raised again")
	}
	if p := primaryOf(f); len(p) != 1 || p[0].Key != "event:2" {
		t.Errorf("chose the marathon, primary = %+v", p)
	}

	f = FocusForWeek(objs, ws, []FocusChoice{{Between: []string{"event:1", "event:2"}, Choice: FocusBalance}})
	p := primaryOf(f)
	if len(p) != 2 || p[0].Share != p[1].Share {
		t.Errorf("balanced: %+v", f.Objectives)
	}
	if !strings.Contains(f.Guidance[0], "balance") {
		t.Errorf("guidance = %v", f.Guidance)
	}
}

func TestTwoAObjectivesInTheSameSportAreNotAConflict(t *testing.T) {
	events := []Event{
		{ID: 1, Name: "Half", Kind: "run", Date: "2027-04-10", Priority: "A",
			SubEvents: []SubEvent{{Discipline: "run", DistanceM: 21097}}},
		{ID: 2, Name: "Marathon", Kind: "run", Date: "2027-05-15", Priority: "A",
			SubEvents: []SubEvent{{Discipline: "run", DistanceM: 42195}}},
	}
	f := FocusForWeek(BuildObjectives(events, nil, PlanPreferences{}), monday("2027-03-01"), nil)
	if f.Conflict != nil {
		t.Errorf("same main sport raised a conflict")
	}
	if p := primaryOf(f); p[0].Key != "event:1" {
		t.Errorf("nearer race should lead: %+v", p)
	}
}

func TestGeneralFocusFillsAnEmptyCalendar(t *testing.T) {
	prefs := PlanPreferences{SportWeights: map[string]int{"strength": 3, "run": 2, "swim": 1}}
	objs := BuildObjectives(nil, nil, prefs)
	f := FocusForWeek(objs, monday("2027-01-04"), nil)
	if len(f.Objectives) != 1 || f.Objectives[0].Key != "general" || f.Objectives[0].Share != 1 {
		t.Fatalf("%+v", f.Objectives)
	}
	if f.SportShares["strength"] <= f.SportShares["run"] || f.SportShares["run"] <= f.SportShares["swim"] {
		t.Errorf("shares %v do not follow the weights", f.SportShares)
	}

	// With an event, the general focus becomes the lowest-weight secondary.
	events := []Event{{ID: 1, Name: "10k", Kind: "run", Date: "2027-02-20", Priority: "B"}}
	f = FocusForWeek(BuildObjectives(events, nil, prefs), monday("2027-01-04"), nil)
	if g := entry(f, "general"); g.Role != "secondary" || g.Share <= 0 {
		t.Errorf("general = %+v", g)
	}
}

func TestLinkedGoalsRefineTheirEventAndUnsportedGoalsShape(t *testing.T) {
	evID := 1
	events := []Event{{ID: 1, Name: "Elk hunt", Kind: "hunt", Date: "2027-09-20", Priority: "A"}}
	goals := []Goal{
		{ID: 5, Name: "Pack 60 lb", Discipline: "ruck", EventID: &evID, Priority: "B", Active: true},
		{ID: 6, Name: "Lose 10 lb", Kind: "body_comp", Priority: "B", Active: true},
	}
	objs := BuildObjectives(events, goals, PlanPreferences{})
	if len(objs) != 2 || objs[0].Supporting[0] != "Pack 60 lb" {
		t.Fatalf("objectives %+v", objs)
	}
	f := FocusForWeek(objs, monday("2027-07-01"), nil)
	if e := entry(f, "goal:6"); e.Role != "shaping" || e.Share != 0 {
		t.Errorf("body comp goal = %+v, want shaping with no hours", e)
	}
	if p := primaryOf(f); len(p) != 1 || p[0].Share != 1 {
		t.Errorf("hunt should own the hours: %+v", f.Objectives)
	}
	if !strings.Contains(strings.Join(f.Guidance, " "), "Rucking") {
		t.Errorf("guidance = %v", f.Guidance)
	}
}

func TestPhases(t *testing.T) {
	o := Objective{LeadWeeks: 12, TaperWeeks: 2}
	// A Saturday race: six days into its week. Two weeks of taper are the
	// race week and the one before it.
	for n, want := range map[int]string{30: ObjPrep, 13: ObjPrep, 12: ObjBuild,
		7: ObjBuild, 5: ObjPeak, 2: ObjPeak, 1: ObjTaper, 0: ObjTaper} {
		if got := objectivePhase(o, 7*n+6); got != want {
			t.Errorf("%d weeks out: %s, want %s", n, got, want)
		}
	}
}

func TestSharesSumToOne(t *testing.T) {
	events, goals := deadliftAndHalf()
	prefs := PlanPreferences{SportWeights: map[string]int{"run": 2}}
	goals = append(goals, Goal{ID: 9, Name: "Swim more", Discipline: "swim", Priority: "C", Active: true})
	objs := BuildObjectives(events, goals, prefs)
	for _, d := range []string{"2026-12-10", "2027-03-01", "2027-06-01"} {
		f := FocusForWeek(objs, monday(d), nil)
		total := 0.0
		for _, e := range f.Objectives {
			total += e.Share
		}
		if total < 0.97 || total > 1.03 {
			t.Errorf("%s: objective shares sum to %.2f", d, total)
		}
		total = 0
		for _, v := range f.SportShares {
			total += v
		}
		if total < 0.97 || total > 1.03 {
			t.Errorf("%s: sport shares sum to %.2f", d, total)
		}
	}
}

func TestFocusQuestionRoundTrips(t *testing.T) {
	c := &FocusConflict{Keys: []string{"event:1", "event:2"}, Names: []string{"Meet", "Marathon"}}
	q := focusQuestion(c)
	for answer, want := range map[string]string{
		q.Options[0]:                "event:1",
		q.Options[1]:                "event:2",
		q.Options[2]:                FocusBalance,
		"the marathon matters more": "event:2",
		"split them equally":        FocusBalance,
	} {
		got, ok := parseFocusAnswer(c, answer)
		if !ok || got != want {
			t.Errorf("%q -> %q %v, want %q", answer, got, ok, want)
		}
	}
	if _, ok := parseFocusAnswer(c, "not sure"); ok {
		t.Error("an answer naming neither was accepted")
	}
	if _, ok := parseFocusAnswer(c, "meet then marathon"); ok {
		t.Error("an answer naming both was accepted")
	}
}

func TestPreferencesValidateFocusSettings(t *testing.T) {
	p := PlanPreferences{
		SportWeights: map[string]int{"Run": 2, "swim": 0},
		FocusChoices: []FocusChoice{
			{Between: []string{"event:2", "event:1"}, Choice: "event:1"},
			{Between: []string{"event:1", "event:2"}, Choice: FocusBalance},
		},
	}
	if err := p.Normalize(); err != nil {
		t.Fatal(err)
	}
	if len(p.SportWeights) != 1 || p.SportWeights["run"] != 2 {
		t.Errorf("weights %v", p.SportWeights)
	}
	if len(p.FocusChoices) != 1 || p.FocusChoices[0].Choice != FocusBalance ||
		p.FocusChoices[0].Between[0] != "event:1" {
		t.Errorf("choices %+v: the newest answer about a pair should win", p.FocusChoices)
	}
	for _, bad := range []PlanPreferences{
		{SportWeights: map[string]int{"run": 4}},
		{SportWeights: map[string]int{"polo": 1}},
		{FocusChoices: []FocusChoice{{Between: []string{"event:1"}, Choice: "event:1"}}},
		{FocusChoices: []FocusChoice{{Between: []string{"event:1", "event:2"}, Choice: "event:3"}}},
	} {
		if err := bad.Normalize(); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}

func TestFocusShareWarnings(t *testing.T) {
	f := &WeekFocus{
		Objectives:  []FocusEntry{{Name: "Deadlift", Role: "primary"}},
		SportShares: map[string]float64{"strength": 0.6, "bike": 0.3, "swim": 0.1},
	}
	week := []PlannedSession{
		{Sport: "bike", DurationMin: 300},
		{Sport: "strength", DurationMin: 60},
		{Sport: "strength", DurationMin: 600, Status: "missed"},
	}
	w := FocusShareWarnings(week, f)
	if len(w) != 1 || !strings.Contains(w[0].Message, "strength") || !strings.Contains(w[0].Message, "Deadlift") {
		t.Errorf("warnings %+v", w)
	}
	week = append(week, PlannedSession{Sport: "strength", DurationMin: 400})
	if w := FocusShareWarnings(week, f); len(w) != 0 {
		t.Errorf("balanced week warned: %+v", w)
	}
}

func TestRedactFocusLeavesTheOriginalAlone(t *testing.T) {
	events, goals := deadliftAndHalf()
	f := FocusForWeek(BuildObjectives(events, goals, PlanPreferences{}), monday("2026-12-10"), nil)
	b := WeekBrief{Priorities: &f, SeasonOutline: []OutlineWindow{{Primary: "Deadlift 500 lb"}}}
	red := NewRedactor([]User{{ID: 1, Name: "Deadlift"}}, 1, true)
	redactFocus(red, &b)
	if b.Priorities == &f {
		t.Fatal("focus redacted in place")
	}
	if f.Objectives[0].Name != "Deadlift 500 lb" {
		t.Errorf("original changed: %q", f.Objectives[0].Name)
	}
}

// An ongoing goal with no sport can outscore a target that is still far off.
// It must not displace the lead, or the interference rules never apply.
func TestShapingGoalsDoNotDisplaceTheLead(t *testing.T) {
	events := []Event{{ID: 1, Name: "Meet", Kind: "strength", Date: "2027-09-15", Priority: "A"}}
	goals := []Goal{{ID: 7, Name: "Train 4x a week", Kind: "consistency", Priority: "A", Active: true}}
	prefs := PlanPreferences{SportWeights: map[string]int{"run": 2}}
	f := FocusForWeek(BuildObjectives(events, goals, prefs), monday("2026-12-10"), nil)
	if f.Objectives[0].Key != "event:1" || f.Objectives[len(f.Objectives)-1].Role != "shaping" {
		t.Errorf("order %+v", f.Objectives)
	}
	if len(f.Guidance) == 0 || !strings.Contains(f.Guidance[0], "Strength leads") {
		t.Errorf("guidance %v: strength-leads rule lost behind a shaping goal", f.Guidance)
	}
}

// Running moves off the legs while strength leads, but not away from a
// secondary race that is itself in its build.
func TestBuildingSecondaryKeepsItsRunning(t *testing.T) {
	events := []Event{
		{ID: 1, Name: "10k", Kind: "run", Date: "2027-01-30", Priority: "A",
			SubEvents: []SubEvent{{Discipline: "run", DistanceM: 10000}}},
		{ID: 2, Name: "Meet", Kind: "strength", Date: "2027-02-20", Priority: "A"},
		{ID: 3, Name: "Sprint", Kind: "triathlon_sprint", Date: "2027-05-30", Priority: "A"},
	}
	choice := []FocusChoice{{Between: []string{"event:1", "event:2"}, Choice: "event:2"}}
	f := FocusForWeek(BuildObjectives(events, nil, PlanPreferences{}), monday("2026-12-13"), choice)
	ten := entry(f, "event:1")
	if f.SportShares["run"] < ten.Share*0.85-0.01 {
		t.Errorf("run share %.2f, the 10k alone needs %.2f", f.SportShares["run"], ten.Share*0.85)
	}
}

// The built-in planner sizes a week already underway to the days left.
func TestStubWeekUnderwayUsesTheDaysLeft(t *testing.T) {
	b := WeekBrief{TargetHours: 7, PlanFrom: "2026-12-10", DaysRemaining: 3,
		Availability: []DayAvailability{
			{Date: "2026-12-10", Windows: []string{"06:00–09:00"}},
			{Date: "2026-12-11", Windows: []string{"06:00–09:00"}},
			{Date: "2026-12-12", Windows: []string{"06:00–09:00"}},
		},
		RecentByDisc: []map[string]any{{"discipline": "run", "weekly_minutes": 300}}}
	if h := sessionHours(StubWeek(b).Sessions); h > 3.2 {
		t.Errorf("%.1fh written into three days of a 7h week", h)
	}
}
