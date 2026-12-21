package internal

import (
	"testing"
	"time"
)

// What went wrong in production: a block built the week of a 70.3 read the
// taper as the athlete's volume, opened in base at six hours, and revisions
// then cut the next weeks further for the missed sessions of the rest after
// the race. Two weeks after a six-hour race the plan held a 20-minute spin.

var laQuinta = Event{ID: 1, Name: "La Quinta 70.3", Kind: "triathlon_70.3", Date: "2026-12-06", Priority: "A"}

// postRaceActivities is nine hours of swim, bike and run a week through
// October and early November, a lost week, a two-week taper, the race, and
// walking since.
func postRaceActivities() []Activity {
	var acts []Activity
	id := 0
	add := func(day time.Time, sport string, mins int) {
		id++
		acts = append(acts, Activity{ID: id, Sport: sport, DurationS: mins * 60,
			StartTime: time.Date(day.Year(), day.Month(), day.Day(), 12, 0, 0, 0, time.Local)})
	}
	for ws := time.Date(2026, 10, 11, 0, 0, 0, 0, time.Local); ws.Before(time.Date(2026, 11, 22, 0, 0, 0, 0, time.Local)); ws = ws.AddDate(0, 0, 7) {
		if ws.Day() == 1 && ws.Month() == 11 {
			continue // the hunt
		}
		add(ws.AddDate(0, 0, 1), "bike", 300)
		add(ws.AddDate(0, 0, 2), "run", 180)
		add(ws.AddDate(0, 0, 3), "swim", 60)
	}
	for _, ws := range []int{22, 29} { // taper
		add(time.Date(2026, 11, ws+1, 0, 0, 0, 0, time.Local), "bike", 150)
		add(time.Date(2026, 11, ws+2, 0, 0, 0, 0, time.Local), "run", 60)
	}
	add(time.Date(2026, 12, 6, 0, 0, 0, 0, time.Local), "other", 363)
	for d := 7; d < 20; d++ {
		add(time.Date(2026, 12, d, 0, 0, 0, 0, time.Local), "hike", 45)
	}
	return acts
}

func TestReferenceAfterARaceIsTheTrainingBeforeItsTaper(t *testing.T) {
	acts := postRaceActivities()
	sbr := []string{"swim", "bike", "run"}
	ws := time.Date(2026, 12, 20, 0, 0, 0, 0, time.Local)

	recent := RecentDisciplineHours(acts, sbr, ws, 4)
	ref, race := ReferenceHours(acts, sbr, []Event{laQuinta}, ws, false)
	if race == nil || race.ID != laQuinta.ID {
		t.Fatalf("the race two weeks ago was not found")
	}
	// Nine hours before the taper, the lost week ignored, resumed at 85%.
	if want := round1(9 * reopenShare); ref != want {
		t.Errorf("reference = %.1f, want %.1f (recent four weeks: %.1f)", ref, want, recent)
	}
	if ref <= recent {
		t.Errorf("reference %.1f should be above the post-race trough %.1f", ref, recent)
	}
}

func TestReferenceIsRecentVolumeAwayFromARace(t *testing.T) {
	acts := postRaceActivities()
	sbr := []string{"swim", "bike", "run"}
	for _, ws := range []time.Time{
		time.Date(2026, 11, 29, 0, 0, 0, 0, time.Local), // before it
		time.Date(2027, 1, 24, 0, 0, 0, 0, time.Local),  // seven weeks after
	} {
		ref, race := ReferenceHours(acts, sbr, []Event{laQuinta}, ws, false)
		if race != nil || ref != RecentDisciplineHours(acts, sbr, ws, 4) {
			t.Errorf("%s: reference %.1f from %v, want the plain four-week average",
				ws.Format("2006-01-02"), ref, race)
		}
	}
	// A C race has no taper behind it to read through.
	c := laQuinta
	c.Priority = "C"
	if _, race := ReferenceHours(acts, sbr, []Event{c}, time.Date(2026, 12, 20, 0, 0, 0, 0, time.Local), false); race != nil {
		t.Error("a C race should not move the reference")
	}
}

func TestBlockAfterARaceOwesOnlyTheRecoveryLeft(t *testing.T) {
	leg := blockLeg{Key: "event:2", Name: "100k", Date: "2027-07-17", Taper: 1, Event: true}
	for _, tc := range []struct {
		start   time.Time
		recover int
	}{
		{time.Date(2026, 12, 6, 0, 0, 0, 0, time.Local), 2},  // race week: it and the next
		{time.Date(2026, 12, 20, 0, 0, 0, 0, time.Local), 0}, // both behind
	} {
		p := blockPlan{Start: tc.start, Legs: []blockLeg{leg}, StartingHours: 7.7, PeakHours: 13,
			Recover: tc.recover, RecoverFrom: "La Quinta 70.3", RecoverPeak: 9}
		weeks := layoutBlock(p, 26)
		easy := 0
		for _, w := range weeks {
			if w.Phase == PhaseRecovery {
				easy++
			}
		}
		if easy != tc.recover {
			t.Errorf("from %s: %d recovery weeks, want %d", tc.start.Format("2006-01-02"), easy, tc.recover)
		}
		first := weeks[tc.recover]
		if first.Hours != 7.7 {
			t.Errorf("from %s: training resumes at %.1fh, want 7.7", tc.start.Format("2006-01-02"), first.Hours)
		}
	}
}

