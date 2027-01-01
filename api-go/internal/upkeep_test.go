package internal_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"workout-tracker/demo"
	"workout-tracker/internal"
)

var (
	mst      = time.FixedZone("MST", -7*3600)
	friday   = time.Date(2026, 12, 11, 4, 0, 0, 0, mst)
	saturday = friday.AddDate(0, 0, 1)
)

// keptApp is the split app at 04:00 on a Friday, with a block running and
// nothing on the calendar from next week on.
func keptApp(t *testing.T) (*internal.API, *demo.MemStore, *[]string) {
	t.Helper()
	a, store, calls := splitApp(t, internal.WeekAdjust{})
	store.SetNow(friday)
	a.Revisions = internal.NewRevisionStore()
	var ev *internal.Event
	for _, e := range store.Events(1) {
		if e.Date > "2027-01-15" && (ev == nil || e.Date < ev.Date) {
			cp := e
			ev = &cp
		}
	}
	if ev == nil {
		t.Fatal("the demo has no event to build toward")
	}
	for _, b := range store.TrainingBlocks(1) {
		b.Status = "superseded"
		store.SaveTrainingBlock(1, b)
	}
	b, err := a.BuildBlockFor(1, ev.ID)
	if err != nil {
		t.Fatal(err)
	}
	b.Status = "active"
	store.SaveTrainingBlock(1, b)
	var keep []internal.PlannedSession
	for _, s := range store.Sessions(1) {
		if s.Date < week {
			keep = append(keep, s)
		}
	}
	store.OnlySessions(1, keep)
	// Steady, healthy training, so only what a test sets is a warning sign.
	setHRV(store, 60, 60)
	store.OnlyActivities(1, nil)
	for i := range keep {
		keep[i].Status = "completed"
	}
	return a, store, calls
}

func setHRV(store *demo.MemStore, before, lastWeek int) {
	ms := store.Metrics(1)
	for i := range ms {
		ms[i].HRVMs = before
		if i >= len(ms)-7 {
			ms[i].HRVMs = lastWeek
		}
	}
}

func nextWeek(store *demo.MemStore) (out []internal.PlannedSession) {
	for _, s := range store.Sessions(1) {
		if s.Date >= week && s.Date <= "2026-12-19" && !s.Archived {
			out = append(out, s)
		}
	}
	return
}

func activeWeek(store *demo.MemStore) internal.BlockWeek {
	for _, b := range store.TrainingBlocks(1) {
		if b.Status == "active" {
			return *b.CurrentWeek(week)
		}
	}
	return internal.BlockWeek{}
}

