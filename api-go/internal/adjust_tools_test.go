package internal_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"workout-tracker/internal"
)

// toolApp is splitApp with a model that reads messages with tools: each turn
// gets what the tools said last.
func toolApp(t *testing.T, turn func(n int, heard string, msgs []internal.ToolMessage) internal.ToolMessage) (*internal.API, *[]string) {
	t.Helper()
	a, _, _ := splitApp(t, internal.WeekAdjust{})
	savedWeek(t, a)
	var paths []string
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		var body struct {
			Messages []internal.ToolMessage `json:"messages"`
		}
		json.NewDecoder(r.Body).Decode(&body)
		switch {
		case r.URL.Path == "/adjust":
			json.NewEncoder(w).Encode(internal.WeekAdjust{FreeDays: []string{"2026-12-18"}})
		case r.URL.Path == "/adjust_turn" && turn != nil:
			heard := ""
			if len(body.Messages) > 0 {
				heard = body.Messages[len(body.Messages)-1].Content
			}
			n++
			json.NewEncoder(w).Encode(turn(n, heard, body.Messages))
		default:
			http.Error(w, `{"detail":"no"}`, http.StatusServiceUnavailable)
		}
	}))
	t.Cleanup(srv.Close)
	a.Planner, a.ReadWithTools = internal.NewPlannerClient(srv.URL), true
	return a, &paths
}

func use(calls ...string) internal.ToolMessage {
	var m internal.ToolMessage
	for i := 0; i < len(calls); i += 2 {
		var c internal.ToolCall
		c.Function.Name, c.Function.Arguments = calls[i], json.RawMessage(calls[i+1])
		m.ToolCalls = append(m.ToolCalls, c)
	}
	return m
}

func say(s string) internal.ToolMessage { return internal.ToolMessage{Content: s} }

func ask(t *testing.T, a *internal.API, msg string) internal.ChatResponse {
	t.Helper()
	var res internal.ChatResponse
	post(t, a.ChatForTest, internal.ChatRequest{WeekStart: week, Message: msg}, &res)
	return res
}

func TestToolsShowTheWeekAndChangeNothingUntilAgreed(t *testing.T) {
	a, _ := toolApp(t, func(n int, heard string, _ []internal.ToolMessage) internal.ToolMessage {
		switch n {
		case 1:
			return use("keep_free", `{"date":"2026-12-16"}`)
		case 2:
			if !strings.Contains(heard, "2026-12-16 Wednesday: free") || !strings.Contains(heard, "hours in all") {
				t.Errorf("the model was not shown the week:\n%s", heard)
			}
			return say("I moved everything for you!")
		}
		return say("")
	})
	res := ask(t, a, "nothing Wednesday")
	if res.Adjust == nil || len(res.Understood) != 1 || !strings.Contains(res.Understood[0], "Wednesday") {
		t.Fatalf("%+v", res)
	}
	if res.Reply.Proposal != nil || strings.Contains(res.Reply.Text, "I moved") {
		t.Errorf("claimed a change nobody agreed to: %q", res.Reply.Text)
	}
}

func TestWrongToolCallsChangeNothingAndSayWhy(t *testing.T) {
	a, _ := toolApp(t, func(n int, _ string, msgs []internal.ToolMessage) internal.ToolMessage {
		if n == 1 {
			return use("keep_free", `{"date":"Tuesday"}`, "keep_free", `{"date":"2026-12-05"}`, "remove_session", `{"session":99}`,
				"leave_out_sport", `{"sport":"chess"}`, "limit_day", `{"date":"2026-12-16"}`, "fly", `{}`, "change_volume", `{"volume":"huge"}`)
		}
		for _, m := range msgs[1:] {
			if m.Role == "tool" && !strings.HasPrefix(m.Content, "Error:") {
				t.Errorf("%s was accepted: %s", m.ToolName, m.Content)
			}
		}
		return say("Your week has none of that.")
	})
	res := ask(t, a, "do odd things")
	if res.Adjust != nil || res.Reply.Text != "Your week has none of that." {
		t.Errorf("%+v", res)
	}
}

func TestAMistakeCanBeTakenBack(t *testing.T) {
	a, _ := toolApp(t, func(n int, _ string, _ []internal.ToolMessage) internal.ToolMessage {
		switch n {
		case 1:
			return use("change_volume", `{"volume":"less"}`, "make_easy", `{}`)
		case 2:
			return use("start_over", `{}`, "change_volume", `{"volume":"more"}`)
		}
		return say("Done.")
	})
	res := ask(t, a, "a bigger week")
	if len(res.Understood) != 1 || !strings.Contains(res.Understood[0], "bigger") {
		t.Errorf("%v", res.Understood)
	}
}

func TestASessionMovedBackIsNotMoved(t *testing.T) {
	var last internal.PlannedSession
	num := 0
	a, _ := toolApp(t, func(n int, heard string, _ []internal.ToolMessage) internal.ToolMessage {
		switch n {
		case 1:
			return use("move_session", fmt.Sprintf(`{"session":%d,"date":"2026-12-16"}`, num))
		case 2:
			if !strings.Contains(heard, "Move ") {
				t.Errorf("the first move was not made:\n%s", heard)
			}
			return use("move_session", fmt.Sprintf(`{"session":%d,"date":%q}`, num, last.Date))
		case 3:
			if strings.Contains(heard, "Changes so far") || !strings.Contains(heard, "The week would be") {
				t.Errorf("the model was not shown the week as planned:\n%s", heard)
			}
		}
		return say("It stays where it was.")
	})
	for _, s := range a.S.Sessions(1) { // the last day's one session has the highest number
		if s.Status == "planned" && s.Date >= week && s.Date <= "2026-12-19" {
			num++
			if s.Date > last.Date {
				last = s
			}
		}
	}
	if last.Date <= "2026-12-16" {
		t.Fatalf("no session late in the week to move: %+v", last)
	}
	if res := ask(t, a, "leave it after all"); res.Adjust != nil || len(res.Understood) != 0 {
		t.Errorf("still moves it: %v", res.Understood)
	}
}

