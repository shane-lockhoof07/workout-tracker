package internal

import (
	"fmt"
	"math"
	"net/http"
	"sort"
	"strings"
	"time"
)

// The goal timeline.
//
// A block is built around one event, and everything else the athlete wanted
// reached the model as prose for it to weigh. "Deadlift 500 lb by 31 March"
// and "half Ironman on 31 August" were two paragraphs, and which of them
// mattered this week, and by how much, was the model's guess — different on
// every run and much worse on a medium-sized local model than on a large one.
//
// The answer follows from the dates and priorities, so Go computes it. Every
// current event and goal becomes an objective; each week, each objective has a
// phase (prep, build, peak, taper) from how far away it is, a score from its
// priority and urgency, and a share of the week's hours. The highest score
// leads. The model then writes sessions to a split it was given rather than
// one it had to invent. See docs/multi-goal-planning.md.

// Objective is one thing the athlete is training toward.
type Objective struct {
	Key      string `json:"key"` // event:12 | goal:5 | general
	Name     string `json:"name"`
	Source   string `json:"source"` // event | goal | general
	Kind     string `json:"kind,omitempty"`
	Priority string `json:"priority"`
	// Date is when it happens or is due. Empty for an ongoing goal and for
	// the general focus.
	Date string `json:"date,omitempty"`
	// EndDate is the last day of a multi-day event.
	EndDate string `json:"-"`
	// Mix is the share of the objective's training time each sport takes,
	// summing to 1. Empty when the objective names no sport — a body
	// composition goal shapes sessions without owning hours of its own.
	Mix map[string]float64 `json:"-"`
	// LeadWeeks is how long a focused build takes; TaperWeeks how long the
	// taper before it.
	LeadWeeks  int `json:"-"`
	TaperWeeks int `json:"-"`
	// Supporting names the goals attached to this event. They refine the
	// event rather than compete with it.
	Supporting []string `json:"supporting_goals,omitempty"`
}

// Objective phases. These extend the block phases: prep is the long run-in
// before a build starts, and ongoing is an objective with no date.
const (
	ObjPrep    = "prep"
	ObjBuild   = "build"
	ObjPeak    = "peak"
	ObjTaper   = "taper"
	ObjOngoing = "ongoing"
)

// FocusEntry is one objective's place in a particular week.
type FocusEntry struct {
	Key        string   `json:"key"`
	Name       string   `json:"name"`
	Priority   string   `json:"priority"`
	Date       string   `json:"date,omitempty"`
	WeeksOut   *int     `json:"weeks_out,omitempty"`
	Role       string   `json:"role"` // primary | secondary | shaping
	Phase      string   `json:"phase"`
	Share      float64  `json:"share"` // of the week's training hours
	Sports     []string `json:"sports,omitempty"`
	Supporting []string `json:"supporting_goals,omitempty"`

	// Starts is the first day of the week the objective joins the plan,
	// for one that is still too far off to train for.
	Starts string `json:"starts,omitempty"`

	score   float64
	main    string // the sport with the largest share of its mix
	dormant bool   // too far off to take any of this week's hours
}

// WeekFocus is how one week divides between the athlete's objectives.
type WeekFocus struct {
	WeekStart  string       `json:"week_start"`
	Objectives []FocusEntry `json:"objectives"`
	// SportShares is the week's hours by sport, summing to 1 over the sports
	// that have any.
	SportShares map[string]float64 `json:"sport_shares,omitempty"`
	// Guidance is the interference rules that apply this week, as
	// instructions.
	Guidance []string `json:"guidance,omitempty"`
	// Conflict is two A objectives that both need this week and lead with
	// different sports. Only the athlete can say which comes first.
	Conflict *FocusConflict `json:"conflict,omitempty"`
	// Assumption says how an unresolved conflict was settled for now.
	Assumption string `json:"assumption,omitempty"`
	// Later is the dated objectives too far off to train for yet, nearest
	// first. Kept out of the brief: the planner is told what to train
	// this week, and naming a race a year away invites sessions for it.
	Later []FocusEntry `json:"-"`
}

// FocusConflict names the objectives competing for the lead.
type FocusConflict struct {
	Keys  []string `json:"keys"`
	Names []string `json:"names"`
}

