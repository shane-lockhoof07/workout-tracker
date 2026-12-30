package internal

import (
	"encoding/json"
	"fmt"
	"log"
	"math"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Building the plan towards the goal times, and what to do where it falls
// short. A race's hours are split by its kind; its goal then moves some of them
// to the sport whose test is furthest behind, and has that sport tested.

const (
	// leanPerGap is how much more of a race's time a sport gets for each 1% its
	// test will be short of the goal, and leanMost the most that adds up to.
	leanPerGap, leanMost = 0.04, 0.6
	// leanSpare is what is left to a sport that is already there.
	leanSpare = 0.6
)

// testRecordFor gathers what is known of an athlete's tests.
func (a *API) testRecordFor(uid int) testRecord {
	return testRecord{results: a.testsLive(uid), refs: a.S.Refs(uid), experience: a.userByID(uid).Experience,
		sessions: a.sessionsLive(uid), block: a.activeBlock(uid)}
}

// objectives are what the athlete trains for, each race leaning towards the
// sports its goal time is short in.
func (a *API) objectives(uid int, readiness []EventReadiness) []Objective {
	objs := BuildObjectives(a.liveEvents(uid), a.liveGoals(uid), a.S.Preferences(uid))
	k, today := a.testRecordFor(uid), a.S.Now().Format("2006-01-02")
	byKey := map[string]EventReadiness{}
	for _, e := range readiness {
		byKey[fmt.Sprintf("event:%d", e.Event.ID)] = e
	}
	for i := range objs {
		if e, ok := byKey[objs[i].Key]; ok && !e.Insufficient {
			objs[i].Mix = leanMix(objs[i].Mix, e, goalTests(e, k, today))
		}
	}
	return objs
}

// leanMix moves a race's time between its own legs, so what other goals get,
// and what strength does, stays as it was. A leg only gives time up when it is
// fast enough and has the endurance for the distance as well.
func leanMix(mix map[string]float64, e EventReadiness, tests []GoalTest) map[string]float64 {
	weight, short := map[string]float64{}, false
	for _, g := range tests {
		if len(g.Results) == 0 {
			continue
		}
		weight[g.Sport] = 1
		if gap := g.shortBy(); gap > 0 {
			weight[g.Sport] += math.Min(leanMost, leanPerGap*gap*100)
			short = true
		}
		for _, d := range e.Disciplines {
			if d.Discipline == g.Sport && g.Met && d.Components["fitness_ratio"] >= 1 {
				weight[g.Sport] = leanSpare
			}
		}
	}
	if !short {
		return mix
	}
	before, after := 0.0, 0.0
	for s, w := range weight {
		before += mix[s]
		after += mix[s] * w
	}
	if after <= 0 {
		return mix
	}
	out := map[string]float64{}
	for s, v := range mix {
		out[s] = v
		if w, ok := weight[s]; ok {
			out[s] = v * w * before / after
		}
	}
	return out
}

// goalWeeks are the block's weeks to add a test to, up to a day: at least
// benchmarkSpacingWeeks from any other of its kind, an easy week where one is
// next, and never one that is written already.
func goalWeeks(b TrainingBlock, kind TestKind, tests []TestResult, written map[string]bool, today, until string) []int {
	const spacing = 7 * benchmarkSpacingWeeks
	var taken []string
	if r, ok := latestResult(tests, kind, today, ""); ok {
		taken = append(taken, r.Date)
	}
	for _, w := range b.Weeks {
		if w.WeekStart >= today && hasTest(w.Tests, kind) {
			taken = append(taken, w.WeekStart)
		}
	}
	free := func(i int) bool {
		if i >= len(b.Weeks) {
			return false
		}
		w := b.Weeks[i]
		if w.WeekStart <= today || written[w.WeekStart] || addDays(w.WeekStart, 6) > until ||
			w.Phase == PhaseTaper || w.Phase == PhaseRecovery || len(w.Tests) >= maxTestsPerWeek {
			return false
		}
		for _, d := range taken {
			if n := daysBetween(d, w.WeekStart); n > -spacing && n < spacing {
				return false
			}
		}
		return true
	}
	var out []int
	for i := range b.Weeks {
		if !free(i) || (!b.Weeks[i].Recovery && free(i+1) && b.Weeks[i+1].Recovery) {
			continue
		}
		out = append(out, i)
		taken = append(taken, b.Weeks[i].WeekStart)
	}
	return out
}

// addGoalTests puts a goal's test in the block. A test the block didn't have
// gets its prediction now; one it had keeps the prediction it was given.
func (a *API) addGoalTests(uid int, b *TrainingBlock, kind TestKind, weeks []int) {
	if len(weeks) == 0 {
		return
	}
	at := -1
	for i := range b.Benchmarks {
		if b.Benchmarks[i].Kind == kind {
			at = i
		}
	}
	now := a.S.Now()
	today := now.Format("2006-01-02")
	added := at < 0
	if added {
		proto, _ := ProtocolFor(kind)
		m := trendMetrics[kind]
		bm := BlockBenchmark{Kind: kind, Name: proto.Name, Sport: benchmarkSport[kind],
			Metric: m.metric, Label: m.label, Unit: m.unit, HigherIsBetter: m.higherBetter}
		if r, ok := latestResult(a.testsLive(uid), kind, today, ""); ok && daysBetween(r.Date, today) <= baselineFreshDays {
			v := r.Derived[m.metric]
			bm.Baseline = &BenchmarkPoint{Date: r.Date, Value: v, Display: benchmarkDisplay(kind, v)}
		}
		b.Benchmarks = append(b.Benchmarks, bm)
		at = len(b.Benchmarks) - 1
	}
	for _, i := range weeks {
		b.Weeks[i].Tests = append(b.Weeks[i].Tests, kind)
		b.Benchmarks[at].Weeks = append(b.Benchmarks[at].Weeks, b.Weeks[i].Index)
	}
	sort.Ints(b.Benchmarks[at].Weeks)
	if added {
		ws, _ := WeekBounds(now)
		hours := TrainingBaselineHours(a.activitiesLive(uid), nil, ws, 4)
		b.Benchmarks[at].Expected = expectBenchmark(b.Benchmarks[at], *b, a.userByID(uid), hours, a.benchmarkFits(uid, now)[kind], today)
	}
}

// planGoalTests adds, to a new block, the tests its goals turn on.
func (a *API) planGoalTests(uid int, b *TrainingBlock) {
	k, today := a.testRecordFor(uid), a.S.Now().Format("2006-01-02")
	for _, e := range a.readinessFor(uid) {
		for _, g := range goalTests(e, k, today) {
			if len(g.Results) == 0 || g.shortBy() > 0 {
				a.addGoalTests(uid, b, g.kind, goalWeeks(*b, g.kind, k.results, nil, today, addDays(e.Event.Date, -testsReadyDays)))
			}
		}
	}
}

// writtenWeeks are the weeks that have sessions, which a new test would miss.
func writtenWeeks(sessions []PlannedSession) map[string]bool {
	out := map[string]bool{}
	for _, s := range sessions {
		if d, err := time.Parse("2006-01-02", s.Date); err == nil {
			ws, _ := WeekBounds(d)
			out[ws.Format("2006-01-02")] = true
		}
	}
	return out
}

// GoalFix is one thing to do about a goal that is short, done with a tap.
type GoalFix struct {
	Do     string `json:"do"` // test | goal
	Label  string `json:"label"`
	Detail string `json:"detail"`
	// TestKind is the test to plan, and Targets the goal times to set.
	TestKind TestKind `json:"test_kind,omitempty"`
	Targets  []Target `json:"targets,omitempty"`
	// Dismissed is set when the athlete doesn't want it. It is still sent, so
	// that they can bring it back.
	Dismissed bool `json:"dismissed,omitempty"`
}

// key names the suggestion. The times it offers move a little with every
// session, and must not bring a dismissed one back.
func (f GoalFix) key() string {
	if f.Do == "test" {
		return "test:" + string(f.TestKind)
	}
	return f.Do
}

// DismissedFix is a suggestion the athlete doesn't want for an event, as long
// as Goal, what they set for that event, stays as it was.
type DismissedFix struct {
	EventID int
	Fix     string // GoalFix.key
	Goal    string // PredictionInputs.Goal
}

// markDismissed marks the suggestions the athlete has said no to.
func markDismissed(notes []GoalNote, events []EventReadiness, dismissed []DismissedFix) {
	no := map[DismissedFix]bool{}
	for _, d := range dismissed {
		no[d] = true
	}
	goals := map[int]string{}
	for _, e := range events {
		goals[e.Event.ID] = predictionInputs(e).Goal
	}
	for _, n := range notes {
		for i, f := range n.Fixes {
			n.Fixes[i].Dismissed = no[DismissedFix{EventID: n.EventID, Fix: f.key(), Goal: goals[n.EventID]}]
		}
	}
}

// outlook is what the tests and the training point to on the day.
type outlook struct {
	legs    map[string]float64 // seconds
	fixed   int                // transitions
	total   int
	planned bool // the plan reaches the day
}

// outlookFor predicts the day from where each test will be by then, slowed for
// endurance still missing the way today's prediction is. It needs a result in
// every leg.
func outlookFor(e EventReadiness, tests []GoalTest, k testRecord, p fitnessPaths) *outlook {
	if len(tests) == 0 || len(tests) != len(e.Event.SubEvents) || len(tests) != len(e.Disciplines) {
		return nil
	}
	o := &outlook{legs: map[string]float64{}, fixed: e.Overall.PredictedTimeS, planned: p.planEnds != "" && e.Event.Date <= p.planEnds}
	path := p.same
	if o.planned {
		path = p.plan
	}
	sum := 0.0
	for i, g := range tests {
		if len(g.Results) == 0 {
			return nil
		}
		d := e.Disciplines[i]
		o.fixed -= d.PredictedTimeS
		s := legTime(e.Event, e.Event.SubEvents[i], k.refs.withTest(g.kind, g.onTheDay)) * (1 + d.AltitudeAdjPct/100)
		s *= enduranceCost(p.at(path, e.Event.Date, g.Sport) / timeFitness(e.Event))
		o.legs[g.Sport] = s
		sum += s
	}
	o.total = o.fixed + int(math.Round(sum))
	return o
}

func (o outlook) text() string {
	how := "if you follow the plan"
	if !o.planned {
		how = "if you train as you have been. Your plan doesn't reach this far yet"
	}
	return fmt.Sprintf("Rough finish time: %s %s.", aboutTime(o.total), how)
}

// goalFixes lists what can be done about a goal's shortfalls.
func goalFixes(e EventReadiness, tests []GoalTest, o *outlook, k testRecord, today string) []GoalFix {
	var out []GoalFix
	short := false
	for _, g := range tests {
		short = short || g.shortBy() > 0
		if g.Met || g.next || k.block == nil {
			continue
		}
		weeks := goalWeeks(*k.block, g.kind, k.results, writtenWeeks(k.sessions), today, addDays(e.Event.Date, -testsReadyDays))
		if len(weeks) == 0 {
			continue
		}
		var when []string
		for _, i := range weeks[:min(3, len(weeks))] {
			d, _ := time.Parse("2006-01-02", k.block.Weeks[i].WeekStart)
			when = append(when, d.Format("Jan 2"))
		}
		detail := "In the week of " + when[0] + "."
		if len(when) > 1 {
			detail = "In the weeks of " + listText(when) + "."
			if len(weeks) > len(when) {
				detail = fmt.Sprintf("%d times, from the week of %s.", len(weeks), when[0])
			}
		}
		out = append(out, GoalFix{Do: "test", TestKind: g.kind, Label: "Plan " + g.Sport + " tests", Detail: detail + " Takes a hard session's place."})
	}
	if goal := goalSeconds(e); short && o != nil && o.planned && goal > 0 {
		out = append(out, o.goalFix(e, goal))
	}
	return out
}

// goalFix offers goal times the plan can meet: the same finish shared out by
// what each sport can do, or a later one.
func (o outlook) goalFix(e EventReadiness, goal int) GoalFix {
	minutes := func(s float64) int { return int(math.Ceil(s/60)) * 60 }
	f := GoalFix{Do: "goal", Label: "Share out the time again"}
	total := goal
	if o.total > goal {
		total = minutes(float64(o.total))
		f.Label = "Set the goal to " + aboutTime(total)
	}
	f.Targets = []Target{{TargetTimeS: total, Active: true}}
	if len(e.Disciplines) == 1 {
		f.Detail = "What your tests and the plan point to."
		return f
	}
	var parts []string
	left := total - o.fixed
	for i, d := range e.Disciplines {
		s := int(math.Round(o.legs[d.Discipline] * float64(total-o.fixed) / float64(o.total-o.fixed)))
		if i == len(e.Disciplines)-1 {
			s = left // so the legs add up to the whole
		}
		left -= s
		f.Targets = append(f.Targets, Target{Discipline: d.Discipline, TargetTimeS: s, Active: true})
		parts = append(parts, d.Discipline+" "+aboutTime(s))
	}
	f.Detail = "What your tests and the plan point to: " + listText(parts) + "."
	if o.total <= goal {
		f.Detail = "Keep " + aboutTime(goal) + ", with " + listText(parts) + "."
	}
	return f
}

// goalSeconds is the finish time wanted, added up from the legs when only they
// have one, or 0.
func goalSeconds(e EventReadiness) int {
	if e.Overall.TargetTimeS > 0 {
		return e.Overall.TargetTimeS
	}
	sum := e.Overall.PredictedTimeS
	for _, d := range e.Disciplines {
		if d.TargetTimeS <= 0 {
			return 0
		}
		sum += d.TargetTimeS - d.PredictedTimeS
	}
	if len(e.Disciplines) == 0 {
		return 0
	}
	return sum
}

// setEventGoal serves PUT /api/events/{id}/goal {"targets": [...]}: new goal
// times, leaving the rest of the event alone.
func (a *API) setEventGoal(w http.ResponseWriter, r *http.Request) {
	uid := userID(r)
	id, _ := strconv.Atoi(r.PathValue("id"))
	var body struct {
		Targets []Target `json:"targets"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "targets: could not be read: " + err.Error()})
		return
	}
	e := a.eventByID(uid, &id)
	if e == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "id: no such event"})
		return
	}
	legs := map[string]bool{"": true}
	for _, se := range e.SubEvents {
		legs[se.Discipline] = true
	}
	if len(body.Targets) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "targets: give at least one goal time"})
		return
	}
	for _, t := range body.Targets {
		if !legs[t.Discipline] || t.TargetTimeS <= 0 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "targets: each needs a time, and a sport the event has"})
			return
		}
	}
	a.S.SaveTargets(uid, id, activeTargets(body.Targets))
	writeJSON(w, http.StatusOK, a.eventWithTargets(uid, *e))
}

// dismissFix serves PUT /api/events/{id}/fixes {"do", "test_kind",
// "dismissed"}: it puts one suggestion away, or brings it back.
func (a *API) dismissFix(w http.ResponseWriter, r *http.Request) {
	uid := userID(r)
	id, _ := strconv.Atoi(r.PathValue("id"))
	var body struct {
		Do        string   `json:"do"`
		TestKind  TestKind `json:"test_kind"`
		Dismissed bool     `json:"dismissed"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "could not read the request: " + err.Error()})
		return
	}
	if body.Do != "goal" && body.Do != "test" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "do: must be goal or test"})
		return
	}
	if body.Do == "test" && benchmarkSport[body.TestKind] == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "test_kind: not a test a plan can hold"})
		return
	}
	events := a.readinessFor(uid)
	at := slices.IndexFunc(events, func(e EventReadiness) bool { return e.Event.ID == id })
	if at < 0 {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "id: no such upcoming event"})
		return
	}
	fix := GoalFix{Do: body.Do, TestKind: body.TestKind}.key()
	var err error
	if body.Dismissed {
		err = a.S.DismissFix(uid, DismissedFix{EventID: id, Fix: fix, Goal: predictionInputs(events[at]).Goal})
	} else {
		err = a.S.RestoreFix(uid, id, fix)
	}
	if err != nil {
		log.Printf("events: dismissing a suggestion: %v", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Something went wrong"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"dismissed": body.Dismissed})
}

// planGoalTest serves POST /api/plan/tests {"event_id", "test_kind"}: it puts
// the test in the weeks of the current plan that aren't written yet.
func (a *API) planGoalTest(w http.ResponseWriter, r *http.Request) {
	uid := userID(r)
	defer a.trainingLock(uid)()
	var body struct {
		EventID  int      `json:"event_id"`
		TestKind TestKind `json:"test_kind"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "could not read the request: " + err.Error()})
		return
	}
	sport := benchmarkSport[body.TestKind]
	if sport == "" || benchmarkTest[sport] != body.TestKind {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "test_kind: not a test a plan can hold"})
		return
	}
	e, b := a.eventByID(uid, &body.EventID), a.activeBlock(uid)
	if e == nil || b == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "event_id: there is no such event, or no plan to add to"})
		return
	}
	weeks := goalWeeks(*b, body.TestKind, a.testsLive(uid), writtenWeeks(a.sessionsLive(uid)),
		a.S.Now().Format("2006-01-02"), addDays(e.Date, -testsReadyDays))
	if len(weeks) == 0 {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "No week before the event has room for this test."})
		return
	}
	a.addGoalTests(uid, b, body.TestKind, weeks)
	log.Printf("plan: %d %s tests added for user %d", len(weeks), strings.ReplaceAll(string(body.TestKind), "_", " "), uid)
	writeJSON(w, http.StatusOK, a.S.SaveTrainingBlock(uid, *b))
}
