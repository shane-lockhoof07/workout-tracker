package internal

import (
	"slices"
	"strings"
	"testing"
	"time"
)

var progressDay = time.Date(2026, 11, 1, 18, 0, 0, 0, time.Local)

// trained is a finished log of one exercise, day days in: sets planned at
// reps × lb, each done for the reps given. 0 is a set not done.
func trained(day int, name string, lb float64, reps int, did ...int) WorkoutLog {
	at := progressDay.AddDate(0, 0, day)
	end := at.Add(time.Hour)
	e := LogExercise{Name: name}
	for _, n := range did {
		e.Sets = append(e.Sets, LogSet{Planned: true, Done: n > 0, Reps: n, WeightKg: PoundsToKg(lb),
			TargetReps: reps, TargetKg: PoundsToKg(lb)})
	}
	return WorkoutLog{ID: name + at.Format("0102"), StartedAt: at, FinishedAt: &end, Exercises: []LogExercise{e}}
}

func TestLoggedSetsMoveTheWorkingMax(t *testing.T) {
	was := LocalDate(progressDay.AddDate(0, 0, -10))
	for _, c := range []struct {
		name string
		logs []WorkoutLog
		want float64
		note string
	}{
		{"untouched", nil, 300, ""},
		{"every rep", []WorkoutLog{trained(0, "Back squats", 225, 5, 5, 5, 5)}, 307.5, "up"},
		{"one miss holds", []WorkoutLog{trained(0, "Back squat", 225, 5, 5, 5, 3)}, 300, "held"},
		{"two misses drop", []WorkoutLog{trained(0, "Back squat", 225, 5, 5, 3), trained(3, "Back squat", 225, 5, 4, 3)}, 285, "backed off"},
		{"a good day between", []WorkoutLog{trained(0, "Back squat", 225, 5, 3), trained(3, "Back squat", 225, 5, 5), trained(6, "Back squat", 230, 5, 3)}, 307.5, "held"},
		{"light work says nothing", []WorkoutLog{trained(0, "Back squat", 165, 8, 8, 8)}, 300, ""},
		{"stopped early says nothing", []WorkoutLog{trained(0, "Back squat", 225, 5, 5, 5, 0, 0)}, 300, ""},
		{"before the test", []WorkoutLog{trained(-20, "Back squat", 225, 5, 5, 5)}, 300, ""},
		{"another lift", []WorkoutLog{trained(0, "Front squat", 225, 5, 5, 5)}, 300, ""},
	} {
		st := workingMax("Back squat", 300, was, finishedLogs(c.logs))
		if st.Working < c.want-0.1 || st.Working > c.want+0.1 || !strings.HasPrefix(st.Note, c.note) || (c.note == "") != (st.Note == "") {
			t.Errorf("%s: %.1f %q, want %.1f %q", c.name, st.Working, st.Note, c.want, c.note)
		}
	}
	var many []WorkoutLog
	for i := range 30 {
		many = append(many, trained(i, "Back squat", 300, 5, 5, 5))
	}
	if st := workingMax("Back squat", 300, was, many); st.Working > 300*mostProgress+0.1 {
		t.Errorf("ran away to %.0f", st.Working)
	}
}

func TestAnUntestedExerciseGoesUpAfterTwoGoodSessions(t *testing.T) {
	logs := []WorkoutLog{trained(0, "Goblet squat", 50, 8, 8, 8)}
	if m := nextMoves(logs, nil, "imperial")["goblet squat"]; m.Note != "" || round1(KgToPounds(m.WeightKg)) != 50 {
		t.Errorf("after one: %+v", m)
	}
	logs = append(logs, trained(3, "Goblet squats", 50, 8, 8, 9))
	if m := nextMoves(logs, nil, "imperial")["goblet squat"]; m.Note == "" || round1(KgToPounds(m.WeightKg)) != 55 {
		t.Errorf("after two: %+v", m)
	}
	logs = append(logs, trained(6, "Goblet squat", 55, 8, 8, 6))
	if m := nextMoves(logs, nil, "imperial")["goblet squat"]; m.Note != "" || round1(KgToPounds(m.WeightKg)) != 55 {
		t.Errorf("after a miss: %+v", m)
	}
}

