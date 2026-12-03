package internal

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// ---- Durable jobs ----------------------------------------------------------

func waitJob(t *testing.T, r *JobRunner, uid int, id string) AIJob {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if j, ok := r.Get(uid, id); ok && j.Status != JobRunning {
			return j
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("job did not finish")
	return AIJob{}
}

func TestJobResultOutlivesTheRequest(t *testing.T) {
	a := &API{Jobs: NewJobRunner(nil)}
	release := make(chan struct{})
	h := a.durable("week", weekJobKey, func(w http.ResponseWriter, r *http.Request) {
		<-release // a slow model call
		writeJSON(w, 200, map[string]string{"summary": "a good week"})
	})

	rec := httptest.NewRecorder()
	h(rec, WithUser(httptest.NewRequest("POST", "/api/plan/week?async=1&user=2",
		strings.NewReader(`{"week_start":"2026-10-07","mode":"propose"}`)), 2))
	if rec.Code != 202 {
		t.Fatalf("an async start should answer at once with 202, got %d", rec.Code)
	}
	var started AIJob
	json.Unmarshal(rec.Body.Bytes(), &started)
	if started.Key != "2026-10-04" {
		t.Errorf("key = %q, want the week's start so any day of it finds the job", started.Key)
	}

	// The client is gone; the work finishes anyway.
	close(release)
	j := waitJob(t, a.Jobs, 2, started.ID)
	if j.Status != JobDone || !strings.Contains(string(j.Result), "a good week") {
		t.Errorf("job = %+v, want done with the handler's response", j)
	}
	if latest, ok := a.Jobs.Latest(2, "week", "2026-10-04"); !ok || latest.ID != started.ID {
		t.Error("a reopened dialog could not find its job by week")
	}
	if _, ok := a.Jobs.Get(1, started.ID); ok {
		t.Error("another athlete could read the job")
	}
}

func TestASecondStartJoinsTheRunningJob(t *testing.T) {
	r := NewJobRunner(nil)
	release := make(chan struct{})
	var calls int
	var mu sync.Mutex
	fn := func() (int, []byte) {
		mu.Lock()
		calls++
		mu.Unlock()
		<-release
		return 200, []byte(`{}`)
	}
	a := r.Start(1, "week", "2026-10-04", nil, fn)
	b := r.Start(1, "week", "2026-10-04", nil, fn)
	close(release)
	waitJob(t, r, 1, a.ID)
	if a.ID != b.ID {
		t.Error("a retry after reopening started — and paid for — a second model call")
	}
	if calls != 1 {
		t.Errorf("handler ran %d times, want 1", calls)
	}
}

func TestAFailedHandlerIsAFailedJob(t *testing.T) {
	r := NewJobRunner(nil)
	j := r.Start(1, "week", "k", nil, func() (int, []byte) {
		return 502, []byte(`{"error":"no usable sessions were produced"}`)
	})
	got := waitJob(t, r, 1, j.ID)
	if got.Status != JobFailed || got.Error != "no usable sessions were produced" {
		t.Errorf("job = %+v, want failed with the handler's message", got)
	}
}

func TestWithoutAsyncTheHandlerRunsInline(t *testing.T) {
	a := &API{Jobs: NewJobRunner(nil)}
	h := a.durable("week", weekJobKey, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]string{"ok": "yes"})
	})
	rec := httptest.NewRecorder()
	h(rec, WithUser(httptest.NewRequest("POST", "/api/plan/week", strings.NewReader(`{}`)), 1))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "yes") {
		t.Error("existing callers must see the route unchanged")
	}
}

// ---- Performance profile ---------------------------------------------------

