package internal

import (
	"fmt"
	"maps"
	"math"
	"sort"
	"strings"
	"time"
)

// Benchmarks: a block says what it expects, and the athlete's tests say
// whether it happened.
//
// A plan that never states what it expects cannot be judged. The load model
// says whether the athlete trained more, not whether they got faster, and
// "did the plan work?" otherwise waits for race day, by which time it is too
// late to change anything.
//
// So a block schedules field tests from the existing protocols
// (testing_protocols.go): a baseline at the start when there is no recent
// result, then one in each recovery week at least four weeks after the last,
// when the athlete is fresh enough for the number to mean something, and none
// in the taper. Once a baseline exists the block records a prediction for its
// last test: a range, frozen when it is made, so a later change to these
// rates cannot quietly rewrite what the block promised.
//
// Each later result is then compared with the prediction prorated to its
// date, alongside how much of the planned training was done, because
// "behind, with 60% of the hours done" and "behind, with everything done"
// call for different responses.

// benchmarkTest is the field test that measures each sport.
var benchmarkTest = map[string]TestKind{
	"run":      TestRunThresh,
	"bike":     TestFTP20,
	"swim":     TestCSS,
	"strength": TestOneRM,
	"ruck":     TestRuckTT,
	"hike":     TestRuckTT,
}

// benchmarkSport is the sport a test session is written as.
var benchmarkSport = map[TestKind]string{
	TestRunThresh: "run",
	TestFTP20:     "bike",
	TestCSS:       "swim",
	TestOneRM:     "strength",
	TestRuckTT:    "ruck",
}

const (
	// maxBenchmarkKinds bounds the tests a block tracks. Each one is a hard
	// session taken out of a week; past three they crowd out training.
	maxBenchmarkKinds = 3
	// benchmarkMinShare is the smallest share of the block's hours a sport
	// needs before it is worth testing.
	benchmarkMinShare = 0.15
	// benchmarkSpacingWeeks is the least time between two tests of one kind.
	// Less than four weeks of training rarely moves a field test past its
	// own day-to-day noise.
	benchmarkSpacingWeeks = 4
	// maxTestsPerWeek: two hard tests in a week is already a lot.
	maxTestsPerWeek = 2
	// baselineFreshDays is how recent a result must be to serve as the
	// block's baseline without a new test.
	baselineFreshDays = 28
	// recentTestDays: a test already done this close before its week is not
	// asked for again.
	recentTestDays = 14
)

// benchmarkRate is the improvement per build week a recreational athlete
// can expect from consistent training, as a fraction of the baseline. These
// are opinions with a rationale, like the constants in load.go: early gains
// in threshold power and maximal strength run at a few percent a month, pace
// gains somewhat less. They are the starting point, not the answer.
// Each block's predictions and results move them towards the athlete's own
// (benchmark_fit.go).
var benchmarkRate = map[TestKind]float64{
	TestFTP20:     0.008,
	TestRunThresh: 0.006,
	TestCSS:       0.006,
	TestOneRM:     0.010,
	TestRuckTT:    0.010,
}

// experienceRate scales the rate: the less trained, the faster the gains.
var experienceRate = map[string]float64{
	"new":          2.0,
	"recreational": 1.0,
	"experienced":  0.6,
	"competitive":  0.35,
}

// maxBenchmarkGain caps a block's predicted change. A long block at a high
// rate would otherwise promise improvements nobody gets.
const maxBenchmarkGain = 0.12

// BlockBenchmark is one test the block tracks, with its prediction.
type BlockBenchmark struct {
	Kind           TestKind `json:"kind"`
	Name           string   `json:"name"`
	Sport          string   `json:"sport"`
	Metric         string   `json:"metric"`
	Label          string   `json:"label"`
	Unit           string   `json:"unit"`
	HigherIsBetter bool     `json:"higher_is_better"`
	// Weeks are the block weeks (1-based) the test is scheduled in.
	Weeks []int `json:"weeks"`
	// Lift is the lift a 1RM benchmark follows: the notes of its baseline
	// result. Results for other lifts are not compared with it.
	Lift     string                `json:"lift,omitempty"`
	Baseline *BenchmarkPoint       `json:"baseline,omitempty"`
	Expected *BenchmarkExpectation `json:"expected,omitempty"`
}

