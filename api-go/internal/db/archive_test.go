package db

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"workout-tracker/internal"
)

// Archiving end to end: through the HTTP handler, into Postgres, and back
// out of every path that reasons about the athlete.

func archiveAPI(t *testing.T) (*internal.API, *Store) {
	s := testStore(t)
	s.SeedUsers()
	return signedInAPI(t, s), s
}

func post(t *testing.T, a *internal.API, path, body string) int {
	t.Helper()
	rec := httptest.NewRecorder()
	r := httptest.NewRequest("POST", path+"?user=1", strings.NewReader(body))
	signIn(r)
	a.Routes().ServeHTTP(rec, r)
	return rec.Code
}

func TestArchivingAnFTPTestRestoresTheEarlierFTP(t *testing.T) {
	a, s := archiveAPI(t)
	s.SaveTest(1, internal.TestResult{ID: 10, Kind: internal.TestFTP20, Date: "2026-08-01",
		Applied: true, Derived: map[string]float64{"ftp_w": 240}})
	s.SaveTest(1, internal.TestResult{ID: 11, Kind: internal.TestFTP20, Date: "2026-09-20",
		Applied: true, Derived: map[string]float64{"ftp_w": 300}})
	s.SetRefs(1, internal.AthleteRefs{FTPWatts: 300})

	if code := post(t, a, "/api/archive", `{"type":"test_result","id":11,"archived":true}`); code != 200 {
		t.Fatalf("archive returned %d", code)
	}
	if got := s.Refs(1).FTPWatts; got != 240 {
		t.Errorf("FTP = %v after archiving the 300 W test, want the earlier 240", got)
	}
	var archived bool
	for _, x := range s.Tests(1) {
		if x.ID == 11 {
			archived = x.Archived
		}
	}
	if !archived {
		t.Error("the archived flag was not stored")
	}

	// Archiving the last one leaves no FTP at all, rather than a disowned one.
	post(t, a, "/api/archive", `{"type":"test_result","id":10,"archived":true}`)
	if got := s.Refs(1).FTPWatts; got != 0 {
		t.Errorf("FTP = %v with every FTP test archived, want 0", got)
	}
	// And restoring brings it back.
	post(t, a, "/api/archive", `{"type":"test_result","id":11,"archived":false}`)
	if got := s.Refs(1).FTPWatts; got != 300 {
		t.Errorf("FTP = %v after restoring the 300 W test, want 300", got)
	}
}

func TestArchivingALinkedActivityFreesItsSession(t *testing.T) {
	a, s := archiveAPI(t)
	sid, aid := 20, 21
	s.SetSessions(1, []internal.PlannedSession{{ID: sid, UserID: 1, Date: "2026-09-14",
		Sport: "run", DurationMin: 45, Status: "completed", LinkedActivity: &aid}})
	s.SetActivities(1, []internal.Activity{{ID: aid, UserID: 1, Sport: "run",
		StartTime: time.Date(2026, 9, 14, 14, 0, 0, 0, time.UTC), DurationS: 2700,
		PlannedSessionID: &sid, LinkSource: "auto"}})

	if code := post(t, a, "/api/archive", `{"type":"activity","id":21,"archived":true}`); code != 200 {
		t.Fatalf("archive returned %d", code)
	}
	act := s.Activities(1)[0]
	if !act.Archived || act.PlannedSessionID != nil {
		t.Errorf("activity = archived %v linked %v, want archived and unlinked", act.Archived, act.PlannedSessionID)
	}
	sess := s.Sessions(1)[0]
	if sess.LinkedActivity != nil || sess.Status != "planned" {
		t.Errorf("session = %+v, want unlinked and back to planned", sess)
	}
}

// A fill, a block restart and a plan apply all rewrite sessions wholesale.
// None of them may drop an archived one.
func TestArchivedSessionsSurviveRewrites(t *testing.T) {
	a, s := archiveAPI(t)
	future := time.Now().AddDate(0, 0, 3).Format("2006-01-02")
	s.SetSessions(1, []internal.PlannedSession{
		{ID: 30, UserID: 1, Date: future, Sport: "run", DurationMin: 40, Status: "planned", Archived: true},
		{ID: 31, UserID: 1, Date: future, Sport: "bike", DurationMin: 60, Status: "planned"},
	})
	// Apply a plan for that week that mentions only the live session.
	code := post(t, a, "/api/plan/apply",
		`{"sessions":[{"id":31,"user_id":1,"date":"`+future+`","sport":"bike","duration_min":75,"status":"planned"}]}`)
	if code != 200 {
		t.Fatalf("apply returned %d", code)
	}
	var kept bool
	for _, x := range s.Sessions(1) {
		if x.ID == 30 && x.Archived {
			kept = true
		}
	}
	if !kept {
		t.Error("applying a plan to the week deleted the archived session")
	}
}

func TestArchivingAWholeTestUnpinsIt(t *testing.T) {
	a, s := archiveAPI(t)
	s.SetTestPinned(1, "css", true)
	s.SetTestPinned(1, "ftp_20", true)
	if code := post(t, a, "/api/archive", `{"type":"test","kind":"css","archived":true}`); code != 200 {
		t.Fatalf("archive returned %d", code)
	}
	if got := s.ArchivedTests(1); len(got) != 1 || got[0] != "css" {
		t.Errorf("archived tests = %v", got)
	}
	if got := s.PinnedTests(1); len(got) != 1 || got[0] != "ftp_20" {
		t.Errorf("pins = %v, want css removed", got)
	}
	if code := post(t, a, "/api/archive", `{"type":"test","kind":"nonsense","archived":true}`); code != 404 {
		t.Errorf("an unknown test kind returned %d, want 404", code)
	}
}

