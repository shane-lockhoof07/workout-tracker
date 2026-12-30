package internal

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

func lapBrief(units string) WeekBrief {
	refs := AthleteRefs{FTPWatts: 250, SwimCSSPer100S: 110, RunRefDistanceM: 10000, RunRefTimeS: 2700}
	return WeekBrief{Units: units, WeekStart: "2026-12-20", Phase: "build",
		Performance: BuildPerformanceProfile(refs, nil, units, time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC))}
}

func mainSet(minutes int, text string) string {
	return partsText([]WritePart{{"warm-up", 10, "easy, building at the end"}, {"main set", minutes, text},
		{"cool-down", 5, "easy"}}, []string{"Stay loose", "Hold form. Breathe", ""})
}

// Every set the app can write has to be one it can read back.
func TestEverySetTheAppWritesCanBeReadBack(t *testing.T) {
	for _, units := range []string{"imperial", "metric"} {
		b := lapBrief(units)
		check := func(name, sport, text string, reps int, total float64, timed, target bool) {
			t.Helper()
			p := readSets(mainSet(20, text))
			if p == nil {
				t.Errorf("%s %s: not read: %s", units, name, text)
				return
			}
			sum := 0.0
			for _, r := range p.reps {
				sum += r
			}
			if len(p.reps) != reps || sum-total > 0.01 || total-sum > 0.01 || p.timed != timed ||
				(p.target != setTarget{}) != target || strings.Contains(p.text, "Hold form") {
				t.Errorf("%s %s: %s\nread as %+v", units, name, text, p)
			}
		}
		menu := map[string][]interval{"run": append(slices.Clone(hardSets["run"]), climbSets...),
			"bike": hardSets["bike"], "ruck": hardSets["ruck"], "hike": hardSets["hike"]}
		for sport, sets := range menu {
			for _, o := range append(slices.Clone(sets), tempoSets...) {
				numbers := o.zone != "climb" && (sport == "run" || sport == "bike")
				if len(o.ladder) > 0 {
					total := 0
					for _, m := range o.ladder {
						total += m * 60
					}
					check(o.id(), sport, o.text(b, sport, 1), len(o.ladder), float64(total), true, numbers)
					continue
				}
				for _, n := range []int{1, 4} {
					check(o.id(), sport, o.text(b, sport, n), n, float64(n*o.work*60), true, numbers)
				}
			}
		}
		_, metres := poolUnit(b)
		for _, sets := range swimSets {
			for _, o := range sets {
				for _, n := range []int{1, 3} {
					check(o.id(), "swim", o.text(b, n, o.reps), n*o.reps, float64(n*o.reps*o.dist)*metres, false, true)
				}
			}
		}
		check("steady", "run", "steady at tempo, "+zoneText(b, "run", "tempo"), 1, 20*60, true, true)
	}
	for _, s := range []string{"", "- main set, 20 min: whatever feels good", "- steady part, 40 min: easy, effort 3 out of 10",
		"- main set, 20 min: 0 × 5 min at tempo (x)"} {
		if p := readSets(s); p != nil {
			t.Errorf("%q read as %+v", s, p)
		}
	}
}

// And a whole session, as it is really described.
func TestTheSetsOfAWrittenSessionAreRead(t *testing.T) {
	for _, s := range []PlannedSession{
		{Sport: "run", Intensity: "hard", DurationMin: 50, Date: "2026-12-22", Title: "Intervals"},
		{Sport: "bike", Intensity: "moderate", DurationMin: 75, Date: "2026-12-22", Title: "Tempo"},
		{Sport: "swim", Intensity: "hard", DurationMin: 45, Date: "2026-12-22", Title: "Swim"},
	} {
		text := partsText(sessionParts(lapBrief("imperial"), s), nil)
		if p := readSets(text); p == nil || p.target == (setTarget{}) {
			t.Errorf("%s: %+v from\n%s", s.Sport, p, text)
		}
	}
}

// lap runs for some seconds at a pace per mile.
func lap(secs, perMile float64) Lap {
	return Lap{DurationS: secs, DistanceM: secs / perMile * metresPerMile, AvgHR: 150}
}

func reps(views []lapView) string {
	var out []string
	for i, v := range views {
		if v.Rep > 0 {
			rep := fmt.Sprint(v.Rep)
			if v.Reps > 1 {
				rep += fmt.Sprintf("-%d", v.Rep+v.Reps-1)
			}
			out = append(out, fmt.Sprintf("%d=%s %s", i+1, rep, v.Verdict))
		}
	}
	return strings.Join(out, ", ")
}