// BenchmarkPoint is one measured value.
type BenchmarkPoint struct {
	Date    string  `json:"date"`
	Value   float64 `json:"value"`
	Display string  `json:"display"`
}

// BenchmarkExpectation is the block's prediction for its last test of a kind.
// Low and High are the range's numeric bounds, whichever way is better.
type BenchmarkExpectation struct {
	By          string  `json:"by"`
	Low         float64 `json:"low"`
	High        float64 `json:"high"`
	Mid         float64 `json:"mid"`
	Display     string  `json:"display"`
	PredictedOn string  `json:"predicted_on"`
	// BuildWeeks is how many training weeks the prediction counts between
	// the baseline and By; Gain is the predicted change as a fraction.
	BuildWeeks int     `json:"build_weeks"`
	Gain       float64 `json:"gain"`
	// Fit is the athlete's own multiplier on the typical rate, when there
	// were earlier results to learn it from (benchmark_fit.go).
	Fit   float64 `json:"fit,omitempty"`
	Basis string  `json:"basis"`
}

// benchmarkDisplay formats a metric's value in its own units.
func benchmarkDisplay(kind TestKind, v float64) string {
	m := trendMetrics[kind]
	switch kind {
	case TestCSS, TestRunThresh:
		return fmtPace(v) + " " + m.unit
	}
	if m.unit == "" {
		return fmt.Sprintf("%.0f", v)
	}
	return fmt.Sprintf("%.0f %s", v, m.unit)
}

// benchmarkSports picks the sports a block tests: those with a meaningful
// share of its hours, largest first.
func benchmarkSports(shares map[string]float64) []TestKind {
	type sp struct {
		sport string
		share float64
	}
	var list []sp
	for s, v := range shares {
		if _, ok := benchmarkTest[s]; ok && v >= benchmarkMinShare {
			list = append(list, sp{s, v})
		}
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].share != list[j].share {
			return list[i].share > list[j].share
		}
		return list[i].sport < list[j].sport
	})
	var out []TestKind
	seen := map[TestKind]bool{}
	for _, s := range list {
		k := benchmarkTest[s.sport]
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, k)
		if len(out) == maxBenchmarkKinds {
			break
		}
	}
	return out
}

// latestResult is the most recent live result of a kind on or before a date,
// and for a 1RM, of the given lift ("" takes any).
func latestResult(tests []TestResult, kind TestKind, onOrBefore, lift string) (TestResult, bool) {
	var best TestResult
	found := false
	metric := trendMetrics[kind].metric
	for _, t := range tests {
		if t.Kind != kind || t.Archived || t.Date > onOrBefore {
			continue
		}
		if _, ok := t.Derived[metric]; !ok {
			continue
		}
		if lift != "" && t.Notes != lift {
			continue
		}
		if !found || t.Date > best.Date {
			best, found = t, true
		}
	}
	return best, found
}

// openWeek is the first block week a test can still be put in: one whose
// Wednesday has not passed, so there are days left to fit a test into.
func openWeek(b TrainingBlock, today string) int {
	for _, w := range b.Weeks {
		if addDays(w.WeekStart, 3) >= today {
			return w.Index
		}
	}
	return len(b.Weeks) + 1
}

