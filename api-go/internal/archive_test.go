package internal

import (
	"testing"
	"time"
)

// Archived items are kept on record and out of every decision.

func TestLiveFiltersDropArchived(t *testing.T) {
	acts := []Activity{{ID: 1}, {ID: 2, Archived: true}}
	if got := liveActivities(acts); len(got) != 1 || got[0].ID != 1 {
		t.Errorf("live activities = %+v", got)
	}
	ss := []PlannedSession{{ID: 1, Archived: true}, {ID: 2}}
	if got := liveSessions(ss); len(got) != 1 || got[0].ID != 2 {
		t.Errorf("live sessions = %+v", got)
	}
	tests := []TestResult{
		{ID: 1, Kind: TestFTP20},
		{ID: 2, Kind: TestFTP20, Archived: true},
		{ID: 3, Kind: TestCSS},
	}
	got := liveTests(tests, []string{string(TestCSS)})
	if len(got) != 1 || got[0].ID != 1 {
		t.Errorf("an archived result and every result of an archived test must drop: %+v", got)
	}
}

// The linker must neither match an archived activity to a plan nor count an
// archived session as missed.
func TestReconcileIgnoresArchived(t *testing.T) {
	now := time.Date(2026, 9, 20, 12, 0, 0, 0, time.UTC)
	a := act(1, "2026-09-14", "06:00", "run", 50, "easy")
	a.Archived = true
	p := plan(1, "2026-09-14", "06:00", "run", 50, "easy", false)
	res := Reconcile([]Activity{a}, []PlannedSession{p}, now)
	if len(res.Linked) != 0 || len(res.Suggestions) != 0 {
		t.Error("an archived activity was matched to a session")
	}

	b := act(2, "2026-09-14", "06:00", "run", 50, "easy")
	q := plan(2, "2026-09-14", "06:00", "run", 50, "easy", false)
	q.Archived = true
	res = Reconcile([]Activity{b}, []PlannedSession{q}, now)
	if len(res.Linked) != 0 {
		t.Error("an activity was matched to an archived session")
	}
	if len(res.Missed) != 0 {
		t.Error("an archived session was marked missed")
	}
	if len(res.Unplanned) != 0 {
		t.Error("an archived session's day still made its activity 'unplanned'")
	}
}

func TestComplianceIgnoresArchivedViaLiveLists(t *testing.T) {
	ss := liveSessions([]PlannedSession{
		{ID: 1, Date: "2026-09-14", Sport: "run", DurationMin: 60, Status: "missed"},
		{ID: 2, Date: "2026-09-15", Sport: "run", DurationMin: 60, Status: "missed", Archived: true},
	})
	c := ComputeCompliance("2026-09-13", ss, nil)
	if c.Planned != 1 || c.Missed != 1 {
		t.Errorf("planned %d missed %d, want 1/1 — the archived session must not count", c.Planned, c.Missed)
	}
}

// ---- Custom value types ----------------------------------------------------

func TestPacePowerHeartRateAndSpeedTypes(t *testing.T) {
	cases := []struct {
		c    CustomProtocol
		v    float64
		want string
	}{
		{CustomProtocol{ValueType: ValuePace, Unit: "/mi"}, 465, "7:45 /mi"},
		{CustomProtocol{ValueType: ValuePace}, 95, "1:35 /mi"},
		{CustomProtocol{ValueType: ValuePower, Unit: "w"}, 310.4, "310 W"},
		{CustomProtocol{ValueType: ValueHeartRate}, 152, "152 bpm"},
		{CustomProtocol{ValueType: ValueSpeed, Unit: "MPH"}, 18.24, "18.2 mph"},
	}
	for _, tc := range cases {
		c := tc.c
		if err := c.Normalize(); err != nil {
			t.Fatalf("%+v: %v", tc.c, err)
		}
		if got := CustomDisplay(c, tc.v); got != tc.want {
			t.Errorf("%s %q: display %q, want %q", c.ValueType, c.Unit, got, tc.want)
		}
	}
	p := CustomProtocol{ValueType: ValuePace, Unit: "/100yd"}
	p.Normalize()
	if in := ProtocolFromCustom(p).Inputs[0]; in.Kind != "duration" {
		t.Errorf("a pace is entered as mm:ss, got input kind %q", in.Kind)
	}
	bad := CustomProtocol{ValueType: ValuePower, Unit: "bpm"}
	if err := bad.Normalize(); err == nil {
		t.Error("a power in bpm should be rejected")
	}
}

