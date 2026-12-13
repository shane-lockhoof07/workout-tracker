package internal

import (
	"regexp"
	"strconv"
	"strings"
	"testing"
)

var repeatRe = regexp.MustCompile(`(\d+) × (\d+) min .*?(?:, (\d+) min easy|$)`)

// Whatever the sport, length and week, the repeats and their recoveries are
// exactly the main set, and the parts are exactly the session.
func TestSetsAlwaysFitTheirTime(t *testing.T) {
	b := structureBrief()
	for week := 0; week < 12; week++ {
		b.WeekStart = addDays("2026-12-13", 7*week)
		for _, sport := range []string{"run", "bike", "swim", "ruck", "hike", "strength"} {
			for _, intensity := range []string{"easy", "moderate", "hard"} {
				for d := 20; d <= 180; d += 5 {
					s := PlannedSession{Sport: sport, DurationMin: d, Intensity: intensity, Date: b.WeekStart}
					if sport == "strength" {
						s.Key = intensity == "hard"
					}
					sum := 0
					for _, p := range sessionParts(b, s) {
						sum += p.Minutes
						if p.Set == "" || p.Minutes <= 0 {
							t.Fatalf("%s %s %d: empty part %+v", sport, intensity, d, p)
						}
						if m := repeatRe.FindStringSubmatch(p.Set); m != nil {
							n, _ := strconv.Atoi(m[1])
							w, _ := strconv.Atoi(m[2])
							r, _ := strconv.Atoi(m[3])
							if n*(w+r) != p.Minutes {
								t.Fatalf("%s %s %d: %q in %d min", sport, intensity, d, p.Set, p.Minutes)
							}
						}
					}
					if sum != d {
						t.Fatalf("%s %s %d: parts add up to %d", sport, intensity, d, sum)
					}
				}
			}
		}
	}
}

func TestSetsUseTheAthletesOwnNumbers(t *testing.T) {
	b := structureBrief()
	b.Goals = []map[string]any{{"name": "Deadlift 405 lb"}}
	b.Performance = map[string]any{
		"run":          map[string]any{"zones": map[string]string{"easy": "8:34–9:25 /mi", "threshold": "7:04–7:17 /mi"}},
		"strength_1rm": []map[string]any{{"lift": "Back Squat", "one_rm_lb": 350.0}, {"lift": "Deadlift", "one_rm_lb": 380.0}},
	}
	easy := PlannedSession{Sport: "run", DurationMin: 50, Intensity: "easy"}
	writeTemplate(b, purposeEasy, &easy)
	if !strings.Contains(easy.Description, "8:34–9:25 /mi") {
		t.Errorf("easy pace missing: %s", easy.Description)
	}
	heavy := PlannedSession{Sport: "strength", DurationMin: 60, Intensity: "hard", Key: true, Date: b.WeekStart}
	writeTemplate(b, purposeMain, &heavy)
	// 80% of the tested 380, never of the 405 goal.
	if !strings.Contains(heavy.Description, "Deadlift, 5 sets of 3 at 305 lb") || heavy.Title != "Heavy deadlift" {
		t.Errorf("%s: %s", heavy.Title, heavy.Description)
	}
}

