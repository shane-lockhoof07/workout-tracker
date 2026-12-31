package internal

import (
	"fmt"
	"log"
	"math"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Personal records: the best an athlete has done at each event or lift.
//
// A PR tracker is one thing to hold a record in: a 5K, a 70.3, a bench press.
// The usual ones are in PRDefaults; an athlete hides the ones they do not
// care about and adds their own. The record is worked out from the results, so
// nobody has to mark one and deleting a mistyped result moves it back.
//
// A tracker can be linked to a test. A result is stored once, where it was
// logged, and the link makes it count on the other card too. Copying it
// instead would leave two to correct, and unlinking would have to guess which
// copy to throw away.

// PRPart is one timed (or measured) piece of a result: the swim of a 70.3.
type PRPart struct {
	Key  string `json:"key"`
	Name string `json:"name"`
}

// PRLink is the test a tracker shares results with.
type PRLink struct {
	// Kind is a custom test, one_rm (with Lift) or run_time_trial (with
	// DistanceM): those two hold many lifts and distances in one test.
	Kind      TestKind `json:"kind"`
	Lift      string   `json:"lift,omitempty"`
	DistanceM float64  `json:"distance_m,omitempty"`
}

// PRTracker is one thing to hold a record in.
type PRTracker struct {
	Key            string   `json:"key"`
	ID             int      `json:"id,omitempty"` // custom trackers only
	Label          string   `json:"label"`
	Sport          string   `json:"sport"`
	ValueType      string   `json:"value_type"` // as for custom tests
	Unit           string   `json:"unit"`       // what it is entered and shown in
	HigherIsBetter bool     `json:"higher_is_better"`
	Parts          []PRPart `json:"parts"`
	Link           *PRLink  `json:"link,omitempty"`
	Custom         bool     `json:"custom"`

	// aliases are other names the 1RM test may have for a default lift.
	aliases []string
}

// PRTrackerKey is a custom tracker's key.
func PRTrackerKey(id int) string { return fmt.Sprintf("pr_%d", id) }

var triathlonParts = []PRPart{
	{"swim", "Swim"}, {"t1", "T1"}, {"bike", "Bike"}, {"t2", "T2"}, {"run", "Run"},
}

func runPR(key, label string, metres float64) PRTracker {
	return PRTracker{Key: key, Label: label, Sport: "run", ValueType: ValueTime,
		Link: &PRLink{Kind: TestRunTT, DistanceM: metres}}
}

func triathlonPR(key, label string) PRTracker {
	return PRTracker{Key: key, Label: label, Sport: "triathlon", ValueType: ValueTime, Parts: triathlonParts}
}

func liftPR(key, label, lift string, aliases ...string) PRTracker {
	return PRTracker{Key: key, Label: label, Sport: "strength", ValueType: ValueWeight, Unit: "lb",
		HigherIsBetter: true, Link: &PRLink{Kind: TestOneRM, Lift: lift}, aliases: aliases}
}

// PRDefaults is what every athlete starts with, in page order.
var PRDefaults = []PRTracker{
	runPR("run_mile", "Mile", metresPerMile),
	runPR("run_3k", "3K", 3000),
	runPR("run_5k", "5K", 5000),
	runPR("run_10k", "10K", 10000),
	runPR("run_half", "Half marathon", 21097.5),
	runPR("run_marathon", "Marathon", 42195),
	runPR("run_50k", "50K", 50000),
	triathlonPR("triathlon_sprint", "Sprint triathlon"),
	triathlonPR("triathlon_olympic", "Olympic triathlon"),
	triathlonPR("triathlon_70.3", "70.3"),
	triathlonPR("triathlon_140.6", "140.6"),
	liftPR("lift_bench", "Bench", "Bench press",
		"bench", "barbell bench press", "barbell bench", "flat bench press", "flat bench"),
	liftPR("lift_squat", "Squat", "Back squat",
		"squat", "barbell squat", "barbell back squat", "high bar squat", "low bar squat"),
	liftPR("lift_deadlift", "Deadlift", "Deadlift",
		"barbell deadlift", "conventional deadlift", "sumo deadlift"),
	{Key: "pull_ups", Label: "Pull-ups", Sport: "strength", ValueType: ValueReps, HigherIsBetter: true},
}

// PRResult is one result as stored. Value and Parts are in base units:
// seconds, kg, metres. See prToBase.
type PRResult struct {
	ID      int                `json:"id"`
	Tracker string             `json:"tracker"`
	Date    string             `json:"date"`
	Value   float64            `json:"value"`
	Parts   map[string]float64 `json:"parts,omitempty"`
	Name    string             `json:"name,omitempty"` // the race, or where it was
	Notes   string             `json:"notes,omitempty"`
	// Applied says race predictions may be built on this result.
	Applied bool `json:"applied"`
}

// prToBase converts a value from the unit it was typed in to the one stored,
// so that changing a tracker's unit never touches its results.
func prToBase(valueType, unit string, v float64) float64 {
	if f, ok := unitFactors[valueType][unit]; ok {
		return v * f
	}
	return v
}

func prFromBase(valueType, unit string, v float64) float64 {
	if f, ok := unitFactors[valueType][unit]; ok {
		v /= f
	}
	return round2(v)
}

// protocol presents a tracker as a custom test, which already knows how to
// show, chart and compare every value type.
func (t PRTracker) protocol() CustomProtocol {
	return CustomProtocol{Kind: TestKind(t.Key), Name: t.Label, ValueType: t.ValueType,
		Unit: t.Unit, HigherIsBetter: t.HigherIsBetter}
}

func (t PRTracker) display(base float64) string {
	return CustomDisplay(t.protocol(), prFromBase(t.ValueType, t.Unit, base))
}

func (t PRTracker) better(a, b float64) bool {
	if t.HigherIsBetter {
		return a > b
	}
	return a < b
}

// difference says how a compares with b, such as "0:42 faster than".
func (t PRTracker) difference(a, b float64) string {
	d := t.display(math.Abs(a - b))
	if d == "" { // a time under half a second
		d = "a moment"
	}
	if t.ValueType == ValueReps && d == "1 reps" {
		d = "1 rep"
	}
	more, less := "more", "less"
	switch {
	case t.ValueType == ValueTime && t.HigherIsBetter:
		more, less = "longer", "shorter"
	case t.ValueType == ValueTime, t.ValueType == ValuePace:
		more, less = "slower", "faster"
	}
	if a > b {
		return d + " " + more
	}
	return d + " " + less
}

// sumsUp says whether the overall value is the sum of the parts: a race's legs
// or a powerlifting total, but not an average pace.
func (t PRTracker) sumsUp() bool {
	switch t.ValueType {
	case ValueTime, ValueDistance, ValueWeight, ValueReps:
		return true
	}
	return false
}

// feedsPredictions says whether a result can be the race predictions'
// reference: a run of a mile to a marathon. Ultras are decided by terrain and
// fuelling more than by the pace the predictions read from a result.
func (t PRTracker) feedsPredictions() bool {
	return t.Link != nil && t.Link.Kind == TestRunTT &&
		t.Link.DistanceM >= metresPerMile*(1-prDistanceSlack) && t.Link.DistanceM <= 42195*(1+prDistanceSlack)
}

// prDistanceSlack is how far a time trial may be from a tracker's distance and
// still count: a 5K is logged as 3.1 miles, which is 11 m short.
const prDistanceSlack = 0.005

func (l PRLink) sameDistance(metres float64) bool {
	return l.DistanceM > 0 && math.Abs(metres-l.DistanceM) <= l.DistanceM*prDistanceSlack
}

func (t PRTracker) sameLift(name string) bool {
	k := exerciseKey(name)
	if k == exerciseKey(t.Link.Lift) {
		return true
	}
	return slices.ContainsFunc(t.aliases, func(a string) bool { return exerciseKey(a) == k })
}

// customFor is the custom test a tracker is linked to, if it still exists and
// still measures the same thing.
func (t PRTracker) customFor(customs []CustomProtocol) (CustomProtocol, bool) {
	for _, c := range customs {
		if t.Link != nil && c.Kind == t.Link.Kind && c.ValueType == t.ValueType &&
			(c.ValueType != ValueNumber || strings.EqualFold(c.Unit, t.Unit)) {
			return c, true
		}
	}
	return CustomProtocol{}, false
}

// linkLabel names the linked test for the page, or is empty without one.
func (t PRTracker) linkLabel(customs []CustomProtocol) string {
	if t.Link == nil {
		return ""
	}
	switch t.Link.Kind {
	case TestRunTT:
		return "Run time trial at this distance"
	case TestOneRM:
		return "Estimated 1RM, " + t.Link.Lift
	}
	c, _ := t.customFor(customs)
	return c.Name
}

// asTest is a PR result as the linked test would have recorded it. ok is false
// when the tracker has no linked test.
func (t PRTracker) asTest(uid int, r PRResult, tests []TestResult, customs []CustomProtocol) (TestResult, bool) {
	if t.Link == nil {
		return TestResult{}, false
	}
	out := TestResult{ID: r.ID, UserID: uid, Kind: t.Link.Kind, Date: r.Date,
		Notes: r.Name, Conditions: r.Notes, Applied: r.Applied, FromPR: t.Label, prKey: t.Key}
	switch t.Link.Kind {
	case TestRunTT:
		out.Inputs = map[string]float64{"distance_mi": MetresToMiles(t.Link.DistanceM), "time_s": r.Value}
		out.Derived, out.Display = ComputeTest(TestRunTT, out.Inputs)
	case TestOneRM:
		// The weight was lifted once, so it is the max: the estimate's
		// formulas would add to it.
		lb := prFromBase(ValueWeight, "lb", r.Value)
		out.Inputs = map[string]float64{"weight_lb": lb, "reps": 1}
		out.Derived = map[string]float64{"one_rm_lb": lb}
		out.Display = map[string]string{"one_rm_lb": fmt.Sprintf("%g lb", lb)}
		// Written the way the athlete already writes it, or one lift would
		// show as two.
		out.Notes = t.Link.Lift
		date := ""
		for _, x := range tests {
			if x.Kind == TestOneRM && x.Date >= date && t.sameLift(x.Notes) {
				out.Notes, date = x.Notes, x.Date
			}
		}
	default:
		c, ok := t.customFor(customs)
		if !ok {
			return TestResult{}, false
		}
		v := prFromBase(c.ValueType, c.Unit, r.Value)
		out.Inputs = map[string]float64{"value": v}
		out.Derived = map[string]float64{"value": v}
		out.Display = map[string]string{"value": CustomDisplay(c, v)}
	}
	return out, true
}

// fromTest is a test result as this tracker would have recorded it. ok is
// false when the result is not one of the linked test's.
func (t PRTracker) fromTest(x TestResult, customs []CustomProtocol) (e prEntry, ok bool) {
	if t.Link == nil || x.Kind != t.Link.Kind || x.Archived || x.prKey == t.Key {
		return e, false
	}
	e = prEntry{PRResult: PRResult{ID: x.ID, Tracker: t.Key, Date: x.Date, Name: x.Notes,
		Notes: x.Conditions, Applied: x.Applied}, FromTest: true}
	switch x.Kind {
	case TestRunTT:
		if !t.Link.sameDistance(MilesToMetres(x.Inputs["distance_mi"])) {
			return e, false
		}
		e.Value = x.Inputs["time_s"]
	case TestOneRM:
		if !t.sameLift(x.Notes) {
			return e, false
		}
		e.Name = ""
		lb, reps := x.Inputs["weight_lb"], x.Inputs["reps"]
		if reps > 1 {
			e.Name, e.Estimated = fmt.Sprintf("%g lb × %g", lb, reps), true
			lb = x.Derived["one_rm_lb"]
		}
		e.Value = PoundsToKg(lb)
	default:
		c, found := t.customFor(customs)
		if !found {
			return e, false
		}
		e.Value = prToBase(c.ValueType, c.Unit, x.Derived["value"])
	}
	return e, e.Value > 0
}

// prEntry is a result that counts toward a tracker, wherever it was logged.
type prEntry struct {
	PRResult
	FromTest  bool
	Estimated bool // a 1RM worked out from a set of several reps
}

// prEntries is everything that counts toward a tracker.
func prEntries(t PRTracker, results []PRResult, tests []TestResult, customs []CustomProtocol) []prEntry {
	var out []prEntry
	for _, r := range results {
		if r.Tracker == t.Key {
			out = append(out, prEntry{PRResult: r})
		}
	}
	for _, x := range tests {
		if e, ok := t.fromTest(x, customs); ok {
			out = append(out, e)
		}
	}
	return out
}

// PRPartView is one part of a result, ranked against that part of the others.
type PRPartView struct {
	Value   float64 `json:"value"`
	Display string  `json:"display"`
	Rank    int     `json:"rank"`
}

// PRResultView is a result as the page shows it, in the tracker's unit.
type PRResultView struct {
	ID        int                   `json:"id"`
	Date      string                `json:"date"`
	Value     float64               `json:"value"`
	Display   string                `json:"display"`
	Rank      int                   `json:"rank"`
	Parts     map[string]PRPartView `json:"parts"`
	Name      string                `json:"name,omitempty"`
	Notes     string                `json:"notes,omitempty"`
	FromTest  bool                  `json:"from_test"`
	Estimated bool                  `json:"estimated"`
}

// PRView is a tracker with its results, best first.
type PRView struct {
	PRTracker
	Hidden           bool           `json:"hidden"`
	LinkLabel        string         `json:"link_label,omitempty"`
	FeedsPredictions bool           `json:"feeds_predictions"`
	SumsUp           bool           `json:"sums_up"`
	Results          []PRResultView `json:"results"`
	Latest           *PRResultView  `json:"latest"`
	BestAgeDays      int            `json:"best_age_days"`
	// VsBest and VsLast compare the latest result with the record and with the
	// one before it: "1:10 slower". Empty when there is nothing to compare.
	VsBest string     `json:"vs_best,omitempty"`
	VsLast string     `json:"vs_last,omitempty"`
	Trend  *TestTrend `json:"trend"`
}

// buildPRView ranks a tracker's results and compares the latest with the rest.
// Equal results share a rank, the earlier one first: it set the mark.
func buildPRView(t PRTracker, entries []prEntry, now time.Time) PRView {
	if t.Parts == nil {
		t.Parts = []PRPart{}
	}
	v := PRView{PRTracker: t, SumsUp: t.sumsUp(), FeedsPredictions: t.feedsPredictions(), Results: []PRResultView{}}
	if len(entries) == 0 {
		return v
	}
	entries = slices.Clone(entries)
	sort.SliceStable(entries, func(i, j int) bool {
		a, b := entries[i], entries[j]
		if a.Value != b.Value {
			return t.better(a.Value, b.Value)
		}
		return a.Date < b.Date || (a.Date == b.Date && a.ID < b.ID)
	})
	latest, previous := -1, -1 // by date
	newer := func(i, j int) bool {
		return j < 0 || entries[i].Date > entries[j].Date ||
			(entries[i].Date == entries[j].Date && entries[i].ID > entries[j].ID)
	}
	var points []TestResult
	for i, e := range entries {
		r := PRResultView{ID: e.ID, Date: e.Date, Name: e.Name, Notes: e.Notes, Rank: 1, Parts: map[string]PRPartView{},
			Value: prFromBase(t.ValueType, t.Unit, e.Value), Display: t.display(e.Value),
			FromTest: e.FromTest, Estimated: e.Estimated}
		for _, o := range entries {
			if t.better(o.Value, e.Value) {
				r.Rank++
			}
		}
		for _, p := range t.Parts {
			x := e.Parts[p.Key]
			if x <= 0 {
				continue
			}
			pv := PRPartView{Value: prFromBase(t.ValueType, t.Unit, x), Display: t.display(x), Rank: 1}
			for _, o := range entries {
				if y := o.Parts[p.Key]; y > 0 && t.better(y, x) {
					pv.Rank++
				}
			}
			r.Parts[p.Key] = pv
		}
		v.Results = append(v.Results, r)
		points = append(points, TestResult{ID: e.ID, Kind: TestKind(t.Key), Date: e.Date,
			Derived: map[string]float64{"value": r.Value}})
		if newer(i, latest) {
			latest, previous = i, latest
		} else if newer(i, previous) {
			previous = i
		}
	}
	v.Latest = &v.Results[latest]
	if d, err := time.Parse("2006-01-02", entries[0].Date); err == nil {
		v.BestAgeDays = max(0, int(now.Sub(d).Hours()/24))
	}
	if x := entries[latest].Value; x != entries[0].Value {
		v.VsBest = t.difference(x, entries[0].Value)
	}
	if previous >= 0 {
		if x, y := entries[latest].Value, entries[previous].Value; x != y {
			v.VsLast = t.difference(x, y)
		}
	}
	if trends := BuildTrends(points, now, []CustomProtocol{t.protocol()}); len(trends) == 1 {
		v.Trend = &trends[0]
	}
	return v
}

// prNote says what a new result did to the record, or nothing when it did not
// change it. others are the entries before it.
func prNote(t PRTracker, value float64, others []prEntry) string {
	var best *prEntry
	for i, o := range others {
		if best == nil || t.better(o.Value, best.Value) || (o.Value == best.Value && o.Date < best.Date) {
			best = &others[i]
		}
	}
	switch {
	case best == nil:
		return fmt.Sprintf("First %s logged: %s is your PR", t.Label, t.display(value))
	case t.better(value, best.Value):
		return fmt.Sprintf("New %s PR: %s than %s (%s)", t.Label,
			t.difference(value, best.Value), t.display(best.Value), best.Date)
	}
	return ""
}

// Limits on what is stored: far above anything real, to refuse typing slips.
const (
	maxPRTimeS    = 1000 * 3600 // multi-day events are custom PRs too
	maxPRValue    = 1e7
	maxPRNameLen  = 120
	maxPRNotesLen = 1000
	maxPRParts    = 20
	maxPRTrackers = 200
)

var prSports = []string{"", "run", "bike", "swim", "ruck", "strength", "hike", "triathlon", "other"}

// Validate tidies a custom tracker and says which field is wrong, if one is.
// New parts are given a key by nextID; old is the tracker being changed, whose
// parts keep theirs so that a renamed part keeps its results.
func (t *PRTracker) Validate(old *PRTracker, customs []CustomProtocol, nextID func() int) error {
	t.Label = strings.TrimSpace(t.Label)
	if t.Label == "" {
		return fmt.Errorf("label: give it a name")
	}
	if utf8.RuneCountInString(t.Label) > maxPRNameLen {
		return fmt.Errorf("label: at most %d characters", maxPRNameLen)
	}
	if !slices.Contains(prSports, t.Sport) {
		return fmt.Errorf("sport: %q is not one of the listed sports", t.Sport)
	}
	c := CustomProtocol{ValueType: t.ValueType, Unit: t.Unit}
	if err := c.Normalize(); err != nil {
		return fmt.Errorf("unit: %w", err)
	}
	t.ValueType, t.Unit = c.ValueType, c.Unit

	if len(t.Parts) > maxPRParts {
		return fmt.Errorf("parts: at most %d", maxPRParts)
	}
	known := map[string]bool{}
	if old != nil {
		for _, p := range old.Parts {
			known[p.Key] = true
		}
	}
	names := map[string]bool{}
	for i := range t.Parts {
		p := &t.Parts[i]
		p.Name = strings.TrimSpace(p.Name)
		if p.Name == "" || utf8.RuneCountInString(p.Name) > 40 {
			return fmt.Errorf("parts: name each part, in at most 40 characters")
		}
		if n := strings.ToLower(p.Name); names[n] {
			return fmt.Errorf("parts: %q is there twice", p.Name)
		} else {
			names[n] = true
		}
		if known[p.Key] {
			known[p.Key] = false // a key names one part
		} else {
			p.Key = fmt.Sprintf("p%d", nextID())
		}
	}

	if t.Link == nil {
		return nil
	}
	t.Link.Lift = strings.TrimSpace(t.Link.Lift)
	switch t.Link.Kind {
	case TestOneRM:
		if t.ValueType != ValueWeight {
			return fmt.Errorf("link: the 1RM test measures a weight, so this PR must too")
		}
		if t.Link.Lift == "" || utf8.RuneCountInString(t.Link.Lift) > maxPRNameLen {
			return fmt.Errorf("link: say which lift, in at most %d characters", maxPRNameLen)
		}
		t.Link.DistanceM = 0
	case TestRunTT:
		if t.ValueType != ValueTime {
			return fmt.Errorf("link: the run time trial measures a time, so this PR must too")
		}
		if !(t.Link.DistanceM > 0 && t.Link.DistanceM < 1e6) {
			return fmt.Errorf("link: say how far the time trial is")
		}
		t.Link.Lift = ""
	default:
		if _, ok := t.customFor(customs); !ok {
			return fmt.Errorf("link: pick one of your custom tests that measures the same thing")
		}
		t.Link.Lift, t.Link.DistanceM = "", 0
	}
	return nil
}

// normalize converts a result from the tracker's unit to base units, adds up
// the parts when no overall value was given, and says which field is wrong.
func (r *PRResult) normalize(t PRTracker) error {
	r.Name, r.Notes = strings.TrimSpace(r.Name), strings.TrimSpace(r.Notes)
	if _, err := time.Parse("2006-01-02", r.Date); err != nil {
		return fmt.Errorf("date: must be a date (YYYY-MM-DD)")
	}
	limit := float64(maxPRValue)
	if t.ValueType == ValueTime {
		limit = maxPRTimeS
	}
	parts, sum := map[string]float64{}, 0.0
	for _, p := range t.Parts {
		v, given := r.Parts[p.Key]
		if !given || v == 0 {
			continue
		}
		if !(v > 0 && v <= limit) {
			return fmt.Errorf("parts: %s is not a usable value", p.Name)
		}
		parts[p.Key] = v
		sum += v
	}
	for k := range r.Parts {
		if !slices.ContainsFunc(t.Parts, func(p PRPart) bool { return p.Key == k }) {
			return fmt.Errorf("parts: %s has no part %q", t.Label, k)
		}
	}
	if r.Value == 0 && t.sumsUp() && len(t.Parts) > 0 && len(parts) == len(t.Parts) {
		r.Value = sum
	}
	if !(r.Value > 0 && r.Value <= limit) {
		if t.sumsUp() && len(t.Parts) > 0 {
			return fmt.Errorf("value: enter the overall result, or every part of it")
		}
		return fmt.Errorf("value: enter the result")
	}
	// Splits rarely add up to the overall time to the second, so only a part
	// that could not fit inside it is refused.
	if t.sumsUp() {
		for _, p := range t.Parts {
			if parts[p.Key] > r.Value {
				return fmt.Errorf("parts: %s is more than the overall result", p.Name)
			}
		}
	}
	if utf8.RuneCountInString(r.Name) > maxPRNameLen {
		return fmt.Errorf("name: at most %d characters", maxPRNameLen)
	}
	if utf8.RuneCountInString(r.Notes) > maxPRNotesLen {
		return fmt.Errorf("notes: at most %d characters", maxPRNotesLen)
	}
	if t.ValueType == ValueTime {
		// Shown to the second, so kept to the second: two results that read
		// the same must not rank apart.
		r.Value = math.Max(1, math.Round(r.Value))
	}
	r.Value = prToBase(t.ValueType, t.Unit, r.Value)
	for k, v := range parts {
		parts[k] = prToBase(t.ValueType, t.Unit, v)
	}
	r.Parts = parts
	return nil
}

// PRStore keeps what an athlete adds to the default PRs.
type PRStore interface {
	ListPRTrackers(uid int) ([]PRTracker, error) // the athlete's own, not the defaults
	SavePRTracker(uid int, t PRTracker) error
	DeletePRTracker(uid, id int) error // with its results
	HiddenPRs(uid int) ([]string, error)
	SetPRHidden(uid int, key string, hidden bool) error
	ListPRResults(uid int) ([]PRResult, error)
	SavePRResult(uid int, r PRResult) error
	DeletePRResult(uid, id int) error
}

// MemPRs is the demo's, lost on exit.
type MemPRs struct {
	mu       sync.Mutex
	trackers map[int][]PRTracker
	hidden   map[int][]string
	results  map[int][]PRResult
}

func NewMemPRs() *MemPRs {
	return &MemPRs{trackers: map[int][]PRTracker{}, hidden: map[int][]string{}, results: map[int][]PRResult{}}
}

func (m *MemPRs) ListPRTrackers(uid int) ([]PRTracker, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.trackers[uid]), nil
}

