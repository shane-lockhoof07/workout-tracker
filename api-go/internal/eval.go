package internal

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
)

// Planner evaluation.
//
// Choosing a model, changing a prompt, or splitting the planner into one
// call per sport all need the same question answered: is the week better?
// Without a fixed set of athletes and a fixed way of scoring their weeks,
// every answer is an impression from one run.
//
// EvalWeek writes one week through exactly the path the week dialog uses —
// the same brief, the same planner call with the same fallback, the same
// scoring — and then grades it. Every check here is computed by Go from
// the week and the brief; no model judges another model. A rubric for what
// code cannot check (is this a good session?) is a separate, later layer.
//
// The scenarios and the runner are in api-go/cmd/planner-eval and
// eval/scenarios. See docs/multi-goal-planning.md, section 4.

// EvalExpect is what one scenario requires beyond the general checks.
type EvalExpect struct {
	// SportsPresent must each have at least one session.
	SportsPresent []string `json:"sports_present,omitempty"`
	// SportsAbsent must have none.
	SportsAbsent []string `json:"sports_absent,omitempty"`
	MinHours     float64  `json:"min_hours,omitempty"`
	MaxHours     float64  `json:"max_hours,omitempty"`
	// MaxHard bounds sessions at hard or max intensity. -1 means none at all
	// may be hard; 0 means no bound.
	MaxHard     int `json:"max_hard,omitempty"`
	MaxSessions int `json:"max_sessions,omitempty"`
	// Primary is the objective the timeline must put first. It checks Go's
	// side of the plan, not the model's.
	Primary string `json:"primary,omitempty"`
	// Conflict says two A objectives must be found competing this week.
	Conflict bool `json:"conflict,omitempty"`
	// Days the week must leave free of sessions (YYYY-MM-DD).
	FreeDays []string `json:"free_days,omitempty"`
}

// EvalCheck is one graded property of a week.
type EvalCheck struct {
	Name   string  `json:"name"`
	Weight float64 `json:"weight"`
	// Value is 0 to 1. Most checks are pass or fail; some are graded, so a
	// week 20% over its hours scores better than one 80% over.
	Value  float64 `json:"value"`
	Detail string  `json:"detail,omitempty"`
}

// EvalRun is one scenario's week and its grades.
type EvalRun struct {
	WeekStart  string           `json:"week_start"`
	Brief      WeekBrief        `json:"-"`
	Sessions   []PlannedSession `json:"sessions"`
	Summary    string           `json:"summary,omitempty"`
	Model      string           `json:"model,omitempty"`
	Stubbed    bool             `json:"stubbed"`
	StubReason string           `json:"stub_reason,omitempty"`
	CostUSD    float64          `json:"cost_usd,omitempty"`
	Seconds    float64          `json:"seconds"`
	Hours      float64          `json:"hours"`
	Target     float64          `json:"target_hours"`
	Checks     []EvalCheck      `json:"checks"`
	Score      float64          `json:"score"` // 0 to 100
	Warnings   []Warning        `json:"warnings,omitempty"`
	Problems   []string         `json:"problems,omitempty"`
	Questions  []WeekQuestion   `json:"questions,omitempty"`
	// Corrections Go sent back to the model; Revised says the revision was
	// kept.
	Corrections []string `json:"corrections,omitempty"`
	Revised     bool     `json:"revised,omitempty"`
	// Templated counts sessions left on their built-in text (split planner).
	Templated int `json:"templated,omitempty"`
}