// Editing a custom test's unit converts its history; changing its type is
// refused once results exist.
func TestCustomTestEditsKeepHistoryMeaningful(t *testing.T) {
	a, s := archiveAPI(t)
	c := s.SaveCustomProtocol(1, internal.CustomProtocol{ID: 50, UserID: 1, Name: "Loop",
		Measures: "Distance in 20 min", ValueType: internal.ValueDistance, Unit: "mi",
		HigherIsBetter: true})
	s.SaveTest(1, internal.TestResult{ID: 51, Kind: internal.CustomKind(c.ID), Date: "2026-09-01",
		Derived: map[string]float64{"value": 3.1}, Inputs: map[string]float64{"value": 3.1}})

	put := func(body string) int {
		rec := httptest.NewRecorder()
		a.Routes().ServeHTTP(rec, signedIn(httptest.NewRequest("PUT", "/api/protocols/custom/50?user=1",
			strings.NewReader(body))))
		return rec.Code
	}
	if code := put(`{"name":"Loop","measures":"Distance in 20 min","value_type":"distance","unit":"km","higher_is_better":true}`); code != 200 {
		t.Fatalf("unit change returned %d", code)
	}
	got := s.Tests(1)[0].Derived["value"]
	if got < 4.98 || got > 4.995 {
		t.Errorf("3.1 mi became %v km, want ~4.989", got)
	}
	if code := put(`{"name":"Loop","measures":"x","value_type":"time","higher_is_better":true}`); code != 400 {
		t.Errorf("a type change with results returned %d, want 400", code)
	}
}

// A proposal held for approval survives on the block, is shown, and is
// applied or dismissed only by the athlete.
func TestPendingRevisionApproveAndDismiss(t *testing.T) {
	a, s := archiveAPI(t)
	ws, _ := internal.WeekBounds(time.Now())
	next := ws.AddDate(0, 0, 7).Format("2006-01-02")
	hours := 6.0
	mk := func() {
		s.SaveTrainingBlock(1, internal.TrainingBlock{ID: 70, UserID: 1, Status: "active",
			StartDate: ws.Format("2006-01-02"), PeakSetByAthlete: true,
			Weeks: []internal.BlockWeek{
				{Index: 1, WeekStart: ws.Format("2006-01-02"), Phase: internal.PhaseBuild, Hours: 10, DesignedHours: 10},
				{Index: 2, WeekStart: next, Phase: internal.PhaseBuild, Hours: 12, DesignedHours: 12},
			},
			PendingRevision: &internal.PlanRevision{NeedsRevision: true,
				Revisions: []internal.WeekRevision{{WeekStart: next, Hours: &hours, Why: "plan less"}}},
		})
	}
	mk()
	rec := httptest.NewRecorder()
	a.Routes().ServeHTTP(rec, signedIn(httptest.NewRequest("GET", "/api/plan/revision?user=1", nil)))
	if !strings.Contains(rec.Body.String(), `"pending_approval"`) || !strings.Contains(rec.Body.String(), "plan less") {
		t.Fatalf("the pending proposal is not shown: %s", rec.Body.String())
	}

	// Dismiss: plan untouched, proposal gone.
	if code := post(t, a, "/api/plan/revision/decide", `{"approve":false}`); code != 200 {
		t.Fatalf("dismiss returned %d", code)
	}
	b := s.TrainingBlocks(1)[0]
	if b.PendingRevision != nil || b.Weeks[1].Hours != 12 {
		t.Errorf("after dismiss: pending %v, week 2 %vh — want none and 12h", b.PendingRevision, b.Weeks[1].Hours)
	}

	// Approve: applied, within the designed-hours floor (6 = half of 12).
	mk()
	if code := post(t, a, "/api/plan/revision/decide", `{"approve":true}`); code != 200 {
		t.Fatalf("approve returned %d", code)
	}
	b = s.TrainingBlocks(1)[0]
	if b.PendingRevision != nil || b.Weeks[1].Hours != 6 {
		t.Errorf("after approve: pending %v, week 2 %vh — want none and 6h", b.PendingRevision, b.Weeks[1].Hours)
	}
	if code := post(t, a, "/api/plan/revision/decide", `{"approve":true}`); code != 404 {
		t.Errorf("deciding with nothing pending returned %d, want 404", code)
	}
}

func TestPreferencesRoundTripThroughTheAPI(t *testing.T) {
	a, s := archiveAPI(t)
	rec := httptest.NewRecorder()
	a.Routes().ServeHTTP(rec, signedIn(httptest.NewRequest("PUT", "/api/preferences?user=1",
		strings.NewReader(`{"sessions_per_week":{"swim":{"max":1},"bike":{}},"notes":" very comfortable swimming "}`))))
	if rec.Code != 200 {
		t.Fatalf("save returned %d: %s", rec.Code, rec.Body.String())
	}
	p := s.Preferences(1)
	if p.SessionsPerWeek["swim"].Max != 1 || p.Notes != "very comfortable swimming" || p.UpdatedAt == "" {
		t.Errorf("stored = %+v", p)
	}
	if !s.Preferences(2).Empty() {
		t.Error("one athlete's preferences leaked to the other")
	}
	rec = httptest.NewRecorder()
	a.Routes().ServeHTTP(rec, signedIn(httptest.NewRequest("PUT", "/api/preferences?user=1",
		strings.NewReader(`{"sessions_per_week":{"swim":{"min":3,"max":1}}}`))))
	if rec.Code != 400 {
		t.Errorf("an impossible bound returned %d, want 400", rec.Code)
	}
}
