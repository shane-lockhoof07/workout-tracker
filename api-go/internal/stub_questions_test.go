package internal

import "testing"

func askedIDs(t OnboardTurn) []string {
	var out []string
	for _, q := range t.Questions {
		out = append(out, q.ID)
	}
	return out
}

func has(ids []string, id string) bool {
	for _, x := range ids {
		if x == id {
			return true
		}
	}
	return false
}

func TestStubDoesNotAskWhatItAlreadyKnows(t *testing.T) {
	// The complaint from production: it asked "how would you describe your
	// training background?" of an athlete whose profile already said
	// experienced, with three events and a stated weekly volume.
	profile := map[string]any{
		"experience":           "experienced",
		"typical_weekly_hours": 10.0,
		"events": []map[string]any{
			{"name": "Lakeside 70.3", "kind": "triathlon_70.3"},
		},
	}
	got := askedIDs(StubOnboard("", nil, profile))

	for _, unwanted := range []string{"background", "focus", "availability"} {
		if has(got, unwanted) {
			t.Errorf("asked %q despite it being in the profile: %v", unwanted, got)
		}
	}
	// Injuries and bad stretches are not in any data, so this one stands.
	if !has(got, "concerns") {
		t.Errorf("did not ask about concerns: %v", got)
	}
}

// askedOver walks a whole conversation, collecting every question asked. The
// stub serves one per turn, so a single call only reveals the first.
func askedOver(profile map[string]any, turns int) []string {
	var out []string
	// The client sends history WITHOUT the message it is sending, appending it
	// only after the reply lands. Passing both would double-count the answer
	// and skip a question.
	var history []ChatMessage
	msg := ""
	for i := 0; i < turns; i++ {
		t := StubOnboard(msg, history, profile)
		if len(t.Questions) == 0 {
			break
		}
		out = append(out, t.Questions[0].ID)
		if msg != "" {
			history = append(history, ChatMessage{Role: "user", Text: msg})
		}
		history = append(history, ChatMessage{Role: "assistant", Text: t.Reply})
		msg = "an answer"
	}
	return out
}

func TestStubStillAsksWhatIsMissing(t *testing.T) {
	got := askedOver(map[string]any{}, 6)
	for _, want := range []string{"background", "focus", "availability", "concerns"} {
		if !has(got, want) {
			t.Errorf("an empty profile never asked %q across the conversation: %v", want, got)
		}
	}
}

func TestStubAsksOnlyTheGapsInAPartialProfile(t *testing.T) {
	profile := map[string]any{
		"experience": "competitive",
		// No events, no stated hours.
	}
	got := askedOver(profile, 6)
	if has(got, "background") {
		t.Errorf("asked about a known background: %v", got)
	}
	if !has(got, "focus") || !has(got, "availability") {
		t.Errorf("did not ask the genuinely unknown things: %v", got)
	}
}

func TestAFullProfileAsksFewQuestions(t *testing.T) {
	// The whole point: someone whose data is complete should reach a plan
	// after one question, not four.
	profile := map[string]any{
		"experience":           "experienced",
		"typical_weekly_hours": 10.0,
		"events": []map[string]any{
			{"name": "Lakeside 70.3", "kind": "triathlon_70.3"},
		},
	}
	got := askedOver(profile, 6)
	if len(got) > 1 {
		t.Errorf("asked %d questions of a complete profile: %v", len(got), got)
	}
}

func TestWeeklyHoursSurvivesAJSONRoundTrip(t *testing.T) {
	// The profile is float64 in Go and still float64 after JSON, but an int
	// literal would fail the assertion silently and reintroduce the question.
	for _, v := range []any{10.0, float64(8), 12.5} {
		profile := map[string]any{"typical_weekly_hours": v, "experience": "experienced"}
		if has(askedIDs(StubOnboard("", nil, profile)), "availability") {
			t.Errorf("asked about availability with hours = %v (%T)", v, v)
		}
	}
}