// EvalWeek writes and grades one week for an athlete.
//
// The week is written unattended — the planner cannot ask — because an
// evaluation has nobody to answer. request is what the athlete typed into
// the dialog, if anything.
func (a *API) EvalWeek(uid int, weekStart, request string, expect EvalExpect) (*EvalRun, error) {
	setup, err := a.prepareWeekPlan(uid, weekStart)
	if err != nil {
		return nil, err
	}
	brief := setup.brief
	brief.AthleteRequest = strings.TrimSpace(request)
	brief.CanAsk = false

	started := time.Now()
	result := a.runWeekGeneration(uid, setup, brief)
	run := &EvalRun{
		WeekStart: setup.weekStart, Brief: brief,
		Summary: result.Summary, Model: result.Model, Stubbed: result.Stubbed,
		StubReason: result.StubReason, CostUSD: result.CostUSD,
		Seconds:     math.Round(time.Since(started).Seconds()*10) / 10,
		Questions:   result.Questions,
		Corrections: result.Corrections, Revised: result.Revised,
		Templated: result.Templated,
	}

	sessions, problems := validateWeekSessionsFrom(result.Sessions, setup.weekStart, brief.PlanFrom)
	problems = append(problems, UnjustifiedSessions(sessions, setup.events, setup.goals...)...)
	run.Problems = problems
	run.Sessions = sessions
	var quality float64
	if len(sessions) > 0 {
		quality, run.Warnings = a.finishProposal(uid, setup, sessions)
	}
	run.Checks = gradeWeek(brief, setup.kept, sessions, len(result.Sessions), quality,
		run.Warnings, problems, expect)
	run.Hours = sessionHours(sessions)
	run.Target = evalTargetHours(brief)
	run.Score = evalScore(run.Checks)
	return run, nil
}

func sessionHours(ss []PlannedSession) float64 {
	m := 0
	for _, s := range ss {
		m += s.DurationMin
	}
	return math.Round(float64(m)/6) / 10
}

// evalTargetHours is what the brief asked the week to hold: the block's
// target or the maintenance volume, scaled to the days left to plan.
func evalTargetHours(b WeekBrief) float64 {
	t := b.TargetHours
	if t <= 0 {
		t = b.MaintenanceHours
	}
	if b.PlanFrom != "" && b.DaysRemaining > 0 && b.DaysRemaining < 7 {
		t = t * float64(b.DaysRemaining) / 7
	}
	return math.Round(t*10) / 10
}

// evalScore is the weighted mean of the checks, out of 100. A week with no
// sessions scores nothing, whatever else is true of it.
func evalScore(checks []EvalCheck) float64 {
	total, got := 0.0, 0.0
	for _, c := range checks {
		if c.Name == "produced" && c.Value == 0 {
			return 0
		}
		total += c.Weight
		got += c.Weight * c.Value
	}
	if total == 0 {
		return 0
	}
	return math.Round(got/total*1000) / 10
}

func passFail(ok bool) float64 {
	if ok {
		return 1
	}
	return 0
}

// graded maps an error onto 0..1: full marks within ok, none at or past bad.
func graded(err, ok, bad float64) float64 {
	switch {
	case err <= ok:
		return 1
	case err >= bad:
		return 0
	}
	return 1 - (err-ok)/(bad-ok)
}

// gradeWeek runs every check on a week.
func gradeWeek(b WeekBrief, kept, sessions []PlannedSession, returned int, quality float64,
	warnings []Warning, problems []string, expect EvalExpect) []EvalCheck {

	var out []EvalCheck
	add := func(name string, weight, value float64, detail string, args ...any) {
		out = append(out, EvalCheck{Name: name, Weight: weight,
			Value: math.Round(value*100) / 100, Detail: fmt.Sprintf(detail, args...)})
	}

	add("produced", 3, passFail(len(sessions) > 0), "%d sessions", len(sessions))
	if len(sessions) == 0 {
		return out
	}

	// Sessions the validator had to drop or repair. Dropped ones are gone
	// from the week, so they are counted against what the planner returned.
	invalid := 0
	for _, p := range problems {
		if !strings.Contains(p, "no upcoming event or goal") {
			invalid++
		}
	}
	add("valid", 2, 1-float64(invalid)/float64(max(returned, 1)), "%d of %d needed repair or were dropped",
		invalid, returned)

	// On a day with time to train, starting inside one of its windows.
	windows := map[string][]string{}
	for _, d := range b.Availability {
		windows[d.Date] = d.Windows
	}
	inside := 0
	var outside []string
	for _, s := range sessions {
		if startsInWindow(s, windows[s.Date]) {
			inside++
		} else {
			outside = append(outside, s.Date+" "+s.StartTime+" "+s.Sport)
		}
	}
	add("availability", 2, float64(inside)/float64(len(sessions)), "outside: %s",
		strings.Join(outside, ", "))

	add("sequence", 2, quality, "rule score %.2f", quality)

	strong := 0
	var strongMsgs []string
	for _, w := range warnings {
		if w.Severity == "strong" && w.Rule != "preference_frequency" && w.Rule != "focus_share" {
			strong++
			strongMsgs = append(strongMsgs, w.Message)
		}
	}
	add("no_strong_warnings", 1, 1/float64(1+strong), "%s", strings.Join(strongMsgs, " | "))

	if target := evalTargetHours(b); target > 0 {
		hours := sessionHours(sessions)
		err := math.Abs(hours-target) / target
		add("hours", 2, graded(err, 0.15, 0.5), "%.1fh against %.1fh", hours, target)
	}

	if b.Priorities != nil && len(b.Priorities.SportShares) > 0 {
		tvd := shareDistance(weekSessionsWith(kept, sessions), b.Priorities.SportShares)
		add("focus_split", 2, graded(tvd, 0.1, 0.4), "%.0f%% of the time is in a different sport than the split asks",
			tvd*100)
	}

	prefWarn := 0
	for _, w := range warnings {
		if w.Rule == "preference_frequency" {
			prefWarn++
		}
	}
	if b.Preferences != nil && len(b.Preferences.SessionsPerWeek) > 0 {
		add("preferences", 2, passFail(prefWarn == 0), "%d frequency preferences missed", prefWarn)
	}

	unjustified := 0
	for _, p := range problems {
		if strings.Contains(p, "no upcoming event or goal") {
			unjustified++
		}
	}
	add("justified", 1, passFail(unjustified == 0), "%d sessions with no reason in the calendar", unjustified)

	out = append(out, gradeCraft(b, sessions)...)
	out = append(out, gradeExpect(b, sessions, expect)...)
	return out
}

