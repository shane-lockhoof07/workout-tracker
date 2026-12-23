package internal_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"workout-tracker/demo"
	"workout-tracker/internal"
)

// splitApp is the app on demo data, on a Saturday, with the new planner on
// and a model stand-in that reads every message as adj and writes a cue for
// every part.
func splitApp(t *testing.T, adj internal.WeekAdjust) (*internal.API, *demo.MemStore, *[]string) {
	t.Helper()
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.URL.Path)
		switch r.URL.Path {
		case "/adjust":
			var body struct {
				Brief internal.AdjustRequest `json:"brief"`
			}
			json.NewDecoder(r.Body).Decode(&body)
			for _, c := range body.Brief.Conversation {
				calls = append(calls, c.Role+": "+c.Text)
			}
			json.NewEncoder(w).Encode(adj)
		case "/choose": // the last of each choice's options, and one that was not offered
			var body struct {
				Brief internal.ChooseRequest `json:"brief"`
			}
			json.NewDecoder(r.Body).Decode(&body)
			out := []map[string]any{}
			for i, s := range body.Brief.Sessions {
				if s.N != i+1 { // a small model would renumber its answers
					t.Errorf("%s: session %d of the request is numbered %d", r.URL.Path, i+1, s.N)
				}
				picks := []string{"session=sprints-to-failure"}
				for _, c := range s.Choices {
					picks = append(picks, c.Options[len(c.Options)-1].ID)
				}
				out = append(out, map[string]any{"n": s.N, "picks": picks})
			}
			json.NewEncoder(w).Encode(map[string]any{"sessions": out})
		case "/repick": // the second option for what the message names
			var body struct {
				Brief internal.RepickRequest `json:"brief"`
			}
			json.NewDecoder(r.Body).Decode(&body)
			out := []map[string]any{}
			for i, s := range body.Brief.Sessions {
				if s.N != i+1 { // a small model would renumber its answers
					t.Errorf("%s: session %d of the request is numbered %d", r.URL.Path, i+1, s.N)
				}
				picks := []string{"lower=made-up"}
				for _, c := range s.Choices {
					if c.Now != c.Options[0].ID {
						http.Error(w, "now is not marked", 500)
						return
					}
					if strings.Contains(body.Brief.Message, c.Slot) {
						picks = append(picks, c.Options[1].ID)
					}
				}
				out = append(out, map[string]any{"n": s.N, "picks": picks})
			}
			json.NewEncoder(w).Encode(map[string]any{"sessions": out})
		case "/write":
			var body struct {
				Brief internal.WriteRequest `json:"brief"`
			}
			json.NewDecoder(r.Body).Decode(&body)
			var res internal.WriteResult
			for i, s := range body.Brief.Sessions {
				if s.N != i+1 { // a small model would renumber its answers
					t.Errorf("%s: session %d of the request is numbered %d", r.URL.Path, i+1, s.N)
				}
				out := internal.WrittenSession{N: s.N, Title: "Written " + s.Sport, Why: "Because."}
				for range s.Parts {
					out.Parts = append(out.Parts, "Stay relaxed")
				}
				res.Sessions = append(res.Sessions, out)
			}
			json.NewEncoder(w).Encode(res)
		default:
			http.Error(w, "unexpected call", 500)
		}
	}))
	t.Cleanup(srv.Close)
	now := time.Date(2026, 12, 12, 9, 0, 0, 0, time.FixedZone("MST", -7*3600))
	store := demo.NewStore(now, nil)
	return &internal.API{S: store, Planner: internal.NewPlannerClient(srv.URL), SplitWeeks: true}, store, &calls
}

func post(t *testing.T, h http.HandlerFunc, body any, out any) {
	t.Helper()
	b, _ := json.Marshal(body)
	w := httptest.NewRecorder()
	h(w, internal.WithUser(httptest.NewRequest("POST", "/", bytes.NewReader(b)), 1))
	if w.Code != 200 {
		t.Fatalf("%d: %s", w.Code, w.Body)
	}
	if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
		t.Fatal(err)
	}
}

const week = "2026-12-13"

func savedWeek(t *testing.T, a *internal.API) {
	var res struct{ Saved bool }
	post(t, a.WeekForTest, map[string]any{"week_start": week, "mode": "commit", "replace": true}, &res)
	if !res.Saved {
		t.Fatal("week not saved")
	}
}

