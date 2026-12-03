package internal

import (
	"testing"
	"time"
)

// Linking is what makes evaluation mean anything: without it "compliance" is a
// session count that cannot tell a missed session from a substituted one.

func act(id int, date, start, sport string, durMin int, intensity string) Activity {
	t, _ := time.Parse("2006-01-02 15:04", date+" "+start)
	a := Activity{
		ID: id, Sport: sport, StartTime: t, DurationS: durMin * 60,
		Intensity: intensity, Name: sport, LinkSource: "none",
	}
	a.Vectors = ScoreVectors(sport, intensity, durMin, 0, 78, 0)
	a.Contrib = ScoreContrib(sport, a.Vectors)
	return a
}

func plan(id int, date, start, sport string, durMin int, intensity string, key bool) PlannedSession {
	p := sess(id, date, start, sport, intensity, durMin, key)
	p.Vectors = ScoreVectors(sport, intensity, durMin, 0, 78, 0)
	return p
}

var testNow = time.Date(2026, 9, 20, 12, 0, 0, 0, time.UTC)

func TestExactMatchAutoLinks(t *testing.T) {
	acts := []Activity{act(1, "2026-09-14", "06:05", "run", 50, "easy")}
	plans := []PlannedSession{plan(1, "2026-09-14", "06:00", "run", 50, "easy", false)}

	res := Reconcile(acts, plans, testNow)
	if len(res.Linked) != 1 {
		t.Fatalf("expected 1 auto-link, got %d (suggestions %d)", len(res.Linked), len(res.Suggestions))
	}
	if res.Linked[0].Status != "completed" {
		t.Errorf("status = %q, want completed", res.Linked[0].Status)
	}
}

// A much shorter session is "modified", not "completed" — you did something,
// but not the thing planned.
func TestShortSessionIsModified(t *testing.T) {
	acts := []Activity{act(1, "2026-09-14", "06:00", "run", 25, "easy")}
	plans := []PlannedSession{plan(1, "2026-09-14", "06:00", "run", 60, "easy", false)}

	res := Reconcile(acts, plans, testNow)
	all := append(res.Linked, LinkResult{})
	found := ""
	for _, l := range all {
		if l.PlannedSessionID == 1 {
			found = l.Status
		}
	}
	if found == "" && len(res.Suggestions) > 0 {
		found = res.Suggestions[0].Status
	}
	if found != "modified" {
		t.Errorf("status = %q, want modified", found)
	}
}

// The case a session count cannot see: a ruck done instead of a run is not a
// missed session.
func TestDifferentSportIsSubstituted(t *testing.T) {
	acts := []Activity{act(1, "2026-09-14", "06:00", "ruck", 60, "easy")}
	plans := []PlannedSession{plan(1, "2026-09-14", "06:00", "run", 60, "easy", false)}

	res := Reconcile(acts, plans, testNow)
	status := ""
	for _, l := range res.Linked {
		status = l.Status
	}
	for _, s := range res.Suggestions {
		status = s.Status
	}
	if status != "substituted" {
		t.Errorf("status = %q, want substituted", status)
	}
}

func TestPlannedSessionWithNoActivityIsMissed(t *testing.T) {
	plans := []PlannedSession{plan(1, "2026-09-14", "06:00", "run", 50, "easy", false)}
	res := Reconcile(nil, plans, testNow)
	if len(res.Missed) != 1 || res.Missed[0] != 1 {
		t.Errorf("expected session 1 missed, got %v", res.Missed)
	}
}

// A session from this morning is not missed — it may simply not be logged yet.
func TestRecentSessionIsNotYetMissed(t *testing.T) {
	today := testNow.Format("2006-01-02")
	plans := []PlannedSession{plan(1, today, "06:00", "run", 50, "easy", false)}
	res := Reconcile(nil, plans, testNow)
	if len(res.Missed) != 0 {
		t.Errorf("today's session marked missed: %v", res.Missed)
	}
}

