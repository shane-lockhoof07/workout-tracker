package internal_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"workout-tracker/demo"
	"workout-tracker/internal"
)

// The phone has the sets and the watch has the time and heart rate. However
// and whenever the two arrive, one workout is one activity with both.

type gym struct {
	t     *testing.T
	a     *internal.API
	st    *demo.MemStore
	srv   http.Handler
	watch []map[string]any // what Garmin returns
	start time.Time
	daily func() // runs while the sync waits on Garmin
}

func newGym(t *testing.T) *gym {
	t.Helper()
	now := time.Now().Truncate(time.Second)
	g := &gym{t: t, st: demo.NewStore(now, nil), start: now.Add(-90 * time.Minute)}
	garmin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasPrefix(r.URL.Path, "/activities") {
			json.NewEncoder(w).Encode(map[string]any{"activities": g.watch})
			return
		}
		if g.daily != nil {
			g.daily()
		}
		fmt.Fprint(w, `{"metrics":[]}`)
	}))
	t.Cleanup(garmin.Close)
	g.a = &internal.API{S: g.st, Workouts: internal.NewMemWorkouts(),
		Garmin: &internal.GarminClient{BaseURL: garmin.URL, HTTP: garmin.Client()}}
	g.st.OnlyActivities(1, nil)
	g.st.OnlySessions(1, []internal.PlannedSession{{ID: 501, UserID: 1, Date: internal.LocalDate(g.start), StartTime: "12:00",
		Sport: "strength", DurationMin: 60, Intensity: "hard", Title: "Heavy deadlift", Description: "Warm up first", Status: "planned",
		Blocks: []internal.StrengthBlock{
			{ID: 1, Label: "A", Kind: "straight", Rounds: 4, RestS: 180, Exercises: []internal.BlockExercise{
				{Name: "Deadlift", Reps: "5", WeightLb: 225}}},
			{ID: 2, Label: "B1/B2", Kind: "superset", Rounds: 2, RestS: 60, Exercises: []internal.BlockExercise{
				{Name: "Step-up", Reps: "10 ea"}, {Name: "Plank", Reps: "40s"}}}}}})
	return g
}

func (g *gym) call(h func(http.ResponseWriter, *http.Request), method, id, query string, body any) *httptest.ResponseRecorder {
	b, _ := json.Marshal(body)
	r := internal.WithUser(httptest.NewRequest(method, "/x?"+query, strings.NewReader(string(b))), 1)
	r.SetPathValue("id", id)
	w := httptest.NewRecorder()
	h(w, r)
	return w
}

// log is the planned workout with the first n sets done.
func (g *gym) log(n int, finished bool) internal.WorkoutLog {
	g.t.Helper()
	w := g.call(g.a.WorkoutPlan, "GET", "", "session_id=501", nil)
	var l internal.WorkoutLog
	if err := json.Unmarshal(w.Body.Bytes(), &l); err != nil || len(l.Exercises) != 3 {
		g.t.Fatalf("plan: %v %s", err, w.Body)
	}
	l.ID, l.StartedAt, l.Rev = "phone-0001", g.start, 1
	for i := range l.Exercises {
		for j := range l.Exercises[i].Sets {
			if n > 0 {
				at := g.start.Add(40 * time.Minute)
				l.Exercises[i].Sets[j].Done, l.Exercises[i].Sets[j].DoneAt = true, &at
				n--
			}
		}
	}
	if finished {
		end := g.start.Add(50 * time.Minute)
		l.FinishedAt, l.Rev = &end, 2
	}
	return l
}

func (g *gym) save(l internal.WorkoutLog, want int) internal.WorkoutLog {
	g.t.Helper()
	w := g.call(g.a.SaveWorkout, "PUT", l.ID, "", l)
	if w.Code != want {
		g.t.Fatalf("save: %d %s", w.Code, w.Body)
	}
	var out internal.WorkoutLog
	json.Unmarshal(w.Body.Bytes(), &out)
	return out
}