// PlanBenchmarks schedules a block's tests and, where a recent result
// already serves as the baseline, records its prediction. shares is the
// block's hours by sport; baselineHours the athlete's recent weekly hours.
func PlanBenchmarks(b *TrainingBlock, shares map[string]float64, tests []TestResult,
	user User, baselineHours float64, fits map[TestKind]RateFit, now time.Time) {

	for i := range b.Weeks {
		b.Weeks[i].Tests = nil
	}
	b.Benchmarks = nil
	today := now.Format("2006-01-02")
	first := openWeek(*b, today)
	perWeek := map[int]int{}

	// place puts a test in week idx or the next week that has room,
	// never in a taper or straight after a race. It returns the week used, or 0.
	place := func(kind TestKind, idx int) int {
		for i := idx; i <= len(b.Weeks); i++ {
			w := &b.Weeks[i-1]
			if w.Phase == PhaseTaper || w.Phase == PhaseRecovery {
				continue // sharpening for a race, or just out of one
			}
			if perWeek[i] < maxTestsPerWeek {
				perWeek[i]++
				w.Tests = append(w.Tests, kind)
				return i
			}
		}
		return 0
	}

	for _, kind := range benchmarkSports(shares) {
		proto, _ := ProtocolFor(kind)
		m := trendMetrics[kind]
		bm := BlockBenchmark{Kind: kind, Name: proto.Name, Sport: benchmarkSport[kind],
			Metric: m.metric, Label: m.label, Unit: m.unit, HigherIsBetter: m.higherBetter}

		last := 0 // the week of the last test, 0 when none is scheduled
		if r, ok := latestResult(tests, kind, today, ""); ok && daysBetween(r.Date, today) <= baselineFreshDays {
			bm.Baseline = &BenchmarkPoint{Date: r.Date, Value: r.Derived[m.metric],
				Display: benchmarkDisplay(kind, r.Derived[m.metric])}
			if kind == TestOneRM {
				bm.Lift = r.Notes
			}
			// Weeks since the result count toward the spacing.
			last = first - daysBetween(r.Date, today)/7
		} else if w := place(kind, first); w > 0 {
			bm.Weeks = append(bm.Weeks, w)
			last = w
		} else {
			continue // no room in the block at all
		}

		// A checkpoint in each recovery week far enough from the last.
		for _, w := range b.Weeks {
			if w.Index < first || !w.Recovery || w.Phase == PhaseRecovery || w.Index-last < benchmarkSpacingWeeks {
				continue
			}
			if got := place(kind, w.Index); got > 0 {
				bm.Weeks = append(bm.Weeks, got)
				last = got
			}
		}
		// A block with no recovery week left still ends with a check, in its
		// last training week, if that is a few weeks on.
		if lastTrain := lastTrainingWeek(*b); lastTrain > 0 &&
			lastTrain-last >= benchmarkSpacingWeeks-1 && !hasInt(bm.Weeks, lastTrain) {
			if got := place(kind, lastTrain); got > 0 {
				bm.Weeks = append(bm.Weeks, got)
			}
		}
		if len(bm.Weeks) == 0 {
			continue // a baseline and nothing to compare it with
		}
		sort.Ints(bm.Weeks)
		if bm.Baseline != nil {
			bm.Expected = expectBenchmark(bm, *b, user, baselineHours, fits[bm.Kind], today)
		}
		b.Benchmarks = append(b.Benchmarks, bm)
	}
}

// lastTrainingWeek is the last week before the final taper.
func lastTrainingWeek(b TrainingBlock) int {
	last := 0
	for _, w := range b.Weeks {
		if w.Phase != PhaseTaper {
			last = w.Index
		}
	}
	return last
}

func hasInt(xs []int, x int) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}

// daysBetween counts days from a to b (YYYY-MM-DD); 0 if either is bad.
func daysBetween(a, b string) int {
	da, err1 := time.Parse("2006-01-02", a)
	db, err2 := time.Parse("2006-01-02", b)
	if err1 != nil || err2 != nil {
		return 0
	}
	return int(math.Round(db.Sub(da).Hours() / 24))
}

// buildWeeksBetween counts the block's training weeks — not recovery, not
// taper — that start after one date and on or before another.
func buildWeeksBetween(b TrainingBlock, after, through string) int {
	n := 0
	for _, w := range b.Weeks {
		if w.WeekStart > after && w.WeekStart <= through && !w.Recovery && w.Phase != PhaseTaper {
			n++
		}
	}
	return n
}

