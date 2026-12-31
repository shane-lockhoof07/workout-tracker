package db

import (
	"database/sql"
	"os"
	"testing"
	"time"

	"workout-tracker/internal"
)

// These tests need a real Postgres: the point is to catch what a mock cannot —
// a column name that does not match the struct, a JSONB round-trip that loses
// a nested field, an ON CONFLICT clause naming the wrong constraint. Set
// TEST_DATABASE_URL to run them.
func testStore(t *testing.T) *Store {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	conn, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := conn.Ping(); err != nil {
		t.Fatalf("ping: %v", err)
	}
	// Each test starts from a known-empty schema so ordering between tests
	// cannot make one pass because another happened to run first.
	//
	// This needs a role that owns the schema. The deploy script's `workout`
	// role deliberately does not (it is granted create rights, not
	// ownership), so point TEST_DATABASE_URL at a throwaway database owned by
	// the connecting user rather than at the deployed one.
	if _, err := conn.Exec(`DROP SCHEMA public CASCADE; CREATE SCHEMA public`); err != nil {
		t.Fatalf("reset schema: %v", err)
	}
	if err := Migrate(conn); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	s := NewStore(conn)
	t.Cleanup(func() { conn.Close() })
	return s
}

func TestMigrateIsIdempotent(t *testing.T) {
	s := testStore(t)
	// Running again must be a no-op, not an error: every pod start calls it.
	if err := Migrate(s.conn); err != nil {
		t.Fatalf("second migrate: %v", err)
	}
	// Every migration on disk must be recorded exactly once, however many
	// there are — the count is not pinned so adding one does not fail this.
	all, err := loadMigrations()
	if err != nil {
		t.Fatal(err)
	}
	var n int
	if err := s.conn.QueryRow(`SELECT COUNT(*) FROM schema_migrations`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != len(all) {
		t.Errorf("schema_migrations has %d rows, want %d", n, len(all))
	}
}

func TestUserRoundTrip(t *testing.T) {
	s := testStore(t)
	s.SeedUsers()

	users := s.Users()
	if len(users) != 2 {
		t.Fatalf("got %d users, want 2", len(users))
	}
	if users[0].Name != "Jordan" || users[1].Name != "Alex" {
		t.Errorf("unexpected users: %v", users)
	}
	if !users[1].ShiftWorker {
		t.Error("Alex should be a shift worker")
	}
	if users[0].HomeAltitudeM != 1609 {
		t.Errorf("altitude = %d, want 1609", users[0].HomeAltitudeM)
	}

	// Seeding twice must not duplicate or reset — a redeploy calls this.
	u := users[0]
	u.TypicalWeeklyHours = 14
	s.SaveUser(u)
	s.SeedUsers()

	again := s.Users()
	if len(again) != 2 {
		t.Fatalf("reseeding changed user count to %d", len(again))
	}
	if again[0].TypicalWeeklyHours != 14 {
		t.Errorf("reseeding clobbered an edited profile: hours = %v", again[0].TypicalWeeklyHours)
	}
}

// Activities carry the most nesting, so this is where a JSONB mistake shows.
func TestActivityRoundTrip(t *testing.T) {
	s := testStore(t)
	s.SeedUsers()

	sessionID := 42
	orig := internal.StrengthSet{
		ID: 1, Exercise: "squat", SetNum: 1, Reps: 5, WeightKg: 100, Source: "garmin",
	}
	acts := []internal.Activity{{
		ID: 100, UserID: 1, Sport: "run", SubSport: "trail",
		StartTime: time.Date(2026, 9, 1, 6, 30, 0, 0, time.UTC),
		DurationS: 3600, DistanceM: 10000, ElevGainM: 300,
		AvgHR: 148, Name: "Morning trail run", Intensity: "moderate",
		Vectors:          internal.Vectors{AerobicLoad: 55.5, StructuralLower: 30},
		Contrib:          map[string]float64{"run": 1.0},
		PlannedSessionID: &sessionID, LinkConfidence: 0.92, LinkSource: "auto",
	}, {
		ID: 101, UserID: 1, Sport: "strength",
		StartTime: time.Date(2026, 9, 2, 17, 0, 0, 0, time.UTC),
		DurationS: 2700, Name: "Lower body", Intensity: "hard",
		StrengthSets: []internal.StrengthSet{{
			ID: 1, Exercise: "squat", SetNum: 1, Reps: 5, WeightKg: 102.5,
			RPE: 8, Source: "user", Edited: true,
			GarminOriginal: &orig,
		}},
	}}
	s.SetActivities(1, acts)

	got := s.Activities(1)
	if len(got) != 2 {
		t.Fatalf("got %d activities, want 2", len(got))
	}

	// By id, not position: the store returns newest-first, and a test that
	// depends on ordering is really testing two things at once.
	byID := map[int]internal.Activity{}
	for _, x := range got {
		byID[x.ID] = x
	}

	a := byID[100]
	if a.Sport != "run" || a.SubSport != "trail" {
		t.Errorf("sport = %q/%q", a.Sport, a.SubSport)
	}
	if a.Vectors.AerobicLoad != 55.5 || a.Vectors.StructuralLower != 30 {
		t.Errorf("vectors did not survive: %+v", a.Vectors)
	}
	if a.Contrib["run"] != 1.0 {
		t.Errorf("contrib did not survive: %+v", a.Contrib)
	}
	if a.PlannedSessionID == nil || *a.PlannedSessionID != 42 {
		t.Errorf("planned_session_id = %v, want 42", a.PlannedSessionID)
	}
	if !a.StartTime.Equal(acts[0].StartTime) {
		t.Errorf("start_time = %v, want %v", a.StartTime, acts[0].StartTime)
	}

	// The self-referential GarminOriginal is the fiddliest part of the schema.
	b := byID[101]
	if len(b.StrengthSets) != 1 {
		t.Fatalf("got %d strength sets", len(b.StrengthSets))
	}
	set := b.StrengthSets[0]
	if set.WeightKg != 102.5 || !set.Edited {
		t.Errorf("set did not survive: %+v", set)
	}
	if set.GarminOriginal == nil {
		t.Fatal("GarminOriginal was lost — a re-sync would silently revert the correction")
	}
	if set.GarminOriginal.WeightKg != 100 {
		t.Errorf("GarminOriginal.WeightKg = %v, want 100", set.GarminOriginal.WeightKg)
	}

	// An activity with no link must come back with a nil pointer, not zero.
	if b.PlannedSessionID != nil {
		t.Errorf("unlinked activity has PlannedSessionID = %v", *b.PlannedSessionID)
	}

	// Leaving one out keeps it; only naming it deletes it.
	s.SetActivities(1, acts[:1])
	if n := len(s.Activities(1)); n != len(acts) {
		t.Errorf("after saving one: %d activities, want %d", n, len(acts))
	}
	s.ReplaceActivities(1, acts[:1], []int{acts[1].ID})
	if n := len(s.Activities(1)); n != len(acts)-1 {
		t.Errorf("after deleting one: %d activities, want %d", n, len(acts)-1)
	}

	// A user with no data gets an empty slice, never nil — nil marshals to
	// JSON null and breaks the frontend.
	if got := s.Activities(2); got == nil {
		t.Error("Activities returned nil for an empty user")
	}
}

// The deployed Postgres runs in UTC, so lib/pq hands back start times in UTC.
// The frontend takes the calendar day from the serialized string, so a 19:16
// Denver session came out as "2026-10-10T01:16:45Z" and showed on the 10th.
func TestActivityStartTimeComesBackInLocalZone(t *testing.T) {
	denver, err := time.LoadLocation("America/Denver")
	if err != nil {
		t.Skip("tzdata unavailable")
	}
	orig := time.Local
	time.Local = denver
	defer func() { time.Local = orig }()

	s := testStore(t)
	s.SeedUsers()
	if _, err := s.conn.Exec(`SET TIME ZONE 'UTC'`); err != nil {
		t.Fatal(err)
	}
	evening := time.Date(2026, 10, 10, 1, 16, 45, 0, time.UTC)
	s.SetActivities(1, []internal.Activity{{
		ID: 300, UserID: 1, Sport: "run", StartTime: evening, DurationS: 1800}})

	got := s.Activities(1)
	if len(got) != 1 {
		t.Fatalf("got %d activities, want 1", len(got))
	}
	b, _ := got[0].StartTime.MarshalJSON()
	if want := `"2026-10-09T19:16:45-06:00"`; string(b) != want {
		t.Errorf("start_time serialized as %s, want %s", b, want)
	}
}

func TestUpdateActivity(t *testing.T) {
	s := testStore(t)
	s.SeedUsers()
	s.SetActivities(1, []internal.Activity{{
		ID: 5, UserID: 1, Sport: "bike", StartTime: time.Now().UTC(),
		DurationS: 1800, Intensity: "easy",
	}})

	a := s.Activities(1)[0]
	a.Intensity = "hard"
	linked := 77
	a.PlannedSessionID = &linked
	if !s.UpdateActivity(1, a) {
		t.Fatal("UpdateActivity reported no row")
	}

	got := s.Activities(1)[0]
	if got.Intensity != "hard" {
		t.Errorf("intensity = %q, want hard", got.Intensity)
	}
	if got.PlannedSessionID == nil || *got.PlannedSessionID != 77 {
		t.Errorf("link not written: %v", got.PlannedSessionID)
	}

	// A missing row must report false rather than silently succeeding.
	a.ID = 9999
	if s.UpdateActivity(1, a) {
		t.Error("UpdateActivity claimed success for a nonexistent id")
	}
}

func TestSessionsAndSupersets(t *testing.T) {
	s := testStore(t)
	s.SeedUsers()

	s.SetSessions(1, []internal.PlannedSession{{
		ID: 10, UserID: 1, PlanID: 3, Date: "2026-09-07", StartTime: "06:00",
		Sport: "strength", DurationMin: 60, Intensity: "hard",
		Title: "Lower A", Key: true, Status: "planned", Venue: "gym", TestKind: "one_rm", Recipe: "lower=goblet-squat",
		Vectors: internal.Vectors{StructuralLower: 40},
		Blocks: []internal.StrengthBlock{{
			ID: 1, Label: "B1/B2", Kind: "superset", Rounds: 3, RestS: 120,
			Exercises: []internal.BlockExercise{
				{Name: "Back squat", Reps: "5", WeightLb: 225, RPE: 8, Share: 0.75},
				{Name: "Pull-up", Reps: "AMRAP"},
			},
		}},
	}})

	got := s.Sessions(1)
	if len(got) != 1 {
		t.Fatalf("got %d sessions", len(got))
	}
	p := got[0]
	if !p.Key || p.Venue != "gym" || p.TestKind != "one_rm" || p.Recipe != "lower=goblet-squat" {
		t.Errorf("session flags lost: key=%v venue=%q test=%q", p.Key, p.Venue, p.TestKind)
	}
	if len(p.Blocks) != 1 {
		t.Fatalf("blocks lost")
	}
	blk := p.Blocks[0]
	if blk.Kind != "superset" || blk.Rounds != 3 {
		t.Errorf("block = %+v", blk)
	}
	if len(blk.Exercises) != 2 || blk.Exercises[0].WeightLb != 225 || blk.Exercises[0].Share != 0.75 {
		t.Errorf("exercises lost: %+v", blk.Exercises)
	}
	if blk.Exercises[1].Reps != "AMRAP" {
		t.Errorf("reps = %q, want AMRAP", blk.Exercises[1].Reps)
	}
}

func TestEventsCascade(t *testing.T) {
	s := testStore(t)
	s.SeedUsers()

	ev := s.SaveEvent(1, internal.Event{
		Name: "Lakeside 70.3", Kind: "triathlon", Date: "2027-06-12",
		Priority: "A", Location: "Lakeside", AltitudeM: 850,
		SubEvents: []internal.SubEvent{
			{Discipline: "swim", DistanceM: 1931},
			{Discipline: "bike", DistanceM: 90000, ElevGainM: 900},
			{Discipline: "run", DistanceM: 21097},
		},
	})
	if ev.ID == 0 {
		t.Fatal("SaveEvent did not allocate an id")
	}

	got := s.Events(1)
	if len(got) != 1 || len(got[0].SubEvents) != 3 {
		t.Fatalf("event round trip failed: %+v", got)
	}
	if got[0].SubEvents[1].ElevGainM != 900 {
		t.Errorf("sub-event elevation lost")
	}
	if got[0].AltitudeM != 850 {
		t.Errorf("altitude = %d", got[0].AltitudeM)
	}

	s.SaveTargets(1, ev.ID, []internal.Target{
		{EventID: ev.ID, Discipline: "", TargetTimeS: 19800, Version: 1, Active: true},
		{EventID: ev.ID, Discipline: "swim", TargetTimeS: 2100, Version: 1, Active: true},
	})
	if n := len(s.Targets(1)); n != 2 {
		t.Fatalf("got %d targets, want 2", n)
	}

	s.SaveAssessment(1, internal.ReadinessAssessment{
		EventID: ev.ID, GeneratedAt: "2026-09-05T04:00:00Z",
		TargetVerdict: "ambitious", Headline: "Bike is the limiter",
	})
	if n := len(s.Assessments(1)); n != 1 {
		t.Fatalf("got %d assessments", n)
	}

	// Deleting the event must take its targets and assessments with it, or a
	// future event reusing the id inherits them.
	if !s.DeleteEvent(1, ev.ID) {
		t.Fatal("DeleteEvent reported nothing deleted")
	}
	if n := len(s.Targets(1)); n != 0 {
		t.Errorf("%d orphaned targets remain", n)
	}
	if n := len(s.Assessments(1)); n != 0 {
		t.Errorf("%d orphaned assessments remain", n)
	}
	if s.DeleteEvent(1, ev.ID) {
		t.Error("second delete claimed success")
	}
}

func TestAnEventsReviewSurvivesAnEditAndIsTheAthletesOwn(t *testing.T) {
	s := testStore(t)
	s.SeedUsers()
	ev := s.SaveEvent(1, internal.Event{Name: "10k", Kind: "run", Date: "2026-11-26"})
	if got := s.Events(1)[0].Review; ev.Review != nil || got != nil {
		t.Fatalf("a new event has a review: %v %v", ev.Review, got)
	}
	if ok, err := s.SaveEventReview(2, ev.ID, "not mine"); ok || err != nil {
		t.Errorf("another user reviewed it: %v %v", ok, err)
	}
	// Empty is an answer, told apart from none.
	for _, want := range []string{"", "Went out too fast."} {
		if ok, err := s.SaveEventReview(1, ev.ID, want); !ok || err != nil {
			t.Fatalf("SaveEventReview: %v %v", ok, err)
		}
		if got := s.Events(1)[0].Review; got == nil || *got != want {
			t.Errorf("review = %v, want %q", got, want)
		}
	}
	ev.Location = "Denver"
	saved := s.SaveEvent(1, ev)
	if got := s.Events(1)[0]; got.Location != "Denver" || got.Review == nil || saved.Review == nil ||
		*saved.Review != "Went out too fast." {
		t.Errorf("an edit lost the review: saved %+v, stored %+v", saved, got)
	}
}

func TestMetricsUpsertPreservesHistory(t *testing.T) {
	s := testStore(t)
	s.SeedUsers()

	s.SetMetrics(1, []internal.DailyMetric{
		{UserID: 1, Date: "2026-01-01", HRVMs: 60, SleepH: 7.5, SleepScore: 80},
		{UserID: 1, Date: "2026-09-01", HRVMs: 65, SleepH: 8, SleepScore: 85},
	})

	// A nightly sync writes only a trailing window. Older days must survive.
	s.SetMetrics(1, []internal.DailyMetric{
		{UserID: 1, Date: "2026-09-01", HRVMs: 70, SleepH: 8.2, SleepScore: 88},
	})

	got := s.Metrics(1)
	if len(got) != 2 {
		t.Fatalf("got %d metrics, want 2 — the sync window overwrote history", len(got))
	}
	if got[0].Date != "2026-01-01" || got[0].HRVMs != 60 {
		t.Errorf("old metric changed: %+v", got[0])
	}
	if got[1].HRVMs != 70 || got[1].SleepScore != 88 {
		t.Errorf("resync did not update the day: %+v", got[1])
	}
}

func TestShiftsKeyedByDate(t *testing.T) {
	s := testStore(t)
	s.SeedUsers()

	s.SetShift(2, internal.Shift{UserID: 2, Date: "2026-09-07", ShiftType: "day12",
		StartTime: "07:00", EndTime: "19:00", Source: "manual"})
	s.SetShift(2, internal.Shift{UserID: 2, Date: "2026-09-07", ShiftType: "night12",
		StartTime: "19:00", EndTime: "07:00", Source: "manual"})

	sh := s.Shifts(2)
	if len(sh) != 1 {
		t.Fatalf("got %d shifts, want 1 — resetting a day should replace it", len(sh))
	}
	if sh["2026-09-07"].ShiftType != "night12" {
		t.Errorf("shift = %+v, want night12", sh["2026-09-07"])
	}
}

func TestGoalsAndRefs(t *testing.T) {
	s := testStore(t)
	s.SeedUsers()

	g := s.SaveGoal(1, internal.Goal{
		Name: "Sub-1:45 CSS", Kind: "performance", Discipline: "swim",
		Metric: "css_per_100", TargetValue: 105, Unit: "s", Priority: "A",
		Active: true, CreatedAt: "2026-09-05",
	})
	if g.ID == 0 {
		t.Fatal("no id allocated")
	}
	if n := len(s.Goals(1)); n != 1 {
		t.Fatalf("got %d goals", n)
	}

	g.CurrentValue = 108
	s.SaveGoal(1, g)
	if v := s.Goals(1)[0].CurrentValue; v != 108 {
		t.Errorf("current value = %v, want 108", v)
	}
	if !s.DeleteGoal(1, g.ID) || len(s.Goals(1)) != 0 {
		t.Error("goal delete failed")
	}

	// Refs is a singleton per user; a missing row is the zero value.
	if r := s.Refs(2); r.FTPWatts != 0 {
		t.Errorf("expected zero refs for a new athlete, got %+v", r)
	}
	s.SetRefs(1, internal.AthleteRefs{
		RunRefDistanceM: 10000, RunRefTimeS: 2610, RunExponent: 1.062,
		FTPWatts: 268, SwimCSSPer100S: 105, WeightKg: 78,
	})
	s.SetRefs(1, internal.AthleteRefs{
		RunRefDistanceM: 10000, RunRefTimeS: 2550, RunExponent: 1.062,
		FTPWatts: 275, SwimCSSPer100S: 102, WeightKg: 77.5,
	})
	r := s.Refs(1)
	if r.FTPWatts != 275 || r.RunRefTimeS != 2550 {
		t.Errorf("refs did not update in place: %+v", r)
	}
}

func TestCustomProtocolCascade(t *testing.T) {
	s := testStore(t)
	s.SeedUsers()

	c := s.SaveCustomProtocol(1, internal.CustomProtocol{
		Name: "Weighted pack carry", Discipline: "hunt", Measures: "time",
		Unit: "min", HigherIsBetter: false, RetestAfterDays: 42,
		Steps: []string{"Load 45 lb", "Climb 1000 ft", "Record time"},
	})
	if c.Kind == "" {
		t.Fatal("no kind assigned")
	}
	if got := s.CustomProtocols(1); len(got) != 1 || len(got[0].Steps) != 3 {
		t.Fatalf("protocol round trip failed: %+v", got)
	}

	s.SaveTest(1, internal.TestResult{
		Kind: c.Kind, Date: "2026-09-01",
		Inputs:  map[string]float64{"minutes": 28.5},
		Derived: map[string]float64{"pace": 2.85},
		Display: map[string]string{"time": "28:30"},
	})
	s.SetTestPinned(1, string(c.Kind), true)
	s.SetTestPinned(1, "cooper", true)

	if n := len(s.Tests(1)); n != 1 {
		t.Fatalf("got %d tests", n)
	}
	if n := len(s.PinnedTests(1)); n != 2 {
		t.Fatalf("got %d pins", n)
	}

	// Deleting the protocol must remove its results and its pin: a result
	// whose definition is gone cannot be interpreted.
	if !s.DeleteCustomProtocol(1, c.ID) {
		t.Fatal("delete reported nothing")
	}
	if n := len(s.Tests(1)); n != 0 {
		t.Errorf("%d orphaned test results remain", n)
	}
	pins := s.PinnedTests(1)
	if len(pins) != 1 || pins[0] != "cooper" {
		t.Errorf("pins = %v, want [cooper]", pins)
	}
}

func TestNextIDIsUniqueAndSeeded(t *testing.T) {
	s := testStore(t)
	s.SeedUsers()

	seen := map[int]bool{}
	for i := 0; i < 50; i++ {
		id := s.NextID()
		if id == 0 {
			t.Fatal("NextID returned 0")
		}
		if seen[id] {
			t.Fatalf("duplicate id %d", id)
		}
		seen[id] = true
	}

	// An id imported explicitly must not be handed out again.
	s.SetActivities(1, []internal.Activity{
		{ID: 900000, UserID: 1, Sport: "run", StartTime: time.Now().UTC()},
	})
	s.SeedIDCounter()
	if id := s.NextID(); id <= 900000 {
		t.Errorf("NextID = %d, would collide with imported id 900000", id)
	}
}

func TestEmptyReadsAreNeverNil(t *testing.T) {
	s := testStore(t)
	s.SeedUsers()

	// nil slices marshal to JSON null, which broke the frontend before.
	if s.Activities(1) == nil || s.Sessions(1) == nil || s.Plans(1) == nil ||
		s.Events(1) == nil || s.Goals(1) == nil || s.Tests(1) == nil ||
		s.Targets(1) == nil || s.Metrics(1) == nil || s.Blocks(1) == nil ||
		s.CustomProtocols(1) == nil || s.PinnedTests(1) == nil ||
		s.Assessments(1) == nil || s.TrainingBlocks(1) == nil {
		t.Error("an empty read returned nil instead of an empty slice")
	}
	if s.Shifts(1) == nil {
		t.Error("Shifts returned a nil map")
	}
}

func TestActivitiesComeBackNewestFirst(t *testing.T) {
	// Every view of this list asks "what have I done recently". The in-memory
	// store ordered it descending and SortActivities does too; reading
	// ascending here silently reversed the Activities page after the move to
	// Postgres.
	s := testStore(t)
	s.SeedUsers()

	base := time.Date(2026, 9, 1, 6, 0, 0, 0, time.UTC)
	var acts []internal.Activity
	for i := 0; i < 5; i++ {
		acts = append(acts, internal.Activity{
			ID: 100 + i, UserID: 1, Sport: "run",
			StartTime: base.AddDate(0, 0, -i*3),
			DurationS: 3600,
		})
	}
	// Insert in a deliberately jumbled order — the query, not the insert, must
	// decide what comes back first.
	acts[0], acts[3] = acts[3], acts[0]
	s.SetActivities(1, acts)

	got := s.Activities(1)
	if len(got) != 5 {
		t.Fatalf("got %d activities", len(got))
	}
	for i := 1; i < len(got); i++ {
		if got[i].StartTime.After(got[i-1].StartTime) {
			t.Fatalf("activity %d (%s) is newer than the one before it (%s) — "+
				"the list is not newest-first",
				i, got[i].StartTime.Format("2006-01-02"),
				got[i-1].StartTime.Format("2006-01-02"))
		}
	}
	if !got[0].StartTime.Equal(base) {
		t.Errorf("first activity is %s, want the most recent (%s)",
			got[0].StartTime.Format("2006-01-02"), base.Format("2006-01-02"))
	}
}

func TestBodyWeightRoundTripAndPreservation(t *testing.T) {
	s := testStore(t)
	s.SeedUsers()

	s.SetMetrics(1, []internal.DailyMetric{
		{UserID: 1, Date: "2026-09-01", SleepH: 7.5, WeightKg: 78.4, BodyFatPct: 14.2},
		{UserID: 1, Date: "2026-09-02", SleepH: 8.0},
	})

	got := s.Metrics(1)
	if len(got) != 2 {
		t.Fatalf("got %d metrics", len(got))
	}
	if got[0].WeightKg != 78.4 || got[0].BodyFatPct != 14.2 {
		t.Errorf("weight did not round trip: %+v", got[0])
	}
	// Most days have no reading; zero is the honest answer.
	if got[1].WeightKg != 0 {
		t.Errorf("a day with no scale reading reported %v kg", got[1].WeightKg)
	}

	// A later sync with no weight for that day must not blank the earlier
	// reading — the sync window and the scale do not run on the same schedule.
	s.SetMetrics(1, []internal.DailyMetric{
		{UserID: 1, Date: "2026-09-01", SleepH: 7.6, SleepScore: 88},
	})
	after := s.Metrics(1)
	if after[0].WeightKg != 78.4 {
		t.Errorf("a re-sync without a scale reading blanked the weight: %v",
			after[0].WeightKg)
	}
	if after[0].SleepScore != 88 {
		t.Errorf("the re-sync did not update sleep: %+v", after[0])
	}
}