func (g *gym) record(id int64, start time.Time, minutes int) {
	g.watch = append(g.watch, map[string]any{"garmin_activity_id": id, "sport": "strength", "name": "Strength",
		"start_time": start.Local().Format("2006-01-02T15:04:05"), "duration_s": minutes * 60, "avg_hr": 118, "intensity": "moderate",
		"strength_sets": []map[string]any{{"exercise": "curl", "set_num": 1, "reps": 99, "weight_kg": 1}}})
}

func (g *gym) sync() {
	g.t.Helper()
	if _, _, _, _, err := g.a.SyncGarmin(1, 7); err != nil {
		g.t.Fatal(err)
	}
}

func (g *gym) one() internal.Activity {
	g.t.Helper()
	acts := g.st.Activities(1)
	if len(acts) != 1 {
		g.t.Fatalf("%d activities, want 1: %+v", len(acts), acts)
	}
	return acts[0]
}

// both checks the one activity holds each side's half, tied to the plan.
func (g *gym) both() {
	g.t.Helper()
	x := g.one()
	if x.AvgHR != 118 || x.GarminActivityID == 0 || x.DurationS != 55*60 {
		g.t.Errorf("the watch's side is missing: %+v", x)
	}
	if len(x.StrengthSets) != 8 || x.StrengthSets[0].Exercise != "Deadlift" || x.StrengthSets[0].Reps != 5 ||
		x.StrengthSets[7].Seconds != 40 || x.Name != "Heavy deadlift" {
		g.t.Errorf("the phone's side is missing: %+v", x)
	}
	s := g.st.Sessions(1)[0]
	if s.Status != "completed" || s.LinkedActivity == nil || *s.LinkedActivity != x.ID ||
		x.PlannedSessionID == nil || *x.PlannedSessionID != 501 {
		g.t.Errorf("the plan is not ticked off: %+v", s)
	}
}

func TestPhoneThenWatchIsOneWorkout(t *testing.T) {
	g := newGym(t)
	g.save(g.log(3, false), 200)
	g.save(g.log(8, true), 200)
	if x := g.one(); x.DurationS != 50*60 || len(x.StrengthSets) != 8 {
		t.Fatalf("on its own: %+v", x)
	}
	g.record(9001, g.start.Add(-4*time.Minute), 55)
	for range 3 { // it comes back on every sync
		g.sync()
		g.both()
	}
}

func TestWatchThenPhoneIsOneWorkout(t *testing.T) {
	g := newGym(t)
	g.record(9001, g.start.Add(-4*time.Minute), 55)
	g.sync()
	g.one()
	l := g.log(8, true)
	g.save(l, 200)
	g.both()
	g.save(l, 200) // the reply was lost, and the phone sends it again
	g.sync()
	g.both()
}

func TestAWorkoutFinishedDuringASyncIsKept(t *testing.T) {
	g := newGym(t)
	g.record(9001, g.start.Add(-4*time.Minute), 55)
	l := g.log(8, true)
	g.daily = func() { g.save(l, 200) }
	g.sync()
	g.both()
}

func TestPartOfAPlanIsModified(t *testing.T) {
	g := newGym(t)
	g.save(g.log(4, true), 200)
	if s := g.st.Sessions(1)[0]; s.Status != "modified" || !strings.Contains(s.LinkNote, "4 of 8") {
		t.Errorf("%s: %s", s.Status, s.LinkNote)
	}
}

func TestAnOldSaveCannotUndoANewOne(t *testing.T) {
	g := newGym(t)
	newer := g.log(4, false)
	newer.Rev = 9
	g.save(newer, 200)
	g.save(g.log(1, false), http.StatusConflict)
	g.save(g.log(0, true), http.StatusConflict)
	empty := g.log(0, true)
	empty.Rev = 10
	g.save(empty, 400) // nothing was done
	if n := len(g.st.Activities(1)); n != 0 {
		t.Errorf("%d activities from refused saves", n)
	}
}

