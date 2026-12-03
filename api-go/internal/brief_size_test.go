package internal

import (
	"encoding/json"
	"testing"
)

// The brief is what the model reads before it can start writing, so every
// irrelevant token costs both latency and money. Two things dominated it: the
// entire venue catalogue regardless of the athlete's sports, and twenty weeks
// of per-sport breakdown where the weekly hours already carry the trend.

func TestVenuesForDiscouragedDisciplinesAreDropped(t *testing.T) {
	g := disciplineGuidance(nil) // no events: rucking is unjustified
	b := WeekBrief{
		Disciplines: &g,
		Venues: []map[string]any{
			{"id": "pool", "sport": "swim"},
			{"id": "trail_ruck", "sport": "ruck"},
			{"id": "road_ruck", "sport": "ruck"},
			{"id": "gym", "sport": "strength"},
		},
	}
	pruneVenues(&b)

	for _, v := range b.Venues {
		if v["sport"] == "ruck" {
			t.Errorf("a ruck venue survived for an athlete told not to ruck: %v", v)
		}
	}
	if len(b.Venues) != 2 {
		t.Errorf("want the two justified venues, got %d", len(b.Venues))
	}
}

func TestVenuesAreKeptWhenNothingIsDiscouraged(t *testing.T) {
	g := disciplineGuidance([]Event{{Kind: "hunt", Date: "2026-10-12"}})
	b := WeekBrief{
		Disciplines: &g,
		Venues: []map[string]any{
			{"id": "trail_ruck", "sport": "ruck"},
			{"id": "gym", "sport": "strength"},
		},
	}
	pruneVenues(&b)
	if len(b.Venues) != 2 {
		t.Errorf("a hunting athlete keeps their ruck venues, got %d", len(b.Venues))
	}
}

// No guidance at all must not silently empty the list.
func TestPruneIsANoOpWithoutGuidance(t *testing.T) {
	b := WeekBrief{Venues: []map[string]any{{"id": "pool", "sport": "swim"}}}
	pruneVenues(&b)
	if len(b.Venues) != 1 {
		t.Errorf("want the venue kept, got %d", len(b.Venues))
	}
}

// The older half of the trend carries hours only. Those weeks still answer
// "building or sliding?"; what proportion of them was cycling does not change
// next week.
func TestOnlyRecentTrendWeeksCarryPerSportDetail(t *testing.T) {
	var acts []Activity
	for i := 1; i <= PlanningLookbackWeeks; i++ {
		day := addDays("2026-09-06", -7*i)
		acts = append(acts, activityAt(i, day+"T07:00:00", "run", 60))
	}

	trend := summariseVolumeTrend(acts, "2026-09-06", PlanningLookbackWeeks)

	detailed, bare := 0, 0
	for _, w := range trend {
		if _, ok := w["minutes_by_sport"]; ok {
			detailed++
		} else {
			bare++
		}
		if _, ok := w["hours"]; !ok {
			t.Errorf("every week must report hours: %v", w)
		}
	}
	if detailed != volumeTrendDetailWeeks {
		t.Errorf("want %d detailed weeks, got %d", volumeTrendDetailWeeks, detailed)
	}
	if bare == 0 {
		t.Error("the older weeks should be hours-only")
	}
}

// A guard on the thing that actually matters: the brief has to stay small
// enough to read quickly. This is deliberately generous — it catches a section
// being added unbounded, not ordinary growth.
func TestBriefStaysWithinAReasonableSize(t *testing.T) {
	b := WeekBrief{
		Mode: "block", Phase: "base", TargetHours: 5.6,
		VolumeTrend:  summariseVolumeTrend(nil, "2026-09-06", PlanningLookbackWeeks),
		Availability: weekDays("2026-09-06"),
	}
	for _, v := range Venues {
		b.Venues = append(b.Venues, map[string]any{
			"id": v.ID, "sport": v.Sport, "label": v.Label, "note": v.Note,
		})
	}
	raw, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	// ~4 chars per token; 6000 tokens of brief would be past reasonable.
	if len(raw) > 24000 {
		t.Errorf("brief is %d chars (~%d tokens) — something is unbounded",
			len(raw), len(raw)/4)
	}
}