// Greedy per-activity matching would let a good-but-not-best pair steal a
// session that another activity matched better.
func TestMatchingIsGlobalNotGreedy(t *testing.T) {
	acts := []Activity{
		act(1, "2026-09-14", "06:00", "run", 30, "easy"), // weaker match
		act(2, "2026-09-14", "06:00", "run", 60, "easy"), // exact match
	}
	plans := []PlannedSession{plan(1, "2026-09-14", "06:00", "run", 60, "easy", false)}

	res := Reconcile(acts, plans, testNow)
	if len(res.Linked) != 1 {
		t.Fatalf("expected exactly 1 link, got %d", len(res.Linked))
	}
	if res.Linked[0].ActivityID != 2 {
		t.Errorf("linked activity %d, want 2 (the better match)", res.Linked[0].ActivityID)
	}
}

func TestOneActivityLinksToOneSession(t *testing.T) {
	acts := []Activity{act(1, "2026-09-14", "06:00", "run", 50, "easy")}
	plans := []PlannedSession{
		plan(1, "2026-09-14", "06:00", "run", 50, "easy", false),
		plan(2, "2026-09-14", "06:30", "run", 50, "easy", false),
	}
	res := Reconcile(acts, plans, testNow)
	if len(res.Linked) > 1 {
		t.Errorf("one activity linked to %d sessions", len(res.Linked))
	}
}

// A user's own link is authoritative and the matcher must not re-decide it.
func TestUserLinkIsNotOverridden(t *testing.T) {
	a := act(1, "2026-09-14", "06:00", "run", 50, "easy")
	a.LinkSource = "user"
	sid := 99
	a.PlannedSessionID = &sid

	plans := []PlannedSession{plan(1, "2026-09-14", "06:00", "run", 50, "easy", false)}
	res := Reconcile([]Activity{a}, plans, testNow)
	for _, l := range res.Linked {
		if l.ActivityID == 1 {
			t.Error("matcher overrode a user link")
		}
	}
}

// Activities from before any plan existed are not "unplanned" in a useful
// sense; counting them makes the number meaningless.
func TestUnplannedOnlyCountsDaysWithAPlan(t *testing.T) {
	acts := []Activity{
		act(1, "2026-09-14", "06:00", "swim", 40, "easy"), // day has a plan
		act(2, "2026-08-01", "06:00", "swim", 40, "easy"), // no plan then
	}
	plans := []PlannedSession{plan(1, "2026-09-14", "17:00", "strength", 45, "moderate", false)}

	res := Reconcile(acts, plans, testNow)
	for _, id := range res.Unplanned {
		if id == 2 {
			t.Error("activity from before the plan counted as unplanned")
		}
	}
}

func TestApplyReconcileSetsBothSides(t *testing.T) {
	acts := []Activity{act(1, "2026-09-14", "06:00", "run", 50, "easy")}
	plans := []PlannedSession{plan(1, "2026-09-14", "06:00", "run", 50, "easy", false)}

	res := Reconcile(acts, plans, testNow)
	acts, plans = ApplyReconcile(res, acts, plans)

	if acts[0].PlannedSessionID == nil || *acts[0].PlannedSessionID != 1 {
		t.Error("activity not linked to the session")
	}
	if plans[0].LinkedActivity == nil || *plans[0].LinkedActivity != 1 {
		t.Error("session not linked to the activity")
	}
	if acts[0].LinkSource != "auto" {
		t.Errorf("link source = %q, want auto", acts[0].LinkSource)
	}
	if plans[0].Status != "completed" {
		t.Errorf("session status = %q, want completed", plans[0].Status)
	}
}

// --- Compliance ---------------------------------------------------------

func TestComplianceCountsSubstitutionsAsDone(t *testing.T) {
	sessions := []PlannedSession{
		{ID: 1, Date: "2026-09-14", Status: "completed"},
		{ID: 2, Date: "2026-09-15", Status: "substituted"},
		{ID: 3, Date: "2026-09-16", Status: "missed"},
	}
	c := ComputeCompliance("2026-09-14", sessions, nil)
	if c.CompliancePct < 66 || c.CompliancePct > 67 {
		t.Errorf("compliance = %.1f%%, want ~66.7 (substitution counts as done)", c.CompliancePct)
	}
}