func keep(t *testing.T, a *internal.API, want string) {
	t.Helper()
	got, err := a.KeepPlan(1, true)
	if err != nil {
		t.Fatal(err)
	}
	if (want == "") != (got == "") || !strings.Contains(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestNextWeekIsWrittenOnFridayAndLeftAloneWhenNothingChanged(t *testing.T) {
	a, store, calls := keptApp(t)
	before, hours := len(store.Sessions(1)), activeWeek(store).Hours
	keep(t, a, "wrote next week")
	if got := activeWeek(store).Hours; got != hours {
		t.Errorf("a week ticked off by hand cut the next one from %.1fh to %.1fh", hours, got)
	}
	wrote := nextWeek(store)
	if len(wrote) < 3 || !strings.Contains(wrote[0].Title, "Written") {
		t.Fatalf("%d sessions, first %+v", len(wrote), wrote)
	}
	if len(store.Sessions(1)) != before+len(wrote) {
		t.Error("this week's sessions were touched")
	}
	if w := activeWeek(store); w.Draft == nil || !w.Generated {
		t.Errorf("the block does not know the week was drafted: %+v", w)
	}

	store.SetNow(saturday)
	*calls = nil
	keep(t, a, "nothing has changed")
	if len(*calls) != 0 {
		t.Errorf("an unchanged week called the model: %v", *calls)
	}
}

func TestADraftFollowsThePlanUntilTheAthleteTouchesIt(t *testing.T) {
	a, store, _ := keptApp(t)
	keep(t, a, "wrote")
	old := minutes(nextWeek(store))

	store.SetNow(saturday)
	for _, b := range store.TrainingBlocks(1) {
		if b.Status == "active" {
			b.CurrentWeek(week).Hours *= 0.6
			store.SaveTrainingBlock(1, b)
		}
	}
	keep(t, a, "rewrote next week")
	if got := minutes(nextWeek(store)); got >= old*4/5 {
		t.Errorf("the week went from %d to %d minutes, want about 60%%", old, got)
	}

	// Now the athlete moves a session: the plan changing no longer matters.
	ss := store.Sessions(1)
	for i := range ss {
		if ss[i].Date >= week {
			ss[i].DurationMin += 10
			break
		}
	}
	store.OnlySessions(1, ss)
	for _, b := range store.TrainingBlocks(1) {
		if b.Status == "active" {
			b.CurrentWeek(week).Hours *= 1.5
			store.SaveTrainingBlock(1, b)
		}
	}
	after := minutes(nextWeek(store))
	keep(t, a, "left as it is")
	if minutes(nextWeek(store)) != after {
		t.Error("a week the athlete edited was rewritten")
	}
}

func TestAClearedDraftStaysCleared(t *testing.T) {
	a, store, _ := keptApp(t)
	keep(t, a, "wrote")
	var rest []internal.PlannedSession
	for _, s := range store.Sessions(1) {
		if s.Date < week {
			rest = append(rest, s)
		}
	}
	store.OnlySessions(1, rest)
	store.SetNow(saturday)
	keep(t, a, "left as it is")
	if len(nextWeek(store)) != 0 {
		t.Error("a week the athlete deleted came back")
	}
}

func TestUpkeepLeavesTheAthletesOwnWeekAndSetting(t *testing.T) {
	a, store, calls := keptApp(t)
	store.SetNow(friday.AddDate(0, 0, -2))
	keep(t, a, "")
	store.SetNow(friday)
	store.SavePreferences(1, internal.PlanPreferences{ManualWeeks: true})
	keep(t, a, "")
	store.SavePreferences(1, internal.PlanPreferences{})

	own := internal.PlannedSession{ID: store.NextID(), UserID: 1, Date: "2026-12-15", Sport: "run",
		DurationMin: 30, Intensity: "easy", Title: "My run", Status: "planned"}
	store.OnlySessions(1, append(store.Sessions(1), own))
	keep(t, a, "already planned")
	if n := len(nextWeek(store)); n != 1 || len(*calls) != 0 {
		t.Errorf("%d sessions, %d model calls", n, len(*calls))
	}
}

// Without the model the week is still there on Friday, and gets its words on
// Saturday.
func TestARoughDraftIsWrittenUpWhenTheModelIsBack(t *testing.T) {
	a, store, _ := keptApp(t)
	good := a.Planner
	down := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"detail":"down"}`, 503)
	}))
	defer down.Close()
	a.Planner = internal.NewPlannerClient(down.URL)
	keep(t, a, "wrote")
	if len(nextWeek(store)) < 3 {
		t.Fatal("no week without the model")
	}
	a.Planner = good
	store.SetNow(saturday)
	keep(t, a, "rewrote")
	if s := nextWeek(store)[0]; !strings.Contains(s.Title, "Written") {
		t.Errorf("still the built-in text: %q", s.Title)
	}
}

func TestAWornOutWeekEasesTheNextOneOnce(t *testing.T) {
	a, store, _ := keptApp(t)
	planned := activeWeek(store).Hours
	setHRV(store, 60, 48)
	keep(t, a, "wrote")
	eased := activeWeek(store)
	if eased.Hours >= planned || eased.Hours < planned*0.8 || !strings.Contains(eased.Note, "HRV") {
		t.Errorf("%.1fh from %.1fh, note %q", eased.Hours, planned, eased.Note)
	}
	store.SetNow(saturday)
	keep(t, a, "nothing has changed")
	if got := activeWeek(store).Hours; got != eased.Hours {
		t.Errorf("eased again, to %.1fh", got)
	}
}

func TestAMissedWeekEasesTheNextOne(t *testing.T) {
	a, store, _ := keptApp(t)
	ss := store.Sessions(1)
	for i := 0; i < 4; i++ {
		ss = append(ss, internal.PlannedSession{ID: store.NextID(), UserID: 1, Date: "2026-12-0" + string(rune('6'+i)),
			Sport: "run", DurationMin: 60, Intensity: "easy", Status: "missed"})
	}
	for i := range ss {
		if ss[i].Date >= "2026-12-06" {
			ss[i].Status = "missed"
		}
	}
	store.OnlySessions(1, ss)
	planned := activeWeek(store).Hours
	keep(t, a, "wrote")
	if w := activeWeek(store); w.Hours >= planned || !strings.Contains(w.Note, "planned hours") {
		t.Errorf("%.1fh from %.1fh, note %q", w.Hours, planned, w.Note)
	}
}

// Skipping for want of motivation costs the session, not next week's hours. The
// same week missed for any other reason eases it (the test above).
func TestSessionsSkippedForWantOfMotivationDoNotEaseTheNextWeek(t *testing.T) {
	a, store, _ := keptApp(t)
	miss := func(note string) {
		ss := store.Sessions(1)
		for i := range ss {
			if ss[i].Date >= "2026-12-06" && ss[i].Date < week {
				ss[i].Status, ss[i].StatusNote = "missed", note
			}
		}
		store.OnlySessions(1, ss)
	}
	ss := store.Sessions(1)
	for i := 0; i < 4; i++ {
		ss = append(ss, internal.PlannedSession{ID: store.NextID(), UserID: 1, Date: "2026-12-0" + string(rune('6'+i)),
			Sport: "run", DurationMin: 60, Intensity: "easy"})
	}
	store.OnlySessions(1, ss)
	miss("Not motivated, cold and dark")
	planned := activeWeek(store).Hours
	keep(t, a, "wrote")
	if got := activeWeek(store).Hours; got != planned {
		t.Errorf("eased from %.1fh to %.1fh", planned, got)
	}

	// Worn out as well: the HRV decides, whatever they put it down to.
	a, store, _ = keptApp(t)
	miss("Not motivated")
	setHRV(store, 60, 48)
	planned = activeWeek(store).Hours
	keep(t, a, "wrote")
	if got := activeWeek(store).Hours; got >= planned {
		t.Errorf("low HRV was ignored: %.1fh from %.1fh", got, planned)
	}
}

func TestOnlyMissedSessionsCountAsNotMotivated(t *testing.T) {
	c := internal.ComputeCompliance("2026-12-06", []internal.PlannedSession{
		{DurationMin: 60, Status: "completed"},
		{DurationMin: 45, Status: "missed", StatusNote: "not motivated"},
		{DurationMin: 30, Status: "missed", StatusNote: "Ran out of time"},
		{DurationMin: 20, Status: "modified", StatusNote: "Not motivated"},
	}, nil)
	pct, mins, ok := c.Fit()
	if c.Missed != 2 || c.NotMotivated != 1 || c.CompliancePct != 50 || !ok || mins != 110 || pct < 66 || pct > 67 {
		t.Errorf("%+v: fit %.1f%% of %d min", c, pct, mins)
	}
}

// A peak the athlete set is theirs: the cut is a question, not a change.
func TestEasingAnAthletesOwnPlanWaitsForTheirYes(t *testing.T) {
	a, store, _ := keptApp(t)
	for _, b := range store.TrainingBlocks(1) {
		if b.Status == "active" {
			b.PeakSetByAthlete = true
			store.SaveTrainingBlock(1, b)
		}
	}
	planned := activeWeek(store).Hours
	setHRV(store, 60, 48)
	keep(t, a, "wrote")
	if got := activeWeek(store).Hours; got != planned {
		t.Errorf("hours went from %.1f to %.1f without asking", planned, got)
	}
	for _, b := range store.TrainingBlocks(1) {
		if b.Status == "active" && (b.PendingRevision == nil || len(b.PendingRevision.Revisions) != 1) {
			t.Errorf("no proposal waiting: %+v", b.PendingRevision)
		}
	}
}

// With no sync there is nothing new to judge by, but an empty week is still
// worse than a drafted one.
func TestAFailedSyncStillWritesAnEmptyWeek(t *testing.T) {
	a, store, _ := keptApp(t)
	store.SetNow(saturday)
	setHRV(store, 60, 48)
	planned := activeWeek(store).Hours
	if got, err := a.KeepPlan(1, false); err != nil || !strings.Contains(got, "wrote") {
		t.Fatalf("%q, %v", got, err)
	}
	if activeWeek(store).Hours != planned {
		t.Error("judged the week on data that did not arrive")
	}
}

// Feedback does not change a week's shape, so Saturday's look reads it on its
// own: something said after Friday's draft gets the week written again.
func TestFeedbackGivenAfterFridaysDraftIsReadOnSaturday(t *testing.T) {
	a, store, calls := keptApp(t)
	a.Workouts = internal.NewMemWorkouts()
	start := time.Date(2026, 12, 10, 18, 0, 0, 0, mst)
	end := start.Add(time.Hour)
	store.OnlyActivities(1, []internal.Activity{{ID: 777, UserID: 1, Sport: "strength", StartTime: start,
		DurationS: 3600, Intensity: "moderate", Name: "Strength"}})
	l := internal.WorkoutLog{ID: "phone-0777", StartedAt: start, FinishedAt: &end, ActivityID: 777, Title: "Strength"}
	a.Workouts.SaveWorkoutLog(1, l)
	keep(t, a, "wrote next week")

	store.SetNow(saturday)
	*calls = nil
	keep(t, a, "nothing has changed")
	l.Feel, l.Feedback = "too_hard", "Wiped out for two days"
	a.Workouts.SaveWorkoutLog(1, l)
	keep(t, a, "rewrote next week")
	if len(*calls) == 0 {
		t.Error("the week was not written again")
	}
	keep(t, a, "nothing has changed")
}

// Looked up by the wrong name, the load was always zero and this never fired.
func TestALoadSpikeEasesTheNextWeek(t *testing.T) {
	a, store, _ := keptApp(t)
	var acts []internal.Activity
	for d := 1; d <= 60; d++ {
		mins := 40
		if d <= 7 {
			mins = 150
		}
		v := internal.ScoreVectors("bike", "moderate", mins, 0, 80, 0)
		acts = append(acts, internal.Activity{ID: 7000 + d, UserID: 1, Sport: "bike", DurationS: mins * 60,
			Intensity: "moderate", StartTime: friday.AddDate(0, 0, -d), Vectors: v, Contrib: internal.ScoreContrib("bike", v)})
	}
	store.OnlyActivities(1, acts)
	hours := activeWeek(store).Hours
	keep(t, a, "wrote next week")
	if got := activeWeek(store); got.Hours >= hours {
		t.Errorf("a week far above normal left the next one at %.1fh", got.Hours)
	}
}

func TestWalksDoNotHideAMissedWeek(t *testing.T) {
	session := internal.PlannedSession{ID: 1, Sport: "run", Date: "2026-12-08", DurationMin: 60, Status: "missed"}
	walk := internal.Activity{ID: 2, Sport: "walk", DurationS: 5 * 3600, StartTime: friday.AddDate(0, 0, -2),
		Vectors: internal.Vectors{AerobicLoad: 30}}
	c := internal.ComputeCompliance("2026-12-06", []internal.PlannedSession{session}, []internal.Activity{walk})
	if c.ActualMinutes != 0 || c.Unplanned != 0 || c.ActualLoad.AerobicLoad != 30 {
		t.Errorf("%+v", c)
	}
}