func minutes(ss []internal.PlannedSession) (n int) {
	for _, s := range ss {
		n += s.DurationMin
	}
	return
}

// Nothing moves until the athlete has seen what was understood.
func TestChatReadsBackThenChangesThenWrites(t *testing.T) {
	a, _, calls := splitApp(t, internal.WeekAdjust{Volume: "more"})
	savedWeek(t, a)

	var read internal.ChatResponse
	post(t, a.ChatForTest, internal.ChatRequest{WeekStart: week, Message: "I have extra time off"}, &read)
	if len(read.Understood) != 1 || !strings.Contains(read.Understood[0], "bigger") || read.Adjust == nil {
		t.Fatalf("understood %v", read.Understood)
	}
	if read.Reply.Proposal != nil {
		t.Error("the week changed before it was confirmed")
	}

	*calls = nil
	var done internal.ChatResponse
	post(t, a.ChatForTest, internal.ChatRequest{WeekStart: week, Message: "I have extra time off",
		Sessions: read.Sessions, Adjust: read.Adjust}, &done)
	if len(*calls) != 0 {
		t.Errorf("making an agreed change called the model: %v", *calls)
	}
	if done.Reply.Proposal == nil || len(done.Reply.Proposal.Changes) == 0 || len(done.Write) == 0 {
		t.Fatalf("no change proposed: %+v", done.Reply)
	}
	if minutes(done.Sessions) <= minutes(read.Sessions) {
		t.Error("the week did not grow")
	}

	var written internal.ChatResponse
	post(t, a.ChatForTest, internal.ChatRequest{WeekStart: week, Sessions: done.Sessions, Write: done.Write}, &written)
	if len(written.Sessions) != len(done.Sessions) || minutes(written.Sessions) != minutes(done.Sessions) {
		t.Error("writing changed the plan")
	}
	for _, s := range written.Sessions {
		for _, id := range done.Write {
			if s.ID == id && !strings.Contains(s.Description, "Stay relaxed") {
				t.Errorf("%s was not written", s.Title)
			}
		}
	}
}

func TestChatAnswersAQuestionWithoutTouchingTheWeek(t *testing.T) {
	a, _, _ := splitApp(t, internal.WeekAdjust{Volume: "same", Reply: "It sets your zones."})
	savedWeek(t, a)
	var res internal.ChatResponse
	post(t, a.ChatForTest, internal.ChatRequest{WeekStart: week, Message: "Why the FTP test?"}, &res)
	if res.Reply.Text != "It sets your zones." || res.Adjust != nil || res.Reply.Proposal != nil {
		t.Errorf("%+v", res)
	}
}

// The week dialog: read, then write with what was agreed.
func TestWeekDialogConfirmsTheRequest(t *testing.T) {
	a, _, calls := splitApp(t, internal.WeekAdjust{FreeDays: []string{"2026-12-16"}})
	var read struct {
		Confirm    bool
		Understood []string
		Adjust     internal.WeekAdjust
	}
	post(t, a.WeekForTest, map[string]any{"week_start": week, "mode": "read", "context": "nothing Wednesday"}, &read)
	if !read.Confirm || len(read.Understood) != 1 || !strings.Contains(read.Understood[0], "Wednesday") {
		t.Fatalf("%+v", read)
	}
	*calls = nil
	var res struct{ Sessions []internal.PlannedSession }
	post(t, a.WeekForTest, map[string]any{"week_start": week, "mode": "propose", "context": "nothing Wednesday",
		"adjust": read.Adjust}, &res)
	for _, c := range *calls {
		if c == "/adjust" {
			t.Error("read the request again after it was agreed")
		}
	}
	if len(res.Sessions) == 0 {
		t.Fatal("no week")
	}
	for _, s := range res.Sessions {
		if s.Date == "2026-12-16" {
			t.Errorf("%s on the free day", s.Title)
		}
	}
}

