package internal

import (
	"slices"
	"testing"
)

func maxWeek(lead string, shares map[string]float64, eventDay int) WeekBrief {
	b := liftingBrief(StrengthMax, lead, 10, shares)
	b.Preferences.SessionsPerWeek = map[string]FrequencyPref{"strength": {Min: 3}, "bike": {Min: 3}, "run": {Min: 2}}
	b.UpcomingEvents = []map[string]any{{"date": addDays(b.WeekStart, eventDay), "name": "Maxes", "kind": "strength"}}
	return b
}

// Days 7 and 8 are the week after: its first days still look back into this one.
func TestTheTwoDaysBeforeAMaxLiftEventAreEasyWithNoLifting(t *testing.T) {
	for lead, shares := range map[string]map[string]float64{"run": ultraLifting, "bike": triLifting} {
		for day := range 9 {
			b := maxWeek(lead, shares, day)
			event := addDays(b.WeekStart, day)
			week := StructureWeek(b, nil, nil)
			if len(week) < 6 {
				t.Errorf("%s, day %d: only %d sessions", lead, day, len(week))
			}
			for _, s := range week {
				out := daysBetween(s.Date, event)
				if out == 0 {
					t.Errorf("%s, day %d: %s on the day itself", lead, day, s.Title)
				}
				if out > 0 && out <= beforeMaxDays && (s.Sport == "strength" || s.Intensity != "easy") {
					t.Errorf("%s, day %d: %s (%s) %d days before", lead, day, s.Title, s.Intensity, out)
				}
			}
		}
	}
}

// The event is one of the week's lifting days, and its heavy one.
func TestAWeekOfMaxesHasNoOtherHeavyDay(t *testing.T) {
	heavy, n := heavySessions(StructureWeek(maxWeek("run", ultraLifting, 3), nil, nil))
	if len(heavy) != 0 || n != 2 {
		t.Errorf("%d heavy of %d strength sessions, want none of 2", len(heavy), n)
	}
}

func TestAMinimumDoesNotPutTwoLiftingSessionsOnTheLastDays(t *testing.T) {
	for _, style := range []string{"", StrengthMuscle, StrengthMax} {
		for _, hours := range []float64{6, 9, 14} {
			b := liftingBrief(style, "run", hours, triLifting)
			b.Preferences.SessionsPerWeek = map[string]FrequencyPref{"strength": {Min: 3}, "bike": {Min: 3}}
			b.PlanFrom, b.DaysRemaining = addDays(b.WeekStart, 5), 2
			var kept []PlannedSession
			for i, k := range []struct {
				sport string
				mins  int
			}{{"strength", 55}, {"run", 50}, {"bike", 60}, {"swim", 40}, {"run", 45}, {"bike", 60}} {
				kept = append(kept, PlannedSession{Date: addDays(b.WeekStart, 1+i/2), StartTime: "17:30",
					Sport: k.sport, DurationMin: k.mins, Intensity: "easy", Status: "completed", Title: k.sport})
			}
			if _, n := heavySessions(StructureWeek(b, kept, nil)); n != 1 {
				t.Errorf("%q, %g hours: %d lifting sessions in two days, want 1", style, hours, n)
			}
		}
	}
}

func TestAWholeWeekStillHoldsTheAthletesMinimum(t *testing.T) {
	b := liftingBrief(StrengthMax, "run", 9, triLifting)
	b.Preferences.SessionsPerWeek = map[string]FrequencyPref{"strength": {Min: 3}}
	if _, n := heavySessions(StructureWeek(b, nil, nil)); n != 3 {
		t.Errorf("%d lifting sessions, want the 3 asked for", n)
	}
}

func TestASportSetToALotIsTestedWhateverItsShare(t *testing.T) {
	shares := map[string]float64{"run": 0.72, "strength": 0.18, "bike": 0.07, "swim": 0.03}
	kinds := func(prefs PlanPreferences) []TestKind {
		b := triBlock(t, sunday())
		PlanBenchmarks(&b, wantedTests(shares, prefs), nil, User{Experience: "recreational"}, 7, nil, sunday())
		for _, w := range b.Weeks {
			if len(w.Tests) > maxTestsPerWeek {
				t.Errorf("week %d holds %v", w.Index, w.Tests)
			}
		}
		var out []TestKind
		for _, bm := range b.Benchmarks {
			out = append(out, bm.Kind)
		}
		return out
	}
	if got := kinds(PlanPreferences{SportWeights: map[string]int{"bike": 2}}); slices.Contains(got, TestFTP20) {
		t.Errorf("some cycling earned a bike test: %v", got)
	}
	if got := kinds(PlanPreferences{SportWeights: map[string]int{"bike": 3}}); !slices.Contains(got, TestFTP20) ||
		!slices.Contains(got, TestRunThresh) || !slices.Contains(got, TestOneRM) {
		t.Errorf("a lot of cycling should add the bike test to the others: %v", got)
	}
	if shares["bike"] != 0.07 {
		t.Error("the block's own split was changed")
	}
}
