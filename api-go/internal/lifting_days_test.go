package internal

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// liftingBrief is a week led by an endurance race, for an athlete with three
// tested lifts.
func liftingBrief(style, lead string, hours float64, shares map[string]float64) WeekBrief {
	b := structureBrief()
	b.TargetHours = hours
	b.Priorities = &WeekFocus{SportShares: shares, Objectives: []FocusEntry{
		{Name: "Race", Role: "primary", Phase: ObjBuild, Sports: sortedKeys(shares), main: lead}}}
	b.Preferences = &PlanPreferences{StrengthStyle: style}
	b.Performance = map[string]any{"strength_1rm": []map[string]any{{"lift": "Back squat", "one_rm_lb": 300.0},
		{"lift": "Bench press", "one_rm_lb": 200.0}, {"lift": "Deadlift", "one_rm_lb": 400.0}}}
	return b
}

func weekFrom(b WeekBrief, start string) WeekBrief {
	b.WeekStart = start
	b.Availability = slices.Clone(b.Availability)
	for i := range b.Availability {
		b.Availability[i].Date = addDays(start, i)
	}
	return b
}

var (
	triLifting   = map[string]float64{"swim": 0.15, "bike": 0.29, "run": 0.36, "strength": 0.2}
	ultraLifting = map[string]float64{"swim": 0.02, "bike": 0.06, "run": 0.74, "strength": 0.18}
)

func heavySessions(week []PlannedSession) (heavy []PlannedSession, strength int) {
	for _, s := range week {
		if s.Sport == "strength" {
			strength++
			if s.Key && s.TestKind == "" {
				heavy = append(heavy, s)
			}
		}
	}
	return heavy, strength
}

func weekMinutes(week []PlannedSession) (total, key int) {
	for _, s := range week {
		total += s.DurationMin
		if s.Key && isEndurance(s) {
			key += s.DurationMin
		}
	}
	return total, key
}

func TestLiftingForAMaxHasTwoHeavyDaysPaidForByEasyTime(t *testing.T) {
	for name, c := range map[string]struct {
		lead   string
		hours  float64
		shares map[string]float64
		min    int
	}{
		"triathlon":                {"bike", 9, triLifting, 0},
		"light triathlon week":     {"bike", 7, triLifting, 0},
		"triathlon, three lifting": {"run", 8, triLifting, 3},
		"ultra":                    {"run", 11, ultraLifting, 3},
		"light ultra week":         {"run", 6, ultraLifting, 0},
	} {
		usual, maxed := liftingBrief("", c.lead, c.hours, c.shares), liftingBrief(StrengthMax, c.lead, c.hours, c.shares)
		if c.min > 0 {
			f := map[string]FrequencyPref{"strength": {Min: c.min}}
			usual.Preferences.SessionsPerWeek, maxed.Preferences.SessionsPerWeek = f, f
		}
		before, after := StructureWeek(usual, nil, nil), StructureWeek(maxed, nil, nil)
		heavy, n := heavySessions(after)
		if len(heavy) != 2 || n < c.min {
			t.Fatalf("%s: %d heavy of %d strength sessions", name, len(heavy), n)
		}
		for _, s := range heavy {
			if s.DurationMin < heavyMinutes || s.Intensity != "hard" || s.Blocks[0].Rounds < 4 {
				t.Errorf("%s: %s is %d min, %s, %d sets", name, s.Title, s.DurationMin, s.Intensity, s.Blocks[0].Rounds)
			}
		}
		if daysBetween(heavy[0].Date, heavy[1].Date) < 2 {
			t.Errorf("%s: heavy on %s and %s", name, heavy[0].Date, heavy[1].Date)
		}
		t0, k0 := weekMinutes(before)
		t1, k1 := weekMinutes(after)
		if t1 < t0-10 || t1 > t0+10 {
			t.Errorf("%s: %d minutes became %d", name, t0, t1)
		}
		if k0 != k1 {
			t.Errorf("%s: key endurance went from %d to %d minutes", name, k0, k1)
		}
		if _, ws := EvaluateWeek(after, RuleContext{}); len(ws) > 0 {
			t.Errorf("%s: rule warnings %+v", name, ws)
		}
	}
}

// Everyone else keeps the rule there was: one heavy day, from 100 minutes.
func TestOtherLiftingStylesKeepOneHeavyDay(t *testing.T) {
	for _, style := range []string{"", StrengthMuscle} {
		for hours, want := range map[float64]int{7: 0, 9: 1} {
			week := StructureWeek(liftingBrief(style, "bike", hours, triLifting), nil, nil)
			if heavy, _ := heavySessions(week); len(heavy) != want {
				t.Errorf("%q at %g hours: %d heavy days, want %d", style, hours, len(heavy), want)
			}
		}
	}
}

