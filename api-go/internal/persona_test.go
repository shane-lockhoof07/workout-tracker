package internal

import (
	"strings"
	"testing"
)

// The app grew up around one household's triathlons, strength and hunts.
// These tests walk the athletes it was not built around through the two
// places the plan is shaped without a model: the first week of a new
// athlete (the onboarding fallback) and the weeks of an existing athlete
// who changes the general mix in their preferences.

type persona struct {
	name string
	// history is weekly minutes by sport over the last weeks.
	history map[string]int
	// events are what they have entered, if anything.
	events []Event
	// weights are their general mix in preferences, 0 to 3.
	weights map[string]int
}

var personas = []persona{
	{name: "bodybuilder", history: map[string]int{"strength": 300},
		weights: map[string]int{"strength": 3}},
	{name: "powerlifter", history: map[string]int{"strength": 240, "run": 20},
		events:  []Event{{ID: 1, Name: "Meet", Kind: "strength", Date: "2027-03-20", Priority: "A"}},
		weights: map[string]int{"strength": 3}},
	{name: "runner", history: map[string]int{"run": 300, "strength": 30},
		weights: map[string]int{"run": 3, "strength": 1}},
	{name: "cyclist", history: map[string]int{"bike": 420},
		weights: map[string]int{"bike": 3}},
	{name: "hybrid", history: map[string]int{"strength": 180, "run": 120, "bike": 60},
		weights: map[string]int{"strength": 3, "run": 2, "bike": 1}},
	{name: "general fitness", history: map[string]int{"run": 60, "strength": 60, "bike": 30},
		weights: map[string]int{"strength": 2, "run": 2, "bike": 1, "swim": 1}},
}

func (p persona) profile() map[string]any {
	total := 0
	for _, m := range p.history {
		total += m
	}
	prof := map[string]any{
		"experience": "recreational", "typical_weekly_hours": 5.0,
		"last_4_weeks": map[string]any{"minutes_per_week_by_sport": p.history,
			"hours_per_week": float64(total) / 60, "sessions_per_week": 4.0},
		"last_12_weeks": map[string]any{"minutes_per_week_by_sport": p.history},
	}
	if len(p.events) > 0 {
		var evs []map[string]any
		for _, e := range p.events {
			evs = append(evs, map[string]any{"name": e.Name, "kind": e.Kind, "date": e.Date})
		}
		prof["events"] = evs
	}
	return prof
}

// onboard answers every question the fallback asks until it writes a week.
func onboard(t *testing.T, prof map[string]any, answers map[string]string) OnboardTurn {
	t.Helper()
	var history []ChatMessage
	msg := ""
	for i := 0; i < 10; i++ {
		turn := StubOnboard(msg, history, prof)
		if turn.Phase == "ready" {
			return turn
		}
		if msg != "" {
			history = append(history, ChatMessage{Role: "user", Text: msg})
		}
		history = append(history, ChatMessage{Role: "assistant", Text: turn.Reply})
		msg = answers[turn.Questions[0].ID]
		if msg == "" {
			msg = "Nothing"
		}
	}
	t.Fatal("onboarding never wrote a week")
	return OnboardTurn{}
}

func minutesBySport(week []PlannedSession) map[string]int {
	m := map[string]int{}
	for _, s := range week {
		m[s.Sport] += s.DurationMin
	}
	return m
}

func leadingSport(week []PlannedSession) string {
	m := map[string]float64{}
	for d, v := range minutesBySport(week) {
		m[d] = float64(v)
	}
	return largest(m)
}

func TestANewLifterIsGivenALiftingWeekNotARunningOne(t *testing.T) {
	for _, p := range personas[:2] {
		turn := onboard(t, p.profile(), map[string]string{"focus": "General fitness"})
		if got := leadingSport(turn.Sessions); got != "strength" {
			t.Errorf("%s: the week is led by %s: %+v", p.name, got, turn.Sessions)
		}
		for _, s := range turn.Sessions {
			if s.Sport != "strength" && (s.DurationMin > 30 || s.Intensity != "easy") {
				t.Errorf("%s: more than a short easy session of %s: %+v", p.name, s.Sport, s)
			}
			// Endurance words read as nonsense on a lifting day.
			if s.Title == "Easy strength" || s.Title == "Quality strength" || strings.HasPrefix(s.Title, "Long") {
				t.Errorf("%s: titled %q", p.name, s.Title)
			}
		}
		if !strings.Contains(turn.PlanSummary, "Lifting days") {
			t.Errorf("%s: the summary describes an endurance week: %q", p.name, turn.PlanSummary)
		}
		heavy := 0
		for _, s := range turn.Sessions {
			if s.Sport == "strength" && s.Key {
				heavy++
			}
		}
		if heavy != 1 {
			t.Errorf("%s: %d heavy days, want one", p.name, heavy)
		}
	}
}

func TestANewLifterWithNoHistoryIsNotOverloaded(t *testing.T) {
	prof := map[string]any{"experience": "new", "typical_weekly_hours": 6.0,
		"events": []map[string]any{{"name": "Meet", "kind": "strength"}}}
	turn := onboard(t, prof, nil)
	if n := strengthDays(turn.Sessions); n != 3 {
		t.Errorf("%d lifting days for someone new to it, want 3", n)
	}
	for _, s := range turn.Sessions {
		if s.DurationMin > maxSessionFor(s.Sport) {
			t.Errorf("session longer than its cap: %+v", s)
		}
	}
}