// FocusChoice is the athlete's answer to a conflict, kept so it is asked once.
type FocusChoice struct {
	// Between is the competing objective keys, sorted.
	Between []string `json:"between"`
	// Choice is the key that leads, or "balance".
	Choice string `json:"choice"`
	// Names are the objectives' names when the choice was made, for display.
	Names []string `json:"names,omitempty"`
}

// FocusBalance is the choice that gives two competing objectives equal weight.
const FocusBalance = "balance"

// priorityWeight scores A over B over C.
func priorityWeight(p string) float64 {
	switch strings.ToUpper(p) {
	case "A":
		return 3
	case "C":
		return 1
	default:
		return 2
	}
}

// Urgency for objectives with no date. Low enough that anything dated and in
// its build leads; high enough that an ongoing A goal outranks a C race a year
// away.
const (
	ongoingUrgency = 0.35
	generalScore   = 0.5
	minUrgency     = 0.1
)

// eventMix is the share of training time each sport takes when preparing for
// an event of this kind. Strength is in every endurance mix: it is what keeps
// a triathlete or a runner training at all.
func eventMix(ev Event) map[string]float64 {
	switch {
	case ev.Kind == "triathlon_140.6":
		return map[string]float64{"swim": 0.15, "bike": 0.5, "run": 0.27, "strength": 0.08}
	case ev.Kind == "triathlon_70.3":
		return map[string]float64{"swim": 0.18, "bike": 0.45, "run": 0.27, "strength": 0.1}
	case strings.HasPrefix(ev.Kind, "triathlon"):
		return map[string]float64{"swim": 0.22, "bike": 0.38, "run": 0.3, "strength": 0.1}
	case ev.Kind == "run":
		return map[string]float64{"run": 0.85, "strength": 0.15}
	case ev.Kind == "hunt":
		return map[string]float64{"ruck": 0.4, "hike": 0.1, "run": 0.15, "strength": 0.35}
	case ev.Kind == "strength":
		return map[string]float64{"strength": 1}
	}
	// Anything else: its legs, evenly, if it has any.
	mix := map[string]float64{}
	for _, se := range ev.SubEvents {
		if se.Discipline != "" {
			mix[se.Discipline] = 1
		}
	}
	return normaliseMix(mix)
}

// eventLead is how many weeks an event needs a focused build.
func eventLead(ev Event) int {
	switch ev.Kind {
	case "triathlon_140.6":
		return MaxBlockWeeks
	case "triathlon_70.3":
		return 20
	case "triathlon_olympic":
		return 12
	case "triathlon_sprint":
		return 8
	case "hunt", "strength":
		return 12
	case "run":
		longest := 0.0
		for _, se := range ev.SubEvents {
			longest = math.Max(longest, se.DistanceM)
		}
		switch {
		case longest > 21100:
			return 18
		case longest > 10000:
			return 12
		case longest > 0:
			return 8
		}
		return 12
	}
	return 10
}

// goalMix is a goal's sport, if it names one.
func goalMix(g Goal) map[string]float64 {
	if g.Discipline == "" {
		return nil
	}
	return map[string]float64{g.Discipline: 1}
}

func goalLead(g Goal) int {
	switch g.Kind {
	case "consistency", "health":
		return 6
	}
	return 12
}

func normaliseMix(m map[string]float64) map[string]float64 {
	total := 0.0
	for _, v := range m {
		total += v
	}
	if total <= 0 {
		return nil
	}
	out := make(map[string]float64, len(m))
	for k, v := range m {
		if v > 0 {
			out[k] = v / total
		}
	}
	return out
}

// sportWeightValue turns the athlete's 0–3 setting into a mix weight.
var sportWeightValue = map[int]float64{1: 1, 2: 2, 3: 4}