func (m *MemPRs) SavePRTracker(uid int, t PRTracker) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	t.Key, t.Custom = PRTrackerKey(t.ID), true
	for i, x := range m.trackers[uid] {
		if x.ID == t.ID {
			m.trackers[uid][i] = t
			return nil
		}
	}
	m.trackers[uid] = append(m.trackers[uid], t)
	return nil
}

func (m *MemPRs) DeletePRTracker(uid, id int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := PRTrackerKey(id)
	m.trackers[uid] = slices.DeleteFunc(m.trackers[uid], func(t PRTracker) bool { return t.ID == id })
	m.results[uid] = slices.DeleteFunc(m.results[uid], func(r PRResult) bool { return r.Tracker == key })
	m.hidden[uid] = slices.DeleteFunc(m.hidden[uid], func(k string) bool { return k == key })
	return nil
}

func (m *MemPRs) HiddenPRs(uid int) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.hidden[uid]), nil
}

func (m *MemPRs) SetPRHidden(uid int, key string, hidden bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.hidden[uid] = slices.DeleteFunc(m.hidden[uid], func(k string) bool { return k == key })
	if hidden {
		m.hidden[uid] = append(m.hidden[uid], key)
	}
	return nil
}

func (m *MemPRs) ListPRResults(uid int) ([]PRResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.results[uid]), nil
}