// The headline percentage hides the distinction that matters most.
func TestComplianceNoteHighlightsKeySessions(t *testing.T) {
	sessions := []PlannedSession{
		{ID: 1, Date: "2026-09-14", Status: "completed", Key: true},
		{ID: 2, Date: "2026-09-15", Status: "missed"},
		{ID: 3, Date: "2026-09-16", Status: "missed"},
	}
	c := ComputeCompliance("2026-09-14", sessions, nil)
	if c.KeySessionsHit != 1 || c.KeySessions != 1 {
		t.Fatalf("key sessions %d/%d, want 1/1", c.KeySessionsHit, c.KeySessions)
	}
	if c.Note == "" || c.CompliancePct >= 90 {
		t.Errorf("note should call out that the key session landed: %q", c.Note)
	}
}

// --- Assessment ---------------------------------------------------------

func briefFor(delta float64, daysOut int, disciplines int) ReadinessBrief {
	var b ReadinessBrief
	b.Event.Name = "Test Race"
	b.Event.Kind = "triathlon_70.3"
	b.Event.DaysOut = daysOut
	b.Targets = append(b.Targets, struct {
		Discipline string  `json:"discipline"`
		Target     string  `json:"target_time"`
		Predicted  string  `json:"predicted_time"`
		Range      string  `json:"prediction_range"`
		DeltaPct   float64 `json:"delta_pct"`
	}{"overall", "5:45:00", "6:00:00", "5:50:00–6:20:00", delta})

	for i := 0; i < disciplines; i++ {
		name := []string{"swim", "bike", "run"}[i]
		b.Disciplines = append(b.Disciplines, struct {
			Discipline    string  `json:"discipline"`
			Readiness     int     `json:"readiness"`
			FitnessRatio  float64 `json:"fitness_ratio"`
			Specificity   float64 `json:"specificity"`
			Trajectory    float64 `json:"trajectory"`
			WeeklyMinutes int     `json:"weekly_minutes_last_8wk"`
			TrendPerWeek  float64 `json:"fitness_trend_per_week"`
			Limiter       string  `json:"limiter,omitempty"`
		}{name, 40 + i*20, 0.5, 0.5, 0.6, 60, 0.5, ""})
	}
	return b
}

func TestVerdictTracksTheGap(t *testing.T) {
	cases := []struct {
		delta float64
		days  int
		want  string
	}{
		{-5, 60, "conservative"},
		{2, 60, "realistic"},
		{8, 60, "ambitious"},
		{25, 30, "unrealistic"},
	}
	for _, c := range cases {
		got := StubReadinessAssessment(briefFor(c.delta, c.days, 3), 1, testNow)
		if got.TargetVerdict != c.want {
			t.Errorf("delta %.0f%% at %d days -> %q, want %q",
				c.delta, c.days, got.TargetVerdict, c.want)
		}
	}
}

// A large gap 6 months out is ambitious, not unrealistic — there is time.
func TestLongRunwaySoftensTheVerdict(t *testing.T) {
	near := StubReadinessAssessment(briefFor(25, 30, 3), 1, testNow)
	far := StubReadinessAssessment(briefFor(25, 200, 3), 1, testNow)
	if near.TargetVerdict != "unrealistic" {
		t.Errorf("near-term big gap = %q, want unrealistic", near.TargetVerdict)
	}
	if far.TargetVerdict == "unrealistic" {
		t.Error("a 25% gap 200 days out should not be called unrealistic")
	}
}

func TestConfidenceRisesAsTheEventApproaches(t *testing.T) {
	far := StubReadinessAssessment(briefFor(5, 300, 3), 1, testNow)
	near := StubReadinessAssessment(briefFor(5, 10, 3), 1, testNow)
	if far.Confidence != "low" || near.Confidence != "high" {
		t.Errorf("confidence far=%q near=%q, want low/high", far.Confidence, near.Confidence)
	}
}