// BuildObjectives turns current events and goals, and the athlete's general
// focus, into objectives. Callers pass current events and goals only.
func BuildObjectives(events []Event, goals []Goal, prefs PlanPreferences) []Objective {
	var out []Objective
	byEvent := map[int]int{} // event id -> index in out
	for _, ev := range events {
		// A multi-day event's build is aimed at its first day.
		date := ev.Date
		o := Objective{
			Key: fmt.Sprintf("event:%d", ev.ID), Name: ev.Name, Source: "event",
			Kind: ev.Kind, Priority: ev.Priority, Date: date, EndDate: ev.EndDate,
			Mix: eventMix(ev), LeadWeeks: eventLead(ev), TaperWeeks: taperWeeks(&ev),
		}
		byEvent[ev.ID] = len(out)
		out = append(out, o)
	}
	for _, g := range goals {
		if g.EventID != nil {
			if i, ok := byEvent[*g.EventID]; ok {
				o := &out[i]
				o.Supporting = append(o.Supporting, g.Name)
				// A goal in a sport the event's mix lacks — "deadlift
				// 400 for hunt season" — adds that sport to it.
				if g.Discipline != "" && o.Mix[g.Discipline] == 0 {
					m := map[string]float64{}
					for k, v := range o.Mix {
						m[k] = v
					}
					m[g.Discipline] = 0.15
					o.Mix = normaliseMix(m)
				}
				if priorityWeight(g.Priority) > priorityWeight(o.Priority) {
					o.Priority = g.Priority
				}
				continue
			}
		}
		o := Objective{
			Key: fmt.Sprintf("goal:%d", g.ID), Name: g.Name, Source: "goal",
			Kind: g.Kind, Priority: g.Priority, Date: g.TargetDate,
			Mix: goalMix(g), LeadWeeks: goalLead(g),
		}
		if o.Date != "" && g.Kind == "performance" {
			o.TaperWeeks = 1
		}
		out = append(out, o)
	}
	mix := map[string]float64{}
	for d, w := range prefs.SportWeights {
		mix[d] = sportWeightValue[w]
	}
	if m := normaliseMix(mix); m != nil {
		out = append(out, Objective{
			Key: "general", Name: "General training", Source: "general",
			Priority: "C", Mix: m,
		})
	}
	return out
}

// weeksBetween counts whole weeks from a week's first day to a date. Zero
// means the date falls in that week.
func weeksBetween(weekStart time.Time, date string) (int, bool) {
	d, err := time.Parse("2006-01-02", date)
	if err != nil {
		return 0, false
	}
	return int(math.Floor(d.Sub(weekStart).Hours() / 24 / 7)), true
}

// objectivePhase places an objective that many days after the week's first
// day. The taper is the last TaperWeeks weeks before the date, the week it
// falls in included, as a block lays it out.
func objectivePhase(o Objective, days int) string {
	n := days / 7
	switch {
	case days <= 7*o.TaperWeeks:
		return ObjTaper
	case n > o.LeadWeeks:
		return ObjPrep
	}
	build := o.LeadWeeks - o.TaperWeeks
	if build < 1 {
		build = 1
	}
	progress := float64(o.LeadWeeks-n) / float64(build)
	if progress >= 2.0/3 {
		return ObjPeak
	}
	return ObjBuild
}

// runInWeeks is how long before its build an objective joins the week, as
// prep: a base period. Further off than that it takes no hours. Without it
// every race on the calendar, an Ironman a year away included, took a slice
// of every week from today, and a week with seven of them was scattered
// across all seven rather than built for the ones that are close.
const runInWeeks = 12

// dormantAt reports whether an objective is too far off, n weeks out, to
// train for yet, and the first day of the week it joins.
func dormantAt(o Objective, weekStart time.Time, n int) (bool, string) {
	if o.Date == "" || len(o.Mix) == 0 || n <= o.LeadWeeks+runInWeeks {
		return false, ""
	}
	return true, weekStart.AddDate(0, 0, 7*(n-o.LeadWeeks-runInWeeks)).Format("2006-01-02")
}

// inWindow reports whether a phase is the focused part of an objective.
func inWindow(phase string) bool {
	return phase == ObjBuild || phase == ObjPeak || phase == ObjTaper
}

func mainSport(mix map[string]float64) string {
	best, bestV := "", 0.0
	for _, k := range sortedKeys(mix) {
		if mix[k] > bestV {
			best, bestV = k, mix[k]
		}
	}
	return best
}

