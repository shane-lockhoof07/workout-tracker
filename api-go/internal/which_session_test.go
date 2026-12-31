package internal

import (
	"strings"
	"testing"
)

func TestAsksWhichSessionIsMeant(t *testing.T) {
	week := []PlannedSession{ // 2026-12-14 is a Monday
		{Date: "2026-12-14", Sport: "swim", Title: "Technique swim"},
		{Date: "2026-12-14", Sport: "run", Title: "Easy run"},
		{Date: "2026-12-16", Sport: "swim", Title: "Threshold swim"},
		{Date: "2026-12-17", Sport: "strength", Title: "Full body"},
		{Date: "2026-12-18", Sport: "swim", Title: "Easy swim"},
		{Date: "2026-12-19", Sport: "run", Title: "Tempo run"},
		{Date: "2026-12-20", Sport: "bike", Title: "Long ride"},
	}
	move := func(n int, to string) WeekAdjust { return WeekAdjust{Moves: []SessionMove{{n, to}}} }
	swims := "Which swim do you mean: “Technique swim” on Monday Dec 14 or “Threshold swim” on Wednesday Dec 16?"
	runs := "Which run do you mean: “Easy run” on Monday Dec 14 or “Tempo run” on Saturday Dec 19?"
	spoke := func(role, text string) []ChatTurn { return []ChatTurn{{role, text}} }
	for _, c := range []struct {
		msg  string
		adj  WeekAdjust
		said []ChatTurn
		ask  string
	}{
		{msg: "Move my swim to Friday.", adj: move(1, "2026-12-18"), ask: swims},
		{msg: "Move my swim to Friday.", adj: WeekAdjust{Moves: []SessionMove{{1, "2026-12-18"}, {3, "2026-12-18"}}}, ask: swims},
		{msg: "Drop the run.", adj: WeekAdjust{Remove: []int{2}}, ask: runs},
		{msg: "Swap my run for a ride.", adj: WeekAdjust{Add: []SessionAdd{{Date: "2026-12-14", Sport: "bike", Replaces: 2}}}, ask: runs},
		// Only one strength session, so only the run is in doubt.
		{msg: "Swap my run and my strength session.", adj: WeekAdjust{Moves: []SessionMove{{2, "2026-12-17"}, {4, "2026-12-14"}}}, ask: runs},
		{msg: "Swap my run and my strength session.", adj: WeekAdjust{Sports: []SportChange{{"run", "less"}}}, ask: runs},
		{msg: "Move my swim to Friday.", adj: move(1, "2026-12-18"), said: spoke("user", "I slept badly."), ask: swims},

		// The words, the week or the conversation say which.
		{msg: "Move Wednesday's swim to Tuesday.", adj: move(3, "2026-12-15")},
		{msg: "Move my swim on Wednesday to Tuesday.", adj: move(3, "2026-12-15")},
		{msg: "Move the swim from Monday to Tuesday.", adj: move(1, "2026-12-15")},
		{msg: "Move the threshold swim to Tuesday.", adj: move(3, "2026-12-15")},
		{msg: "Move my run, the short one, to Tuesday.", adj: move(2, "2026-12-15")},
		{msg: "Move the ride to Saturday.", adj: move(7, "2026-12-19")},
		{msg: "Drop all the runs.", adj: WeekAdjust{Remove: []int{2, 6}}},
		{msg: "Drop my swims.", adj: WeekAdjust{Remove: []int{1, 3, 5}}},
		{msg: "Drop tomorrow's session and keep the run.", adj: WeekAdjust{Remove: []int{4}}},
		{msg: "Move the run to Saturday.", adj: move(2, "2026-12-19")},
		{msg: "Move the swim to Tuesday.", adj: move(3, "2026-12-15"), said: spoke("assistant", "Wednesday's swim is a threshold set.")},
		// Nothing was picked.
		{msg: "My shoulder is killing me after yesterday's swim.", adj: WeekAdjust{AvoidSports: []string{"swim"}}},
		{msg: "What is the run for?", adj: WeekAdjust{Reply: "It builds endurance."}},
		{msg: "I loved the swim, make the week bigger.", adj: WeekAdjust{Volume: "more"}},
		{msg: "Move my swim to Friday.", adj: WeekAdjust{Moves: []SessionMove{{99, "2026-12-18"}}}},
	} {
		if got := whichSession(WeekBrief{Conversation: c.said}, week, c.msg, &c.adj); got != c.ask {
			t.Errorf("%q: asked %q, want %q", c.msg, got, c.ask)
		}
	}
	// Once answered, it isn't asked again; and the model's own question stands.
	adj := move(1, "2026-12-18")
	answered := WeekBrief{Answers: []WeekAnswer{{Question: swims, Answer: "The technique one"}}}
	if got := whichSession(answered, week, "Move my swim to Friday.", &adj); got != "" {
		t.Errorf("asked again: %q", got)
	}
	adj.Question = "Which one?"
	if got := whichSession(WeekBrief{}, week, "Move my swim to Friday.", &adj); got != "" {
		t.Errorf("asked over the model: %q", got)
	}

	// Two in doubt are asked about together.
	two := append([]PlannedSession{{Date: "2026-12-15", Sport: "strength", Title: "Upper body"}}, week...)
	adj = WeekAdjust{Remove: []int{1, 3}}
	got := whichSession(WeekBrief{}, two, "Drop my run and my strength session.", &adj)
	if !strings.HasPrefix(got, "Which run ") || !strings.Contains(got, "? And which strength session do you mean: “Upper body”") {
		t.Errorf("asked %q", got)
	}
}

func TestAFreeDaysSessionsMoveRatherThanGo(t *testing.T) {
	week := []PlannedSession{{Date: "2026-12-13"}, {Date: "2026-12-14"}, {Date: "2026-12-16"}}
	for msg, left := range map[string]int{
		"Family in town Sunday and Monday, can't train then.": 1, // the third was on no free day
		"Can't train Sunday and Monday, drop those sessions.": 3,
		"I'm away Sunday and Monday, cancel what's planned.":  3,
	} {
		adj := WeekAdjust{FreeDays: []string{"2026-12-13", "2026-12-14"}, Remove: []int{1, 2, 3}}
		keepFreed(week, msg, &adj)
		if len(adj.Remove) != left {
			t.Errorf("%q: removes %v", msg, adj.Remove)
		}
	}
}