// minDescribed is the shortest description that can hold a written
// session — a warm-up, a main set with numbers, a cool-down — rather than a
// label like "easy run, 45 minutes".
const minDescribed = 80

// gradeCraft checks what separates a good week from a valid one, as far as
// code can see it: whether the lead objective gets a long session and a
// quality session, and whether sessions are written out at all.
func gradeCraft(b WeekBrief, sessions []PlannedSession) []EvalCheck {
	var out []EvalCheck

	described := 0
	for _, s := range sessions {
		if len(s.Description) >= minDescribed && strings.ContainsAny(s.Description, "0123456789") {
			described++
		}
	}
	out = append(out, EvalCheck{Name: "written_out", Weight: 1,
		Value:  math.Round(float64(described)/float64(len(sessions))*100) / 100,
		Detail: fmt.Sprintf("%d of %d sessions have a written description", described, len(sessions))})

	lead := leadObjective(b)
	if lead == nil {
		return out
	}

	// A focused build has at least one quality session for the lead.
	if lead.Phase == ObjBuild || lead.Phase == ObjPeak {
		quality := 0
		for _, s := range sessions {
			if hasString(lead.Sports, s.Sport) && (s.Intensity == "hard" || s.Intensity == "max" ||
				(s.Key && s.Intensity == "moderate")) {
				quality++
			}
		}
		out = append(out, EvalCheck{Name: "key_session", Weight: 1, Value: passFail(quality > 0),
			Detail: fmt.Sprintf("%d quality sessions for %s", quality, lead.Name)})
	}

	// An endurance lead outside its taper has one session clearly longer
	// than the rest in its main sport: the long run, the long ride.
	if enduranceSports[lead.main] && lead.Phase != ObjTaper {
		var durs []int
		for _, s := range sessions {
			if s.Sport == lead.main {
				durs = append(durs, s.DurationMin)
			}
		}
		if len(durs) >= 2 {
			sort.Sort(sort.Reverse(sort.IntSlice(durs)))
			rest := 0
			for _, d := range durs[1:] {
				rest += d
			}
			mean := float64(rest) / float64(len(durs)-1)
			ratio := float64(durs[0]) / mean
			out = append(out, EvalCheck{Name: "long_session", Weight: 2,
				Value:  graded(1.5-ratio, 0, 0.5),
				Detail: fmt.Sprintf("longest %s is %.1f× the others' average", lead.main, ratio)})
		}
	}
	return out
}