func sortedKeys(m map[string]float64) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// conflictKey identifies a pair of competing objectives regardless of order.
func conflictKey(keys []string) string {
	k := append([]string(nil), keys...)
	sort.Strings(k)
	return strings.Join(k, "|")
}

// findChoice returns the athlete's stored answer for a conflict.
func findChoice(choices []FocusChoice, keys []string) (FocusChoice, bool) {
	want := conflictKey(keys)
	for _, c := range choices {
		if conflictKey(c.Between) == want {
			return c, true
		}
	}
	return FocusChoice{}, false
}

// FocusForWeek divides one week between the objectives.
func FocusForWeek(objs []Objective, weekStart time.Time, choices []FocusChoice) WeekFocus {
	wf := WeekFocus{WeekStart: weekStart.Format("2006-01-02")}
	var entries []FocusEntry
	for _, o := range objs {
		e := FocusEntry{
			Key: o.Key, Name: o.Name, Priority: o.Priority, Date: o.Date,
			Sports: sortedKeys(o.Mix), Supporting: o.Supporting, main: mainSport(o.Mix),
		}
		switch {
		case o.Source == "general":
			e.Phase = ObjOngoing
			e.score = generalScore
		case o.Date == "":
			e.Phase = ObjOngoing
			e.score = priorityWeight(o.Priority) * ongoingUrgency
		default:
			n, ok := weeksBetween(weekStart, o.Date)
			if !ok || n < 0 {
				continue
			}
			nn := n
			e.WeeksOut = &nn
			e.Phase = objectivePhase(o, daysBetween(wf.WeekStart, o.Date))
			urgency := 1.0
			if n > o.LeadWeeks {
				urgency = math.Max(minUrgency, float64(o.LeadWeeks)/float64(n))
			}
			e.score = priorityWeight(o.Priority) * urgency
			e.dormant, e.Starts = dormantAt(o, weekStart, n)
		}
		entries = append(entries, e)
	}
	if len(entries) == 0 {
		return wf
	}

	// Highest score leads; on a tie the nearer date, then the higher
	// priority, then the key, so the order never depends on map iteration.
	sort.SliceStable(entries, func(i, j int) bool {
		a, b := entries[i], entries[j]
		if a.score != b.score {
			return a.score > b.score
		}
		if (a.WeeksOut != nil) != (b.WeeksOut != nil) {
			return a.WeeksOut != nil
		}
		if a.WeeksOut != nil && *a.WeeksOut != *b.WeeksOut {
			return *a.WeeksOut < *b.WeeksOut
		}
		return a.Key < b.Key
	})

	// Conflict: two A objectives both in their focused window, leading with
	// different sports. The dates do not settle which comes first, so the
	// athlete does.
	var contenders []int
	for i, e := range entries {
		if strings.EqualFold(e.Priority, "A") && inWindow(e.Phase) && len(e.Sports) > 0 {
			contenders = append(contenders, i)
		}
	}
	balanced := []int{}
	if len(contenders) >= 2 {
		// The two nearest; three competing A builds is a question for the
		// athlete's calendar, not this one.
		sort.SliceStable(contenders, func(i, j int) bool {
			return *entries[contenders[i]].WeeksOut < *entries[contenders[j]].WeeksOut
		})
		a, b := contenders[0], contenders[1]
		if entries[a].main != entries[b].main {
			keys := []string{entries[a].Key, entries[b].Key}
			if c, ok := findChoice(choices, keys); ok {
				switch c.Choice {
				case FocusBalance:
					balanced = []int{a, b}
				case entries[b].Key:
					a = b
				}
			} else {
				wf.Conflict = &FocusConflict{Keys: keys,
					Names: []string{entries[a].Name, entries[b].Name}}
				wf.Assumption = fmt.Sprintf(
					"%s and %s are both A priority and both need this week. "+
						"%s leads because it is sooner, until the athlete says otherwise.",
					entries[a].Name, entries[b].Name, entries[a].Name)
			}
			if len(balanced) == 0 && a != 0 {
				// Move the chosen lead to the front.
				lead := entries[a]
				entries = append(entries[:a], entries[a+1:]...)
				entries = append([]FocusEntry{lead}, entries...)
			}
		}
	}
	if len(balanced) == 2 {
		x, y := entries[balanced[0]], entries[balanced[1]]
		rest := []FocusEntry{}
		for i, e := range entries {
			if i != balanced[0] && i != balanced[1] {
				rest = append(rest, e)
			}
		}
		entries = append([]FocusEntry{x, y}, rest...)
	}

	// What is too far off leaves the week, unless it leads: with nothing
	// nearer to train for, the nearest race is still what the base is for.
	lead := -1
	for i, e := range entries {
		if len(e.Sports) > 0 {
			lead = i
			break
		}
	}
	kept := entries[:0:0]
	for i, e := range entries {
		if e.dormant && i != lead {
			wf.Later = append(wf.Later, e)
			continue
		}
		e.dormant = false
		e.Starts = ""
		kept = append(kept, e)
	}
	entries = kept
	sort.SliceStable(wf.Later, func(i, j int) bool { return *wf.Later[i].WeeksOut < *wf.Later[j].WeeksOut })

	allocateShares(entries, len(balanced) == 2)
	// Lead first, then what shares the week, then what only shapes it.
	// Everything after this reads entries[0] as the lead, and an ongoing
	// goal with no sport can outscore a race that is still far off.
	sort.SliceStable(entries, func(i, j int) bool {
		return roleOrder[entries[i].Role] < roleOrder[entries[j].Role]
	})
	wf.Objectives = entries
	wf.SportShares = sportShares(entries, objs)
	wf.Guidance = interference(entries, wf.SportShares)
	if len(balanced) == 2 {
		wf.Guidance = append([]string{fmt.Sprintf(
			"The athlete chose to balance %s and %s equally: give each its key sessions.",
			entries[0].Name, entries[1].Name)}, wf.Guidance...)
	}
	return wf
}

