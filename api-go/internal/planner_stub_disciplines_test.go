package internal

import "testing"

func sportsIn(sessions []PlannedSession) map[string]int {
	m := map[string]int{}
	for _, s := range sessions {
		m[s.Sport]++
	}
	return m
}

func triProfile(bySport map[string]int) map[string]any {
	return map[string]any{
		"experience": "experienced",
		"events": []map[string]any{
			{"name": "Lakeside 70.3", "kind": "triathlon_70.3", "days_out": 84},
		},
		"last_12_weeks": map[string]any{
			"minutes_per_week_by_sport": bySport,
		},
	}
}

func TestTriathlonWeekAlwaysIncludesTheBike(t *testing.T) {
	// The bug this test exists for: an athlete twelve weeks out from a 70.3,
	// whose recent volume was mostly hiking, was handed a week with three
	// hikes, two swims, and no cycling at all.
	bySport := map[string]int{"hike": 300, "swim": 90, "run": 40}
	got := stubFirstWeek(8, bySport, triProfile(bySport))

	sports := sportsIn(got)
	if sports["bike"] == 0 {
		t.Errorf("a 70.3 plan with no bike session: %v", sports)
	}
	if sports["run"] == 0 {
		t.Errorf("a 70.3 plan with no run session: %v", sports)
	}
	if sports["swim"] == 0 {
		t.Errorf("a 70.3 plan with no swim session: %v", sports)
	}
	// Hiking is not part of a triathlon, however much of it they have done.
	if sports["hike"] > 0 {
		t.Errorf("hiking appeared in a triathlon week: %v", sports)
	}
}

func TestTriathlonWeekCoversAllThreeLegsRegardlessOfHistory(t *testing.T) {
	for _, hist := range []map[string]int{
		{"run": 400},               // runner only
		{"swim": 400},              // swimmer only
		{"bike": 400},              // cyclist only
		{"hike": 400, "ruck": 200}, // neither
		{},                         // no history at all
	} {
		got := stubFirstWeek(9, hist, triProfile(hist))
		sports := sportsIn(got)
		for _, need := range []string{"swim", "bike", "run"} {
			if sports[need] == 0 {
				t.Errorf("history %v produced no %s: %v", hist, need, sports)
			}
		}
	}
}

func TestHuntWeekUsesCarryDisciplines(t *testing.T) {
	profile := map[string]any{
		"experience": "experienced",
		"events": []map[string]any{
			{"name": "Elk", "kind": "hunt", "days_out": 60},
		},
	}
	got := stubFirstWeek(8, map[string]int{"run": 200}, profile)
	sports := sportsIn(got)
	if sports["hike"] == 0 && sports["ruck"] == 0 {
		t.Errorf("a hunt plan with no hiking or rucking: %v", sports)
	}
	if sports["swim"] > 0 {
		t.Errorf("swimming appeared in a hunt plan: %v", sports)
	}
}

func TestNoEventFallsBackToTheirOwnSports(t *testing.T) {
	// With nothing to train for, history is the right answer.
	profile := map[string]any{
		"experience": "recreational",
		"last_12_weeks": map[string]any{
			"minutes_per_week_by_sport": map[string]int{"hike": 300, "run": 100},
		},
	}
	got := stubFirstWeek(6, map[string]int{"hike": 300, "run": 100}, profile)
	sports := sportsIn(got)
	if sports["hike"] == 0 {
		t.Errorf("a maintenance week ignored what they actually do: %v", sports)
	}
}

func TestEventsSurviveAJSONRoundTrip(t *testing.T) {
	// The profile is []map[string]any in Go but []any once it has been through
	// the planner service. Seeing no events in one path would silently
	// reintroduce the original bug.
	profile := map[string]any{
		"experience": "experienced",
		"events": []any{
			map[string]any{"name": "Lakeside 70.3", "kind": "triathlon_70.3"},
		},
	}
	got := requiredDisciplines(profile)
	if len(got) != 3 || got[0] != "bike" {
		t.Errorf("disciplines from a JSON-shaped profile = %v, want the three tri legs", got)
	}
}

func TestPrimaryPrefersTheStrongestRequiredDiscipline(t *testing.T) {
	// Among the disciplines that matter, lean on the one they actually do —
	// a first week should still feel familiar.
	bySport := map[string]int{"bike": 300, "run": 60, "swim": 30, "hike": 500}
	got := stubFirstWeek(8, bySport, triProfile(bySport))
	sports := sportsIn(got)
	if sports["bike"] < sports["swim"] {
		t.Errorf("expected the bike to lead given the history: %v", sports)
	}
}
