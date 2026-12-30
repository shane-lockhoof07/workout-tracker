package internal

import (
	"strings"
	"testing"
	"time"
)

// A session takes about as long as it says, by the same estimate the editor
// shows, whatever the lifting is for and whichever movements come up.
func TestAStrengthSessionFillsItsTime(t *testing.T) {
	for _, style := range []string{"", StrengthMuscle, StrengthMax} {
		for _, phase := range []string{"base", "peak"} {
			for _, effort := range []int{-1, 0, 1} {
				for week := range 5 {
					b := weekFrom(liftingBrief(style, "run", 8, triLifting), addDays("2026-12-13", 7*week))
					b.Phase, b.Training = phase, &TrainingState{Effort: effort}
					for _, heavy := range []bool{false, true} {
						for d := 25; d <= 75; d += 5 {
							s := PlannedSession{Sport: "strength", DurationMin: d, Intensity: "moderate", Date: b.WeekStart}
							if heavy {
								s.Intensity, s.Key = "hard", true
							} else if d > 65 {
								break // five rounds of everything is enough
							}
							fillRecipe(b, &s)
							parts, blocks := strengthWork(b, s)
							took := parts[0].Minutes * 60
							names := map[string]bool{}
							for _, bl := range blocks {
								took += blockSeconds(bl)
								for _, e := range bl.Exercises {
									if e.Name == "" || names[exerciseKey(e.Name)] {
										t.Fatalf("%q %d min: %q is empty or twice in %s", style, d, e.Name, s.Recipe)
									}
									names[exerciseKey(e.Name)] = true
								}
							}
							least := 0.8
							if effort < 0 {
								least = 0.7
							}
							if share := float64(took) / float64(d*60); share < least || share > 1.12 {
								t.Errorf("%q %s effort %d heavy %v: %d min of work in %d: %s", style, phase, effort, heavy, took/60, d, partsText(parts, nil))
							}
						}
					}
				}
			}
		}
	}
}

func TestAHeavyDayTrainsMoreThanItsLift(t *testing.T) {
	b := liftingBrief(StrengthMax, "bike", 7, triLifting)
	b.Phase = "base"
	s := PlannedSession{Sport: "strength", DurationMin: 45, Intensity: "hard", Key: true, Date: b.WeekStart}
	writeTemplate(b, purposeMain, &s)
	sets := 0
	for _, bl := range s.Blocks {
		sets += bl.Rounds * len(bl.Exercises)
	}
	for _, slot := range []string{"main", "second", "push", "pull", "leg", "core"} {
		if picked(s.Recipe, slot) == "" {
			t.Errorf("no %s in %s", slot, s.Recipe)
		}
	}
	if sets < 16 {
		t.Errorf("%d sets in 45 min: %s", sets, s.Description)
	}
}

// Two heavy days cannot lead with three lifts, but none goes a week without.
func TestNoTestedLiftGoesAWeekWithoutWork(t *testing.T) {
	for week := range 9 {
		b := weekFrom(liftingBrief(StrengthMax, "bike", 9, triLifting), addDays("2026-12-13", 7*week))
		done := map[string]int{}
		for _, s := range StructureWeek(b, nil, nil) {
			for _, bl := range s.Blocks {
				for _, e := range bl.Exercises {
					if e.Share > 0 {
						done[e.Name] += bl.Rounds
					}
				}
			}
		}
		for _, l := range lifts(b) {
			if done[l.name] < 3 {
				t.Errorf("week %d: %d sets of %s: %v", week, done[l.name], l.name, done)
			}
		}
	}
}