func TestATestAndASessionOfItsSportFitOnOneDay(t *testing.T) {
	a, _ := toolApp(t, func(n int, _ string, _ []internal.ToolMessage) internal.ToolMessage {
		if n == 1 {
			return use("add_session", `{"date":"2026-12-18","sport":"bike","test":"ftp_20"}`,
				"add_session", `{"date":"2026-12-18","sport":"bike","minutes":30}`,
				// the ride again, longer: a correction
				"add_session", `{"date":"2026-12-18","sport":"bike","test":"none","minutes":45}`)
		}
		return say("Both are in.")
	})
	res := ask(t, a, "an FTP test and an easy ride Friday")
	if res.Adjust == nil || len(res.Adjust.Add) != 2 || res.Adjust.Add[0].Test != "ftp_20" || res.Adjust.Add[1].Minutes != 45 {
		t.Errorf("%v", res.Understood)
	}
}

func TestAskingEndsTheReading(t *testing.T) {
	turns := 0
	a, _ := toolApp(t, func(n int, _ string, _ []internal.ToolMessage) internal.ToolMessage {
		turns = n
		return use("ask", `{"question":"More riding, or less?"}`)
	})
	if res := ask(t, a, "worried about the bike"); res.Reply.Text != "More riding, or less?" || res.Adjust != nil || turns != 1 {
		t.Errorf("%q after %d turns", res.Reply.Text, turns)
	}
}

func TestASilentModelIsToldOnceToCarryOn(t *testing.T) {
	var last string
	a, _ := toolApp(t, func(n int, heard string, _ []internal.ToolMessage) internal.ToolMessage {
		last = heard
		if n == 1 {
			return say("")
		}
		return say("It sets your zones.")
	})
	if res := ask(t, a, "Why the FTP test?"); res.Reply.Text != "It sets your zones." || !strings.HasPrefix(last, "Carry on") {
		t.Errorf("%q, told %q", res.Reply.Text, last)
	}
}

func TestAFalseClaimIsSentBackOnce(t *testing.T) {
	const bluff = "I removed all your swims."
	for _, x := range []struct {
		name   string
		second internal.ToolMessage
		swims  bool   // left out in the end
		text   string // what the athlete is told, when nothing changes
		turns  int
	}{
		{"put right", use("leave_out_sport", `{"sport":"swim"}`), true, "", 3},
		{"owns up", say("Your week has no swims to take out."), false, "Your week has no swims to take out.", 2},
		{"asks", use("ask", `{"question":"Which swim?"}`), false, "Which swim?", 2},
		{"insists", say(bluff), false, "I didn't find a change", 2},
	} {
		turns, told := 0, ""
		a, _ := toolApp(t, func(n int, heard string, msgs []internal.ToolMessage) internal.ToolMessage {
			turns = n
			switch n {
			case 1:
				return say(bluff)
			case 2:
				told = heard
				if len(msgs) != 2 || msgs[0].Content != bluff {
					t.Errorf("%s: it can't see what it said: %+v", x.name, msgs)
				}
				return x.second
			}
			return say("The swims are out.")
		})
		res := ask(t, a, "my shoulder is sore")
		if !strings.HasPrefix(told, "Nothing has changed") || turns != x.turns {
			t.Errorf("%s: %d turns, told %q", x.name, turns, told)
		}
		if got := res.Adjust != nil && len(res.Adjust.AvoidSports) == 1; got != x.swims {
			t.Errorf("%s: %+v", x.name, res)
		}
		if !x.swims && (res.Adjust != nil || !strings.HasPrefix(res.Reply.Text, x.text)) {
			t.Errorf("%s: %q", x.name, res.Reply.Text)
		}
	}
}

func TestATrueClaimIsNotSentBack(t *testing.T) {
	turns := 0
	a, _ := toolApp(t, func(n int, _ string, _ []internal.ToolMessage) internal.ToolMessage {
		if turns = n; n == 1 {
			return use("leave_out_sport", `{"sport":"swim"}`)
		}
		return say("I removed all your swims.")
	})
	if res := ask(t, a, "my shoulder is sore"); res.Adjust == nil || turns != 2 {
		t.Errorf("%d turns: %+v", turns, res)
	}
}

func TestWhenToolsFailTheMessageIsReadInOneCall(t *testing.T) {
	endless := func(int, string, []internal.ToolMessage) internal.ToolMessage { return use("make_easy", `{}`) }
	for name, turn := range map[string]func(int, string, []internal.ToolMessage) internal.ToolMessage{"no such model": nil, "never finishes": endless} {
		a, paths := toolApp(t, turn)
		res := ask(t, a, "Friday off")
		if len(res.Understood) != 1 || !strings.Contains(res.Understood[0], "Friday") || (*paths)[len(*paths)-1] != "/adjust" {
			t.Errorf("%s: %v %v", name, res.Understood, *paths)
		}
	}
}

func TestToolsAreOffUnlessAsked(t *testing.T) {
	a, paths := toolApp(t, nil)
	a.ReadWithTools = false
	ask(t, a, "Friday off")
	for _, p := range *paths {
		if p == "/adjust_turn" {
			t.Error("used tools")
		}
	}
}