// A flat discipline is a worse problem than a low-but-climbing one.
func TestLimiterPrefersFlatTrend(t *testing.T) {
	b := briefFor(5, 60, 3)
	b.Disciplines[0].Readiness = 55      // swim: higher score...
	b.Disciplines[0].TrendPerWeek = -0.2 // ...but going backwards
	b.Disciplines[1].Readiness = 45      // bike: lower score, improving
	b.Disciplines[1].TrendPerWeek = 1.2
	b.Disciplines[2].Readiness = 70
	b.Disciplines[2].TrendPerWeek = 0.8

	got := StubReadinessAssessment(b, 1, testNow)
	if got.Limiter != "swim" {
		t.Errorf("limiter = %q, want swim (flat trend beats raw score)", got.Limiter)
	}
}

// An event with no legs still has a limiting discipline.
func TestHuntGetsALimiter(t *testing.T) {
	var b ReadinessBrief
	b.Event.Kind = "hunt"
	b.Event.DaysOut = 40
	got := StubReadinessAssessment(b, 1, testNow)
	if got.Limiter == "" {
		t.Error("hunt assessment has no limiter")
	}
	if got.LimiterReason == "" {
		t.Error("hunt assessment has no limiter reason")
	}
}

// Claiming "0% compliance" from weeks that had no plan is worse than silence.
func TestNoComplianceClaimWithoutData(t *testing.T) {
	b := briefFor(5, 60, 3)
	b.Compliance = []Compliance{{WeekStart: "2026-09-07", Planned: 0}}
	got := StubReadinessAssessment(b, 1, testNow)
	for _, r := range got.Recommendations {
		if r.Action == "Plan fewer sessions per week." {
			t.Error("recommended fewer sessions from weeks that had no plan")
		}
	}
	// Match the phrase, not the digits — "40% readiness" contains "0%".
	if contains(got.Assessment, "Compliance is 0%") {
		t.Errorf("assessment cites 0%% compliance from absent data: %q", got.Assessment)
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

// The model may judge; it may not invent disciplines.
func TestValidationRejectsUnknownDiscipline(t *testing.T) {
	b := briefFor(5, 60, 3)
	b.BiggestLever = "bike"
	a := ReadinessAssessment{
		Limiter: "kayaking", TargetVerdict: "realistic", Headline: "x",
		Recommendations: []Recommendation{{Discipline: "curling", Action: "a", Why: "b"}},
	}
	problems := ValidateAssessment(&a, b)
	if len(problems) < 2 {
		t.Errorf("expected 2 problems, got %d: %v", len(problems), problems)
	}
	if a.Limiter != "bike" {
		t.Errorf("limiter not corrected: %q", a.Limiter)
	}
	if a.Recommendations[0].Discipline != "" {
		t.Errorf("bad recommendation discipline not cleared: %q", a.Recommendations[0].Discipline)
	}
}

func TestValidationRejectsUnknownVerdict(t *testing.T) {
	a := ReadinessAssessment{TargetVerdict: "vibes", Headline: "x"}
	if problems := ValidateAssessment(&a, briefFor(5, 60, 3)); len(problems) == 0 {
		t.Error("unknown verdict accepted")
	}
	if a.TargetVerdict != "realistic" {
		t.Errorf("verdict not corrected: %q", a.TargetVerdict)
	}
}

// A suggested target is offered only when the current one is out of reach.
func TestSuggestedTargetOnlyWhenUnrealistic(t *testing.T) {
	ok := StubReadinessAssessment(briefFor(2, 60, 3), 1, testNow)
	if ok.SuggestedTarget != "" {
		t.Errorf("suggested a new target for a realistic one: %q", ok.SuggestedTarget)
	}
	bad := StubReadinessAssessment(briefFor(30, 20, 3), 1, testNow)
	if bad.SuggestedTarget == "" {
		t.Error("no suggested target for an unrealistic one")
	}
}
