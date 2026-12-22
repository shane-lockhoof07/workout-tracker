package internal

import (
	"math"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func swimBrief() WeekBrief {
	b := triBrief()
	b.Performance = map[string]any{"swim": map[string]any{"css": "1:45 /100yd", "zones": map[string]string{
		"easy": "1:55–2:00 /100yd", "aerobic": "1:50–1:53 /100yd", "threshold": "1:43–1:47 /100yd",
		"fast": "1:40–1:42 /100yd"}}}
	return b
}

// "3 × 4 × 100 yd", "4 × 100 yd" or "300 yd" at the start of a part.
var swimDistRe = regexp.MustCompile(`^(?:(\d+) × )?(?:(\d+) × )?(\d+) (yd|m) `)

func partDistance(t *testing.T, set string) int {
	m := swimDistRe.FindStringSubmatch(set)
	if m == nil {
		t.Fatalf("no distance in %q", set)
	}
	n := 1
	for _, v := range m[1:4] {
		if v != "" {
			x, _ := strconv.Atoi(v)
			n *= x
		}
	}
	return n
}

func TestASwimIsSetsOfRepeatsAtAPaceWithRests(t *testing.T) {
	b := swimBrief()
	s := PlannedSession{Sport: "swim", DurationMin: 45, Intensity: "hard", Date: b.WeekStart}
	writeTemplate(b, purposeQuality, &s)
	main := sessionParts(b, s)[1]
	if main.Part != "main set" || !regexp.MustCompile(`^\d+ × \d+ × \d+ yd at (threshold|fast) pace \(1:4\d–1:4\d /100yd\), \d+ s rest between reps, .+ between sets$`).MatchString(main.Set) {
		t.Errorf("main set: %q", main.Set)
	}
	if strings.Contains(s.Description, "min at") || !strings.HasPrefix(s.Title, "Swim: ") || !strings.Contains(s.Title, " yd at ") {
		t.Errorf("%s\n%s", s.Title, s.Description)
	}
}

// Every swim, of any length and effort, is written in yards, and its distance
// is what the parts add up to.
func TestEverySwimIsWrittenInYards(t *testing.T) {
	for _, b := range []WeekBrief{swimBrief(), triBrief()} {
		for _, intensity := range []string{"easy", "moderate", "hard"} {
			for d := 10; d <= 120; d += 5 {
				s := PlannedSession{Sport: "swim", DurationMin: d, Intensity: intensity, Date: b.WeekStart, Key: d >= 90}
				writeTemplate(b, sessionPurpose(s, false), &s)
				total, mins := 0, 0
				for _, p := range sessionParts(b, s) {
					total += partDistance(t, p.Set)
					mins += p.Minutes
					if p.Minutes <= 0 {
						t.Fatalf("%s %d: %+v", intensity, d, p)
					}
				}
				if mins != d || math.Abs(YardsToMetres(float64(total))-s.DistanceM) > 1 {
					t.Fatalf("%s %d: %d min, %d yd, distance %.0f m\n%s", intensity, d, mins, total, s.DistanceM, s.Description)
				}
				if d >= 20 && !strings.Contains(s.Description, "rest between reps") {
					t.Fatalf("%s %d: no repeats\n%s", intensity, d, s.Description)
				}
			}
		}
	}
}

// A long hard swim does not spend half an hour warming up because hard work
// is capped.
func TestALongHardSwimKeepsItsWarmUpShort(t *testing.T) {
	b := swimBrief()
	s := PlannedSession{Sport: "swim", DurationMin: 90, Intensity: "hard", Date: b.WeekStart}
	for _, p := range sessionParts(b, s) {
		if (p.Part == "warm-up" || p.Part == "cool-down") && p.Minutes > 20 {
			t.Errorf("%s of %d min: %s", p.Part, p.Minutes, partsText(sessionParts(b, s), nil))
		}
	}
}

func TestAMetricSwimmerSwimsInMetres(t *testing.T) {
	b := swimBrief()
	b.Units = "metric"
	b.Performance["swim"] = map[string]any{"css": "1:55 /100m", "zones": map[string]string{"aerobic": "2:00–2:03 /100m"}}
	s := PlannedSession{Sport: "swim", DurationMin: 45, Intensity: "moderate", Date: b.WeekStart}
	writeTemplate(b, purposeQuality, &s)
	if strings.Contains(s.Description, "yd") || !strings.Contains(s.Description, "00 m at aerobic pace (2:00–2:03 /100m)") {
		t.Errorf("%s", s.Description)
	}
	if got := swimCSS(b); got != 115 {
		t.Errorf("css %v", got)
	}
	b.Performance["swim"].(map[string]any)["css"] = "1:45 /100yd"
	if got := swimCSS(b); math.Abs(got-105/metresPerYard) > 0.01 {
		t.Errorf("css from yards %v", got)
	}
}

// The swim sets on the menu are ones that fit, and picking one gets it.
func TestAPickedSwimSetIsTheOneSwum(t *testing.T) {
	b := swimBrief()
	s := PlannedSession{Sport: "swim", DurationMin: 50, Intensity: "hard", Date: b.WeekStart}
	menu := menuFor(b, s)
	if len(menu) != 1 || len(menu[0].Options) < 2 {
		t.Fatalf("%+v", menu)
	}
	for _, o := range menu[0].Options {
		got := s
		applyPicks(b, &got, []string{o.ID})
		writeTemplate(b, purposeQuality, &got)
		if !strings.Contains(got.Description, o.What+" (") {
			t.Errorf("picked %q, got\n%s", o.What, got.Description)
		}
	}
}

// A coach's swim picked over a generated one is matched on the coach's
// distance, not on the one it took the place of.
func TestACoachsSwimHasItsOwnDistance(t *testing.T) {
	b := swimBrief()
	coach := LibraryWorkout{ID: 7, Sport: "swim", Title: "Coach swim", Description: "2500 yd straight", Intensity: "hard",
		DurationMin: 45, DistanceM: 2286, Active: true}
	for _, c := range []struct {
		name          string
		minutes       int
		given, wanted float64
	}{
		{"as long as the session", 45, 2286, 2286},
		{"with 5 min easy after it", 50, 2286, 2286 + 250*metresPerYard},
		{"with no distance given", 45, 0, 0},
	} {
		coach.DistanceM = c.given
		b.Library = []LibraryWorkout{coach}
		s := PlannedSession{Sport: "swim", DurationMin: c.minutes, Intensity: "hard", Date: b.WeekStart}
		writeTemplate(b, purposeQuality, &s)
		if s.DistanceM == 0 || !applyPicks(b, &s, []string{"session=library-7"}) {
			t.Fatalf("%s: %+v", c.name, s)
		}
		writeTemplate(b, purposeQuality, &s)
		if s.Title != "Coach swim" || math.Abs(s.DistanceM-c.wanted) > 1 {
			t.Errorf("%s: %q, %.0f m, not %.0f", c.name, s.Title, s.DistanceM, c.wanted)
		}
	}
}

// A swim that becomes another sport does not ask for the swim's distance.
func TestASwimMadeAnotherSportDropsItsDistance(t *testing.T) {
	for name, adj := range map[string]WeekAdjust{
		"avoided":   {AvoidSports: []string{"swim"}},
		"swapped":   {Sports: []SportChange{{"swim", "less"}, {"ruck", "more"}}},
		"more ruck": {Sports: []SportChange{{"ruck", "more"}}},
	} {
		b := swimBrief()
		swim := PlannedSession{Sport: "swim", DurationMin: 45, Intensity: "easy", Date: b.WeekStart, StartTime: "07:00"}
		writeTemplate(b, purposeEasy, &swim)
		ride := PlannedSession{Sport: "bike", DurationMin: 90, Intensity: "easy", Key: true, Date: addDays(b.WeekStart, 2),
			StartTime: "07:00"}
		writeTemplate(b, purposeLong, &ride)
		if swim.DistanceM == 0 {
			t.Fatal("the swim has no distance to drop")
		}
		out := ApplyAdjust(b, []PlannedSession{swim, ride}, adj, nil, nil).Sessions
		if len(out) != 2 {
			t.Fatalf("%s: %+v", name, out)
		}
		for _, s := range out {
			if s.Sport == "swim" || s.DistanceM != 0 {
				t.Errorf("%s: %q (%s) of %.0f m", name, s.Title, s.Sport, s.DistanceM)
			}
		}
	}
}

func TestASwimConvertedInChatDropsItsDistance(t *testing.T) {
	week := []PlannedSession{{Sport: "swim", DurationMin: 45, Intensity: "easy", Status: "planned", DistanceM: 1966}}
	emphasise(&week, "ruck", AthleteRefs{})
	if week[0].Sport != "ruck" || week[0].DistanceM != 0 {
		t.Errorf("%+v", week[0])
	}
}