func TestANewEnduranceAthleteIsGivenAWeekInTheirSport(t *testing.T) {
	for _, p := range []persona{personas[2], personas[3]} {
		turn := onboard(t, p.profile(), map[string]string{"focus": "General fitness"})
		want := map[string]string{"runner": "run", "cyclist": "bike"}[p.name]
		if got := leadingSport(turn.Sessions); got != want {
			t.Errorf("%s: the week is led by %s: %+v", p.name, got, turn.Sessions)
		}
		long := false
		for _, s := range turn.Sessions {
			long = long || s.Sport == want && strings.HasPrefix(s.Title, "Long")
		}
		if !long {
			t.Errorf("%s: no long session in their sport: %+v", p.name, turn.Sessions)
		}
	}
}

func TestANewHybridAthleteKeepsBothLiftingAndRunning(t *testing.T) {
	turn := onboard(t, personas[4].profile(), map[string]string{"focus": "General fitness"})
	m := minutesBySport(turn.Sessions)
	if m["strength"] == 0 || m["run"] == 0 {
		t.Errorf("a hybrid week without both lifting and running: %v", m)
	}
}

func TestANewGeneralFitnessAthleteWithNoHistoryGetsAMixedWeek(t *testing.T) {
	prof := map[string]any{"experience": "recreational", "typical_weekly_hours": 5.0}
	turn := onboard(t, prof, map[string]string{"focus": "General fitness"})
	if !strings.Contains(strings.ToLower(turn.Reply), "based on what you told me") {
		t.Errorf("the reply should say there is no history yet: %q", turn.Reply)
	}
	m := minutesBySport(turn.Sessions)
	if m["strength"] == 0 || len(m) < 2 {
		t.Errorf("a general fitness week should mix lifting with aerobic work: %v", m)
	}
}

// An existing athlete changing focus does it in their preferences: the
// general mix. Their history still describes the old focus; the week has to
// follow the new one.
func TestAnExistingAthleteWhoChangesFocusGetsWeeksInTheNewOne(t *testing.T) {
	// Each athlete arrives from a different kind of training.
	from := map[string]map[string]int{
		"bodybuilder":     {"run": 240, "strength": 30},
		"powerlifter":     {"bike": 300},
		"runner":          {"strength": 300},
		"cyclist":         {"run": 200, "strength": 60},
		"hybrid":          {"bike": 400},
		"general fitness": {"strength": 300},
	}
	for _, p := range personas {
		prefs := PlanPreferences{SportWeights: p.weights}
		if err := prefs.Normalize(); err != nil {
			t.Fatalf("%s: preferences refused: %v", p.name, err)
		}
		f := FocusForWeek(BuildObjectives(p.events, nil, prefs), monday("2027-01-04"), nil)

		b := structureBrief()
		b.Phase = ""
		b.Priorities = &f
		b.Disciplines = disciplineGuidanceOrNil(p.events)
		for d, m := range from[p.name] {
			b.RecentByDisc = append(b.RecentByDisc, map[string]any{"discipline": d, "weekly_minutes": m})
		}
		week := StructureWeek(b, nil, nil)
		if len(week) == 0 {
			t.Errorf("%s: no week", p.name)
			continue
		}
		m := minutesBySport(week)
		for d := range m {
			if p.weights[d] == 0 {
				t.Errorf("%s: %s in the week, which their mix leaves out: %v", p.name, d, m)
			}
		}
		for d := range p.weights {
			if m[d] == 0 {
				t.Errorf("%s: no %s, which their mix asks for: %v", p.name, d, m)
			}
		}
		if d := shareDistance(week, f.SportShares); d > 0.15 {
			t.Errorf("%s: split %v is %.2f off the mix %v", p.name, m, d, f.SportShares)
		}
		if h := sessionHours(week); h < 6 || h > 8 {
			t.Errorf("%s: %.1f hours, want about 7", p.name, h)
		}
		if _, ws := EvaluateWeek(week, RuleContext{}); len(ws) > 0 {
			t.Errorf("%s: rule warnings: %+v", p.name, ws)
		}
	}
}

// A lifter's week from the general mix has a heavy day and real sets to log.
func TestALiftingWeekFromTheMixHasAHeavyDayAndSets(t *testing.T) {
	for _, p := range personas[:2] {
		f := FocusForWeek(BuildObjectives(p.events, nil, PlanPreferences{SportWeights: p.weights}),
			monday("2027-01-04"), nil)
		b := structureBrief()
		b.Phase = ""
		b.Priorities = &f
		heavy := 0
		for _, s := range StructureWeek(b, nil, nil) {
			if s.Intensity == "hard" {
				heavy++
			}
			if len(s.Blocks) == 0 {
				t.Errorf("%s: a lifting session with no sets to log: %+v", p.name, s)
			}
		}
		if heavy == 0 {
			t.Errorf("%s: no heavy day", p.name)
		}
	}
}
