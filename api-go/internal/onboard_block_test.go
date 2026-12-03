package internal

import "testing"

func TestModelBlockWithNoDatesGetsThem(t *testing.T) {
	// Opus returns week_start: "" on every week — it reasons in week numbers
	// and dates are Go's to assign. If RepairBlock did not fill them in, the
	// fill loop (which matches weeks by WeekStart) would match nothing and
	// silently generate no weeks at all.
	block := TrainingBlock{
		Name: "13-week block", PeakHours: 13.5,
		Weeks: []BlockWeek{
			{Index: 1, Phase: PhaseBase, Hours: 10.5},
			{Index: 2, Phase: PhaseBase, Hours: 11.5},
			{Index: 3, Phase: PhaseBuild, Hours: 12.5},
		},
	}
	RepairBlock(&block, "2026-09-07", 0)

	want := []string{"2026-09-07", "2026-09-14", "2026-09-21"}
	for i, w := range block.Weeks {
		if w.WeekStart != want[i] {
			t.Errorf("week %d start = %q, want %q", i+1, w.WeekStart, want[i])
		}
		if w.WeekStart == "" {
			t.Fatal("a week with no date can never be matched by the fill loop")
		}
	}
}

func TestEveryWeekIsAddressableAfterRepair(t *testing.T) {
	// The fill loop builds a set of wanted week starts and matches block weeks
	// against it. Duplicate or missing dates would silently drop weeks.
	block := TrainingBlock{Weeks: make([]BlockWeek, 13)}
	for i := range block.Weeks {
		block.Weeks[i] = BlockWeek{Index: i + 1, Phase: PhaseBuild, Hours: 10}
	}
	RepairBlock(&block, "2026-09-07", 0)

	seen := map[string]bool{}
	for _, w := range block.Weeks {
		if w.WeekStart == "" {
			t.Fatal("undated week")
		}
		if seen[w.WeekStart] {
			t.Fatalf("two weeks share the date %s; one would be lost", w.WeekStart)
		}
		seen[w.WeekStart] = true
	}
	if len(seen) != 13 {
		t.Errorf("%d distinct weeks, want 13", len(seen))
	}
}

func TestBlockWeeksAreSevenDaysApart(t *testing.T) {
	// fillBlock looks up the previous week as addDays(WeekStart, -7) to feed
	// progression. Off-by-one spacing would break that lookup for every week.
	block := TrainingBlock{Weeks: []BlockWeek{
		{Index: 1}, {Index: 2}, {Index: 3},
	}}
	RepairBlock(&block, "2026-09-07", 0)
	for i := 1; i < len(block.Weeks); i++ {
		prev := addDays(block.Weeks[i].WeekStart, -7)
		if prev != block.Weeks[i-1].WeekStart {
			t.Errorf("week %d's previous week resolves to %s, not %s",
				i+1, prev, block.Weeks[i-1].WeekStart)
		}
	}
}