// expectBenchmark predicts a benchmark's last test from its baseline.
func expectBenchmark(bm BlockBenchmark, b TrainingBlock, user User, baselineHours float64,
	fit RateFit, today string) *BenchmarkExpectation {

	if bm.Baseline == nil || len(bm.Weeks) == 0 {
		return nil
	}
	lastWeek := b.Weeks[bm.Weeks[len(bm.Weeks)-1]-1]
	by := addDays(lastWeek.WeekStart, 6)
	weeks := buildWeeksBetween(b, bm.Baseline.Date, lastWeek.WeekStart)

	mult, ok := experienceRate[user.Experience]
	if !ok {
		mult = 1
	}
	// More training than the athlete's habit buys a little more, less buys
	// less: the block's mean hours against what they have been doing.
	volume := 1.0
	if baselineHours > 0 {
		planned, n := 0.0, 0
		for _, w := range b.Weeks {
			if w.Phase != PhaseTaper {
				planned += w.Hours
				n++
			}
		}
		if n > 0 {
			volume = math.Max(0.5, math.Min(1.25, planned/float64(n)/baselineHours))
		}
	}
	personal := 1.0
	if fit.Results > 0 {
		personal = fit.Multiplier
	}
	gain := math.Min(benchmarkRate[bm.Kind]*mult*volume*personal*float64(weeks), maxBenchmarkGain)

	at := func(g float64) float64 {
		v := bm.Baseline.Value
		if bm.HigherIsBetter {
			return v * (1 + g)
		}
		return v * (1 - g)
	}
	// The range: from 40% to 160% of the predicted gain, and at least ±1%
	// around a baseline the block only means to hold.
	lo, hi := at(gain*0.4), at(gain*1.6)
	if gain < 0.01 {
		lo, hi = at(-0.01), at(0.01)
	}
	if lo > hi {
		lo, hi = hi, lo
	}
	mid := at(gain)
	round := func(v float64) float64 {
		if bm.Kind == TestOneRM {
			return math.Round(v/2.5) * 2.5
		}
		return math.Round(v)
	}
	e := &BenchmarkExpectation{By: by, Low: round(lo), High: round(hi), Mid: round(mid),
		PredictedOn: today, BuildWeeks: weeks, Gain: math.Round(gain*1000) / 1000}
	if fit.Results > 0 {
		e.Fit = personal
	}
	e.Display = benchmarkDisplay(bm.Kind, e.Low) + " to " + benchmarkDisplay(bm.Kind, e.High)
	if !bm.HigherIsBetter {
		e.Display = benchmarkDisplay(bm.Kind, e.High) + " to " + benchmarkDisplay(bm.Kind, e.Low)
	}
	exp := user.Experience
	if exp == "" {
		exp = "unknown experience"
	}
	e.Basis = fmt.Sprintf("%d training weeks from %s, %s, %.0f%% of usual hours%s: %+.1f%% expected",
		weeks, bm.Baseline.Display, exp, volume*100, fit.basis(), signedGain(bm, gain)*100)
	return e
}

// signedGain is the change in the metric's own direction: a faster pace is
// a negative number of seconds.
func signedGain(bm BlockBenchmark, g float64) float64 {
	if bm.HigherIsBetter {
		return g
	}
	return -g
}

