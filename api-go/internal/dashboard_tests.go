package internal

import (
	"fmt"
	"math"
	"sort"
	"time"
)

// Whether a goal is within reach, by the tests that measure it. A finish time
// projected months ahead rests on a rule of thumb; a test is the athlete's own
// result. So each leg of a race gets the test result its goal time asks for,
// worked back through the same prediction that turns a test into a time, with
// the results so far and the next chance to check.

const (
	// testsBack is how many days of results show, and testsShown how many.
	testsBack, testsShown = 365, 8
	// trainingWeeks is the share of weeks that build: about one in four is easy,
	// and benchmarkRate is per week of building.
	trainingWeeks = 0.75
	// testsReadyDays is how long before the race the needed result should be
	// there. What is gained in a taper is freshness.
	testsReadyDays = 14
)

// GoalTest is one leg of a race, as a test measures it.
type GoalTest struct {
	Sport          string           `json:"sport"`
	Label          string           `json:"label"`
	HigherIsBetter bool             `json:"higher_is_better"`
	Results        []BenchmarkPoint `json:"results"` // oldest first
	// Need is the result the goal time asks for with the endurance in place,
	// and Likely where a usual rate of gain gets to by the day.
	Need   BenchmarkPoint  `json:"need"`
	Likely *BenchmarkPoint `json:"likely,omitempty"`
	Met    bool            `json:"met"`
	// Next is the date of the next planned test and the result to aim for.
	Next *BenchmarkPoint `json:"next,omitempty"`
	Note string          `json:"note"`

	kind     TestKind
	next     bool    // a test is planned
	onTheDay float64 // the result expected by the day
}

// reaches says whether a result is as good as the need, near enough.
func (g GoalTest) reaches(v float64) bool {
	if g.HigherIsBetter {
		return v >= g.Need.Value*(1-closeEnough)
	}
	return v <= g.Need.Value*(1+closeEnough)
}

// shortBy is how far, as a share, the result expected on the day falls short of
// the need, or 0 when it gets there or there is nothing to go by.
func (g GoalTest) shortBy() float64 {
	if len(g.Results) == 0 || g.Met || g.reaches(g.onTheDay) {
		return 0
	}
	return math.Abs(g.Need.Value-g.onTheDay) / g.onTheDay
}

// testRecord is what is known about an athlete's tests.
type testRecord struct {
	results    []TestResult
	refs       AthleteRefs
	experience string
	sessions   []PlannedSession
	block      *TrainingBlock
}

// withTest is the references as they would be after a test result.
func (r AthleteRefs) withTest(kind TestKind, v float64) AthleteRefs {
	switch kind {
	case TestFTP20:
		r.FTPWatts = v
	case TestCSS:
		r.SwimCSSPer100S = v / 0.9144
	case TestRunThresh: // threshold is about what can be held for an hour
		r.RunRefTimeS, r.RunRefDistanceM = 3600, 3600/v*1609.344
	}
	return r
}

// testNeeded is the test result that predicts a goal time for a leg, or 0
// when no result a person could have does.
func testNeeded(kind TestKind, ev Event, se SubEvent, refs AthleteRefs, altAdj float64, goalS float64) float64 {
	time := func(v float64) float64 { return legTime(ev, se, refs.withTest(kind, v)) * (1 + altAdj/100) }
	// The slowest and the fastest results worth asking about.
	slow, fast := 1200.0, 200.0 // seconds a mile
	switch kind {
	case TestFTP20:
		slow, fast = 40, 500
	case TestCSS:
		slow, fast = 300, 50
	}
	if goalS <= 0 || time(fast) > goalS || time(slow) < goalS {
		return 0
	}
	for range 50 {
		if mid := (slow + fast) / 2; time(mid) > goalS {
			slow = mid
		} else {
			fast = mid
		}
	}
	if kind == TestFTP20 { // the prediction is no finer than this
		return math.Round(fast/5) * 5
	}
	return math.Round(fast)
}