// Filling a block uses the same planner as writing one week.
func TestFillingABlockUsesTheNewPlanner(t *testing.T) {
	a, _, calls := splitApp(t, internal.WeekAdjust{})
	block := &internal.TrainingBlock{UserID: 1, Status: "active", StartDate: "2026-12-20", EndDate: "2027-01-02",
		Weeks: []internal.BlockWeek{
			{Index: 1, WeekStart: "2027-03-07", Phase: "build", Hours: 7},
			{Index: 2, WeekStart: "2027-03-14", Phase: "build", Hours: 7.5},
		}}
	res := a.FillForTest(1, block, 0)
	if res.WeeksFilled != 2 || res.Stubbed {
		t.Fatalf("%+v", res)
	}
	for _, c := range *calls {
		if c != "/write" && c != "/choose" {
			t.Errorf("filling called %s", c)
		}
	}
	for i, w := range res.PerWeek {
		if want := block.Weeks[i].Hours; w.Hours < want-0.6 || w.Hours > want+0.6 {
			t.Errorf("week %d: %.1f h, the block says %.1f", i+1, w.Hours, want)
		}
	}
	for _, s := range res.Sessions {
		if s.TestKind == "" && !strings.Contains(s.Description, "Stay relaxed") {
			t.Errorf("%s was not written up", s.Title)
		}
	}
}

// The model picks what goes into the week, and what it writes is for that.
func TestTheModelChoosesTheWorkouts(t *testing.T) {
	a, _, calls := splitApp(t, internal.WeekAdjust{})
	week := func() []internal.PlannedSession {
		var out struct {
			Sessions []internal.PlannedSession `json:"sessions"`
		}
		post(t, a.WeekForTest, map[string]any{"week_start": "2026-12-13", "mode": "propose"}, &out)
		if len(out.Sessions) == 0 {
			t.Fatal("no week")
		}
		return out.Sessions
	}
	chosen := week()
	if got := strings.Join(*calls, " "); !strings.HasPrefix(got, "/choose /write") {
		t.Errorf("calls: %s", got)
	}
	a.StructureOnly = true
	plain := week()
	if len(plain) != len(chosen) {
		t.Fatalf("%d sessions, not %d", len(chosen), len(plain))
	}
	changed := 0
	for i, s := range chosen {
		if s.Date != plain[i].Date || s.Sport != plain[i].Sport || s.DurationMin != plain[i].DurationMin {
			t.Errorf("a pick moved the week: %+v", s)
		}
		if s.Recipe != plain[i].Recipe {
			changed++
		}
		if strings.Contains(s.Recipe, "sprints-to-failure") {
			t.Errorf("made up: %s", s.Recipe)
		}
		for _, b := range s.Blocks {
			for _, e := range b.Exercises {
				if !strings.Contains(strings.ToLower(s.Description), strings.ToLower(e.Name)) && e.Name != "Main lift" {
					t.Errorf("%s is in the sets but not the text: %s", e.Name, s.Description)
				}
			}
		}
	}
	if changed == 0 {
		t.Error("no pick was used")
	}
}

// "Swap the squats for lunges": one part of one session changes, after the
// athlete has seen what into, and nothing else does.
func TestChatChangesWhatIsInAWorkout(t *testing.T) {
	a, store, calls := splitApp(t, internal.WeekAdjust{Volume: "same", Workouts: []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 99}})
	savedWeek(t, a)
	_ = store
	var read internal.ChatResponse
	post(t, a.ChatForTest, internal.ChatRequest{WeekStart: week, Message: "something else for lower"}, &read)
	if len(read.Understood) == 0 || read.Adjust == nil || len(read.Adjust.Picks) != len(read.Understood) {
		t.Fatalf("understood %v, picks %+v", read.Understood, read.Adjust)
	}
	for _, u := range read.Understood {
		if !strings.Contains(u, " instead of ") || strings.Contains(u, "needs:") {
			t.Errorf("%s", u)
		}
	}
	*calls = nil
	var done internal.ChatResponse
	post(t, a.ChatForTest, internal.ChatRequest{WeekStart: week, Message: "something else for lower",
		Sessions: read.Sessions, Adjust: read.Adjust}, &done)
	if len(*calls) != 0 || done.Reply.Proposal == nil {
		t.Fatalf("calls %v, %+v", *calls, done.Reply)
	}
	if n := len(done.Reply.Proposal.Changes); n != len(read.Understood) || len(done.Write) != n {
		t.Errorf("%d changes and %d to write, for %v", n, len(done.Write), read.Understood)
	}
	for _, c := range done.Reply.Proposal.Changes {
		if c.Kind != "changed" || c.From == "" || c.To == "" || strings.Contains(c.From, ",") {
			t.Errorf("%+v", c)
		}
	}
	for i, s := range done.Sessions {
		if o := read.Sessions[i]; o.Date != s.Date || o.StartTime != s.StartTime || o.DurationMin != s.DurationMin {
			t.Errorf("%s moved or changed length", s.Title)
		}
	}
	// With nothing on offer, it says so and changes nothing.
	var none internal.ChatResponse
	post(t, a.ChatForTest, internal.ChatRequest{WeekStart: week, Message: "more yoga"}, &none)
	if none.Adjust != nil || !strings.Contains(none.Reply.Text, "couldn't find") {
		t.Errorf("%+v", none)
	}
}