func TestTheTestedLiftsTakeTurnsBeingHeavy(t *testing.T) {
	b := liftingBrief(StrengthMax, "bike", 9, triLifting)
	count := map[string]int{}
	for w := range 6 {
		heavy, _ := heavySessions(StructureWeek(weekFrom(b, addDays("2027-01-03", 7*w)), nil, nil))
		if len(heavy) != 2 || heavy[0].Title == heavy[1].Title {
			t.Fatalf("week %d: %+v", w+1, heavy)
		}
		for _, s := range heavy {
			count[s.Blocks[0].Exercises[0].Name]++
		}
	}
	for _, l := range []string{"Back squat", "Bench press", "Deadlift"} {
		if count[l] != 4 {
			t.Errorf("%s was heavy %d times in six weeks, want 4 (%v)", l, count[l], count)
		}
	}

	b.Goals = []map[string]any{{"name": "Deadlift 500"}}
	others := map[string]bool{}
	for w := range 4 {
		heavy, _ := heavySessions(StructureWeek(weekFrom(b, addDays("2027-01-03", 7*w)), nil, nil))
		if heavy[0].Title != "Heavy deadlift" {
			t.Errorf("week %d: the goal's lift gave way to %s", w+1, heavy[0].Title)
		}
		others[heavy[1].Title] = true
	}
	if len(others) != 2 {
		t.Errorf("beside the goal's lift there was only %v", others)
	}
}

func TestLightTestAndRaceWeeksGetNoExtraHeavyDays(t *testing.T) {
	for name, set := range map[string]func(*WeekBrief){
		"recovery":  func(b *WeekBrief) { b.Recovery = true },
		"taper":     func(b *WeekBrief) { b.Phase = string(PhaseTaper) },
		"lift test": func(b *WeekBrief) { b.Benchmarks = []map[string]any{{"test_kind": "one_rm"}} },
		"race": func(b *WeekBrief) {
			b.UpcomingEvents = []map[string]any{{"date": addDays(b.WeekStart, 6), "name": "10k"}}
		},
	} {
		usual, maxed := liftingBrief("", "bike", 9, triLifting), liftingBrief(StrengthMax, "bike", 9, triLifting)
		set(&usual)
		set(&maxed)
		shape := func(b WeekBrief) (out []string) {
			for _, s := range StructureWeek(b, nil, nil) {
				out = append(out, fmt.Sprint(s.Date, s.Sport, s.DurationMin, s.Intensity, s.Key))
			}
			return out
		}
		if a, b := shape(usual), shape(maxed); !slices.Equal(a, b) {
			t.Errorf("%s week changed:\n%v\n%v", name, a, b)
		}
	}
}

func TestTheAthletesLimitsAndASmallWeekComeBeforeHeavyDays(t *testing.T) {
	one := liftingBrief(StrengthMax, "bike", 9, triLifting)
	one.Preferences.SessionsPerWeek = map[string]FrequencyPref{"strength": {Max: 1}}
	if heavy, n := heavySessions(StructureWeek(one, nil, nil)); n != 1 || len(heavy) != 1 {
		t.Errorf("one session a week at most: %d, %d heavy", n, len(heavy))
	}
	for _, hours := range []float64{1.5, 2.5, 4} {
		week := StructureWeek(liftingBrief(StrengthMax, "run", hours, triLifting), nil, nil)
		total, _ := weekMinutes(week)
		if float64(total) > hours*60+20 {
			t.Errorf("a %g-hour week holds %d minutes", hours, total)
		}
		heavy, _ := heavySessions(week)
		for _, s := range heavy {
			if s.DurationMin < leastHeavy {
				t.Errorf("a heavy day of %d minutes in a %g-hour week", s.DurationMin, hours)
			}
		}
	}
}

// Midweek, what was lifted already counts, and its lift is not repeated.
func TestAHeavyDayAlreadyDoneCounts(t *testing.T) {
	b := liftingBrief(StrengthMax, "bike", 6, triLifting)
	b.PlanFrom = addDays(b.WeekStart, 3)
	kept := []PlannedSession{{Sport: "strength", Status: "completed", Key: true, Intensity: "hard", DurationMin: 45,
		Date: addDays(b.WeekStart, 1), StartTime: "06:00", Title: "Heavy", Recipe: "main=bench-press"}}
	heavy, _ := heavySessions(StructureWeek(b, kept, nil))
	if len(heavy) != 1 || strings.Contains(heavy[0].Recipe, "main=bench-press") {
		t.Errorf("after a heavy bench day: %+v", heavy)
	}
	kept[0].Status = "missed"
	if heavy, _ := heavySessions(StructureWeek(b, kept, nil)); len(heavy) != 2 {
		t.Errorf("a missed heavy day still counted: %d left", len(heavy))
	}
}

func TestTheModelCannotUndoTheTurns(t *testing.T) {
	b := liftingBrief(StrengthMax, "bike", 9, triLifting)
	heavy, _ := heavySessions(StructureWeek(b, nil, nil))
	mains := func(menu []MenuSlot) (ids []string) {
		for _, m := range menu {
			if m.Slot == "main" {
				for _, o := range m.Options {
					ids = append(ids, o.ID)
				}
			}
		}
		return ids
	}
	if got := mains(menuFor(b, heavy[0])); got != nil {
		t.Errorf("offered %v with nothing asked", got)
	}
	b.AthleteRequest = "Travelling, no barbell"
	got := mains(menuFor(b, heavy[0]))
	if !slices.Contains(got, "main=goblet-squat") {
		t.Errorf("no way round the barbell in %v", got)
	}
	for _, l := range []string{"main=back-squat", "main=bench-press", "main=deadlift"} {
		if slices.Contains(got, l) && !strings.Contains(heavy[0].Recipe, l) {
			t.Errorf("another day's lift was offered: %s", l)
		}
	}
	if all := mains(fullMenu(b, heavy[0])); !slices.Contains(all, "main=deadlift") || !slices.Contains(all, "main=back-squat") {
		t.Errorf("asked for by name, any lift should do: %v", all)
	}
}
