package internal

import (
	"slices"
	"strings"
	"testing"
)

// Every option on every menu, picked, gives a session that still adds up,
// says what was picked, and stays the same when worked out again.
func TestWhateverIsPickedFits(t *testing.T) {
	b := structureBrief()
	b.Performance = map[string]any{"strength_1rm": []map[string]any{{"lift": "Back Squat", "one_rm_lb": 300.0}}}
	b.Library = []LibraryWorkout{
		{ID: 7, Sport: "run", Title: "The quarry loop", Description: "Warm up 15 min.\n- 3 laps hard\n- Jog home", Intensity: "hard", DurationMin: 55},
		{ID: 8, Sport: "run", Title: "Too long", Description: "x", Intensity: "hard", DurationMin: 200},
		{ID: 9, Sport: "bike", Title: "Race brick", Description: "Ride, then run off the bike", Intensity: "easy", DurationMin: 60}}
	seen := 0
	for _, phase := range []string{"base", "build", "peak", "taper"} {
		b.Phase = phase
		for _, sport := range []string{"run", "bike", "swim", "ruck", "hike", "strength"} {
			for _, intensity := range []string{"easy", "moderate", "hard"} {
				for d := 20; d <= 140; d += 20 {
					for _, key := range []bool{false, true} {
						base := PlannedSession{Sport: sport, DurationMin: d, Intensity: intensity, Date: b.WeekStart, Key: key}
						purpose := sessionPurpose(base, false)
						writeTemplate(b, purpose, &base)
						menu := menuFor(b, base)
						for _, m := range menu {
							if len(m.Options) < 2 || len(m.Options) > mostOptions {
								t.Fatalf("%d options: %+v", len(m.Options), m)
							}
							for _, o := range m.Options {
								s := base
								applyPicks(b, &s, []string{o.ID, "session=nonsense"})
								writeTemplate(b, purpose, &s)
								if !hasString(strings.Split(s.Recipe, ";"), o.ID) {
									t.Fatalf("%s %d: picked %s, got %s", sport, d, o.ID, s.Recipe)
								}
								sum := 0
								for _, p := range sessionParts(b, s) {
									sum += p.Minutes
								}
								if sum != d {
									t.Fatalf("%s %d %s: %d min", sport, d, o.ID, sum)
								}
								if strings.HasPrefix(o.ID, "session=library-") {
									seen++
									if s.Title != "The quarry loop" || !strings.Contains(s.Description, "Warm up 15 min; 3 laps hard; Jog home") {
										t.Fatalf("%s\n%s", s.Title, s.Description)
									}
								}
								again := s
								writeTemplate(b, purpose, &again)
								if again.Description != s.Description || again.Title != s.Title {
									t.Fatalf("changed when worked out again:\n%s\n%s", s.Description, again.Description)
								}
							}
						}
					}
				}
			}
		}
	}
	if seen == 0 {
		t.Error("the coach's workout was never offered")
	}
}

func TestAPickOffTheMenuIsIgnored(t *testing.T) {
	b := structureBrief()
	s := PlannedSession{Sport: "strength", DurationMin: 60, Intensity: "moderate", Date: b.WeekStart}
	writeTemplate(b, purposeSupport, &s)
	was := s.Recipe
	if applyPicks(b, &s, []string{"lower=bench-press", "core=", "rubbish", ""}) || s.Recipe != was {
		t.Errorf("%s became %s", was, s.Recipe)
	}
	// A pick that stops fitting gives way to the rotation.
	run := PlannedSession{Sport: "run", DurationMin: 60, Intensity: "easy", Date: b.WeekStart, Recipe: "session=strides"}
	b.Recovery = true
	writeTemplate(b, purposeEasy, &run)
	if strings.Contains(run.Description, "strides") {
		t.Error(run.Description)
	}
}

func TestWeeksDiffer(t *testing.T) {
	b := structureBrief()
	b.Priorities.SportShares = map[string]float64{"run": 0.6, "strength": 0.4}
	b.Training = &TrainingState{Recent: map[string]bool{}}
	var last map[string]bool
	for w := range 8 {
		b.WeekStart = addDays("2026-12-13", 7*w)
		for i := range b.Availability {
			b.Availability[i].Date = addDays(b.WeekStart, i)
		}
		now := map[string]bool{}
		for _, s := range StructureWeek(b, nil, nil) {
			if s.Recipe == "" {
				continue
			}
			for _, p := range strings.Split(s.Recipe, ";") {
				if strings.HasPrefix(p, "leg=") && (now[p] || last[p]) {
					t.Errorf("week %d: %s again", w+1, p)
				}
				now[p] = true
			}
		}
		last, b.Training = now, &TrainingState{Recent: now}
	}
}