// Two recordings that day, neither at the time: the app asks.
func TestAnUnclearMatchIsTheAthletes(t *testing.T) {
	g := newGym(t)
	if g.start.Hour() < 5 {
		t.Skip("the earlier recording would fall on the day before")
	}
	g.record(9001, g.start.Add(-4*time.Hour), 55)
	g.sync()
	l := g.save(g.log(8, true), 200)
	var page struct {
		Unmatched []internal.UnmatchedWorkout `json:"unmatched"`
	}
	ask := func() int {
		page.Unmatched = nil
		json.Unmarshal(g.call(g.a.WorkoutsPage, "GET", "", "", nil).Body.Bytes(), &page)
		return len(page.Unmatched)
	}
	if ask() != 1 || len(page.Unmatched[0].Candidates) != 1 {
		t.Fatalf("not asked: %+v", page)
	}
	if w := g.call(g.a.MatchWorkout, "POST", l.ID, "", map[string]int{"activity_id": 12345}); w.Code != http.StatusConflict {
		t.Errorf("matched to nothing: %d", w.Code)
	}
	w := g.call(g.a.MatchWorkout, "POST", l.ID, "", map[string]int{"activity_id": page.Unmatched[0].Candidates[0].ID})
	if w.Code != 200 || ask() != 0 {
		t.Fatalf("match: %d %s", w.Code, w.Body)
	}
	g.both()
	g.sync()
	g.both()
}

func TestTheScreenOffersLastTimesWeight(t *testing.T) {
	g := newGym(t)
	g.st.OnlyActivities(1, []internal.Activity{{ID: 1, UserID: 1, Sport: "strength", StartTime: g.start.AddDate(0, 0, -7),
		StrengthSets: []internal.StrengthSet{{Exercise: "step ups", Reps: 10, WeightKg: 20}, {Exercise: "Deadlift", Reps: 5, WeightKg: 90}}}})
	l := g.log(0, false)
	if s := l.Exercises[1]; s.Last == nil || s.Sets[1].WeightKg != 20 || !s.Each || s.Group == "" || s.Tag != "B1" {
		t.Errorf("step-ups: %+v", s)
	}
	if w := l.Exercises[0].Sets[0].WeightKg; w < 102 || w > 102.1 { // the plan's 225 lb, not last time's
		t.Errorf("deadlift at %.1f kg", w)
	}
	if saved := g.save(l, 200); saved.Description != "Warm up first" {
		t.Errorf("the plan's text was dropped: %q", saved.Description)
	}
	if s := l.Exercises[2].Sets[0]; s.Seconds != 40 || s.Reps != 0 {
		t.Errorf("plank: %+v", s)
	}
}

