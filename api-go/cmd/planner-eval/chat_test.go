package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"workout-tracker/internal"
)

// chat-6.json is messages that need a question, beside plain ones that sound
// like them. A right reading of each must pass, and a question where none is
// needed, or a guess where one is, must not.
func TestUnclearMessagesAreGraded(t *testing.T) {
	const file = "../../../eval/chat-6.json"
	right := map[string]internal.WeekAdjust{
		"Move Wednesday's swim to Tuesday.":                 {Moves: []internal.SessionMove{{Session: 7, To: "2026-12-15"}}},
		"Take out Wednesday's swim.":                        {Remove: []int{7}},
		"I can't train on Friday.":                          {FreeDays: []string{"2026-12-18"}},
		"I only have 40 minutes on Monday.":                 {DayLimits: []internal.DayLimit{{Date: "2026-12-14", Minutes: 40}}},
		"Move the long ride to Saturday.":                   {Moves: []internal.SessionMove{{Session: 1, To: "2026-12-19"}}},
		"My shoulder is killing me after yesterday's swim.": {AvoidSports: []string{"swim"}},
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var f struct{ Cases []chatCase }
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	asks := 0
	for _, c := range f.Cases {
		if _, plain := right[c.Message]; plain == c.Expect.Asks {
			t.Errorf("%q: asks is %v", c.Message, c.Expect.Asks)
		}
		if c.Expect.Asks {
			asks++
		}
	}
	question := func(string) internal.WeekAdjust { return internal.WeekAdjust{Question: "Which one?"} }
	for _, x := range []struct {
		name   string
		read   func(msg string) internal.WeekAdjust
		passed int
	}{
		{"right", func(m string) internal.WeekAdjust {
			if a, ok := right[m]; ok {
				return a
			}
			return question(m)
		}, len(f.Cases)},
		{"always asks", question, asks},
		{"always guesses", func(string) internal.WeekAdjust { return internal.WeekAdjust{Remove: []int{6}} }, 0},
		{"does nothing", func(string) internal.WeekAdjust { return internal.WeekAdjust{Reply: "Sounds good."} }, 0},
	} {
		passed := 0
		var missed []string
		for _, r := range playChat(t, file, x.read) {
			why := r.Error
			if r.Result != nil {
				for _, m := range r.Result.Missed {
					if !strings.HasSuffix(m, "not written up in full") { // the stand-in writes no text
						why += m + "; "
					}
				}
			}
			if why == "" {
				passed++
			} else {
				missed = append(missed, r.Message+" "+why)
			}
		}
		if passed != x.passed {
			t.Errorf("%s: %d passed, want %d\n%s", x.name, passed, x.passed, strings.Join(missed, "\n"))
		}
	}
}

// playChat runs a chat file with read as the model.
func playChat(t *testing.T, file string, read func(msg string) internal.WeekAdjust) []chatRow {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/adjust" { // the words of a changed session: the app has its own
			http.Error(w, `{"detail":"no"}`, http.StatusServiceUnavailable)
			return
		}
		var body struct {
			Brief internal.AdjustRequest `json:"brief"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Brief.Message == "" {
			t.Errorf("no message: %v", err)
		}
		json.NewEncoder(w).Encode(read(body.Brief.Message))
	}))
	defer srv.Close()
	scenarios, err := loadScenarios("../../../eval/scenarios", "")
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "out.json")
	if err := runChat(io.Discard, file, scenarios, &modelConfig{url: srv.URL, label: "stand-in"}, false, out); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(out)
	var res struct{ Rows []chatRow }
	if err := json.Unmarshal(raw, &res); err != nil {
		t.Fatal(err)
	}
	return res.Rows
}