// primaryShareFor is the lead objective's share of the week by its phase,
// when anything else is in play. It grows through the build: the closer the
// date, the more the week belongs to it. A taper's share is of fewer hours.
var primaryShareFor = map[string]float64{
	ObjPrep: 0.55, ObjBuild: 0.65, ObjPeak: 0.7, ObjTaper: 0.6, ObjOngoing: 0.55,
}

// secondaryCap bounds a secondary objective's share by its phase. One still
// far off needs keeping alive, not a build of its own.
var secondaryCap = map[string]float64{ObjPrep: 0.3, ObjOngoing: 0.3}

var roleOrder = map[string]int{"primary": 0, "secondary": 1, "shaping": 2}

// allocateShares sets roles and shares of the week's hours, in place.
// entries are in lead order.
func allocateShares(entries []FocusEntry, balanced bool) {
	// Objectives without a sport own no hours; they shape the sessions.
	var withSports []int
	for i := range entries {
		if len(entries[i].Sports) == 0 {
			entries[i].Role = "shaping"
			continue
		}
		withSports = append(withSports, i)
	}
	if len(withSports) == 0 {
		return
	}
	lead := withSports[0]
	if len(withSports) == 1 {
		entries[lead].Role = "primary"
		entries[lead].Share = 1
		return
	}

	primaries := []int{lead}
	primaryShare := primaryShareFor[entries[lead].Phase]
	if balanced {
		primaries = withSports[:2]
		primaryShare = 0.7
	}
	isPrimary := map[int]bool{}
	for _, p := range primaries {
		isPrimary[p] = true
		entries[p].Role = "primary"
		entries[p].Share = primaryShare / float64(len(primaries))
	}

	var rest []int
	total := 0.0
	for _, i := range withSports {
		if !isPrimary[i] {
			rest = append(rest, i)
			total += entries[i].score
		}
	}
	if len(rest) == 0 {
		for _, p := range primaries {
			entries[p].Share = 1 / float64(len(primaries))
		}
		return
	}
	remaining := 1 - primaryShare
	// Every current secondary keeps a floor, so nothing the athlete is
	// working toward silently drops to nothing.
	floor := math.Min(0.1, remaining/float64(len(rest)))
	spare := remaining - floor*float64(len(rest))
	returned := 0.0
	for _, i := range rest {
		entries[i].Role = "secondary"
		share := floor
		if total > 0 {
			share += spare * entries[i].score / total
		}
		// A secondary in its run-in is kept alive, not built: what it
		// cannot use goes back to the lead.
		if c := secondaryCap[entries[i].Phase]; c > 0 && share > c {
			returned += share - c
			share = c
		}
		entries[i].Share = share
	}
	for _, p := range primaries {
		entries[p].Share += returned / float64(len(primaries))
	}
	for i := range entries {
		entries[i].Share = math.Round(entries[i].Share*100) / 100
	}
}

