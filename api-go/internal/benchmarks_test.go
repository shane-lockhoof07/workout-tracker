package internal

import (
	"strings"
	"testing"
	"time"
)

// A 16-week block to a 70.3, starting Sunday 13 December: builds of three
// weeks with recovery in weeks 4, 8 and 12, and a two-week taper.
func triBlock(t *testing.T, now time.Time) TrainingBlock {
	t.Helper()
	ev := &Event{ID: 7, Name: "Lakeside 70.3", Kind: "triathlon_70.3", Date: "2027-04-03"}
	b, err := BuildBlock(User{ID: 1}, ev, 7, 10, now)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

var triShares = map[string]float64{"bike": 0.45, "run": 0.3, "swim": 0.25}

func sunday() time.Time { return time.Date(2026, 12, 13, 9, 0, 0, 0, time.UTC) }

func TestABlockTestsAtTheStartAndInRecoveryWeeks(t *testing.T) {
	b := triBlock(t, sunday())
	PlanBenchmarks(&b, triShares, nil, User{Experience: "recreational"}, 7, nil, sunday())

	if len(b.Benchmarks) != 3 {
		t.Fatalf("want bike, run and swim tracked, got %d", len(b.Benchmarks))
	}
	for _, bm := range b.Benchmarks {
		if bm.Baseline != nil || bm.Expected != nil {
			t.Errorf("%s: no result yet, so no baseline and no prediction", bm.Kind)
		}
		for _, w := range bm.Weeks {
			if b.Weeks[w-1].Phase == PhaseTaper {
				t.Errorf("%s tested in the taper (week %d)", bm.Kind, w)
			}
		}
	}
	// Two tests at most in a week: the third baseline waits a week.
	if n := len(b.Weeks[0].Tests); n != 2 {
		t.Errorf("week 1 holds %d tests, want 2", n)
	}
	if n := len(b.Weeks[1].Tests); n != 1 {
		t.Errorf("week 2 holds %d tests, want the third baseline", n)
	}
	// Week 4 is too soon after the baseline; 8 and 12 are checkpoints.
	if len(b.Weeks[3].Tests) != 0 {
		t.Errorf("week 4 is only three weeks after the baseline: %v", b.Weeks[3].Tests)
	}
	for _, w := range []int{8, 12} {
		if len(b.Weeks[w-1].Tests) == 0 {
			t.Errorf("recovery week %d should hold a checkpoint", w)
		}
	}
}

func TestARecentResultIsTheBaselineAndThePredictionIsMadeAtOnce(t *testing.T) {
	tests := []TestResult{{Kind: TestRunThresh, Date: "2026-12-01",
		Derived: map[string]float64{"threshold_pace_s_per_mi": 480}}}
	b := triBlock(t, sunday())
	PlanBenchmarks(&b, triShares, tests, User{Experience: "recreational"}, 7, nil, sunday())

	var run *BlockBenchmark
	for i := range b.Benchmarks {
		if b.Benchmarks[i].Kind == TestRunThresh {
			run = &b.Benchmarks[i]
		}
	}
	if run == nil || run.Baseline == nil || run.Expected == nil {
		t.Fatalf("want a baseline from the recent test and a prediction: %+v", run)
	}
	if run.Weeks[0] == 1 {
		t.Errorf("no baseline test needed in week 1: %v", run.Weeks)
	}
	e := run.Expected
	// Pace: lower is better, so the whole range is faster than 8:00.
	if !(e.Low < e.Mid && e.Mid < e.High && e.High < 480) {
		t.Errorf("want a range faster than the baseline, got %+v", e)
	}
	if e.BuildWeeks == 0 || !strings.Contains(e.Basis, "recreational") {
		t.Errorf("the basis should say what it counted: %q", e.Basis)
	}
}

func TestTheLessTrainedArePredictedToGainMore(t *testing.T) {
	tests := []TestResult{{Kind: TestFTP20, Date: "2026-12-10", Derived: map[string]float64{"ftp_w": 200}}}
	gain := func(exp string) float64 {
		b := triBlock(t, sunday())
		PlanBenchmarks(&b, triShares, tests, User{Experience: exp}, 7, nil, sunday())
		return b.Benchmarks[0].Expected.Gain
	}
	if !(gain("new") > gain("recreational") && gain("recreational") > gain("competitive")) {
		t.Errorf("gains should fall with experience: %v %v %v",
			gain("new"), gain("recreational"), gain("competitive"))
	}
	if g := gain("new"); g > maxBenchmarkGain {
		t.Errorf("gain %v past the cap", g)
	}
}

func TestTheFirstResultSetsTheBaselineAndThePredictionStaysPut(t *testing.T) {
	b := triBlock(t, sunday())
	user := User{Experience: "recreational"}
	PlanBenchmarks(&b, triShares, nil, user, 7, nil, sunday())
	tests := []TestResult{{Kind: TestFTP20, Date: "2026-12-16", Derived: map[string]float64{"ftp_w": 210}}}

	if !RefreshBenchmarks(&b, tests, user, 7, nil, sunday().AddDate(0, 0, 3)) {
		t.Fatal("a first result should fill the baseline")
	}
	bike := b.Benchmarks[0]
	if bike.Kind != TestFTP20 || bike.Baseline == nil || bike.Baseline.Value != 210 || bike.Expected == nil {
		t.Fatalf("want the bike baseline and its prediction: %+v", bike)
	}
	if hasInt(bike.Weeks, 1) {
		t.Errorf("the baseline week is not a checkpoint: %v", bike.Weeks)
	}
	before := *bike.Expected

	later := append(tests, TestResult{Kind: TestFTP20, Date: "2027-02-05", Derived: map[string]float64{"ftp_w": 230}})
	RefreshBenchmarks(&b, later, User{Experience: "new"}, 3, nil, sunday().AddDate(0, 0, 60))
	if *b.Benchmarks[0].Expected != before {
		t.Errorf("a prediction is frozen once made: %+v became %+v", before, *b.Benchmarks[0].Expected)
	}
}

func progressBlock(t *testing.T) (TrainingBlock, BlockBenchmark) {
	b := triBlock(t, sunday())
	tests := []TestResult{{Kind: TestFTP20, Date: "2026-12-10", Derived: map[string]float64{"ftp_w": 200}}}
	PlanBenchmarks(&b, map[string]float64{"bike": 1}, tests, User{Experience: "recreational"}, 7, nil, sunday())
	return b, b.Benchmarks[0]
}

// completed is a week of training at the block's hours, so adherence is 1.
func completed(b TrainingBlock, upTo string, share float64) []Activity {
	var acts []Activity
	for _, w := range b.Weeks {
		if w.WeekStart >= upTo {
			break
		}
		d, _ := time.Parse("2006-01-02", w.WeekStart)
		acts = append(acts, Activity{Sport: "bike", StartTime: d.Add(30 * time.Hour),
			DurationS: int(w.Hours * share * 3600)})
	}
	return acts
}

func TestAResultIsJudgedAgainstThePredictionForItsDate(t *testing.T) {
	b, bm := progressBlock(t)
	now := time.Date(2027, 2, 9, 12, 0, 0, 0, time.UTC) // after week 8
	acts := completed(b, "2027-02-07", 1)
	cases := []struct {
		watts float64
		want  string
	}{{210, "on_track"}, {240, "ahead"}, {199, "behind"}}
	for _, c := range cases {
		tests := []TestResult{
			{Kind: TestFTP20, Date: "2026-12-10", Derived: map[string]float64{"ftp_w": 200}},
			{Kind: TestFTP20, Date: "2027-02-06", Derived: map[string]float64{"ftp_w": c.watts}},
		}
		p := ComputeBlockProgress(b, tests, acts, now)
		got := p.Benchmarks[0]
		if got.Status != c.want {
			t.Errorf("%v W: want %s, got %s (%s; expected %+v)", c.watts, c.want, got.Status,
				got.Detail, bm.Expected)
		}
		if p.Adherence < 0.95 {
			t.Errorf("every planned hour was done, adherence %v", p.Adherence)
		}
	}
}

func TestBehindWithLittleTrainingDoneSaysSo(t *testing.T) {
	b, _ := progressBlock(t)
	now := time.Date(2027, 2, 9, 12, 0, 0, 0, time.UTC)
	tests := []TestResult{
		{Kind: TestFTP20, Date: "2026-12-10", Derived: map[string]float64{"ftp_w": 200}},
		{Kind: TestFTP20, Date: "2027-02-06", Derived: map[string]float64{"ftp_w": 190}},
	}
	p := ComputeBlockProgress(b, tests, completed(b, "2027-02-07", 0.5), now)
	if p.Benchmarks[0].Status != "behind" || !strings.Contains(p.Benchmarks[0].Detail, "not tested as written") {
		t.Errorf("behind on half the hours should say the plan was not followed: %+v", p.Benchmarks[0])
	}
}

func TestAMissedTestIsNamed(t *testing.T) {
	b, bm := progressBlock(t)
	week := bm.Weeks[0]
	after := mustDate(addDays(b.Weeks[week-1].WeekStart, 8))
	tests := []TestResult{{Kind: TestFTP20, Date: "2026-12-10", Derived: map[string]float64{"ftp_w": 200}}}
	p := ComputeBlockProgress(b, tests, nil, after)
	if p.Benchmarks[0].Status != "not_tested" {
		t.Errorf("want not_tested after week %d passed without a result, got %+v", week, p.Benchmarks[0])
	}
}

func benchWeek() WeekBrief {
	b := WeekBrief{WeekStart: "2026-12-13", Benchmarks: weekBenchmarks([]TestKind{TestFTP20})}
	for _, d := range []string{"2026-12-14", "2026-12-15", "2026-12-16"} {
		b.Availability = append(b.Availability, DayAvailability{Date: d, Windows: []string{"17:00–20:00"}})
	}
	return b
}

func TestATestReplacesTheWeeksQualitySessionInItsSport(t *testing.T) {
	week := []PlannedSession{
		{Date: "2026-12-14", Sport: "bike", Intensity: "easy", DurationMin: 90, Title: "Long ride"},
		{Date: "2026-12-15", Sport: "bike", Intensity: "hard", DurationMin: 60, Title: "Threshold"},
		{Date: "2026-12-16", Sport: "run", Intensity: "easy", DurationMin: 40, Title: "Easy run"},
	}
	got, notes := EnsureBenchmarks(benchWeek(), week)
	if got[1].TestKind != string(TestFTP20) || got[0].TestKind != "" || len(notes) != 1 {
		t.Errorf("want the threshold ride replaced by the test: %+v %v", got, notes)
	}
}

func TestATestTheModelWroteIsKept(t *testing.T) {
	week := []PlannedSession{{Date: "2026-12-15", Sport: "bike", Intensity: "hard", DurationMin: 70,
		Title: "FTP test, my way", TestKind: string(TestFTP20)}}
	got, notes := EnsureBenchmarks(benchWeek(), week)
	if got[0].Title != "FTP test, my way" || len(notes) != 0 {
		t.Errorf("a session already marked with the test stays as written: %+v", got)
	}
}

func TestATestWithNoSessionInItsSportGoesOnAFreeDay(t *testing.T) {
	week := []PlannedSession{{Date: "2026-12-14", Sport: "run", Intensity: "easy", DurationMin: 40}}
	got, _ := EnsureBenchmarks(benchWeek(), week)
	if len(got) != 2 || got[1].Date != "2026-12-15" || got[1].StartTime != "17:00" {
		t.Errorf("want the test added on the first free day with time: %+v", got)
	}
}

func TestAFullWeekGivesUpItsShortestOrdinarySessionForATest(t *testing.T) {
	b := benchWeek()
	week := []PlannedSession{
		{Date: "2026-12-14", Sport: "run", Intensity: "hard", DurationMin: 30, Key: true, Title: "Intervals"},
		{Date: "2026-12-15", Sport: "run", Intensity: "easy", DurationMin: 35, Title: "Easy run"},
		{Date: "2026-12-16", Sport: "swim", Intensity: "easy", DurationMin: 45, Title: "Swim"},
	}
	got, _ := EnsureBenchmarks(b, week)
	if got[1].TestKind != string(TestFTP20) || got[0].TestKind != "" {
		t.Errorf("want the easy run, not the key session, replaced: %+v", got)
	}
}