// Dropping a session says nothing about the others, so they stay put.
func TestDroppingASessionMovesNothingElse(t *testing.T) {
	a, _, _ := splitApp(t, internal.WeekAdjust{})
	savedWeek(t, a)
	var start internal.ChatResponse
	post(t, a.ChatForTest, internal.ChatRequest{WeekStart: week, Message: "hello"}, &start)
	if len(start.Sessions) < 4 {
		t.Fatalf("only %d sessions", len(start.Sessions))
	}
	for n := 1; n <= len(start.Sessions); n++ {
		var done internal.ChatResponse
		post(t, a.ChatForTest, internal.ChatRequest{WeekStart: week, Message: "drop it", Sessions: start.Sessions,
			Adjust: &internal.WeekAdjust{Remove: []int{n}}}, &done)
		want := append(append([]internal.PlannedSession{}, start.Sessions[:n-1]...), start.Sessions[n:]...)
		if len(done.Sessions) != len(want) || len(done.Write) != 0 {
			t.Fatalf("dropping %d left %d sessions, %d to write", n, len(done.Sessions), len(done.Write))
		}
		for i, s := range done.Sessions {
			if w := want[i]; s.Date != w.Date || s.StartTime != w.StartTime || s.Title != w.Title || s.Description != w.Description {
				t.Errorf("dropping %d: %s %s is now %s %s", n, w.Date, w.Title, s.Date, s.Title)
			}
		}
	}
}

// A test is added through the chat, with the earlier messages passed on, and
// survives being applied to the calendar.
func TestChatAddsATest(t *testing.T) {
	a, store, calls := splitApp(t, internal.WeekAdjust{Volume: "same", Reply: "I will add it.",
		Add: []internal.SessionAdd{
			{Date: "2026-12-14", Sport: "run", Test: "run_time_trial", Miles: 1},
			{Date: "2026-12-18", Sport: "run", Test: "run_time_trial", Miles: 3.1},
		}})
	savedWeek(t, a)
	var read, done internal.ChatResponse
	post(t, a.ChatForTest, internal.ChatRequest{WeekStart: week, Message: "Make those changes",
		History: []internal.ChatMessage{{Role: "user", Text: "A mile on Monday?"}}}, &read)
	if read.Adjust == nil || len(read.Understood) < 2 || strings.Contains(read.Reply.Text, "I will add") {
		t.Fatalf("%+v", read)
	}
	if !strings.Contains(strings.Join(*calls, "|"), "user: A mile on Monday?") {
		t.Errorf("the conversation was not sent: %v", *calls)
	}
	post(t, a.ChatForTest, internal.ChatRequest{WeekStart: week, Sessions: read.Sessions, Adjust: read.Adjust}, &done)
	ids := map[int]bool{}
	for _, s := range done.Sessions {
		if s.ID == 0 || ids[s.ID] {
			t.Errorf("%s has id %d", s.Title, s.ID)
		}
		ids[s.ID] = true
	}
	var ok map[string]any
	post(t, a.ApplyForTest, map[string]any{"sessions": done.Sessions}, &ok)
	saved := map[string]string{}
	for _, s := range store.Sessions(1) {
		if s.TestKind == "run_time_trial" {
			saved[s.Date] = s.Title
		}
	}
	if saved["2026-12-14"] != "Mile time trial" || saved["2026-12-18"] != "5k time trial" {
		t.Errorf("saved %v", saved)
	}
}

func TestChatDoesNotClaimAChangeItDidNotMake(t *testing.T) {
	a, _, _ := splitApp(t, internal.WeekAdjust{Volume: "same", Reply: "I will add the test to your Monday run."})
	savedWeek(t, a)
	var res internal.ChatResponse
	post(t, a.ChatForTest, internal.ChatRequest{WeekStart: week, Message: "Add a test"}, &res)
	if !strings.Contains(res.Reply.Text, "nothing has changed") || res.Adjust != nil {
		t.Errorf("%+v", res.Reply)
	}
}