func TestRevisionFloorHoldsThroughTheRestAfterARace(t *testing.T) {
	acts := postRaceActivities()
	sbr := []string{"swim", "bike", "run"}
	ws := time.Date(2026, 12, 20, 0, 0, 0, 0, time.Local)
	ref, race := ReferenceHours(acts, sbr, []Event{laQuinta}, ws, false)

	b := &TrainingBlock{Weeks: []BlockWeek{{WeekStart: "2026-12-27", Phase: PhaseBase, Hours: 7.8}}}
	cut := 4.5
	rev := &PlanRevision{Revisions: []WeekRevision{{WeekStart: "2026-12-27", Hours: &cut}}}
	FloorRevisionToRecentVolume(rev, b, ref)
	if got := *rev.Revisions[0].Hours; got < round1(ref*recentVolumeFloorShare) {
		t.Errorf("a cut to %.1fh after the race should be held near %.1fh, got %.1f", cut, ref, got)
	}
	if postRaceNote(race) == "" {
		t.Error("the revision should be told the recent weeks follow a race")
	}
}

// A trained athlete's light week is fewer sessions of a useful length, not
// half-hour pieces.
func TestLightWeekForATrainedAthleteKeepsSessionsUseful(t *testing.T) {
	b := structureBrief()
	b.TargetHours = 4
	b.Priorities.SportShares = map[string]float64{"run": 0.5, "bike": 0.35, "swim": 0.15}
	for _, s := range StructureWeek(b, nil, nil) {
		if s.DurationMin < usefulMinutes(s.Sport) {
			t.Errorf("%s of %d min is shorter than %d", s.Sport, s.DurationMin, usefulMinutes(s.Sport))
		}
	}
	// A beginner still gets frequency first.
	b.Experience = "new"
	n := 0
	for _, s := range StructureWeek(b, nil, nil) {
		if s.Sport == "bike" {
			n++
		}
	}
	if n < 2 {
		t.Errorf("a beginner's 84 bike minutes should be split, got %d session(s)", n)
	}
}

// A block toward a run still counts the swimming and riding the athlete's
// other A and B races call for, in full; past and C events add nothing.
func TestVolumeCountsTheSeasonsDisciplines(t *testing.T) {
	events := []Event{
		{ID: 1, Name: "100k", Kind: "run", Date: "2027-07-17", Priority: "A",
			SubEvents: []SubEvent{{Discipline: "run"}}},
		{ID: 2, Name: "Olympic", Kind: "triathlon_olympic", Date: "2027-03-13", Priority: "B",
			SubEvents: []SubEvent{{Discipline: "swim"}, {Discipline: "bike"}, {Discipline: "run"}}},
		{ID: 3, Name: "Old ruck", Kind: "hunt", Date: "2026-10-01", Priority: "A",
			SubEvents: []SubEvent{{Discipline: "ruck"}}},
		{ID: 4, Name: "Fun row", Kind: "other", Date: "2027-02-01", Priority: "C",
			SubEvents: []SubEvent{{Discipline: "row"}}},
	}
	got := map[string]bool{}
	for _, d := range volumeDisciplines([]string{"event:1"}, events, nil, "2026-12-20") {
		got[d] = true
	}
	if !got["run"] || !got["swim"] || !got["bike"] || got["ruck"] || got["row"] || len(got) != 3 {
		t.Errorf("disciplines = %v, want run, swim and bike", got)
	}
}

// After a race the block climbs back to the athlete's usual week at the full
// ramp, then builds evenly to the peak, and the validator has nothing to say.
func TestBlockAfterARaceClimbsBackFastThenBuilds(t *testing.T) {
	leg := blockLeg{Key: "event:2", Name: "100k", Date: "2027-07-17", Taper: 1, Event: true}
	p := blockPlan{Start: time.Date(2026, 12, 20, 0, 0, 0, 0, time.Local), Legs: []blockLeg{leg},
		StartingHours: 7.4, PeakHours: 13, RecoverFrom: "La Quinta 70.3", RecoverPeak: 8.7, Normal: 10}
	b, err := seasonBlock(User{TypicalWeeklyHours: 10}, p, p.Start)
	if err != nil {
		t.Fatal(err)
	}
	reached := ""
	last := 0.0
	for _, w := range b.Weeks {
		if w.Recovery {
			continue
		}
		if last > 0 && w.Hours > last*(1+MaxWeeklyRampPct/100)+0.1001 {
			t.Errorf("%s: %.1f -> %.1f is past the ramp", w.WeekStart, last, w.Hours)
		}
		if reached == "" && w.Hours >= 10 {
			reached = w.WeekStart
		}
		last = w.Hours
	}
	if reached == "" || reached > "2027-01-31" {
		t.Errorf("back to the usual 10 h week on %q, want by the end of January", reached)
	}
	ev := &Event{ID: 2, Name: "100k", Kind: "run", Date: "2027-07-17"}
	if ws := ValidateBlock(b, ev, User{TypicalWeeklyHours: 10}); len(ws) != 0 {
		t.Errorf("warnings: %+v", ws)
	}
}