// weeklyGain is how fast an athlete improves on a test, as a share a week: the
// typical rate, moved towards their own as results add up (fitPriorWeight).
func weeklyGain(kind TestKind, experience string, results []BenchmarkPoint, higherBetter bool) float64 {
	rate := benchmarkRate[kind] * trainingWeeks
	if m, ok := experienceRate[experience]; ok {
		rate *= m
	}
	if len(results) < 2 {
		return rate
	}
	first, last := results[0], results[len(results)-1]
	days := daysBetween(first.Date, last.Date)
	if days < fitMinDays || first.Value <= 0 {
		return rate
	}
	own := (last.Value/first.Value - 1) / float64(days) * 7
	if !higherBetter {
		own = -own
	}
	own = math.Max(fitLow*rate, math.Min(fitHigh*rate, own))
	n := float64(len(results) - 1)
	return (fitPriorWeight*rate + n*own) / (fitPriorWeight + n)
}

// nextTest is when a test is next planned before a day: the session if the
// week is written, or else the block's week.
func (k testRecord) nextTest(kind TestKind, today, before string) (date string, isWeek bool) {
	for _, s := range k.sessions {
		if s.TestKind == string(kind) && s.Status == "planned" && s.Date >= today && s.Date < before && (date == "" || s.Date < date) {
			date = s.Date
		}
	}
	if date != "" || k.block == nil {
		return date, false
	}
	ws, _ := time.Parse("2006-01-02", today)
	ws, _ = WeekBounds(ws)
	for _, w := range k.block.Weeks {
		// This week's sessions are written, so a test in it is one of them.
		if w.WeekStart > ws.Format("2006-01-02") && w.WeekStart < before && hasTest(w.Tests, kind) {
			return w.WeekStart, true
		}
	}
	return "", false
}

func hasTest(kinds []TestKind, kind TestKind) bool {
	for _, k := range kinds {
		if k == kind {
			return true
		}
	}
	return false
}

// goalTests works out each leg's test. A leg with no goal time, or a sport
// with no test, has none.
func goalTests(e EventReadiness, k testRecord, today string) []GoalTest {
	out := []GoalTest{}
	// A goal for the whole race and none for its legs asks the same of each.
	share := 0.0
	if o := e.Overall; o.TargetTimeS > 0 && o.PredictedTimeS > 0 {
		legs := 0
		for _, d := range e.Disciplines {
			legs += d.PredictedTimeS
		}
		if fixed := o.PredictedTimeS - legs; legs > 0 && o.TargetTimeS > fixed {
			share = float64(o.TargetTimeS-fixed) / float64(legs)
		}
	}
	for i, d := range e.Disciplines {
		kind, ok := benchmarkTest[d.Discipline]
		if !ok || i >= len(e.Event.SubEvents) || (d.Discipline != "run" && d.Discipline != "bike" && d.Discipline != "swim") {
			continue
		}
		goal := float64(d.TargetTimeS)
		if goal <= 0 {
			goal = share * float64(d.PredictedTimeS)
		}
		need := testNeeded(kind, e.Event, e.Event.SubEvents[i], k.refs, d.AltitudeAdjPct, goal)
		if need <= 0 {
			continue
		}
		m := trendMetrics[kind]
		point := func(date string, v float64) BenchmarkPoint {
			return BenchmarkPoint{Date: date, Value: v, Display: benchmarkDisplay(kind, v)}
		}
		g := GoalTest{kind: kind, Sport: d.Discipline, Label: m.label, HigherIsBetter: m.higherBetter,
			Results: []BenchmarkPoint{}, Need: point(e.Event.Date, need)}
		for _, r := range k.results {
			if v := r.Derived[m.metric]; r.Kind == kind && !r.Archived && v > 0 && r.Date <= today && r.Date > addDays(today, -testsBack) {
				g.Results = append(g.Results, point(r.Date, v))
			}
		}
		sortPoints(g.Results)
		g.Results = g.Results[max(0, len(g.Results)-testsShown):]
		next, isWeek := k.nextTest(kind, today, e.Event.Date)
		g.next = next != ""
		when := ""
		if next != "" {
			day, _ := time.Parse("2006-01-02", next)
			when = day.Format("Jan 2")
			if isWeek {
				when = "in the week of " + when
			}
		}
		g.judge(kind, k.experience, next, when, point)
		out = append(out, g)
	}
	return out
}