// oldSwimWeek is the saved week with its first swim as swims were written
// before they were sets of repeats: minutes and nothing else.
func oldSwimWeek(t *testing.T, a *internal.API, store *demo.MemStore) ([]internal.PlannedSession, internal.PlannedSession) {
	t.Helper()
	savedWeek(t, a)
	var out []internal.PlannedSession
	var old internal.PlannedSession
	for _, s := range store.Sessions(1) {
		if s.Date < week || s.Date > "2026-12-19" {
			continue
		}
		if s.Sport == "swim" && old.ID == 0 {
			s.DistanceM, s.Recipe, s.Title, s.Description = 0, "", "Swim", fmt.Sprintf("%d min easy", s.DurationMin)
			old = s
		}
		out = append(out, s)
	}
	if old.ID == 0 {
		t.Fatal("no swim in the week")
	}
	return out, old
}

// Asked to change a swim written as minutes, the chat offers to write it
// again as sets, even though nothing on its menu is different.
func TestAnOldSwimCanBeWrittenAgainAsSets(t *testing.T) {
	a, store, _ := splitApp(t, internal.WeekAdjust{Volume: "same", Workouts: []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12}})
	sessions, old := oldSwimWeek(t, a, store)
	var read internal.ChatResponse
	post(t, a.ChatForTest, internal.ChatRequest{WeekStart: week, Message: "make it sets and reps",
		Sessions: sessions}, &read)
	if read.Adjust == nil || len(read.Understood) != 1 || !strings.Contains(read.Understood[0], "afresh") ||
		!strings.Contains(read.Understood[0], "repeats") {
		t.Fatalf("understood %q: %s", read.Understood, read.Reply.Text)
	}
	var done internal.ChatResponse
	post(t, a.ChatForTest, internal.ChatRequest{WeekStart: week, Message: "make it sets and reps",
		Sessions: read.Sessions, Adjust: read.Adjust}, &done)
	for _, s := range done.Sessions {
		if s.ID != old.ID {
			continue
		}
		if s.DistanceM == 0 || !strings.Contains(s.Description, "×") || s.Date != old.Date ||
			s.DurationMin != old.DurationMin {
			t.Errorf("not written as sets: %+v", s)
		}
		if !slices.Contains(done.Write, s.ID) {
			t.Error("the new swim is not to be written up")
		}
		return
	}
	t.Fatal("the swim is gone")
}

// When a message changes nothing, the chat offers requests it can carry out,
// among them building a new session in place of the one that was named.
func TestAChangeThatCannotBeMadeComesWithSuggestions(t *testing.T) {
	a, store, _ := splitApp(t, internal.WeekAdjust{Volume: "same", Workouts: []int{1}})
	savedWeek(t, a)
	var res internal.ChatResponse
	post(t, a.ChatForTest, internal.ChatRequest{WeekStart: week, Message: "more yoga in the first one"}, &res)
	if res.Adjust != nil || !strings.Contains(res.Reply.Text, "replace it") {
		t.Fatalf("%+v", res.Reply)
	}
	if len(res.Suggestions) < 2 || !strings.HasPrefix(res.Suggestions[0], "Replace “") {
		t.Errorf("suggestions %q", res.Suggestions)
	}

	// With nothing named, an old swim is what is offered for replacing.
	a, store, _ = splitApp(t, internal.WeekAdjust{Volume: "same"})
	sessions, old := oldSwimWeek(t, a, store)
	post(t, a.ChatForTest, internal.ChatRequest{WeekStart: week, Message: "can you redo it",
		Sessions: sessions}, &res)
	if len(res.Suggestions) == 0 || !strings.Contains(res.Suggestions[0], "“"+old.Title+"”") ||
		!strings.HasSuffix(res.Suggestions[0], "a new swim") {
		t.Errorf("suggestions %q", res.Suggestions)
	}
}

