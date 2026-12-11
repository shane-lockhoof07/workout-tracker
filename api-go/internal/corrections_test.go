package internal

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type refsStore struct{ Store }

func (refsStore) Refs(int) AthleteRefs { return AthleteRefs{} }
func (refsStore) Users() []User        { return []User{{ID: 1, Username: "jordan"}} }

// A beginner's week: two hours, runs only, evenings Monday to Friday.
func correctionSetup() (*weekPlanSetup, WeekBrief) {
	b := WeekBrief{MaintenanceHours: 2,
		Priorities: &WeekFocus{SportShares: map[string]float64{"run": 1}}}
	for _, d := range []string{"2026-12-14", "2026-12-15", "2026-12-16", "2026-12-17", "2026-12-18"} {
		b.Availability = append(b.Availability, DayAvailability{Date: d, Windows: []string{"17:00–20:00"}})
	}
	b.Availability = append(b.Availability, DayAvailability{Date: "2026-12-19"})
	return &weekPlanSetup{weekStart: "2026-12-13", brief: b}, b
}

func run(date, start string, min int) PlannedSession {
	return PlannedSession{Date: date, StartTime: start, Sport: "run", Intensity: "easy",
		DurationMin: min, Title: "Easy run"}
}

func TestCorrectionsNameWhatIsOff(t *testing.T) {
	a := &API{S: refsStore{}}
	setup, b := correctionSetup()
	week := []PlannedSession{
		run("2026-12-14", "18:00", 60), run("2026-12-16", "18:00", 60),
		{Date: "2026-12-17", StartTime: "18:00", Sport: "bike", Intensity: "easy", DurationMin: 60, Title: "Spin"},
		run("2026-12-19", "09:00", 90), // Saturday: no window
	}
	issues, bad := a.weekCorrections(1, setup, b, week)
	all := strings.Join(issues, "\n")
	for _, want := range []string{"4.5 hours", "about 2.0", "no time to train that day", "bike has 22%"} {
		if !strings.Contains(all, want) {
			t.Errorf("corrections should say %q:\n%s", want, all)
		}
	}
	if bad <= 0 {
		t.Errorf("an off week must measure as off, got %v", bad)
	}
}

func TestAWeekOnTargetHasNothingToCorrect(t *testing.T) {
	a := &API{S: refsStore{}}
	setup, b := correctionSetup()
	week := []PlannedSession{run("2026-12-14", "18:00", 40), run("2026-12-16", "18:00", 35),
		run("2026-12-18", "18:00", 45)}
	if issues, bad := a.weekCorrections(1, setup, b, week); len(issues) > 0 || bad != 0 {
		t.Errorf("want nothing to correct, got %v (%v)", issues, bad)
	}
}

// The planner stand-in: records each brief, answers with the next week.
func fakePlanner(t *testing.T, replies ...[]PlannedSession) (*PlannerClient, *[]WeekBrief) {
	var briefs []WeekBrief
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Brief WeekBrief `json:"brief"`
		}
		json.NewDecoder(r.Body).Decode(&body)
		briefs = append(briefs, body.Brief)
		n := min(len(briefs), len(replies)) - 1
		json.NewEncoder(w).Encode(WeekResult{Sessions: replies[n], Summary: "s", CostUSD: 0.01})
	}))
	t.Cleanup(srv.Close)
	return &PlannerClient{BaseURL: srv.URL, HTTP: srv.Client()}, &briefs
}

func TestAnOffWeekGoesBackOnceAndTheBetterVersionIsKept(t *testing.T) {
	setup, b := correctionSetup()
	tooMuch := []PlannedSession{run("2026-12-14", "18:00", 90), run("2026-12-16", "18:00", 90),
		run("2026-12-18", "18:00", 90)}
	fixed := []PlannedSession{run("2026-12-14", "18:00", 40), run("2026-12-16", "18:00", 40),
		run("2026-12-18", "18:00", 40)}
	planner, briefs := fakePlanner(t, tooMuch, fixed)
	a := &API{S: refsStore{}, Planner: planner}

	got := a.runWeekGeneration(1, setup, b)
	if len(*briefs) != 2 {
		t.Fatalf("want the first call and one revision, got %d calls", len(*briefs))
	}
	rev := (*briefs)[1]
	if len(rev.PreviousProposal) != 3 || len(rev.Corrections) == 0 || rev.CanAsk {
		t.Errorf("the revision needs the week, what is wrong with it, and no questions: %+v", rev.Corrections)
	}
	if !got.Revised || sessionHours(got.Sessions) != 2 {
		t.Errorf("want the revised 2-hour week, got %.1fh revised=%v", sessionHours(got.Sessions), got.Revised)
	}
	if got.CostUSD < 0.019 {
		t.Errorf("both calls cost something: %v", got.CostUSD)
	}
}