// leadObjective is the week's primary objective, if the timeline set one.
func leadObjective(b WeekBrief) *FocusEntry {
	if b.Priorities == nil {
		return nil
	}
	for i := range b.Priorities.Objectives {
		if b.Priorities.Objectives[i].Role == "primary" {
			return &b.Priorities.Objectives[i]
		}
	}
	return nil
}

// gradeExpect checks a scenario's own requirements.
func gradeExpect(b WeekBrief, sessions []PlannedSession, e EvalExpect) []EvalCheck {
	var out []EvalCheck
	add := func(name string, ok bool, detail string, args ...any) {
		out = append(out, EvalCheck{Name: name, Weight: 2, Value: passFail(ok),
			Detail: fmt.Sprintf(detail, args...)})
	}
	bySport := map[string]int{}
	hard := 0
	byDay := map[string]int{}
	for _, s := range sessions {
		bySport[s.Sport]++
		byDay[s.Date]++
		if s.Intensity == "hard" || s.Intensity == "max" {
			hard++
		}
	}
	for _, sp := range e.SportsPresent {
		add("has_"+sp, bySport[sp] > 0, "%d %s sessions", bySport[sp], sp)
	}
	for _, sp := range e.SportsAbsent {
		add("no_"+sp, bySport[sp] == 0, "%d %s sessions", bySport[sp], sp)
	}
	hours := sessionHours(sessions)
	if e.MinHours > 0 {
		add("min_hours", hours >= e.MinHours, "%.1fh, at least %.1fh", hours, e.MinHours)
	}
	if e.MaxHours > 0 {
		add("max_hours", hours <= e.MaxHours, "%.1fh, at most %.1fh", hours, e.MaxHours)
	}
	switch {
	case e.MaxHard < 0:
		add("max_hard", hard == 0, "%d hard sessions, none allowed", hard)
	case e.MaxHard > 0:
		add("max_hard", hard <= e.MaxHard, "%d hard sessions, at most %d", hard, e.MaxHard)
	}
	if e.MaxSessions > 0 {
		add("max_sessions", len(sessions) <= e.MaxSessions, "%d sessions, at most %d",
			len(sessions), e.MaxSessions)
	}
	for _, d := range e.FreeDays {
		add("free_"+d, byDay[d] == 0, "%d sessions on %s", byDay[d], d)
	}
	if e.Primary != "" {
		got := ""
		if b.Priorities != nil {
			for _, o := range b.Priorities.Objectives {
				if o.Role == "primary" {
					got = o.Name
					break
				}
			}
		}
		add("primary", got == e.Primary, "timeline leads with %q, want %q", got, e.Primary)
	}
	if e.Conflict {
		found := b.Priorities != nil && b.Priorities.Assumption != ""
		add("conflict", found, "conflict found: %v", found)
	}
	return out
}

// startsInWindow reports whether a session starts inside one of the day's
// windows ("06:00–08:00"). A session with no start time counts as inside
// any day that has a window at all.
func startsInWindow(s PlannedSession, windows []string) bool {
	if len(windows) == 0 {
		return false
	}
	if s.StartTime == "" {
		return true
	}
	for _, w := range windows {
		var from, to string
		if _, err := fmt.Sscanf(w, "%5s–%5s", &from, &to); err != nil {
			continue
		}
		if s.StartTime >= from && s.StartTime < to {
			return true
		}
	}
	return false
}

// shareDistance is how far a week's time by sport is from a target split:
// the share of the week that would have to move to another sport to match.
func shareDistance(week []PlannedSession, want map[string]float64) float64 {
	mins := map[string]float64{}
	total := 0.0
	for _, s := range week {
		if s.Status == "missed" || s.Archived {
			continue
		}
		mins[s.Sport] += float64(s.DurationMin)
		total += float64(s.DurationMin)
	}
	if total == 0 {
		return 1
	}
	sports := map[string]bool{}
	for k := range mins {
		sports[k] = true
	}
	for k := range want {
		sports[k] = true
	}
	keys := make([]string, 0, len(sports))
	for k := range sports {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	d := 0.0
	for _, k := range keys {
		d += math.Abs(mins[k]/total - want[k])
	}
	return d / 2
}

// ScoreChecks is the weighted mean of checks out of 100, for checks that
// have no "produced" gate (internal.GradeBlock's).
func ScoreChecks(checks []EvalCheck) float64 { return evalScore(checks) }
