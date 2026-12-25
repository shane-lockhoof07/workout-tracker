package internal_test

import (
	"encoding/json"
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