// What the suggestion to replace a session asks for: a new swim in place of
// the old one, written as sets.
func TestReplacingAnOldSwimWritesItAsSets(t *testing.T) {
	a, store, _ := splitApp(t, internal.WeekAdjust{})
	sessions, old := oldSwimWeek(t, a, store)
	internal.SortSessions(sessions)
	n := slices.IndexFunc(sessions, func(s internal.PlannedSession) bool { return s.ID == old.ID }) + 1
	var done internal.ChatResponse
	post(t, a.ChatForTest, internal.ChatRequest{WeekStart: week, Message: "replace it", Sessions: sessions,
		Adjust: &internal.WeekAdjust{Add: []internal.SessionAdd{{Date: old.Date, Sport: "swim", Test: "none", Replaces: n}}}}, &done)
	swims := 0
	for _, s := range done.Sessions {
		if s.ID == old.ID {
			t.Error("the old swim is still there")
		}
		if s.Sport == "swim" && s.Date == old.Date {
			swims++
			if s.DistanceM == 0 || !strings.Contains(s.Description, "×") {
				t.Errorf("not written as sets: %+v", s)
			}
		}
	}
	if swims != 1 {
		t.Errorf("%d swims on the day", swims)
	}
}

// The model's answers of 2026-12-22, to an athlete who wanted a swim made
// again. The app can make one, so it says so and offers to.
func TestTheChatDoesNotSayItCannotMakeASession(t *testing.T) {
	const first = "I cannot recreate the swim workout for you, as I don't have a way to generate new swim sessions automatically."
	for _, c := range []struct {
		message, reply string
		history        []internal.ChatMessage
	}{
		{"Can you recreate today's swim workout?", first, nil},
		{"If I delete it, can you make a new one?",
			"I cannot create new swim sessions for you, even if you delete the current one.",
			[]internal.ChatMessage{{Role: "user", Text: "Can you recreate today's swim workout?"}, {Role: "assistant", Text: first}}},
	} {
		// Offered whether the swim is of the old kind or already sets.
		for _, old := range []bool{true, false} {
			a, store, _ := splitApp(t, internal.WeekAdjust{Volume: "same", Reply: c.reply})
			sessions, swim := oldSwimWeek(t, a, store)
			if !old {
				for i := range sessions {
					if sessions[i].ID == swim.ID {
						sessions[i].DistanceM = 1500
					}
				}
			}
			var res internal.ChatResponse
			post(t, a.ChatForTest, internal.ChatRequest{WeekStart: week, Message: c.message, History: c.history,
				Sessions: sessions}, &res)
			if strings.Contains(res.Reply.Text, "cannot") || !strings.Contains(res.Reply.Text, "I can make a new one") {
				t.Errorf("%q: %s", c.message, res.Reply.Text)
			}
			if len(res.Suggestions) == 0 || !strings.HasSuffix(res.Suggestions[0], "with a new swim") {
				t.Errorf("%q: suggestions %q", c.message, res.Suggestions)
			}
		}
	}
	// Advice about training is not a denial.
	for _, ok := range []string{"You can't run on a sore achilles, so I would leave the run out.",
		"The week has two swims because the triathlon is close."} {
		a, store, _ := splitApp(t, internal.WeekAdjust{Volume: "same", Reply: ok})
		savedWeek(t, a)
		_ = store
		var res internal.ChatResponse
		post(t, a.ChatForTest, internal.ChatRequest{WeekStart: week, Message: "Why?"}, &res)
		if res.Reply.Text != ok {
			t.Errorf("%q became %q", ok, res.Reply.Text)
		}
	}
}

func TestASessionMadeAgainKeepsItsLength(t *testing.T) {
	a, store, _ := splitApp(t, internal.WeekAdjust{})
	sessions, old := oldSwimWeek(t, a, store)
	for i := range sessions {
		if sessions[i].ID == old.ID {
			sessions[i].DurationMin = 40
		}
	}
	internal.SortSessions(sessions)
	n := slices.IndexFunc(sessions, func(s internal.PlannedSession) bool { return s.ID == old.ID }) + 1
	var done internal.ChatResponse
	post(t, a.ChatForTest, internal.ChatRequest{WeekStart: week, Message: "recreate it", Sessions: sessions,
		Adjust: &internal.WeekAdjust{KeepRest: true, Add: []internal.SessionAdd{{Date: old.Date, Sport: "swim", Test: "none", Replaces: n}}}}, &done)
	for _, s := range done.Sessions {
		if s.Sport == "swim" && s.Date == old.Date {
			if s.DurationMin != 40 || s.DistanceM == 0 || !strings.Contains(s.Description, "×") {
				t.Errorf("%+v", s)
			}
			return
		}
	}
	t.Error("no swim on the day")
}