func TestABetterSetSuggestsAMax(t *testing.T) {
	now := progressDay.AddDate(0, 0, 7)
	lifts := map[string]LiftState{"back squat": {Name: "Back Squat", Tested: 250, Working: 250}}
	on := map[string]string{"back squat": LocalDate(progressDay.AddDate(0, 0, -5))}
	logs := []WorkoutLog{trained(0, "Back squat", 225, 5, 5, 8), trained(1, "Bench press", 150, 5, 5),
		trained(2, "Goblet squat", 80, 8, 8), trained(3, "Deadlift", 100, 5, 20)}
	got := maxSuggestions(logs, lifts, on, now)
	if len(got) != 2 || got[0].Lift != "Back Squat" || got[0].Reps != 8 || got[0].MaxLb != 282.5 || got[0].WasLb != 250 ||
		got[1].Lift != "Bench press" {
		t.Fatalf("%+v", got)
	}
	logs[0].MaxDismissed = []string{"back squat"}
	if got = maxSuggestions(logs, lifts, on, now); len(got) != 1 {
		t.Errorf("asked again: %+v", got)
	}
	if got = maxSuggestions(logs, lifts, on, now.AddDate(0, 2, 0)); len(got) != 0 {
		t.Errorf("still asking months later: %+v", got)
	}
}

func swappedLog(day int, from, to string) WorkoutLog {
	l := trained(day, to, 40, 8, 8, 8)
	l.Exercises[0].SwappedFrom = from
	return l
}

func TestSwapsAreLearned(t *testing.T) {
	logs := []WorkoutLog{swappedLog(0, "Goblet squat", "Leg press")}
	if got := learnSwaps(logs); len(got) != 0 {
		t.Errorf("learned from one: %v", got)
	}
	logs = append(logs, swappedLog(4, "Goblet squats", "Leg press"))
	if got := learnSwaps(logs); got["goblet squat"].To != "Leg press" {
		t.Errorf("not learned: %v", got)
	}
	if got := learnSwaps(append(slices.Clone(logs), trained(8, "Goblet squat", 50, 8, 8))); len(got) != 0 {
		t.Errorf("kept after doing it as planned: %v", got)
	}

	b := structureBrief()
	b.Training = &TrainingState{Swaps: learnSwaps(logs)}
	for week := range 12 {
		b.WeekStart = addDays("2026-12-13", 7*week)
		s := PlannedSession{Sport: "strength", DurationMin: 60, Intensity: "moderate", Date: b.WeekStart}
		writeTemplate(b, purposeSupport, &s)
		if strings.Contains(strings.ToLower(s.Description+s.Recipe), "goblet") {
			t.Fatalf("still prescribed: %s", s.Description)
		}
		for _, m := range menuFor(b, s) {
			for _, o := range m.Options {
				if strings.Contains(o.ID, "goblet") {
					t.Fatalf("still offered: %+v", m)
				}
			}
		}
	}

	// A tested lift too, even with none to take its place but by feel.
	b = structureBrief()
	b.Performance = map[string]any{"strength_1rm": []map[string]any{{"lift": "Back Squat", "one_rm_lb": 300.0}}}
	b.Training = &TrainingState{Swaps: map[string]LearnedSwap{"back squat": {"Back Squat", "Front squat"}}}
	s := PlannedSession{Sport: "strength", DurationMin: 60, Intensity: "hard", Key: true, Date: b.WeekStart}
	writeTemplate(b, purposeMain, &s)
	if s.Title != "Heavy front squat" || s.Blocks[0].Exercises[0].Name != "Front squat" || s.Blocks[0].Exercises[0].WeightLb != 0 ||
		strings.Contains(s.Description, "Back") {
		t.Errorf("%s: %s", s.Title, s.Description)
	}
}

func TestTheMainLiftClimbsThroughAPhase(t *testing.T) {
	b := structureBrief()
	b.Performance = map[string]any{"strength_1rm": []map[string]any{{"lift": "Back Squat", "one_rm_lb": 300.0}}}
	weight := func(week int, st LiftState) float64 {
		b.Training = &TrainingState{PhaseWeek: week, Lifts: map[string]LiftState{"back squat": st}}
		s := PlannedSession{Sport: "strength", DurationMin: 60, Intensity: "hard", Key: true, Date: b.WeekStart}
		writeTemplate(b, purposeMain, &s)
		return s.Blocks[0].Exercises[0].WeightLb
	}
	fresh := LiftState{Name: "Back Squat", Tested: 300, Working: 300}
	if a, c, d := weight(1, fresh), weight(2, fresh), weight(9, fresh); a != 240 || c != 245 || d != 250 {
		t.Errorf("%v %v %v", a, c, d)
	}
	logged := LiftState{Name: "Back Squat", Tested: 300, Working: 315, Note: "up, as you made every rep last time"}
	if w := weight(3, logged); w != 250 { // 80% of 315: the logs, and not the calendar as well
		t.Errorf("logged: %v", w)
	}
	b.Recovery = true
	if w := weight(3, fresh); w != 195 {
		t.Errorf("recovery: %v", w)
	}
}