func TestPerformanceProfileComputesZones(t *testing.T) {
	refs := AthleteRefs{FTPWatts: 200, SwimCSSPer100S: 86 / metresPerYard,
		RunRefDistanceM: 10000, RunRefTimeS: 50 * 60, WeightKg: 80}
	now := time.Date(2026, 10, 5, 0, 0, 0, 0, time.UTC)
	p := BuildPerformanceProfile(refs, nil, "imperial", now)

	bike := p["bike"].(map[string]any)
	if z := bike["zones"].(map[string]string)["endurance"]; z != "112–150 W" {
		t.Errorf("endurance = %q, want 112–150 W from a 200 W FTP", z)
	}
	if bike["w_per_kg"] != 2.5 {
		t.Errorf("w/kg = %v, want 2.5", bike["w_per_kg"])
	}
	swim := p["swim"].(map[string]any)
	if swim["css"] != "1:26 /100yd" {
		t.Errorf("css = %v, want 1:26 /100yd", swim["css"])
	}
	run := p["run"].(map[string]any)
	if run["threshold_pace"] == nil || run["zones"] == nil {
		t.Error("run threshold and zones should come from the reference")
	}
	if p["missing"] != nil {
		t.Errorf("nothing should be missing: %v", p["missing"])
	}
}

func TestPerformanceProfileNamesWhatIsMissing(t *testing.T) {
	p := BuildPerformanceProfile(AthleteRefs{WeightKg: 70}, nil, "imperial", time.Now())
	miss, _ := p["missing"].([]string)
	if len(miss) != 3 {
		t.Errorf("missing = %v, want bike, swim and run", miss)
	}
	if p["bike"] != nil {
		t.Error("no FTP must mean no invented power zones")
	}
}

func TestStaleReferenceIsFlagged(t *testing.T) {
	now := time.Date(2026, 10, 5, 0, 0, 0, 0, time.UTC)
	tests := []TestResult{{Kind: TestFTP20, Date: "2026-06-01", Applied: true}}
	p := BuildPerformanceProfile(AthleteRefs{FTPWatts: 200}, tests, "imperial", now)
	if p["bike"].(map[string]any)["stale"] != true {
		t.Error("an FTP from four months ago should be marked stale")
	}
}

// ---- Volume shape -----------------------------------------------------------

// The block both athletes ended up with: build weeks revised down below a
// taper that was never allowed to change.
func cutDownBlock() TrainingBlock {
	return TrainingBlock{Weeks: []BlockWeek{
		{Index: 1, WeekStart: "2026-09-06", Phase: PhaseBase, Hours: 5.6},
		{Index: 2, WeekStart: "2026-09-13", Phase: PhaseBase, Hours: 6.3},
		{Index: 3, WeekStart: "2026-09-20", Phase: PhaseBase, Hours: 4.3},
		{Index: 4, WeekStart: "2026-09-27", Phase: PhaseBase, Hours: 3.5, Recovery: true},
		{Index: 5, WeekStart: "2026-10-04", Phase: PhaseBuild, Hours: 3.5},
		{Index: 6, WeekStart: "2026-10-11", Phase: PhaseBuild, Hours: 3.8},
		{Index: 7, WeekStart: "2026-10-18", Phase: PhasePeak, Hours: 4.0},
		{Index: 8, WeekStart: "2026-10-25", Phase: PhaseTaper, Hours: 9.8},
		{Index: 9, WeekStart: "2026-11-01", Phase: PhaseTaper, Hours: 6.5},
	}}
}

func TestCutDownBlockIsFlagged(t *testing.T) {
	ws := validateVolumeShape(cutDownBlock().Weeks)
	for _, rule := range []string{"taper_exceeds_build", "build_below_taper", "build_sags", "peak_in_base"} {
		if !hasBlockRule(ws, rule) {
			t.Errorf("expected %s for a block revised below its taper", rule)
		}
	}
}

func TestAProperBuildIsNotFlagged(t *testing.T) {
	weeks := []BlockWeek{
		{Index: 1, Phase: PhaseBase, Hours: 6},
		{Index: 2, Phase: PhaseBase, Hours: 6.4},
		{Index: 3, Phase: PhaseBuild, Hours: 6.9},
		{Index: 4, Phase: PhaseBuild, Hours: 4.8, Recovery: true},
		{Index: 5, Phase: PhaseBuild, Hours: 7.4},
		{Index: 6, Phase: PhasePeak, Hours: 8},
		{Index: 7, Phase: PhaseTaper, Hours: 6},
		{Index: 8, Phase: PhaseTaper, Hours: 4},
	}
	if ws := validateVolumeShape(weeks); len(ws) != 0 {
		t.Errorf("a clean build with a recovery week was flagged: %+v", ws)
	}
}