// Refilled late in the week, it knows what the week has already used. The
// sessions being replaced don't count.
func TestTheRestOfAWeekDoesNotRepeatItsEarlierMovements(t *testing.T) {
	monday := "lower=reverse-lunge;push=dumbbell-shoulder-press;pull=chest-supported-row;leg=glute-bridge;core=plank"
	lifted := func(date, recipe string) PlannedSession {
		return PlannedSession{Date: date, StartTime: "06:00", Sport: "strength", DurationMin: 55, Intensity: "easy",
			Status: "completed", Title: "Lifting", Recipe: recipe}
	}
	for week := range 12 {
		b := liftingBrief("", "run", 9, triLifting)
		shift := 7 * week
		b.WeekStart = addDays(b.WeekStart, shift)
		for i := range b.Availability {
			b.Availability[i].Date = addDays(b.WeekStart, i)
		}
		b.PlanFrom, b.DaysRemaining = addDays(b.WeekStart, 4), 3
		b.Preferences.SessionsPerWeek = map[string]FrequencyPref{"strength": {Min: 3}}
		kept := []PlannedSession{lifted(addDays(b.WeekStart, 1), monday)}
		for i, sport := range []string{"run", "bike", "swim", "run", "bike"} {
			kept = append(kept, PlannedSession{Date: addDays(b.WeekStart, 1+i/2), StartTime: "17:30", Sport: sport,
				DurationMin: 50, Intensity: "easy", Status: "completed", Title: sport})
		}
		saved := []PlannedSession{lifted(addDays(b.WeekStart, -3), "core=dead-bug"), lifted(addDays(b.WeekStart, -20), "core=bird-dog"),
			lifted(addDays(b.WeekStart, 5), "core=side-plank")}
		b.Training = &TrainingState{Recent: recentPicks(b.WeekStart, saved, kept)}
		if r := b.Training.Recent; !r["core=dead-bug"] || r["core=bird-dog"] || r["core=side-plank"] {
			t.Fatalf("recent picks: %v", r)
		}
		n := 0
		for _, s := range StructureWeek(b, kept, nil) {
			if s.Sport != "strength" {
				continue
			}
			n++
			for _, p := range strings.Split(s.Recipe, ";") {
				if slices.Contains(strings.Split(monday, ";"), p) {
					t.Errorf("week %d: %s again on %s", week+1, p, s.Date)
				}
			}
		}
		if n == 0 {
			t.Errorf("week %d: no lifting to check", week+1)
		}
	}
}

// "Squat 405" is about the back squat, and with no barbell there is another
// way to have a heavy day.
func TestTheHeavyDayCanChangeItsLift(t *testing.T) {
	b := structureBrief()
	b.Goals = []map[string]any{{"name": "Squat 405"}}
	b.Performance = map[string]any{"strength_1rm": []map[string]any{{"lift": "Deadlift", "one_rm_lb": 400.0},
		{"lift": "Back squat", "one_rm_lb": 300.0}}}
	for week := range 3 {
		b.WeekStart = addDays("2026-12-13", 7*week)
		s := PlannedSession{Sport: "strength", DurationMin: 60, Intensity: "hard", Key: true, Date: b.WeekStart}
		writeTemplate(b, purposeMain, &s)
		if s.Title != "Heavy back squat" {
			t.Errorf("week %d: %s", week, s.Title)
		}
		applyPicks(b, &s, []string{"main=goblet-squat"})
		writeTemplate(b, purposeMain, &s)
		if e := s.Blocks[0].Exercises[0]; s.Title != "Heavy goblet squat" || e.Name != "Goblet squat" || e.WeightLb != 0 || e.Reps != "6" {
			t.Errorf("%s %+v", s.Title, e)
		}
	}
}

// A trainer has no rolling ground, whether the style is picked or comes up in
// turn. The road does.
func TestNoRollingGroundIndoors(t *testing.T) {
	b := structureBrief()
	for _, venue := range []string{"", "trainer", "road"} {
		for _, key := range []bool{false, true} {
			for day := 0; day < 7; day++ {
				s := PlannedSession{Sport: "bike", DurationMin: 45, Intensity: "easy", Key: key, Venue: venue,
					Date: addDays(b.WeekStart, day)}
				purpose := sessionPurpose(s, false)
				writeTemplate(b, purpose, &s)
				if venue != "road" && strings.Contains(s.Description, "rolling ground") {
					t.Errorf("venue %q, key %v: %s", venue, key, s.Description)
				}
				picked := applyPicks(b, &s, []string{"session=rolling"})
				writeTemplate(b, purpose, &s)
				if got := strings.Contains(s.Description, "rolling ground"); got != (venue == "road") {
					t.Errorf("venue %q, key %v, picked %v: %s", venue, key, picked, s.Description)
				}
			}
		}
	}
}