// sportShares sums each objective's share across its sport mix.
func sportShares(entries []FocusEntry, objs []Objective) map[string]float64 {
	byKey := map[string]Objective{}
	for _, o := range objs {
		byKey[o.Key] = o
	}
	out := map[string]float64{}
	for _, e := range entries {
		for sport, frac := range byKey[e.Key].Mix {
			out[sport] += e.Share * frac
		}
	}

	// Interference: while strength leads, running costs the legs the heavy
	// lifts need. Half the running of secondary work still in its base
	// moves to the bike, when the bike is already in play. A secondary that
	// is itself building keeps its running: a 10k in seven weeks needs it.
	if len(entries) > 0 && entries[0].Role == "primary" && entries[0].main == "strength" &&
		out["bike"] > 0 {
		moved := 0.0
		for _, e := range entries[1:] {
			if e.Role == "secondary" && !inWindow(e.Phase) {
				moved += e.Share * byKey[e.Key].Mix["run"] / 2
			}
		}
		out["run"] -= moved
		out["bike"] += moved
	}

	out = normaliseMix(out)
	for k, v := range out {
		out[k] = math.Round(v*100) / 100
	}
	return out
}

var enduranceSports = map[string]bool{"swim": true, "bike": true, "run": true, "ruck": true, "hike": true}

// interference states the rules for how the objectives coexist this week.
func interference(entries []FocusEntry, shares map[string]float64) []string {
	if len(entries) == 0 || entries[0].Role != "primary" {
		return nil
	}
	lead := entries[0]
	var out []string
	others := false
	for _, e := range entries[1:] {
		if e.Role == "secondary" {
			others = true
		}
	}
	switch {
	case lead.main == "strength" && others && endurancePresent(shares):
		out = append(out, "Strength leads: keep endurance work easy and mostly aerobic. "+
			"No hard or long runs within 24 hours either side of heavy lower-body lifting.")
	case enduranceSports[lead.main] && inWindow(lead.Phase) && shares["strength"] > 0:
		out = append(out, "Strength is maintenance: one or two short sessions, no maximal "+
			"attempts, nothing heavy within 48 hours before a key session.")
	}
	if lead.main == "ruck" {
		out = append(out, "Rucking and hill work lead; running is secondary aerobic work.")
	}
	if lead.Phase == ObjTaper && others {
		out = append(out, lead.Name+" is in its taper: secondary work stays short and easy, "+
			"and nothing new or hard is added this week.")
	}
	return out
}

func endurancePresent(shares map[string]float64) bool {
	for s := range enduranceSports {
		if shares[s] > 0 {
			return true
		}
	}
	return false
}

// OutlineWindow is a run of weeks with the same lead and phase.
type OutlineWindow struct {
	From      string   `json:"from"`
	To        string   `json:"to"` // last day of the window
	Weeks     int      `json:"weeks"`
	Primary   string   `json:"primary,omitempty"`
	Phase     string   `json:"phase,omitempty"`
	Secondary []string `json:"secondary,omitempty"`
	Conflict  bool     `json:"conflict,omitempty"`
	// ConflictNames are the two A objectives competing for these weeks.
	ConflictNames []string `json:"conflict_names,omitempty"`
}

// maxOutlineWeeks bounds the season outline: a year.
const maxOutlineWeeks = 52