// RefreshBenchmarks fills in a baseline from the first result on or after the
// block's start, for benchmarks that had none, and makes the prediction then.
// It reports whether anything changed, so the caller saves the block.
func RefreshBenchmarks(b *TrainingBlock, tests []TestResult, user User, baselineHours float64,
	fits map[TestKind]RateFit, now time.Time) bool {

	changed := false
	for i := range b.Benchmarks {
		bm := &b.Benchmarks[i]
		if bm.Baseline != nil {
			continue
		}
		var first *TestResult
		for j := range tests {
			t := tests[j]
			if t.Kind != bm.Kind || t.Archived || t.Date < b.StartDate {
				continue
			}
			if _, ok := t.Derived[bm.Metric]; !ok {
				continue
			}
			if first == nil || t.Date < first.Date {
				first = &tests[j]
			}
		}
		if first == nil {
			continue
		}
		v := first.Derived[bm.Metric]
		bm.Baseline = &BenchmarkPoint{Date: first.Date, Value: v, Display: benchmarkDisplay(bm.Kind, v)}
		if bm.Kind == TestOneRM {
			bm.Lift = first.Notes
		}
		// The baseline test itself is not a checkpoint.
		var later []int
		for _, w := range bm.Weeks {
			if b.Weeks[w-1].WeekStart > first.Date {
				later = append(later, w)
			}
		}
		bm.Weeks = later
		bm.Expected = expectBenchmark(*bm, *b, user, baselineHours, fits[bm.Kind], now.Format("2006-01-02"))
		changed = true
	}
	return changed
}

// BenchmarkProgress is how one benchmark stands against its prediction.
type BenchmarkProgress struct {
	Kind     TestKind              `json:"kind"`
	Label    string                `json:"label"`
	Lift     string                `json:"lift,omitempty"`
	Baseline *BenchmarkPoint       `json:"baseline,omitempty"`
	Expected *BenchmarkExpectation `json:"expected,omitempty"`
	Latest   *BenchmarkPoint       `json:"latest,omitempty"`
	// ExpectedThen is the predicted range prorated to Latest's date.
	ExpectedThen string `json:"expected_then,omitempty"`
	// Status: waiting_baseline | not_tested | baseline_only | ahead |
	// on_track | behind.
	Status string `json:"status"`
	Detail string `json:"detail"`
}

// BlockProgress is the block's prediction against what happened so far.
type BlockProgress struct {
	WeeksDone    int     `json:"weeks_done"`
	PlannedHours float64 `json:"planned_hours"`
	DoneHours    float64 `json:"done_hours"`
	// Adherence is done over planned for the weeks finished, 0 to 1+.
	Adherence  float64             `json:"adherence"`
	Benchmarks []BenchmarkProgress `json:"benchmarks"`
	Summary    string              `json:"summary"`
}

// adherenceLow is the share of planned hours below which a missed
// prediction says more about the training done than about the plan.
const adherenceLow = 0.8

// ComputeBlockProgress compares a block's predictions with the tests and the
// training done up to now.
func ComputeBlockProgress(b TrainingBlock, tests []TestResult, acts []Activity, now time.Time) BlockProgress {
	today := now.Format("2006-01-02")
	var p BlockProgress
	done := map[string]float64{}
	for _, a := range acts {
		ws, _ := WeekBounds(a.StartTime)
		done[ws.Format("2006-01-02")] += float64(a.DurationS) / 3600
	}
	for _, w := range b.Weeks {
		if addDays(w.WeekStart, 6) >= today {
			break
		}
		p.WeeksDone++
		p.PlannedHours += w.Hours
		p.DoneHours += done[w.WeekStart]
	}
	p.PlannedHours = round1(p.PlannedHours)
	p.DoneHours = round1(p.DoneHours)
	if p.PlannedHours > 0 {
		p.Adherence = round2(p.DoneHours / p.PlannedHours)
	}

	var notes []string
	for _, bm := range b.Benchmarks {
		bp := benchmarkProgress(b, bm, tests, today)
		if bp.Status == "behind" && p.WeeksDone > 0 && p.Adherence < adherenceLow {
			bp.Detail += fmt.Sprintf(" Only %.0f%% of the planned hours were done, so the "+
				"plan was not tested as written.", p.Adherence*100)
		}
		p.Benchmarks = append(p.Benchmarks, bp)
		switch bp.Status {
		case "ahead", "on_track", "behind":
			notes = append(notes, fmt.Sprintf("%s %s", bp.Label, strings.ReplaceAll(bp.Status, "_", " ")))
		}
	}
	switch {
	case len(notes) > 0:
		p.Summary = strings.Join(notes, ", ") + "."
	case len(b.Benchmarks) > 0:
		p.Summary = "No result to compare with the prediction yet."
	}
	return p
}