// Logging on the phone changes the weights ahead, offers a better max for a
// yes, and remembers what is always swapped.
func TestTrainingAdaptsToTheLog(t *testing.T) {
	g := newGym(t)
	ahead := internal.PlannedSession{ID: 502, UserID: 1, Date: internal.LocalDate(g.start.AddDate(0, 0, 4)), Sport: "strength",
		DurationMin: 60, Intensity: "hard", Title: "Heavy back squat", Status: "planned",
		Description: "- main movements, 30 min: Back squat, 5 sets of 3 at 200 lb (80% of your max), 3 min rest. Drive up hard",
		Blocks: []internal.StrengthBlock{{ID: 1, Label: "A", Rounds: 5, Exercises: []internal.BlockExercise{
			{Name: "Back squat", Reps: "3", WeightLb: 200, Share: 0.8}, {Name: "Back squat", Reps: "3", WeightLb: 111}}}}}
	g.st.OnlySessions(1, append(g.st.Sessions(1), ahead))
	ss := g.st.Sessions(1)
	for i := range ss {
		if ss[i].ID == 501 {
			ss[i].Blocks = []internal.StrengthBlock{{ID: 1, Label: "A", Rounds: 3, Exercises: []internal.BlockExercise{
				{Name: "Back squat", Reps: "3", WeightLb: 300, Share: 0.8}}}, {ID: 2, Label: "B", Rounds: 1, Exercises: []internal.BlockExercise{
				{Name: "Step-up", Reps: "8"}}}, {ID: 3, Label: "C", Rounds: 1, Exercises: []internal.BlockExercise{{Name: "Plank", Reps: "40s"}}}}
		}
	}
	g.st.OnlySessions(1, ss)
	next := func() internal.PlannedSession {
		for _, s := range g.st.Sessions(1) {
			if s.ID == 502 {
				return s
			}
		}
		t.Fatal("session gone")
		return internal.PlannedSession{}
	}
	l := g.log(9, true)
	if l.Exercises[0].Sets[0].TargetReps != 3 || l.Exercises[2].Sets[0].TargetSeconds != 40 {
		t.Fatalf("no targets: %+v", l.Exercises)
	}
	for i := range l.Exercises[0].Sets {
		l.Exercises[0].Sets[i].Reps = 8
	}
	l.Exercises[1].SwappedFrom, l.Exercises[1].Name = "Step-up", "Lunge"
	g.save(l, 200)

	s := next()
	e := s.Blocks[0].Exercises
	if e[0].WeightLb <= 200 || e[1].WeightLb != 111 || !strings.Contains(s.Description, "working max") ||
		!strings.Contains(s.Description, "Drive up hard") || !strings.Contains(s.Description, fmt.Sprintf("%g lb", e[0].WeightLb)) {
		t.Fatalf("%+v\n%s", e, s.Description)
	}
	logged := e[0].WeightLb

	var page struct {
		Maxes []internal.MaxSuggestion `json:"maxes"`
		Swaps []internal.LearnedSwap   `json:"swaps"`
	}
	read := func() {
		page.Maxes, page.Swaps = nil, nil
		json.Unmarshal(g.call(g.a.WorkoutsPage, "GET", "", "", nil).Body.Bytes(), &page)
	}
	read()
	if len(page.Maxes) != 1 || page.Maxes[0].Reps != 8 || len(page.Swaps) != 0 {
		t.Fatalf("%+v", page)
	}
	answer := map[string]any{"lift": page.Maxes[0].Lift, "accept": true}
	if w := g.call(g.a.DecideMax, "POST", l.ID, "", answer); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	read()
	s = next()
	if len(page.Maxes) != 0 || s.Blocks[0].Exercises[0].WeightLb <= logged || !strings.Contains(s.Description, "% of your max)") {
		t.Errorf("after yes: %+v %s", page.Maxes, s.Description)
	}
	if w := g.call(g.a.DecideMax, "POST", l.ID, "", answer); w.Code != http.StatusConflict {
		t.Errorf("taken twice: %d", w.Code)
	}

	// A second time, and the swap is learned; undone, it is forgotten.
	again := l
	end := again.StartedAt.AddDate(0, 0, -3).Add(time.Hour)
	again.ID, again.StartedAt, again.FinishedAt, again.SessionID = "phone-0002", l.StartedAt.AddDate(0, 0, -3), &end, 0
	g.save(again, 200)
	if read(); len(page.Swaps) != 1 || page.Swaps[0].To != "Lunge" {
		t.Fatalf("%+v", page.Swaps)
	}
	g.call(g.a.UndoSwap, "POST", "", "", map[string]string{"from": "Step-up"})
	if read(); len(page.Swaps) != 0 {
		t.Errorf("%+v", page.Swaps)
	}
}

// A superset made on the phone is saved as the phone has it. A plan's labels
// have no limit, so a long one still logs; only a label no plan could give is
// refused, and the message says why.
func TestSupersetsMadeOnThePhone(t *testing.T) {
	g := newGym(t)
	l := g.log(0, false)
	l.Exercises[0].Group, l.Exercises[1].Group, l.Exercises[2].Group = "s1", "s1", "s1"
	l.Exercises[0].Tag, l.Exercises[1].Tag, l.Exercises[2].Tag = "A1", "A2", "A3"
	if saved := g.save(l, 200); saved.Exercises[2].Group != "s1" || saved.Exercises[0].Tag != "A1" {
		t.Errorf("the superset was not kept: %+v", saved.Exercises)
	}

	ss := g.st.Sessions(1)
	long := strings.Repeat("Superset with a long name ", 6) // 156 bytes
	ss[0].Blocks[1].Label = long + "/é" + strings.Repeat("é", 60)
	g.st.OnlySessions(1, ss)
	l = g.log(0, false)
	if tag := l.Exercises[1].Tag; len(tag) > 100 || !strings.HasPrefix(long, tag) {
		t.Errorf("tag %q", tag)
	}
	if tag := l.Exercises[2].Tag; len(tag) > 100 || !utf8.ValidString(tag) {
		t.Errorf("tag %q", tag)
	}
	l.Rev = 5
	g.save(l, 200)

	l.Rev, l.Exercises[0].Tag = 6, strings.Repeat("x", 101)
	if w := g.call(g.a.SaveWorkout, "PUT", l.ID, "", l); w.Code != 400 || !strings.Contains(w.Body.String(), "label is too long") {
		t.Errorf("%d %s", w.Code, w.Body)
	}
}