// The sets saved for the workout screen are the ones the description words,
// at weights worked out from the tested maxes, on support days too.
func TestStrengthIsSavedAsSets(t *testing.T) {
	b := structureBrief()
	b.Performance = map[string]any{"strength_1rm": []map[string]any{
		{"lift": "Back Squat", "one_rm_lb": 300.0}, {"lift": "Bench Press", "one_rm_lb": 200.0}, {"lift": "Pull-up", "one_rm_lb": 45.0}}}
	b.Phase = string(PhaseBase)
	b.Goals = []map[string]any{{"name": "Back squat 350"}}
	heavy := PlannedSession{Sport: "strength", DurationMin: 60, Intensity: "hard", Key: true, Date: b.WeekStart}
	writeTemplate(b, purposeMain, &heavy)
	if len(heavy.Blocks) < 2 || heavy.Blocks[0].Rounds != 4 || heavy.Blocks[0].Exercises[0].Name != "Back Squat" ||
		heavy.Blocks[0].Exercises[0].Reps != "5" || heavy.Blocks[0].Exercises[0].WeightLb != 225 { // 75% of 300
		t.Fatalf("%+v", heavy.Blocks)
	}
	light := PlannedSession{Sport: "strength", DurationMin: 45, Intensity: "moderate", Date: b.WeekStart}
	writeTemplate(b, purposeSupport, &light)
	ex := light.Blocks[0].Exercises
	if len(ex) != 3 || ex[0].Name != "Back Squat" || ex[0].WeightLb != 165 || ex[1].Name != "Bench Press" || ex[1].WeightLb != 120 {
		t.Fatalf("%+v", ex)
	}
	if ex[2].WeightLb != 0 || ex[2].Name == "Pull-up" && ex[2].Note != "" {
		t.Errorf("a pull-up has no percentage: %+v", ex[2])
	}
	for _, s := range []PlannedSession{heavy, light} {
		for _, bl := range s.Blocks {
			for _, e := range bl.Exercises {
				if e.WeightLb > 0 && !strings.Contains(s.Description, strconv.Itoa(int(e.WeightLb))+" lb") {
					t.Errorf("%s at %v is not in the text: %s", e.Name, e.WeightLb, s.Description)
				}
			}
		}
	}
	run := PlannedSession{Sport: "run", DurationMin: 45, Intensity: "easy", Blocks: light.Blocks}
	writeTemplate(b, purposeEasy, &run)
	if run.Blocks != nil {
		t.Error("a run kept a lifting session's sets")
	}
}

func TestTheWriterCannotChangeANumber(t *testing.T) {
	b := structureBrief()
	s := PlannedSession{Sport: "run", DurationMin: 60, Intensity: "hard", Key: true, Date: b.WeekStart}
	writeTemplate(b, purposeQuality, &s)
	title, set := s.Title, sessionParts(b, s)[1].Set
	if !applyWritten(b, &s, WrittenSession{Title: "6 × 8 min at 6:45", Parts: []string{
		"Build up gently at 170 spm", "Do 6 x 8 minutes flat out", "Jog home"}}) {
		t.Fatal("refused")
	}
	if s.Title != title || strings.Contains(s.Description, "flat out") {
		t.Errorf("invented numbers got through: %s\n%s", s.Title, s.Description)
	}
	for _, want := range []string{set, "170 spm", "Jog home"} {
		if !strings.Contains(s.Description, want) {
			t.Errorf("lost %q: %s", want, s.Description)
		}
	}
}

func triBrief() WeekBrief {
	b := structureBrief()
	b.Priorities.Objectives[0].main, b.Priorities.Objectives[0].Sports = "bike", []string{"bike", "run", "swim"}
	b.Priorities.SportShares = map[string]float64{"bike": 0.5, "run": 0.3, "swim": 0.2}
	b.UpcomingEvents = []map[string]any{{"name": "Lake 70.3", "kind": "triathlon_70.3", "date": "2027-03-01"}}
	return b
}

func TestTriathletesGetABrickInTheBuild(t *testing.T) {
	count := func(b WeekBrief) (n int, brick PlannedSession) {
		for _, s := range StructureWeek(b, nil, nil) {
			if isBrick(s) {
				n, brick = n+1, s
			}
		}
		return
	}
	b := triBrief()
	n, brick := count(b)
	if n != 1 || !strings.Contains(brick.Description, "run off the bike") {
		t.Fatalf("%d bricks, %+v", n, brick)
	}
	if h := sessionHours(StructureWeek(b, nil, nil)); h < 6.4 || h > 7.6 {
		t.Errorf("hours = %.1f, want about 7", h)
	}
	rec := b
	rec.Recovery = true
	if n, _ := count(rec); n != 0 {
		t.Error("a brick in a recovery week")
	}
	if n, _ := count(structureBrief()); n != 0 {
		t.Error("a brick for a runner")
	}

	// Made longer, it is still a brick; with a sore calf, it is a ride.
	week := StructureWeek(b, nil, nil)
	find := func(a WeekAdjust) (out []PlannedSession) {
		for _, s := range ApplyAdjust(b, week, a, nil, nil).Sessions {
			if isBrick(s) {
				out = append(out, s)
			}
		}
		return
	}
	if got := find(WeekAdjust{Volume: "more"}); len(got) != 1 || got[0].DurationMin <= brick.DurationMin {
		t.Errorf("a bigger week lost the brick: %+v", got)
	}
	if got := find(WeekAdjust{AvoidSports: []string{"run"}}); len(got) != 0 {
		t.Errorf("still running off the bike: %+v", got)
	}
}