func benchmarkProgress(b TrainingBlock, bm BlockBenchmark, tests []TestResult, today string) BenchmarkProgress {
	bp := BenchmarkProgress{Kind: bm.Kind, Label: bm.Label, Lift: bm.Lift,
		Baseline: bm.Baseline, Expected: bm.Expected}

	if bm.Baseline == nil {
		bp.Status = "waiting_baseline"
		bp.Detail = fmt.Sprintf("Waiting for a %s to set the baseline.", bm.Name)
		if len(bm.Weeks) > 0 {
			bp.Detail = fmt.Sprintf("Waiting for the %s in week %d to set the baseline.", bm.Name, bm.Weeks[0])
		}
		return bp
	}

	r, ok := latestResult(tests, bm.Kind, today, bm.Lift)
	if !ok || r.Date <= bm.Baseline.Date {
		bp.Status = "baseline_only"
		bp.Detail = fmt.Sprintf("Baseline %s on %s.", bm.Baseline.Display, bm.Baseline.Date)
		for _, w := range bm.Weeks {
			if end := addDays(b.Weeks[w-1].WeekStart, 6); end < today {
				bp.Status = "not_tested"
				bp.Detail = fmt.Sprintf("The %s planned for week %d has no result.", bm.Name, w)
			}
		}
		return bp
	}
	v := r.Derived[bm.Metric]
	bp.Latest = &BenchmarkPoint{Date: r.Date, Value: v, Display: benchmarkDisplay(bm.Kind, v)}
	if bm.Expected == nil {
		bp.Status = "baseline_only"
		bp.Detail = fmt.Sprintf("%s → %s; no prediction to compare with.", bm.Baseline.Display, bp.Latest.Display)
		return bp
	}

	// Prorate the prediction to the result's date by training weeks.
	frac := 1.0
	if e := bm.Expected; e.BuildWeeks > 0 {
		through, _ := WeekBounds(mustDate(r.Date))
		n := buildWeeksBetween(b, bm.Baseline.Date, through.Format("2006-01-02"))
		frac = math.Min(1, float64(n)/float64(e.BuildWeeks))
	}
	base := bm.Baseline.Value
	lo := base + (bm.Expected.Low-base)*frac
	hi := base + (bm.Expected.High-base)*frac
	if lo > hi {
		lo, hi = hi, lo
	}
	if bm.HigherIsBetter {
		bp.ExpectedThen = benchmarkDisplay(bm.Kind, lo) + " to " + benchmarkDisplay(bm.Kind, hi)
	} else {
		bp.ExpectedThen = benchmarkDisplay(bm.Kind, hi) + " to " + benchmarkDisplay(bm.Kind, lo)
	}
	better := func(x, y float64) bool { // x better than y
		if bm.HigherIsBetter {
			return x > y
		}
		return x < y
	}
	best, worst := hi, lo
	if !bm.HigherIsBetter {
		best, worst = lo, hi
	}
	switch {
	case better(v, best):
		bp.Status = "ahead"
	case better(worst, v):
		bp.Status = "behind"
	default:
		bp.Status = "on_track"
	}
	bp.Detail = fmt.Sprintf("%s on %s, from %s; expected %s by then.", bp.Latest.Display, r.Date,
		bm.Baseline.Display, bp.ExpectedThen)
	return bp
}

func mustDate(s string) time.Time {
	d, _ := time.Parse("2006-01-02", s)
	return d
}