// ---- Plan audit -------------------------------------------------------------

func TestAuditCatchesACutDownSeventyThreePlan(t *testing.T) {
	now := time.Date(2026, 10, 5, 12, 0, 0, 0, time.Local)
	ev := &Event{ID: 1, Name: "Race", Kind: "triathlon_70.3", Date: "2026-11-08",
		SubEvents: []SubEvent{{Discipline: "swim"}, {Discipline: "bike"}, {Discipline: "run"}}}
	b := cutDownBlock()
	res := AuditPlan(AuditInput{Event: ev, Block: &b, PlannerConfigured: true, Now: now})
	if res.Verdict != "not_ready" {
		t.Errorf("verdict = %s, want not_ready: %s", res.Verdict, res.Summary)
	}
	found := map[string]string{}
	for _, c := range res.Checks {
		found[c.ID] = c.Status
	}
	if found["block_shape"] != AuditFail {
		t.Errorf("block_shape = %s, want fail", found["block_shape"])
	}
	if found["peak_volume"] != AuditWarn {
		t.Errorf("a 6.3h peak for a 70.3 is light, got %s", found["peak_volume"])
	}
	if found["ref_bike"] != AuditInfo {
		t.Errorf("a missing FTP is an opportunity (info), got %s", found["ref_bike"])
	}
	for _, c := range res.Checks {
		if c.Status == AuditFail && c.Fix == "" {
			t.Errorf("failed check %q has no fix", c.ID)
		}
	}
}

func TestAuditJudgesLongSessionsByTrajectory(t *testing.T) {
	now := time.Date(2026, 9, 10, 12, 0, 0, 0, time.Local)
	ev := &Event{ID: 1, Kind: "triathlon_70.3", Date: "2026-12-06"}
	b := TrainingBlock{Weeks: []BlockWeek{
		{Index: 1, WeekStart: "2026-09-06", Phase: PhaseBuild, Hours: 7},
		{Index: 2, WeekStart: "2026-09-13", Phase: PhaseBuild, Hours: 7.5},
	}}
	for i := 3; i <= 10; i++ {
		b.Weeks = append(b.Weeks, BlockWeek{Index: i,
			WeekStart: addDays("2026-09-06", 7*(i-1)), Phase: PhaseBuild, Hours: 8})
	}
	b.Weeks = append(b.Weeks, BlockWeek{Index: 11, WeekStart: "2026-11-15", Phase: PhaseTaper, Hours: 5})
	// Week 1 is written: a 60-minute long run with eight build weeks still
	// to come is early, not short.
	sessions := []PlannedSession{
		{Date: "2026-09-08", Sport: "run", DurationMin: 60},
		{Date: "2026-09-09", Sport: "bike", DurationMin: 120},
	}
	res := AuditPlan(AuditInput{Event: ev, Block: &b, Sessions: sessions,
		PlannerConfigured: true, Now: now})
	for _, c := range res.Checks {
		if c.ID == "long_run" && c.Status != AuditPass {
			t.Errorf("a 60-min long run with 9 weeks to grow should be on track: %+v", c)
		}
	}
}

func TestAuditSkipsNonTriathlons(t *testing.T) {
	res := AuditPlan(AuditInput{Event: &Event{Kind: "hunt", Name: "Elk"}, Now: time.Now()})
	if res.Verdict != "not_assessed" {
		t.Errorf("verdict = %s, want not_assessed", res.Verdict)
	}
}

// ---- Tests only ever add -------------------------------------------------