func TestTwoWorkoutsThatFeltTheSameChangeTheNext(t *testing.T) {
	log := func(day int, feel string) WorkoutLog {
		l := trained(day, "Back squat", 200, 5, 5)
		l.Feel = feel
		return l
	}
	next := LocalDate(progressDay.Add(10 * 24 * time.Hour))
	for _, c := range []struct {
		name string
		logs []WorkoutLog
		want int
	}{
		{"one", []WorkoutLog{log(0, "too_easy")}, 0},
		{"two easy, one unrated between", []WorkoutLog{log(0, "too_easy"), log(1, ""), log(2, "too_easy")}, 1},
		{"two hard", []WorkoutLog{log(0, "too_hard"), log(2, "too_hard")}, -1},
		{"right since", []WorkoutLog{log(0, "too_easy"), log(1, "too_easy"), log(2, "about_right")}, 0},
		{"long ago", []WorkoutLog{log(-60, "too_easy"), log(-58, "too_easy")}, 0},
	} {
		if got := liftingEffort(c.logs, next); got != c.want {
			t.Errorf("%s: %d, want %d", c.name, got, c.want)
		}
	}
	sets := func(effort int, recovery bool) (int, string) {
		b := liftingBrief(StrengthMax, "run", 8, triLifting)
		b.Phase, b.Recovery, b.Training = "base", recovery, &TrainingState{Effort: effort}
		s := PlannedSession{Sport: "strength", DurationMin: 60, Intensity: "hard", Key: true, Date: b.WeekStart}
		writeTemplate(b, purposeMain, &s)
		full := PlannedSession{Sport: "strength", DurationMin: 45, Intensity: "moderate", Date: b.WeekStart}
		writeTemplate(b, purposeSupport, &full)
		return s.Blocks[0].Rounds, full.Blocks[0].Note
	}
	for effort, want := range map[int]string{-1: "3 Stop 4", 0: "4 Stop 3", 1: "5 Stop 2"} {
		n, note := sets(effort, false)
		if got := string(rune('0'+n)) + " " + note; !strings.HasPrefix(got, want) {
			t.Errorf("effort %d: %s", effort, got)
		}
	}
	// More work after too easy, and less after too hard: a set added to the
	// lift must not cost the rest, nor one dropped be made up for.
	for d := 25; d <= 75; d += 5 {
		count := func(effort int) (n int) {
			b := liftingBrief(StrengthMax, "run", 8, triLifting)
			b.Phase, b.Training = "base", &TrainingState{Effort: effort}
			s := PlannedSession{Sport: "strength", DurationMin: d, Intensity: "hard", Key: true, Date: b.WeekStart}
			writeTemplate(b, purposeMain, &s)
			for _, bl := range s.Blocks {
				n += blockSeconds(bl)
			}
			return n
		}
		if hard, usual, easy := count(-1), count(0), count(1); hard >= usual || easy < usual {
			t.Errorf("%d min: %d s of work after too hard, %d usually, %d after too easy", d, hard, usual, easy)
		}
	}
	if n, _ := sets(1, true); n != 3 {
		t.Errorf("a recovery week got %d sets", n)
	}
}

func TestSetsAreTimedByRepsHoldsAndSides(t *testing.T) {
	for reps, want := range map[string]int{"8": 24, "8 ea": 48, "8-10": 24, "40s": 40, "30s ea": 60, "AMRAP": 24, "40 yd": 120, "": 24, "200": 24, "12 each side": 72} {
		if got := setSeconds(reps); got != want {
			t.Errorf("%q: %d s, want %d", reps, got, want)
		}
	}
}

// A name in two lists could come up twice in one session.
func TestNoMovementIsInTwoLists(t *testing.T) {
	seen, n := map[string]bool{}, 0
	for _, list := range [][]move{lowerMoves, pushMoves, pullMoves, legExtras, coreMoves, armMoves, hingeMoves} {
		for _, m := range list {
			if k := exerciseKey(m.name); seen[k] {
				t.Errorf("%s twice", m.name)
			} else {
				seen[k] = true
			}
			n++
		}
	}
	for k := range kit {
		if !seen[k] && k != "back squat" && k != "deadlift" && k != "bench press" {
			t.Errorf("kit names %q, which is on no list", k)
		}
	}
	t.Logf("%d movements", n)
}