// blockShares is the block's hours by sport: the goal timeline's split for
// the week in the middle of the block, which carries any goal running
// alongside the event.
func (a *API) blockShares(uid int, b TrainingBlock) map[string]float64 {
	if len(b.Weeks) == 0 {
		return nil
	}
	mid := b.Weeks[(len(b.Weeks)-1)/2].WeekStart
	f, _ := a.focusFor(uid, mid)
	if f == nil {
		return nil
	}
	return f.SportShares
}

// wantedTests raises a sport the athlete has set to "a lot" to the share that
// earns it tests. Its share is read mid-block, where a race in another sport
// can hide work they care about: a cyclist with an ultra in July was never
// tested on the bike.
func wantedTests(shares map[string]float64, prefs PlanPreferences) map[string]float64 {
	out := maps.Clone(shares)
	for sport, w := range prefs.SportWeights {
		if v, in := shares[sport]; in && w >= 3 && v < benchmarkMinShare {
			out[sport] = benchmarkMinShare
		}
	}
	return out
}

// PlanBlockBenchmarks schedules a new block's tests from the athlete's data.
func (a *API) PlanBlockBenchmarks(uid int, b *TrainingBlock) {
	user := a.userByID(uid)
	now := a.S.Now()
	ws, _ := WeekBounds(now)
	hours := TrainingBaselineHours(a.activitiesLive(uid), nil, ws, 4)
	PlanBenchmarks(b, wantedTests(a.blockShares(uid, *b), a.S.Preferences(uid)), a.testsLive(uid), user, hours, a.benchmarkFits(uid, now), now)
	a.planGoalTests(uid, b)
}

// refreshBlockBenchmarks fills in baselines on the active block from results
// recorded since it started, saving it if anything changed.
func (a *API) refreshBlockBenchmarks(uid int) {
	now := a.S.Now()
	for _, b := range a.S.TrainingBlocks(uid) {
		if b.Status != "active" || len(b.Benchmarks) == 0 {
			continue
		}
		start := mustDate(b.StartDate)
		hours := TrainingBaselineHours(a.activitiesLive(uid), nil, start, 4)
		if RefreshBenchmarks(&b, a.testsLive(uid), a.userByID(uid), hours, a.benchmarkFits(uid, now), now) {
			a.S.SaveTrainingBlock(uid, b)
		}
	}
}

func (a *API) userByID(uid int) User {
	for _, u := range a.S.Users() {
		if u.ID == uid {
			return u
		}
	}
	return User{ID: uid}
}

// --- this week's tests -------------------------------------------------------

// weekBenchmarks is what the week brief says about the week's tests.
func weekBenchmarks(kinds []TestKind) []map[string]any {
	var out []map[string]any
	for _, k := range kinds {
		p, ok := ProtocolFor(k)
		if !ok {
			continue
		}
		out = append(out, map[string]any{
			"test_kind": string(k), "name": p.Name, "sport": benchmarkSport[k],
			"measures": p.Measures, "duration": p.Duration, "steps": p.Steps,
		})
	}
	return out
}

// attachBenchmarks puts the block week's tests in the brief, leaving out any
// the athlete has done in the last two weeks.
func (a *API) attachBenchmarks(uid int, b *WeekBrief, bw *BlockWeek) {
	if bw == nil || len(bw.Tests) == 0 {
		return
	}
	tests := a.testsLive(uid)
	var due []TestKind
	for _, k := range bw.Tests {
		if r, ok := latestResult(tests, k, addDays(b.WeekStart, 6), ""); ok &&
			daysBetween(r.Date, b.WeekStart) <= recentTestDays {
			continue
		}
		due = append(due, k)
	}
	b.Benchmarks = weekBenchmarks(due)
}

// benchmarkDuration is how long a test session is planned for, warm-up and
// cool-down included.
var benchmarkDuration = map[TestKind]int{
	TestFTP20: 60, TestCSS: 45, TestRunThresh: 60, TestOneRM: 45, TestRuckTT: 60,
}