// judge compares the last result with the need, and says what comes next.
func (g *GoalTest) judge(kind TestKind, experience, next, when string, point func(string, float64) BenchmarkPoint) {
	if len(g.Results) == 0 {
		g.Note = "Not tested yet, and no test is planned."
		if next != "" {
			g.Note = "Not tested yet. First test " + when + "."
		}
		return
	}
	last := g.Results[len(g.Results)-1]
	g.onTheDay = last.Value
	if g.Met = g.reaches(last.Value); g.Met {
		g.Note = "Already fast enough."
		return
	}
	gain := weeklyGain(kind, experience, g.Results, g.HigherIsBetter) * float64(daysBetween(last.Date, g.Need.Date)) / 7
	gain = math.Max(0, math.Min(maxBenchmarkGain, gain))
	if !g.HigherIsBetter {
		gain = -gain
	}
	likely := point(g.Need.Date, math.Round(last.Value*(1+gain)))
	g.Likely, g.onTheDay = &likely, likely.Value
	if g.reaches(likely.Value) {
		g.Note = "A usual rate of gain gets you there."
	} else {
		g.Note = "A usual rate of gain gets you to about " + likely.Display + "."
	}
	if next == "" {
		g.Note += " No test is planned to check."
		return
	}
	// A straight line from the last result to the need.
	by := daysBetween(last.Date, addDays(g.Need.Date, -testsReadyDays))
	done := 1.0
	if by > 0 {
		done = math.Min(1, float64(daysBetween(last.Date, next))/float64(by))
	}
	aim := point(next, math.Round(last.Value+(g.Need.Value-last.Value)*done))
	g.Next = &aim
	g.Note += " Next test " + when + ": aim for " + aim.Display + "."
}

func sortPoints(p []BenchmarkPoint) {
	sort.Slice(p, func(i, j int) bool { return p[i].Date < p[j].Date })
}

// testGap judges a goal by its tests. It leaves the note alone, and says so,
// when there are none to judge by.
func (n *GoalNote) testGap(e EventReadiness, tests []GoalTest, o *outlook) bool {
	n.Tests = tests
	var short, coming, untested []string
	for _, g := range tests {
		name := g.Sport
		switch {
		case len(g.Results) == 0:
			untested = append(untested, name)
		case g.Met:
		case g.reaches(g.Likely.Value):
			coming = append(coming, name)
		default:
			short = append(short, name)
		}
	}
	goalS := goalSeconds(e)
	if len(tests) == len(untested) || goalS <= 0 {
		return false
	}
	goal := aboutTime(goalS)
	reached := func(s int) bool { return s > 0 && float64(s) <= float64(goalS)*(1+closeEnough) }
	planned := n.Trend.PlanS > 0
	onTheDay := n.Trend.PlanS
	if !planned {
		onTheDay = n.Trend.SameS
	}
	if o != nil {
		onTheDay = o.total
	}
	switch {
	case len(short) > 0 && o != nil && planned && reached(o.total):
		n.Tone, n.Status = toneGood, "On track overall"
		n.Gap = fmt.Sprintf("Your %s won't reach the split you set, but the rest makes up for it: you're heading for %s or better.", listText(short), goal)
	case len(short) > 0:
		n.Tone, n.Status = toneInfo, capitalise(listText(short))+" short"
		if e.DaysOut <= goalGapSoon {
			n.Tone = toneWatch
		}
		n.Gap = fmt.Sprintf("At a usual rate of gain, your %s won't be fast enough for %s.", listText(short), goal)
		if planned && len(tests) > 1 {
			n.Gap += " The weeks not written yet give " + map[bool]string{true: "it", false: "them"}[len(short) == 1] + " more of the time."
		}
	case len(untested) > 0:
		n.Tone, n.Status = toneInfo, "Test your "+listText(untested)
		n.Gap = fmt.Sprintf("Nothing tested so far rules out %s, but not every sport has a test.", goal)
	case len(coming) > 0:
		n.Tone, n.Status = toneGood, "On track"
		n.Gap = fmt.Sprintf("You're not fast enough for %s yet, but a usual rate of gain gets your %s there.", goal, listText(coming))
	case reached(n.Trend.TodayS):
		n.Tone, n.Status = toneGood, "On track"
		n.Gap = fmt.Sprintf("You're already fast enough for %s. Keep it up until the day.", goal)
	default:
		// The speed is there, and the training to hold it that long is not.
		n.Tone, n.Status = toneInfo, "Needs endurance"
		if planned && reached(onTheDay) {
			n.Tone, n.Status = toneGood, "On track with the plan"
		} else if e.DaysOut <= goalGapSoon {
			n.Tone = toneWatch
		}
		n.Gap = fmt.Sprintf("You're already fast enough for %s. What's missing is the endurance to hold it, and that comes from the hours in your plan.", goal)
	}
	return true
}