func TestWhatTheAthleteSaysOnFinishingIsKept(t *testing.T) {
	g := newGym(t)
	l := g.log(8, true)
	l.Feel, l.Feedback = "too_hard", "  Deadlifts felt heavy after the long run.  "
	g.save(l, 200)
	logs, _ := g.a.Workouts.ListWorkoutLogs(1)
	if len(logs) != 1 || logs[0].Feel != "too_hard" || logs[0].Feedback != "Deadlifts felt heavy after the long run." {
		t.Errorf("not kept as said: %+v", logs)
	}
}

func TestFeedbackTheAppCannotMakeIsRefusedByName(t *testing.T) {
	for field, change := range map[string]func(*internal.WorkoutLog){
		"feel":     func(l *internal.WorkoutLog) { l.Feel = "meh" },
		"feedback": func(l *internal.WorkoutLog) { l.Feedback = strings.Repeat("é", 2001) },
	} {
		g := newGym(t)
		l := g.log(8, true)
		change(&l)
		w := g.call(g.a.SaveWorkout, "PUT", l.ID, "", l)
		if w.Code != 400 || !strings.Contains(w.Body.String(), field+":") {
			t.Errorf("%s: %d %s", field, w.Code, w.Body)
		}
	}
	// The longest note the phone lets through is taken.
	g := newGym(t)
	l := g.log(8, true)
	l.Feedback = strings.Repeat("é", 2000)
	g.save(l, 200)
}

func TestFeedbackCanBeGivenAfterFinishing(t *testing.T) {
	g := newGym(t)
	g.save(g.log(8, true), 200)
	before := g.one()
	w := g.call(g.a.WorkoutFeedback, "PUT", "phone-0001", "", map[string]string{"feel": "too_hard", "feedback": " Knee ached later "})
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	logs, _ := g.a.Workouts.ListWorkoutLogs(1)
	if logs[0].Feel != "too_hard" || logs[0].Feedback != "Knee ached later" || logs[0].FinishedAt == nil || logs[0].ActivityID != before.ID {
		t.Errorf("%+v", logs[0])
	}
	if after := g.one(); len(after.StrengthSets) != len(before.StrengthSets) {
		t.Error("giving feedback changed the activity")
	}
	// Changed again, or taken back.
	g.call(g.a.WorkoutFeedback, "PUT", "phone-0001", "", map[string]string{})
	if logs, _ := g.a.Workouts.ListWorkoutLogs(1); logs[0].Feel != "" || logs[0].Feedback != "" {
		t.Errorf("not cleared: %+v", logs[0])
	}
}

func TestFeedbackLaterIsOnlyForAFinishedWorkoutAndIsChecked(t *testing.T) {
	g := newGym(t)
	g.save(g.log(3, false), 200)
	if w := g.call(g.a.WorkoutFeedback, "PUT", "phone-0001", "", map[string]string{"feel": "too_easy"}); w.Code != 404 {
		t.Errorf("a workout in progress: %d %s", w.Code, w.Body)
	}
	if w := g.call(g.a.WorkoutFeedback, "PUT", "nobody-0001", "", map[string]string{"feel": "too_easy"}); w.Code != 404 {
		t.Errorf("no such workout: %d", w.Code)
	}
	if w := g.call(g.a.WorkoutFeedback, "PUT", "phone-0001", "", map[string]string{"feel": "meh"}); w.Code != 400 ||
		!strings.Contains(w.Body.String(), "feel:") {
		t.Errorf("a bad feel: %d %s", w.Code, w.Body)
	}
}
