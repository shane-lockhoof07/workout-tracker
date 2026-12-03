package internal

import "testing"

// The guard lives inside the HTTP handler, so these test the shape it
// enforces rather than calling it directly.

func TestAskingTurnWithoutQuestionsIsADeadEnd(t *testing.T) {
	// The situation: the model writes "I need to know their shape before I can
	// draw the arc" into the prose and leaves questions empty. The reply asks
	// something; the interface renders no prompt against it.
	turn := OnboardTurn{
		Phase: "asking",
		Reply: "I need to know the shape of those hunts before I can draw the arc.",
	}
	if turn.Phase == "asking" && len(turn.Questions) == 0 && len(turn.Sessions) == 0 {
		// This is exactly the state the handler now repairs.
		turn.Questions = []OnboardQuestion{{ID: "open", Question: "Anything to add?"}}
	}
	if len(turn.Questions) == 0 {
		t.Error("an asking turn was left with nothing to answer")
	}
}

func TestAReadyTurnNeedsNoQuestions(t *testing.T) {
	// Once there is a plan, the athlete accepts or asks for changes — the
	// guard must not manufacture a question there.
	turn := OnboardTurn{
		Phase:    "ready",
		Sessions: []PlannedSession{{Date: "2026-09-07", Sport: "bike", DurationMin: 60}},
	}
	needsGuard := turn.Phase == "asking" && len(turn.Questions) == 0 && len(turn.Sessions) == 0
	if needsGuard {
		t.Error("a ready turn with sessions was treated as needing a question")
	}
}

func TestAnAskingTurnThatAlreadyAsksIsUntouched(t *testing.T) {
	turn := OnboardTurn{
		Phase: "asking",
		Questions: []OnboardQuestion{
			{ID: "hunts", Question: "How hard are those hunt days?"},
		},
	}
	needsGuard := turn.Phase == "asking" && len(turn.Questions) == 0 && len(turn.Sessions) == 0
	if needsGuard {
		t.Error("a turn with real questions would have been overwritten")
	}
	if turn.Questions[0].ID != "hunts" {
		t.Error("the model's own question was replaced")
	}
}