func (m *MemPRs) SavePRResult(uid int, r PRResult) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.results[uid] = append(m.results[uid], r)
	return nil
}

func (m *MemPRs) DeletePRResult(uid, id int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.results[uid] = slices.DeleteFunc(m.results[uid], func(r PRResult) bool { return r.ID == id })
	return nil
}

// prTrackers is the defaults followed by the athlete's own.
func (a *API) prTrackers(uid int) ([]PRTracker, error) {
	own, err := a.PRs.ListPRTrackers(uid)
	if err != nil {
		return nil, err
	}
	return append(slices.Clone(PRDefaults), own...), nil
}

// allTests is every test result, archived ones included, with the results
// logged on linked PRs beside them.
func (a *API) allTests(uid int) []TestResult {
	tests, err := a.withPRResults(uid, slices.Clone(a.S.Tests(uid)))
	if err != nil {
		// Tests still work without them.
		log.Printf("prs: reading results for tests: %v", err)
	}
	return tests
}

// withPRResults adds the results logged on linked PRs to tests.
func (a *API) withPRResults(uid int, tests []TestResult) ([]TestResult, error) {
	if a.PRs == nil {
		return tests, nil
	}
	results, err := a.PRs.ListPRResults(uid)
	if err != nil || len(results) == 0 {
		return tests, err
	}
	trackers, err := a.prTrackers(uid)
	if err != nil {
		return tests, err
	}
	customs, own := a.customs(uid), tests
	for _, t := range trackers {
		for _, r := range results {
			if r.Tracker != t.Key {
				continue
			}
			if x, ok := t.asTest(uid, r, own, customs); ok {
				tests = append(tests, x)
			}
		}
	}
	return tests, nil
}