func TestLapsAreMatchedToTheRepeatsTheyWere(t *testing.T) {
	const five = "5 × 5 min at threshold (7:04–7:17 /mi), 2 min easy after each"
	easy := lap(120, 600)
	for _, c := range []struct {
		name, sport, set string
		laps             []Lap
		want, summary    string
	}{
		{"pressed by hand", "run", five,
			[]Lap{lap(600, 570), lap(303, 430), easy, lap(298, 425), easy, lap(300, 400), easy, lap(300, 470), easy, lap(300, 440), lap(700, 600)},
			"2=1 on target, 4=2 on target, 6=3 faster, 8=4 slower, 10=5 on target",
			"5 of 5 repeats found in the laps: 3 on target, 1 faster, 1 slower."},
		{"stopped early, with a cool-down as long as a repeat", "run", five,
			[]Lap{lap(600, 570), lap(300, 430), easy, lap(300, 430), easy, lap(300, 430), easy, lap(300, 620)},
			"2=1 on target, 4=2 on target, 6=3 on target", "3 of 5 repeats found in the laps: 3 on target."},
		{"recoveries as long as the work", "run", "3 × 1 min at interval pace (6:30–6:50 /mi), 1 min easy after each",
			[]Lap{lap(600, 570), lap(60, 400), lap(60, 640), lap(60, 402), lap(60, 640), lap(60, 398), lap(60, 640), lap(300, 600)},
			"2=1 on target, 4=2 on target, 6=3 on target", "3 of 3 repeats found in the laps: 3 on target."},
		{"a ladder with a rung missing", "run", "1-2-3-2-1 min ladder at interval pace (6:30–6:50 /mi), 2 min easy after each",
			[]Lap{lap(600, 570), lap(60, 400), easy, lap(120, 400), easy, lap(180, 400), easy, lap(60, 400), lap(300, 600)},
			"2=1 on target, 4=2 on target, 6=3 on target, 8=5 on target", "4 of 5 repeats found in the laps: 4 on target."},
		{"a workout on the watch says which laps are work", "run", "2 × 2 min at interval pace (6:30–6:50 /mi), 2 min easy after each",
			[]Lap{{DurationS: 120, DistanceM: 600, Kind: "warmup"}, {DurationS: 120, DistanceM: 480, Kind: "interval"},
				{DurationS: 120, DistanceM: 500, Kind: "recovery"}, {DurationS: 120, DistanceM: 480, Kind: "interval"}},
			"2=1 on target, 4=2 on target", "2 of 2 repeats found in the laps: 2 on target."},
		{"by power on the bike", "bike", "2 × 8 min at threshold (228–262 W), 3 min easy after each",
			[]Lap{{DurationS: 900, AvgPower: 150}, {DurationS: 480, AvgPower: 245}, {DurationS: 180, AvgPower: 110}, {DurationS: 480, AvgPower: 205}, {DurationS: 600, AvgPower: 120}},
			"2=1 on target, 4=2 below", "2 of 2 repeats found in the laps: 1 on target, 1 below."},
		{"climbs are slow and hard", "ruck", "2 × 4 min at a hard uphill effort (effort 8 out of 10), 4 min easy back down after each",
			[]Lap{{DurationS: 240, DistanceM: 200, AvgHR: 165}, {DurationS: 240, DistanceM: 320, AvgHR: 120}, {DurationS: 240, DistanceM: 200, AvgHR: 168}, {DurationS: 240, DistanceM: 320, AvgHR: 121}},
			"1=1 , 3=2 ", "2 of 2 repeats found in the laps."},
		{"swims go by distance, and the wall is not a repeat", "swim", "2 × 2 × 100 yd at threshold pace (1:39–1:43 /100yd), 15 s rest between reps, 1 min between sets",
			[]Lap{{DurationS: 400, DistanceM: 365.8}, {DurationS: 100, DistanceM: 91.4}, {DurationS: 15}, {DurationS: 101, DistanceM: 91.4}, {DurationS: 60}, {DurationS: 110, DistanceM: 91.4}, {DurationS: 15}, {DurationS: 101, DistanceM: 91.4}, {DurationS: 200, DistanceM: 182.9}},
			"2=1 on target, 4=2 on target, 6=3 slower, 8=4 on target", "4 of 4 repeats found in the laps: 3 on target, 1 slower."},
		{"a treadmill with no distance", "run", five, []Lap{{DurationS: 600}, {DurationS: 300}, {DurationS: 120}, {DurationS: 300}},
			"2=1 , 4=2 ", "2 of 5 repeats found in the laps."},
		{"one long block", "run", "steady at tempo, 7:21–7:34 /mi", []Lap{lap(600, 570), lap(1205, 450), lap(300, 600)},
			"2=1 on target", "Found in the laps: on target."},
		// Mile laps at 7:30 are close to an 8 min repeat and are none.
		{"the watch lapped every mile", "run", "3 × 8 min at threshold (7:04–7:17 /mi), 2 min easy after each",
			[]Lap{lap(560, 560), lap(450, 450), lap(470, 470), lap(455, 455), lap(570, 570), lap(100, 600)}, "",
			"These laps are every mile, so they don't show the repeats. Press lap at the start and end of each one to compare them."},
		{"nothing pressed", "run", five, []Lap{lap(3000, 500)}, "",
			"No lap is the length of a planned repeat. Press lap at the start and end of each one to compare them."},
	} {
		views, sets := CompareLaps(c.sport, "imperial", mainSet(20, c.set), c.laps)
		if sets == nil {
			t.Errorf("%s: nothing compared", c.name)
			continue
		}
		if got := reps(views); got != c.want || sets.Summary != c.summary {
			t.Errorf("%s:\n got %s | %s\nwant %s | %s", c.name, got, sets.Summary, c.want, c.summary)
		}
	}
}