func TestARevisionThatIsNoBetterIsDropped(t *testing.T) {
	setup, b := correctionSetup()
	tooMuch := []PlannedSession{run("2026-12-14", "18:00", 90), run("2026-12-16", "18:00", 90),
		run("2026-12-18", "18:00", 90)}
	worse := append(append([]PlannedSession(nil), tooMuch...), run("2026-12-19", "09:00", 60))
	planner, _ := fakePlanner(t, tooMuch, worse)
	a := &API{S: refsStore{}, Planner: planner}

	got := a.runWeekGeneration(1, setup, b)
	if got.Revised || len(got.Sessions) != 3 || len(got.Corrections) == 0 {
		t.Errorf("want the first week kept with its corrections noted, got %d sessions revised=%v",
			len(got.Sessions), got.Revised)
	}
}

func TestAGoodWeekIsNotSentBack(t *testing.T) {
	setup, b := correctionSetup()
	good := []PlannedSession{run("2026-12-14", "18:00", 40), run("2026-12-16", "18:00", 40),
		run("2026-12-18", "18:00", 40)}
	planner, briefs := fakePlanner(t, good)
	a := &API{S: refsStore{}, Planner: planner}
	a.runWeekGeneration(1, setup, b)
	if len(*briefs) != 1 {
		t.Errorf("a week with nothing to correct is one call, got %d", len(*briefs))
	}
}

func TestAnEmptyWeekIsAskedForAgain(t *testing.T) {
	setup, b := correctionSetup()
	good := []PlannedSession{run("2026-12-14", "18:00", 40), run("2026-12-16", "18:00", 40),
		run("2026-12-18", "18:00", 40)}
	planner, briefs := fakePlanner(t, nil, good)
	a := &API{S: refsStore{}, Planner: planner, NoWeekCorrections: true}

	got := a.runWeekGeneration(1, setup, b)
	if len(*briefs) != 2 || len((*briefs)[1].Corrections) != 1 {
		t.Fatalf("an empty week is asked for again, once, with why: %d calls", len(*briefs))
	}
	if got.Stubbed || len(got.Sessions) != 3 {
		t.Errorf("want the second answer, got %d sessions stubbed=%v", len(got.Sessions), got.Stubbed)
	}
}

func TestAWeekEmptyTwiceFallsBackToTheBuiltInWeek(t *testing.T) {
	setup, b := correctionSetup()
	planner, briefs := fakePlanner(t, nil)
	a := &API{S: refsStore{}, Planner: planner}

	got := a.runWeekGeneration(1, setup, b)
	if len(*briefs) != 2 {
		t.Errorf("want one retry, got %d calls", len(*briefs))
	}
	if !got.Stubbed || got.StubReason == "" || len(got.Sessions) == 0 {
		t.Errorf("want the built-in week with a reason, got %d sessions stubbed=%v",
			len(got.Sessions), got.Stubbed)
	}
}

func TestASplitOffAcrossManySportsStillNamesThem(t *testing.T) {
	week := []PlannedSession{
		{Sport: "swim", DurationMin: 30}, {Sport: "bike", DurationMin: 30},
		{Sport: "run", DurationMin: 30}, {Sport: "strength", DurationMin: 10},
	}
	msg := splitCorrection(week, map[string]float64{"swim": 0.4, "bike": 0.3, "run": 0.2, "strength": 0.1})
	if strings.Contains(msg, "split: .") || !strings.Contains(msg, "swim has") {
		t.Errorf("the message must name sports: %s", msg)
	}
}