func TestUnitConversionKeepsMeaning(t *testing.T) {
	check := func(vt, from, to string, v, want float64) {
		t.Helper()
		got, ok := ConvertCustomValue(vt, from, to, v)
		if !ok || got < want*0.999 || got > want*1.001 {
			t.Errorf("%s %v %s -> %s = %v (ok %v), want %v", vt, v, from, to, got, ok, want)
		}
	}
	check(ValueDistance, "mi", "km", 3.1, 4.989)
	check(ValueWeight, "kg", "lb", 100, 220.46)
	check(ValuePace, "/mi", "/km", 480, 298.26) // 8:00/mi is 4:58/km
	check(ValuePace, "/100yd", "/100m", 90, 98.43)
	check(ValueSpeed, "km/h", "mph", 30, 18.64)
	if _, ok := ConvertCustomValue(ValueNumber, "watts", "kcal", 5); ok {
		t.Error("free-text units are labels and cannot be converted")
	}
}

// ---- Custom tests in the planner brief -----------------------------------

func TestCustomTestsReachThePlannerAsMeasuredContext(t *testing.T) {
	hill := CustomProtocol{ID: 7, Kind: CustomKind(7), Name: "Hill repeats", Discipline: "run",
		Measures: "Time for 5 reps", ValueType: ValueTime, HigherIsBetter: false}
	never := CustomProtocol{ID: 8, Kind: CustomKind(8), Name: "Never done", ValueType: ValuePower}
	tests := []TestResult{
		{Kind: hill.Kind, Date: "2026-08-01", Derived: map[string]float64{"value": 1100}},
		{Kind: hill.Kind, Date: "2026-09-12", Derived: map[string]float64{"value": 1042}},
	}
	got := customTestsSummary(tests, []CustomProtocol{hill, never})
	if len(got) != 1 {
		t.Fatalf("only tests with results belong in the brief, got %d", len(got))
	}
	m := got[0]
	if m["latest"] != "17:22" || m["previous"] != "18:20" || m["trend"] != "improving" {
		t.Errorf("summary = %v, want 17:22 from 18:20, improving (lower time is better)", m)
	}
	if briefPerformance(map[string]any{"custom_tests": got}) == nil {
		t.Error("custom tests alone are measured data and belong in the brief")
	}
}

func TestTrendsCarryValueTypes(t *testing.T) {
	now := time.Date(2026, 10, 5, 0, 0, 0, 0, time.UTC)
	c := CustomProtocol{Kind: CustomKind(3), Name: "5-min power", ValueType: ValuePower, Unit: "W", HigherIsBetter: true}
	tests := []TestResult{
		{Kind: TestCSS, Date: "2026-09-01", Derived: map[string]float64{"css_per_100yd_s": 88}},
		{Kind: c.Kind, Date: "2026-09-01", Derived: map[string]float64{"value": 300}},
	}
	for _, tr := range BuildTrends(tests, now, []CustomProtocol{c}) {
		want := map[TestKind]string{TestCSS: ValuePace, c.Kind: ValuePower}[tr.Kind]
		if tr.ValueType != want {
			t.Errorf("%s value type %q, want %q", tr.Kind, tr.ValueType, want)
		}
	}
}

// sessionStore serves sessions for tests; everything else is unused.
type sessionStore struct {
	Store
	ss []PlannedSession
}

func (s sessionStore) Sessions(int) []PlannedSession { return s.ss }

// A revision rewrites weeks that have sessions. On weeks never written it
// became filling them, several weeks ahead, a slow model call each.
func TestRevisionOnlyRegeneratesWrittenWeeks(t *testing.T) {
	a := &API{S: sessionStore{ss: []PlannedSession{
		{ID: 1, Date: "2026-10-14", Sport: "run", Status: "planned"},
		{ID: 2, Date: "2026-10-21", Sport: "run", Status: "planned", Archived: true},
	}}}
	got := a.weeksWithSessions(1, []string{"2026-10-04", "2026-10-11", "2026-10-18"})
	if len(got) != 1 || got[0] != "2026-10-11" {
		t.Errorf("weeks to regenerate = %v, want only 2026-10-11 (archived sessions do not count)", got)
	}
}
