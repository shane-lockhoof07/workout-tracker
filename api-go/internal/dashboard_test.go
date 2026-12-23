package internal

import "testing"

func sessionTitles(s []PlannedSession) []string {
	out := []string{}
	for _, x := range s {
		out = append(out, x.Title)
	}
	return out
}

func sameTitles(t *testing.T, what string, got []PlannedSession, want ...string) {
	t.Helper()
	g := sessionTitles(got)
	if len(g) != len(want) {
		t.Fatalf("%s: got %v, want %v", what, g, want)
	}
	for i := range want {
		if g[i] != want[i] {
			t.Fatalf("%s: got %v, want %v", what, g, want)
		}
	}
}

var dashSessions = []PlannedSession{
	{Title: "evening lift", Date: "2026-03-10", StartTime: "18:00", Status: "planned"},
	{Title: "morning swim", Date: "2026-03-10", StartTime: "06:00", Status: "completed"},
	{Title: "yesterday run", Date: "2026-03-09", StartTime: "07:00", Status: "missed"},
	{Title: "tomorrow bike", Date: "2026-03-11", StartTime: "07:00", Status: "planned"},
	{Title: "tomorrow skipped", Date: "2026-03-11", StartTime: "08:00", Status: "missed"},
	{Title: "later run", Date: "2026-03-12", StartTime: "07:00", Status: "planned"},
}

func TestTodayShowsEverySessionOnTheDayInTimeOrderIncludingFinishedOnes(t *testing.T) {
	sameTitles(t, "today", todaySessions(dashSessions, "2026-03-10"), "morning swim", "evening lift")
}

func TestARestDayIsAnEmptyListRatherThanNull(t *testing.T) {
	if got := todaySessions(dashSessions, "2026-04-01"); got == nil || len(got) != 0 {
		t.Fatalf("got %v, want an empty list", got)
	}
	if got := upcomingSessions(nil, "2026-04-01", 5); got == nil {
		t.Fatal("upcoming is nil, want an empty list")
	}
}

func TestUpNextStartsTomorrowAndListsOnlyPlannedSessions(t *testing.T) {
	sameTitles(t, "upcoming", upcomingSessions(dashSessions, "2026-03-10", 5), "tomorrow bike", "later run")
	sameTitles(t, "capped", upcomingSessions(dashSessions, "2026-03-10", 1), "tomorrow bike")
}

func TestDashboardGoalsComeByPriorityThenNearestDeadlineWithUndatedLast(t *testing.T) {
	in := []Goal{
		{Name: "b undated", Priority: "B"},
		{Name: "a late", Priority: "A", TargetDate: "2026-09-01"},
		{Name: "b soon", Priority: "B", TargetDate: "2026-04-01"},
		{Name: "a undated", Priority: "A"},
		{Name: "a soon", Priority: "A", TargetDate: "2026-05-01"},
	}
	got := dashboardGoals(in)
	want := []string{"a soon", "a late", "a undated", "b soon", "b undated"}
	for i := range want {
		if got[i].Name != want[i] {
			t.Fatalf("position %d: got %q, want %q", i, got[i].Name, want[i])
		}
	}
	if in[0].Name != "b undated" {
		t.Error("sorting changed the caller's slice")
	}
}