// SeasonOutline compresses the timeline from a week onward into windows. Where
// the athlete has a block, its weeks name the phase.
func SeasonOutline(objs []Objective, from time.Time, choices []FocusChoice, block *TrainingBlock) []OutlineWindow {
	last := ""
	for _, o := range objs {
		if o.Date > last {
			last = o.Date
		}
	}
	weeks := 4
	if n, ok := weeksBetween(from, last); ok && n+1 > weeks {
		weeks = n + 1
	}
	if weeks > maxOutlineWeeks {
		weeks = maxOutlineWeeks
	}
	var out []OutlineWindow
	sig := ""
	for i := 0; i < weeks; i++ {
		ws := from.AddDate(0, 0, 7*i)
		f := FocusForWeek(objs, ws, choices)
		if block != nil {
			agreePhases(&f, block.CurrentWeek(f.WeekStart))
		}
		w := OutlineWindow{From: f.WeekStart,
			To: ws.AddDate(0, 0, 6).Format("2006-01-02"), Weeks: 1, Conflict: f.Conflict != nil}
		if f.Conflict != nil {
			w.ConflictNames = f.Conflict.Names
		}
		for _, e := range f.Objectives {
			switch e.Role {
			case "primary":
				if w.Primary == "" {
					w.Primary, w.Phase = e.Name, e.Phase
				} else {
					w.Primary += " + " + e.Name
				}
			case "secondary":
				w.Secondary = append(w.Secondary, e.Name)
			}
		}
		s := fmt.Sprintf("%s|%s|%s|%s", w.Primary, w.Phase, strings.Join(w.Secondary, ","),
			strings.Join(w.ConflictNames, ","))
		if s == sig && len(out) > 0 {
			out[len(out)-1].To = w.To
			out[len(out)-1].Weeks++
			continue
		}
		sig = s
		out = append(out, w)
	}
	return out
}

// focusFor is the athlete's focus for a week and the outline from it on.
func (a *API) focusFor(uid int, weekStart string) (*WeekFocus, []OutlineWindow) {
	ws, err := time.Parse("2006-01-02", weekStart)
	if err != nil {
		return nil, nil
	}
	prefs := a.S.Preferences(uid)
	objs := BuildObjectives(a.liveEvents(uid), a.liveGoals(uid), prefs)
	if len(objs) == 0 {
		return nil, nil
	}
	f := FocusForWeek(objs, ws, prefs.FocusChoices)
	block := a.activeBlock(uid)
	if block != nil {
		agreePhases(&f, block.CurrentWeek(weekStart))
	}
	return &f, SeasonOutline(objs, ws, prefs.FocusChoices, block)
}

// attachFocus adds the goal timeline to a week brief.
func (a *API) attachFocus(uid int, b *WeekBrief) {
	b.Priorities, b.SeasonOutline = a.focusFor(uid, b.WeekStart)
}

// focusQuestionID marks the timeline's own question in the week dialog.
const focusQuestionID = "focus_lead"

// focusQuestion asks the athlete which of two competing objectives leads.
// It comes from Go, not the model: the options must map exactly onto a
// stored choice.
func focusQuestion(c *FocusConflict) WeekQuestion {
	return WeekQuestion{
		ID: focusQuestionID,
		Question: fmt.Sprintf("%s and %s are both A priority and both need the coming weeks. Which should lead?",
			c.Names[0], c.Names[1]),
		Why: "Their dates don't settle it. Your answer is saved, so you won't be asked " +
			"again; you can clear it in Planning preferences.",
		Options: []string{
			"Put " + c.Names[0] + " first",
			"Put " + c.Names[1] + " first",
			"Balance both equally",
		},
	}
}

// parseFocusAnswer maps an answer to the focus question onto a choice.
func parseFocusAnswer(c *FocusConflict, answer string) (string, bool) {
	q := focusQuestion(c)
	ans := strings.ToLower(strings.TrimSpace(answer))
	switch ans {
	case strings.ToLower(q.Options[0]):
		return c.Keys[0], true
	case strings.ToLower(q.Options[1]):
		return c.Keys[1], true
	case strings.ToLower(q.Options[2]):
		return FocusBalance, true
	}
	// Typed rather than picked: accept an answer that names exactly one of
	// them, or says to balance.
	if strings.Contains(ans, "balance") || strings.Contains(ans, "equal") {
		return FocusBalance, true
	}
	n0 := strings.Contains(ans, strings.ToLower(c.Names[0]))
	n1 := strings.Contains(ans, strings.ToLower(c.Names[1]))
	switch {
	case n0 && !n1:
		return c.Keys[0], true
	case n1 && !n0:
		return c.Keys[1], true
	}
	return "", false
}