// EnsureBenchmarks makes sure each of the brief's tests is in the week. A
// session the planner marked with the test is kept as written. Otherwise
// the test replaces the week's quality session in its sport, or failing
// that its longest. With no session in the sport, it goes on the first free
// day with time, or in place of the week's shortest ordinary session. It
// returns the sessions and what it changed.
func EnsureBenchmarks(b WeekBrief, sessions []PlannedSession) ([]PlannedSession, []string) {
	var notes []string
	for _, bmk := range b.Benchmarks {
		kind := TestKind(fmt.Sprint(bmk["test_kind"]))
		sport := benchmarkSport[kind]
		proto, ok := ProtocolFor(kind)
		if !ok {
			continue
		}
		have := false
		for _, s := range sessions {
			if s.TestKind == string(kind) {
				have = true
			}
		}
		if have {
			continue
		}
		best := -1
		for i, s := range sessions {
			if s.Sport != sport || s.TestKind != "" || s.Date < b.PlanFrom {
				continue
			}
			if best < 0 || benchmarkFit(s) > benchmarkFit(sessions[best]) {
				best = i
			}
		}
		test := benchmarkSession(kind, proto)
		if best >= 0 {
			test.Date, test.StartTime = sessions[best].Date, sessions[best].StartTime
			test.Venue = sessions[best].Venue
			notes = append(notes, fmt.Sprintf("%s on %s replaces %q", proto.Name, test.Date, sessions[best].Title))
			sessions[best] = test
			continue
		}
		used := map[string]bool{}
		for _, s := range sessions {
			used[s.Date] = true
		}
		added := false
		for _, d := range b.Availability {
			if used[d.Date] || len(d.Windows) == 0 || d.Date < b.PlanFrom {
				continue
			}
			var from string
			fmt.Sscanf(d.Windows[0], "%5s", &from)
			test.Date, test.StartTime = d.Date, from
			sessions = append(sessions, test)
			notes = append(notes, fmt.Sprintf("%s added on %s", proto.Name, d.Date))
			added = true
			break
		}
		if added {
			continue
		}
		// No free day either: the test takes the place of the week's least
		// important session — the shortest that is neither key nor a test.
		least := -1
		for i, s := range sessions {
			if s.Key || s.TestKind != "" || s.Date < b.PlanFrom {
				continue
			}
			if least < 0 || s.DurationMin < sessions[least].DurationMin {
				least = i
			}
		}
		if least >= 0 {
			test.Date, test.StartTime = sessions[least].Date, sessions[least].StartTime
			notes = append(notes, fmt.Sprintf("%s on %s replaces %q", proto.Name, test.Date, sessions[least].Title))
			sessions[least] = test
		}
	}
	return sessions, notes
}

// benchmarkFit ranks sessions as the place for a test: a quality session
// first, then the longer.
func benchmarkFit(s PlannedSession) int {
	f := s.DurationMin
	if s.Intensity == "hard" || s.Intensity == "max" || s.Key {
		f += 1000
	}
	return f
}

func benchmarkSession(kind TestKind, p Protocol) PlannedSession {
	var desc strings.Builder
	for _, s := range p.Steps {
		desc.WriteString("- " + s + "\n")
	}
	desc.WriteString("*Benchmark test: record the result in Tests. The block's prediction is checked against it.*")
	return PlannedSession{
		Sport: benchmarkSport[kind], DurationMin: benchmarkDuration[kind], Intensity: "hard",
		Title: p.Name, Description: desc.String(), Key: true, TestKind: string(kind),
		Rationale: "Benchmark: measures " + strings.ToLower(p.Measures) + " against the block's prediction.",
	}
}

// withoutKeptTests drops tests the week already holds in sessions that are
// done or past.
func withoutKeptTests(bms []map[string]any, kept []PlannedSession) []map[string]any {
	var out []map[string]any
	for _, b := range bms {
		done := false
		for _, s := range kept {
			if s.TestKind != "" && s.TestKind == fmt.Sprint(b["test_kind"]) {
				done = true
			}
		}
		if !done {
			out = append(out, b)
		}
	}
	return out
}
