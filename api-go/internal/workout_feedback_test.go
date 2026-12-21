package internal

import (
	"strings"
	"testing"
	"time"
)

// What the athlete said on finishing a workout reaches the planner writing
// their next week, on the session it was about.

func feedbackWeek() ([]Activity, []PlannedSession, map[int]workoutFeedback) {
	planned, unplanned := 11, 12
	acts := []Activity{
		{ID: planned, Sport: "strength", StartTime: time.Date(2026, 9, 2, 18, 0, 0, 0, time.Local), DurationS: 3600, PlannedSessionID: new(int)},
		{ID: unplanned, Sport: "strength", StartTime: time.Date(2026, 9, 4, 18, 0, 0, 0, time.Local), DurationS: 2400},
	}
	lastWeek := []PlannedSession{{ID: 1, Date: "2026-09-02", Sport: "strength", DurationMin: 60,
		Status: "completed", LinkedActivity: &planned}}
	fb := feedbackByActivity([]WorkoutLog{
		{ActivityID: planned, Feel: "too_hard", Feedback: "Wrecked for two days, Sam Sample noticed"},
		{ActivityID: unplanned, Feel: "too_easy"},
		{ActivityID: 99}, // nothing said
	})
	return acts, lastWeek, fb
}

func TestLastWeeksFeedbackIsInTheBrief(t *testing.T) {
	acts, lastWeek, fb := feedbackWeek()
	b := BuildWeekBrief("2026-09-07", User{}, nil, nil, nil, acts, lastWeek, nil, nil,
		time.Date(2026, 9, 5, 12, 0, 0, 0, time.Local), fb)
	if len(b.LastWeek) != 1 || b.LastWeek[0]["feel"] != "too_hard" || b.LastWeek[0]["feedback"] == nil {
		t.Errorf("the planned session lost it: %v", b.LastWeek)
	}
	var unplanned map[string]any
	for _, m := range b.LastWeekActual {
		if m["planned"] == false {
			unplanned = m
		} else if m["feel"] != nil {
			t.Errorf("said twice, on the planned session and its activity: %v", m)
		}
	}
	if unplanned == nil || unplanned["feel"] != "too_easy" || unplanned["feedback"] != nil {
		t.Errorf("the unplanned workout lost it: %v", b.LastWeekActual)
	}
}

func TestThisWeeksFeedbackIsInTheBrief(t *testing.T) {
	acts, lastWeek, fb := feedbackWeek()
	got := summariseWeekSoFar(lastWeek, acts, "2026-08-31", "2026-09-05", fb)
	if len(got) != 2 || got[0]["feel"] != "too_hard" || got[1]["feel"] != "too_easy" {
		t.Errorf("%v", got)
	}
}

func TestFeedbackIsRedactedWithoutChangingTheBrief(t *testing.T) {
	acts, lastWeek, fb := feedbackWeek()
	b := BuildWeekBrief("2026-09-07", User{}, nil, nil, nil, acts, lastWeek, nil, nil,
		time.Date(2026, 9, 5, 12, 0, 0, 0, time.Local), fb)
	sent := b
	users := []User{{ID: 1, Name: "Alex Example", Username: "alex"}, {ID: 2, Name: "Sam Sample", Username: "sam"}}
	redactWeekFreeText(NewRedactor(users, 1, true), &sent)
	if s := sent.LastWeek[0]["feedback"].(string); strings.Contains(s, "Sam Sample") {
		t.Errorf("name leaked: %q", s)
	}
	if s := b.LastWeek[0]["feedback"].(string); !strings.Contains(s, "Sam Sample") {
		t.Errorf("the caller's brief was redacted too: %q", s)
	}
}