// redactFocus strips names from a week brief's timeline before it leaves for
// a provider.
func redactFocus(red *Redactor, b *WeekBrief) {
	b.Priorities, b.SeasonOutline = red.Timeline(b.Priorities, b.SeasonOutline)
}

// Timeline returns copies with the objectives' names stripped of anything
// identifying: they are the athlete's own words.
func (r *Redactor) Timeline(f *WeekFocus, outline []OutlineWindow) (*WeekFocus, []OutlineWindow) {
	texts := func(in []string) []string {
		if in == nil {
			return nil
		}
		out := make([]string, len(in))
		for i, s := range in {
			out[i] = r.Text(s)
		}
		return out
	}
	if f != nil {
		c := *f
		c.Objectives = append([]FocusEntry(nil), f.Objectives...)
		for i := range c.Objectives {
			c.Objectives[i].Name = r.Text(c.Objectives[i].Name)
			c.Objectives[i].Supporting = texts(c.Objectives[i].Supporting)
		}
		c.Guidance = texts(f.Guidance)
		c.Assumption = r.Text(f.Assumption)
		if f.Conflict != nil {
			c.Conflict = &FocusConflict{Keys: f.Conflict.Keys, Names: texts(f.Conflict.Names)}
		}
		f = &c
	}
	if outline != nil {
		out := make([]OutlineWindow, len(outline))
		for i, w := range outline {
			w.Primary = r.Text(w.Primary)
			w.Secondary = texts(w.Secondary)
			w.ConflictNames = texts(w.ConflictNames)
			out[i] = w
		}
		outline = out
	}
	return f, outline
}

// Preferences returns a copy with the athlete's notes stripped of anything
// identifying.
func (r *Redactor) Preferences(p *PlanPreferences) *PlanPreferences {
	if p == nil {
		return nil
	}
	c := *p
	c.Notes = r.Text(p.Notes)
	return &c
}

// focusConflict is a week's unresolved conflict, if any.
func focusConflict(f *WeekFocus) *FocusConflict {
	if f == nil {
		return nil
	}
	return f.Conflict
}

// focusWarnShare is the smallest sport share worth checking. Below it a
// missing session is noise, not a plan that ignored the athlete's goals.
const focusWarnShare = 0.15

// FocusShareWarnings checks a week's hours by sport against the split the
// timeline asked for. Advisory: the athlete may have asked for the change.
//
// week is every live session in the week, done and proposed.
func FocusShareWarnings(week []PlannedSession, f *WeekFocus) []Warning {
	if f == nil || len(f.SportShares) == 0 {
		return nil
	}
	mins := map[string]float64{}
	total := 0.0
	for _, s := range week {
		if s.Status == "missed" || s.Archived {
			continue
		}
		mins[s.Sport] += float64(s.DurationMin)
		total += float64(s.DurationMin)
	}
	if total <= 0 {
		return nil
	}
	lead := ""
	for _, e := range f.Objectives {
		if e.Role == "primary" {
			lead = e.Name
			break
		}
	}
	var out []Warning
	for _, sport := range sortedKeys(f.SportShares) {
		want := f.SportShares[sport]
		if want < focusWarnShare {
			continue
		}
		got := mins[sport] / total
		if got < want/2 {
			msg := fmt.Sprintf("%s is %.0f%% of this week's time; your goals call for about %.0f%%.",
				sport, got*100, want*100)
			if lead != "" {
				msg += " " + lead + " leads this week."
			}
			out = append(out, Warning{Rule: "focus_share", Severity: "moderate", Message: msg})
		}
	}
	return out
}

// season serves GET /api/plan/season: this week's split between the
// athlete's objectives and the outline of the season from here.
func (a *API) season(w http.ResponseWriter, r *http.Request) {
	uid := userID(r)
	ws, _ := WeekBounds(a.S.Now())
	f, outline := a.focusFor(uid, ws.Format("2006-01-02"))
	var later []FocusEntry
	if f != nil {
		later = f.Later
	}
	writeJSON(w, 200, map[string]any{"week": f, "outline": outline, "later": later})
}