// Missing tests must not change what the planner is told: no "missing"
// list, no staleness hedging, and no performance section at all when nothing
// has been measured — the brief an untested athlete got before.
func TestBriefPerformanceIsAdditiveOnly(t *testing.T) {
	now := time.Date(2026, 10, 5, 0, 0, 0, 0, time.UTC)
	if p := briefPerformance(BuildPerformanceProfile(AthleteRefs{WeightKg: 80}, nil, "imperial", now)); p != nil {
		t.Errorf("nothing measured must mean no performance section, got %v", p)
	}
	tests := []TestResult{{Kind: TestCSS, Date: "2026-05-01", Applied: true}}
	p := briefPerformance(BuildPerformanceProfile(
		AthleteRefs{SwimCSSPer100S: 94}, tests, "imperial", now))
	if p == nil || p["swim"] == nil {
		t.Fatal("a measured CSS must reach the planner")
	}
	if _, ok := p["missing"]; ok {
		t.Error("the planner must not be told which tests are missing")
	}
	if p["swim"].(map[string]any)["stale"] != nil {
		t.Error("staleness is for the athlete, not the planner")
	}
	if p["bike"] != nil || p["run"] != nil {
		t.Error("untested disciplines must be absent, not described")
	}
}

// Missing tests are information, never a reason a plan is judged worse.
func TestMissingTestsDoNotAffectTheVerdict(t *testing.T) {
	now := time.Date(2026, 10, 5, 12, 0, 0, 0, time.Local)
	ev := &Event{ID: 1, Kind: "triathlon_70.3", Date: "2027-01-31"}
	b := TrainingBlock{Weeks: []BlockWeek{{Index: 1, WeekStart: "2026-10-04", Phase: PhaseBuild, Hours: 9}}}
	with := AuditPlan(AuditInput{Event: ev, Block: &b, PlannerConfigured: true, Now: now,
		Refs: AthleteRefs{FTPWatts: 250, SwimCSSPer100S: 90, RunRefDistanceM: 5000, RunRefTimeS: 1200}})
	without := AuditPlan(AuditInput{Event: ev, Block: &b, PlannerConfigured: true, Now: now})
	if with.Verdict != without.Verdict {
		t.Errorf("verdict with tests %s, without %s: missing tests changed it", with.Verdict, without.Verdict)
	}
}

// The default peak and the audit's target respect the runway: eight weeks
// from a four-hour baseline does not reach a 70.3's ideal.
func TestRecommendedPeakIsCappedByTheRunway(t *testing.T) {
	now := time.Date(2026, 10, 5, 12, 0, 0, 0, time.Local)
	ev := &Event{ID: 1, Kind: "triathlon_70.3", Date: "2026-11-29",
		SubEvents: []SubEvent{{Discipline: "swim"}, {Discipline: "bike"}, {Discipline: "run"}}}
	var weeks []BlockWeek
	for i := 0; i < 8; i++ {
		ph := PhaseBuild
		if i >= 6 {
			ph = PhaseTaper
		}
		weeks = append(weeks, BlockWeek{Index: i + 1, WeekStart: addDays("2026-10-04", 7*i), Phase: ph, Hours: 5})
	}
	// Four hours a week of riding over the last four weeks.
	var acts []Activity
	for d := 0; d < 28; d += 7 {
		acts = append(acts, Activity{Sport: "bike", DurationS: 4 * 3600,
			StartTime: time.Date(2026, 9, 6+d, 9, 0, 0, 0, time.Local)})
	}
	b := TrainingBlock{Weeks: weeks}
	got, why := recommendedPeak(AuditInput{Event: ev, Block: &b, Activities: acts, Now: now},
		raceProfiles["triathlon_70.3"])
	want := ReachablePeakHours(4, 5)
	if got != want || got >= 8 {
		t.Errorf("recommended peak %.1f (%s), want the reachable %.1f", got, why, want)
	}
}

func TestBaselineGivesOtherTrainingHalfCredit(t *testing.T) {
	ws := time.Date(2026, 10, 4, 0, 0, 0, 0, time.Local)
	at := func(sport string, h int) Activity {
		return Activity{Sport: sport, DurationS: h * 3600,
			StartTime: time.Date(2026, 9, 20, 9, 0, 0, 0, time.Local)}
	}
	acts := []Activity{at("run", 4), at("hike", 8)}
	if got := TrainingBaselineHours(acts, []string{"swim", "bike", "run"}, ws, 4); got != 2 {
		t.Errorf("baseline %.1f, want 2.0 ((4 + 8/2) / 4 weeks)", got)
	}
}