// swum is a lap of some yards at a pace per 100, with rest in it.
func swum(yards, per100, rest float64) Lap {
	return Lap{DurationS: yards/100*per100 + rest, DistanceM: yards * metresPerYard}
}

func TestSwumRepeatsThatRanTogetherStillCount(t *testing.T) {
	wall, rep := Lap{DurationS: 15}, swum(300, 101, 0)
	const eights = "8 × 300 yd at threshold pace (1:39–1:43 /100yd), 15 s rest between reps"
	describe := func(set string) string {
		return partsText([]WritePart{{"warm-up", 10, "600 yd easy, 1:51–1:56 /100yd, building at the end"},
			{"main set", 40, set}, {"cool-down", 5, "300 yd easy"}}, nil)
	}
	warm, cool := swum(600, 113, 0), swum(300, 115, 0)
	for _, c := range []struct {
		name, set     string
		laps          []Lap
		want, summary string
	}{
		{"two pairs, one with its rest in the lap and one swum straight", eights,
			[]Lap{warm, rep, wall, rep, wall, swum(600, 102, 15), wall, rep, wall, swum(600, 102, 0), wall, rep, cool},
			"2=1 on target, 4=2 on target, 6=3-4 on target, 8=5 on target, 10=6-7 on target, 12=8 on target",
			"8 of 8 repeats found in the laps (4 ran together): 8 on target."},
		// 1:46 a 100 is slower than the target, but not once the 15 s are out.
		{"rest is allowed for, and slow is still slow", eights,
			[]Lap{warm, swum(600, 103, 15), wall, swum(600, 107, 15), wall, swum(1200, 95, 0), cool},
			"2=1-2 on target, 4=3-4 slower, 6=5-8 faster",
			"8 of 8 repeats found in the laps (8 ran together): 2 on target, 4 faster, 2 slower."},
		{"all present, so the warm-up is no pair", eights,
			[]Lap{swum(600, 100, 0), rep, rep, rep, rep, rep, rep, rep, rep, cool},
			"2=1 on target, 3=2 on target, 4=3 on target, 5=4 on target, 6=5 on target, 7=6 on target, 8=7 on target, 9=8 on target",
			"8 of 8 repeats found in the laps: 8 on target."},
		{"stopped early, and the warm-up does not make it up", eights, []Lap{warm, rep, rep, swum(600, 125, 0), swum(500, 120, 0)},
			"2=1 on target, 3=2 on target", "2 of 8 repeats found in the laps: 2 on target."},
		{"a cool-down as long as a pair, then the wall", "3 × 150 yd at threshold pace (1:39–1:43 /100yd), 15 s rest between reps",
			[]Lap{warm, swum(150, 101, 0), swum(300, 101, 0), wall}, "2=1 on target", "1 of 3 repeats found in the laps: 1 on target."},
		{"nine is not ten", "10 × 100 yd at threshold pace (1:39–1:43 /100yd), 10 s rest between reps",
			[]Lap{warm, swum(900, 101, 80), cool}, "2=1-9 on target", "9 of 10 repeats found in the laps (9 ran together): 9 on target."},
		{"across two sets, with the longer rest", "2 × 2 × 100 yd at threshold pace (1:39–1:43 /100yd), 15 s rest between reps, 1 min between sets",
			[]Lap{warm, swum(400, 101, 90), cool}, "2=1-4 on target", "4 of 4 repeats found in the laps (4 ran together): 4 on target."},
	} {
		views, sets := CompareLaps("swim", "imperial", describe(c.set), c.laps)
		if got := reps(views); got != c.want || sets.Summary != c.summary {
			t.Errorf("%s:\n got %s | %s\nwant %s | %s", c.name, got, sets.Summary, c.want, c.summary)
		}
	}
}

func TestLapsWithNoPlannedSetsAreJustLaps(t *testing.T) {
	views, sets := CompareLaps("swim", "metric", "", []Lap{{DurationS: 110, DistanceM: 100}, {DurationS: 20}})
	if sets != nil || len(views) != 2 || views[0].Pace != "1:50 /100m" || views[1].Pace != "" {
		t.Errorf("%+v %+v", views, sets)
	}
}