// From a live design: a hunt week dips to 2h, the week after returns to
// 6.5h, and the peak goes to 8h. Against the week just before, that read as
// a 23% jump; against the 7.5h held a fortnight earlier it is 7%.
func TestRampIsMeasuredAgainstRecentCapacity(t *testing.T) {
	weeks := []BlockWeek{
		{Index: 1, Phase: PhaseBase, Hours: 6.5},
		{Index: 2, Phase: PhaseBase, Hours: 5.5, Recovery: true},
		{Index: 3, Phase: PhaseBuild, Hours: 7.0},
		{Index: 4, Phase: PhaseBuild, Hours: 7.5},
		{Index: 5, Phase: PhaseBuild, Hours: 2.0, Recovery: true},
		{Index: 6, Phase: PhaseBuild, Hours: 6.5},
		{Index: 7, Phase: PhasePeak, Hours: 8.0},
		{Index: 8, Phase: PhaseTaper, Hours: 6.5},
		{Index: 9, Phase: PhaseTaper, Hours: 4.5},
	}
	if ws := ValidateBlock(TrainingBlock{Weeks: weeks}, nil, User{}); hasBlockRule(ws, "ramp_rate") {
		t.Errorf("returning to a recently held load was flagged as a ramp: %+v", ws)
	}
	// A genuine jump is still caught.
	weeks[6].Hours = 9.5
	if ws := ValidateBlock(TrainingBlock{Weeks: weeks}, nil, User{}); !hasBlockRule(ws, "ramp_rate") {
		t.Error("9.5h after a 7.5h high is a real ramp and should be flagged")
	}
}

// From a live design: "Deliberate down week to absorb the bike load", not
// flagged as recovery, cascaded into three false warnings.
func TestADescribedDownWeekIsLabelledRecovery(t *testing.T) {
	b := TrainingBlock{StartDate: "2026-10-04", Weeks: []BlockWeek{
		{Index: 1, Phase: PhaseBuild, Hours: 5.7, Focus: "Race-pace work"},
		{Index: 2, Phase: PhaseBuild, Hours: 5.0, Focus: "Deliberate down week to absorb the bike load"},
		{Index: 3, Phase: PhaseBuild, Hours: 4.0, Focus: "Long ride cut short", Note: "athlete away"},
	}}
	RepairBlock(&b, "2026-10-04", 3)
	if !b.Weeks[1].Recovery {
		t.Error("a week described as a down week should be marked recovery")
	}
	if b.Weeks[2].Recovery {
		t.Error("a lighter week that does not say it is a down week must stay visible as a sag")
	}
}

// The gap the in-block ramp checks could not see: a design opening at 9h for
// an athlete doing about 5.5h. Every week-to-week step inside it can pass.
func TestBlockStartIsCheckedAgainstWhatTheAthleteDoes(t *testing.T) {
	weeks := []BlockWeek{
		{Index: 1, WeekStart: "2026-10-04", Phase: PhaseBase, Hours: 9.0},
		{Index: 2, WeekStart: "2026-10-11", Phase: PhaseBase, Hours: 8.0, Recovery: true},
		{Index: 3, WeekStart: "2026-10-18", Phase: PhaseBuild, Hours: 9.5},
	}
	ws := ValidateBlockStart(weeks, 5.5, "2026-10-04")
	if len(ws) != 1 || ws[0].Rule != "start_above_baseline" || ws[0].Severity != "strong" {
		t.Errorf("a 64%% opening jump should be a strong warning: %+v", ws)
	}
	// A start near what they do is fine.
	weeks[0].Hours = 5.8
	if ws := ValidateBlockStart(weeks, 5.5, "2026-10-04"); len(ws) != 0 {
		t.Errorf("a 5%% opening step was flagged: %+v", ws)
	}
	// A block under way is judged on its next training week, not week 1.
	weeks[0].Hours = 9.0
	if ws := ValidateBlockStart(weeks, 9.0, "2026-10-11"); len(ws) != 0 {
		t.Errorf("next week 9.5h against 9h done should pass: %+v", ws)
	}
	if ws := ValidateBlockStart(weeks, 0, "2026-10-04"); ws != nil {
		t.Error("no recorded training must not produce a warning")
	}
}
