package internal

import (
	"fmt"
	"math"
	"sort"
	"time"
)

// Weekly AI readiness assessment.
//
// The deterministic scorer answers "where are you against the required
// fitness". It cannot answer the questions that actually matter as a race
// approaches: is this target still realistic given how the block has gone,
// what is the single thing most worth changing, and is the trajectory
// explained by fitness or by a month of missed sessions.
//
// So the split is the same as everywhere else in this app. Go computes every
// number — fitness, trends, compliance, altitude, predicted times. The model
// receives those numbers and supplies judgment: a target verdict, a limiter
// diagnosis, and a recommendation. It is never asked to do arithmetic, and its
// output is validated before it is stored.

// ReadinessBrief is what the model receives. Every field is computed.
type ReadinessBrief struct {
	Athlete struct {
		Name        string  `json:"name"`
		WeeklyHours float64 `json:"typical_weekly_hours"`
		HomeAltFt   int     `json:"home_altitude_ft"`
		// Set by the redactor: a band rather than a coordinate.
		HomeAltitudeBand string `json:"home_altitude_band,omitempty"`
	} `json:"athlete"`

	Event struct {
		Name       string `json:"name"`
		Kind       string `json:"kind"`
		Date       string `json:"date"`
		DaysOut    int    `json:"days_out"`
		Priority   string `json:"priority"`
		AltitudeFt int    `json:"altitude_ft"`
		ArriveDays int    `json:"arrive_days_before"`
		Legs       []struct {
			Discipline string  `json:"discipline"`
			Distance   string  `json:"distance"`
			ElevGainFt float64 `json:"elevation_gain_ft,omitempty"`
		} `json:"legs,omitempty"`
	} `json:"event"`

	Targets []struct {
		Discipline string  `json:"discipline"`
		Target     string  `json:"target_time"`
		Predicted  string  `json:"predicted_time"`
		Range      string  `json:"prediction_range"`
		DeltaPct   float64 `json:"delta_pct"`
	} `json:"targets"`

	// GoalLifts is what a strength event is for, with the current max of each
	// and what it should be by the event at the usual rate of progress.
	GoalLifts []LiftBrief `json:"goal_lifts,omitempty"`

	Disciplines []struct {
		Discipline    string  `json:"discipline"`
		Readiness     int     `json:"readiness"`
		FitnessRatio  float64 `json:"fitness_ratio"`
		Specificity   float64 `json:"specificity"`
		Trajectory    float64 `json:"trajectory"`
		WeeklyMinutes int     `json:"weekly_minutes_last_8wk"`
		TrendPerWeek  float64 `json:"fitness_trend_per_week"`
		Limiter       string  `json:"limiter,omitempty"`
	} `json:"disciplines"`

	Compliance []Compliance `json:"recent_weeks"`

	Recovery struct {
		HRV7d        int     `json:"hrv_7d_avg"`
		HRVBaseline  int     `json:"hrv_baseline"`
		Sleep7d      float64 `json:"sleep_7d_avg_h"`
		ProjectedTSB float64 `json:"projected_race_day_tsb"`
	} `json:"recovery"`

	Goals []struct {
		Name        string `json:"name"`
		Priority    string `json:"priority"`
		Description string `json:"description,omitempty"`
		Progress    string `json:"progress,omitempty"`
	} `json:"goals,omitempty"`

	AltitudeNote       string `json:"altitude_note,omitempty"`
	DeterministicScore int    `json:"deterministic_readiness"`
	BiggestLever       string `json:"computed_biggest_lever,omitempty"`
	// Preferences are the athlete's standing instructions, so assessment
	// recommendations work within them — not "two swims a week" to someone
	// who has said one.
	Preferences *PlanPreferences `json:"athlete_preferences,omitempty"`
	// Priorities is how the coming week divides between everything the
	// athlete is working toward, and SeasonOutline which of them leads when
	// (timeline.go). Without them, hours that went to a deadlift goal that
	// leads until March read as a half Ironman being neglected.
	Priorities    *WeekFocus      `json:"priorities,omitempty"`
	SeasonOutline []OutlineWindow `json:"season_outline,omitempty"`
}

// LiftBrief is a goal lift as the model reads it, in the athlete's unit.
type LiftBrief struct {
	Lift     string `json:"lift"`
	Goal     string `json:"goal"`
	Current  string `json:"current_max"`
	Tested   string `json:"tested,omitempty"`
	Expected string `json:"expected_by_event"`
}

// ReadinessAssessment is the model's judgment. Numbers here are opinions about
// the future; the deterministic score sits alongside, never replaced.
type ReadinessAssessment struct {
	EventID     int     `json:"event_id"`
	GeneratedAt string  `json:"generated_at"`
	Provider    string  `json:"provider"`
	Model       string  `json:"model"`
	CostUSD     float64 `json:"cost_usd"`
	Stubbed     bool    `json:"stubbed"`

	// TargetVerdict is the question the deterministic score cannot answer.
	TargetVerdict string `json:"target_verdict"` // realistic | ambitious | conservative | unrealistic
	Confidence    string `json:"confidence"`     // high | medium | low
	Headline      string `json:"headline"`
	Assessment    string `json:"assessment"`

	// Limiter is the model's diagnosis, which may differ from the computed
	// biggest lever — the computed one is arithmetic on time share, this one
	// can weigh a month of missed swims or a compliance pattern.
	Limiter       string `json:"limiter"`
	LimiterReason string `json:"limiter_reason"`

	Recommendations []Recommendation `json:"recommendations"`
	Risks           []string         `json:"risks,omitempty"`

	// SuggestedTarget is offered only when the verdict is unrealistic, and is
	// a suggestion — the target stays the user's.
	SuggestedTarget string `json:"suggested_target,omitempty"`
}

type Recommendation struct {
	Discipline string `json:"discipline,omitempty"`
	Action     string `json:"action"`
	Why        string `json:"why"`
	Impact     string `json:"impact"` // high | medium | low
}

// BuildReadinessBrief assembles everything the model needs. No judgment here —
// this is pure assembly of computed values.
func BuildReadinessBrief(
	user User, ev EventReadiness, targets []Target,
	fitness, trend map[string]float64, weeklyMinutes map[string]int,
	compliance []Compliance, goals []Goal, metrics []DailyMetric,
	weeklyHours float64,
) ReadinessBrief {

	var b ReadinessBrief
	b.Athlete.Name = user.Name
	b.Athlete.WeeklyHours = weeklyHours
	b.Athlete.HomeAltFt = int(MetresToFeet(float64(user.HomeAltitudeM)))

	b.Event.Name = ev.Event.Name
	b.Event.Kind = ev.Event.Kind
	b.Event.Date = ev.Event.Date
	b.Event.DaysOut = ev.DaysOut
	b.Event.Priority = ev.Event.Priority
	b.Event.AltitudeFt = int(MetresToFeet(float64(ev.Event.AltitudeM)))
	b.Event.ArriveDays = ev.Event.ArriveDaysBefore
	for _, se := range ev.Event.SubEvents {
		b.Event.Legs = append(b.Event.Legs, struct {
			Discipline string  `json:"discipline"`
			Distance   string  `json:"distance"`
			ElevGainFt float64 `json:"elevation_gain_ft,omitempty"`
		}{se.Discipline, FormatDistance(se.DistanceM, se.Discipline),
			math.Round(MetresToFeet(se.ElevGainM))})
	}

	addTarget := func(disc string, r Readiness) {
		if r.TargetTimeS == 0 && r.PredictedTimeS == 0 {
			return
		}
		b.Targets = append(b.Targets, struct {
			Discipline string  `json:"discipline"`
			Target     string  `json:"target_time"`
			Predicted  string  `json:"predicted_time"`
			Range      string  `json:"prediction_range"`
			DeltaPct   float64 `json:"delta_pct"`
		}{
			disc, FormatDuration(r.TargetTimeS), FormatDuration(r.PredictedTimeS),
			fmt.Sprintf("%s–%s", FormatDuration(r.CILowS), FormatDuration(r.CIHighS)),
			r.DeltaPct,
		})
	}
	addTarget("overall", ev.Overall)
	for _, d := range ev.Disciplines {
		addTarget(d.Discipline, d)
	}

	for _, d := range ev.Disciplines {
		b.Disciplines = append(b.Disciplines, struct {
			Discipline    string  `json:"discipline"`
			Readiness     int     `json:"readiness"`
			FitnessRatio  float64 `json:"fitness_ratio"`
			Specificity   float64 `json:"specificity"`
			Trajectory    float64 `json:"trajectory"`
			WeeklyMinutes int     `json:"weekly_minutes_last_8wk"`
			TrendPerWeek  float64 `json:"fitness_trend_per_week"`
			Limiter       string  `json:"limiter,omitempty"`
		}{
			d.Discipline, d.Score,
			d.Components["fitness_ratio"], d.Components["specificity"],
			d.Components["trajectory"], weeklyMinutes[d.Discipline],
			round2(trend[d.Discipline] * 7), d.Limiter,
		})
	}

	for _, l := range ev.Lifts {
		lb := func(kg float64) string {
			if kg <= 0 {
				return "not tested"
			}
			return fmt.Sprintf("%.0f lb", KgToPounds(kg))
		}
		b.GoalLifts = append(b.GoalLifts, LiftBrief{Lift: l.Lift, Goal: lb(l.GoalKg),
			Current: lb(l.CurrentKg), Tested: l.Tested, Expected: lb(l.ProjectedKg)})
	}

	b.Compliance = compliance
	b.AltitudeNote = ev.AltitudeNote
	b.DeterministicScore = ev.Overall.Score
	b.BiggestLever = ev.BiggestLever

	for _, g := range goals {
		if !g.Active {
			continue
		}
		if g.EventID != nil && *g.EventID != ev.Event.ID && g.TargetDate != ev.Event.Date {
			continue
		}
		progress := ""
		if g.TargetValue != 0 {
			progress = fmt.Sprintf("%.4g → %.4g %s (currently %.4g)",
				g.CurrentValue, g.TargetValue, g.Unit, g.CurrentValue)
		}
		b.Goals = append(b.Goals, struct {
			Name        string `json:"name"`
			Priority    string `json:"priority"`
			Description string `json:"description,omitempty"`
			Progress    string `json:"progress,omitempty"`
		}{g.Name, g.Priority, g.Description, progress})
	}

	// Recovery over the trailing week, against a 60-day baseline.
	rec := recoveryFrom(metrics)
	b.Recovery.HRV7d, b.Recovery.HRVBaseline = int(rec.HRV7d), int(rec.HRVBaseline)
	b.Recovery.Sleep7d = rec.Sleep7d
	if len(ev.Overall.Components) > 0 {
		b.Recovery.ProjectedTSB = ev.Overall.Components["freshness"]
	}

	return b
}

// StubReadinessAssessment stands in for the model.
//
// The reasoning below is deliberately concrete rather than generic: a vague
// stub hides UI and prompt problems that a specific one exposes. A real
// provider replaces this function body and nothing else.
func StubReadinessAssessment(b ReadinessBrief, eventID int, now time.Time) ReadinessAssessment {
	// No provider, no model, no cost: nothing was called. Reporting a model
	// name and a plausible price here made stubbed runs indistinguishable
	// from billed ones in any cost total.
	a := ReadinessAssessment{
		EventID: eventID, GeneratedAt: now.Format(time.RFC3339),
		Provider: "none", Model: "deterministic",
		CostUSD: 0, Stubbed: true,
	}

	// Overall delta drives the target verdict — this is the judgment the
	// deterministic score does not make.
	overallDelta := 0.0
	for _, t := range b.Targets {
		if t.Discipline == "overall" {
			overallDelta = t.DeltaPct
		}
	}

	// Weeks of training left, and whether the trend closes the gap in time.
	weeksLeft := float64(b.Event.DaysOut) / 7
	switch {
	case overallDelta <= -2:
		a.TargetVerdict = "conservative"
	case overallDelta < 4:
		a.TargetVerdict = "realistic"
	case overallDelta < 12:
		a.TargetVerdict = "ambitious"
	default:
		a.TargetVerdict = "unrealistic"
	}
	// A long runway makes a large gap far less alarming.
	if a.TargetVerdict == "unrealistic" && weeksLeft > 20 {
		a.TargetVerdict = "ambitious"
	}

	switch {
	case weeksLeft < 4:
		a.Confidence = "high"
	case weeksLeft < 16:
		a.Confidence = "medium"
	default:
		a.Confidence = "low"
	}

	// Diagnose the limiter from trajectory and compliance rather than from
	// time share alone — a discipline that is behind *and* flat is the real
	// problem, even if it is a small share of finish time.
	worst, worstScore := "", 999.0
	for _, d := range b.Disciplines {
		penalty := float64(d.Readiness)
		if d.TrendPerWeek <= 0 {
			penalty -= 15 // behind and not improving
		}
		if d.Specificity < 0.4 {
			penalty -= 10
		}
		if penalty < worstScore {
			worst, worstScore = d.Discipline, penalty
		}
	}
	a.Limiter = worst
	if a.Limiter == "" {
		a.Limiter = b.BiggestLever
	}
	// Events without per-discipline legs — a hunt, a strength target — still
	// have a limiting discipline; it just is not derivable from legs.
	if a.Limiter == "" {
		a.Limiter = impliedDiscipline(b.Event.Kind)
	}

	for _, d := range b.Disciplines {
		if d.Discipline != a.Limiter {
			continue
		}
		switch {
		case d.TrendPerWeek <= 0:
			a.LimiterReason = fmt.Sprintf(
				"%s readiness is %d%% and fitness is flat or falling (%.1f/week). "+
					"At %d minutes a week over the last two months it is not getting the stimulus to move.",
				d.Discipline, d.Readiness, d.TrendPerWeek, d.WeeklyMinutes)
		case d.Specificity < 0.4:
			a.LimiterReason = fmt.Sprintf(
				"%s fitness is climbing, but at %d minutes a week the frequency is too low "+
					"for the specific adaptations this event needs.",
				d.Discipline, d.WeeklyMinutes)
		default:
			a.LimiterReason = fmt.Sprintf(
				"%s is the weakest link at %d%% readiness, though it is trending up "+
					"at %.1f/week.", d.Discipline, d.Readiness, d.TrendPerWeek)
		}
	}

	if a.LimiterReason == "" && a.Limiter != "" {
		a.LimiterReason = fmt.Sprintf(
			"%s is the discipline this event depends on most.", a.Limiter)
	}

	// Compliance changes the diagnosis: a plan not followed is a different
	// problem from a plan that is not working.
	// Only weeks that actually had a plan tell us anything about adherence.
	missedKey, weeks := 0, 0
	avgCompliance := 0.0
	// Whether the plan is too big is judged without sessions skipped for want
	// of motivation.
	fit, fitWeeks := 0.0, 0
	for _, c := range b.Compliance {
		if c.Planned == 0 {
			continue
		}
		weeks++
		avgCompliance += c.CompliancePct
		missedKey += c.KeySessions - c.KeySessionsHit
		if pct, _, ok := c.Fit(); ok {
			fit += pct
			fitWeeks++
		}
	}
	haveCompliance := weeks >= 2
	if weeks > 0 {
		avgCompliance /= float64(weeks)
	}

	a.Headline = buildHeadline(a.TargetVerdict, b, overallDelta, weeksLeft)
	if !haveCompliance {
		avgCompliance = 0 // not enough history to say anything
	}
	a.Assessment = buildAssessment(a, b, overallDelta, weeksLeft, avgCompliance, missedKey)

	// Recommendations, ordered by expected impact.
	if a.Limiter != "" {
		for _, d := range b.Disciplines {
			if d.Discipline == a.Limiter {
				a.Recommendations = append(a.Recommendations, Recommendation{
					Discipline: a.Limiter, Impact: "high",
					Action: fmt.Sprintf("Add one %s session a week, easy, prioritising frequency over duration.", a.Limiter),
					Why: fmt.Sprintf(
						"At %d min/week %s is the constraint. A third session moves it faster than lengthening the existing two.",
						d.WeeklyMinutes, a.Limiter),
				})
			}
		}
	}
	if missedKey > 0 {
		a.Recommendations = append(a.Recommendations, Recommendation{
			Impact: "high",
			Action: "Protect the key sessions ahead of everything else.",
			Why: fmt.Sprintf(
				"%d key session(s) missed in the last %d weeks. Those carry the block's primary stimulus — "+
					"missing them costs more than missing several easy sessions.", missedKey, weeks),
		})
	}
	if haveCompliance && avgCompliance < 70 && fitWeeks > 0 && fit/float64(fitWeeks) < 70 {
		a.Recommendations = append(a.Recommendations, Recommendation{
			Impact: "medium",
			Action: "Plan fewer sessions per week.",
			Why: fmt.Sprintf(
				"Averaging %.0f%% compliance suggests the plan is asking for more than the schedule allows. "+
					"A smaller plan that gets done beats a larger one that does not.", avgCompliance),
		})
	}
	if b.Event.AltitudeFt-b.Athlete.HomeAltFt > 3000 && b.Event.ArriveDays < 6 {
		a.Recommendations = append(a.Recommendations, Recommendation{
			Impact: "medium",
			Action: fmt.Sprintf("Arrive at least 6 days early, not %d.", b.Event.ArriveDays),
			Why: fmt.Sprintf(
				"The event sits %d ft above where you live. Six days recovers roughly half the decrement; "+
					"arriving the day before recovers almost none.",
				b.Event.AltitudeFt-b.Athlete.HomeAltFt),
		})
	}

	// Risks worth naming.
	if b.Recovery.HRVBaseline > 0 && b.Recovery.HRV7d < b.Recovery.HRVBaseline-5 {
		a.Risks = append(a.Risks, fmt.Sprintf(
			"HRV is %d ms against a %d ms baseline — worth watching before adding load.",
			b.Recovery.HRV7d, b.Recovery.HRVBaseline))
	}
	if b.Recovery.Sleep7d > 0 && b.Recovery.Sleep7d < 6.5 {
		a.Risks = append(a.Risks, fmt.Sprintf(
			"Averaging %.1f h sleep. Below about 7 h, added training tends to cost more than it builds.",
			b.Recovery.Sleep7d))
	}
	if a.TargetVerdict == "unrealistic" {
		for _, t := range b.Targets {
			if t.Discipline == "overall" {
				a.SuggestedTarget = t.Predicted
			}
		}
	}

	return a
}

// impliedDiscipline names what an event trains when it has no explicit legs.
func impliedDiscipline(kind string) string {
	switch kind {
	case "hunt":
		return "ruck"
	case "strength":
		return "strength"
	case "run":
		return "run"
	}
	return ""
}

func buildHeadline(verdict string, b ReadinessBrief, delta, weeksLeft float64) string {
	switch verdict {
	case "conservative":
		return fmt.Sprintf("Ahead of your %s target with %.0f weeks to go — there may be room to aim higher.",
			b.Event.Name, weeksLeft)
	case "realistic":
		return fmt.Sprintf("On track for your target at %s, %.0f weeks out.", b.Event.Name, weeksLeft)
	case "ambitious":
		return fmt.Sprintf("The target is reachable but ambitious — currently %.0f%% off with %.0f weeks left.",
			delta, weeksLeft)
	default:
		return fmt.Sprintf("The current target looks out of reach: %.0f%% off with only %.0f weeks remaining.",
			delta, weeksLeft)
	}
}

func buildAssessment(a ReadinessAssessment, b ReadinessBrief, delta, weeksLeft, avgCompliance float64, missedKey int) string {
	s := ""
	if len(b.Targets) > 0 {
		for _, t := range b.Targets {
			if t.Discipline == "overall" {
				s += fmt.Sprintf(
					"Current form predicts %s against a target of %s (range %s). ",
					t.Predicted, t.Target, t.Range)
			}
		}
	}
	if a.LimiterReason != "" {
		s += a.LimiterReason + " "
	}
	if avgCompliance > 0 {
		switch {
		case avgCompliance >= 85 && delta > 4:
			s += fmt.Sprintf(
				"Compliance is good at %.0f%%, so the gap is a fitness problem rather than an adherence one — "+
					"the plan needs to change, not just be followed more closely. ", avgCompliance)
		case avgCompliance < 70:
			s += fmt.Sprintf(
				"Compliance is %.0f%%, so the gap is at least partly about sessions not happening. "+
					"Worth fixing that before adding more. ", avgCompliance)
		default:
			s += fmt.Sprintf("Compliance is %.0f%%. ", avgCompliance)
		}
	}
	if weeksLeft > 16 {
		s += "There is enough runway that the trend matters far more than today's number."
	} else if weeksLeft < 6 {
		s += "This close in, fitness is largely set — the remaining gains come from freshness and execution."
	}
	return s
}

// ValidateAssessment checks model output before it is stored. The model may
// judge; it may not invent disciplines or contradict the arithmetic.
func ValidateAssessment(a *ReadinessAssessment, b ReadinessBrief) []string {
	var problems []string

	valid := map[string]bool{}
	for _, d := range b.Disciplines {
		valid[d.Discipline] = true
	}
	if a.Limiter != "" && len(valid) > 0 && !valid[a.Limiter] {
		problems = append(problems, fmt.Sprintf(
			"limiter %q is not a discipline of this event", a.Limiter))
		a.Limiter = b.BiggestLever
	}
	for i := range a.Recommendations {
		d := a.Recommendations[i].Discipline
		if d != "" && len(valid) > 0 && !valid[d] {
			problems = append(problems, fmt.Sprintf(
				"recommendation references unknown discipline %q", d))
			a.Recommendations[i].Discipline = ""
		}
	}
	switch a.TargetVerdict {
	case "realistic", "ambitious", "conservative", "unrealistic":
	default:
		problems = append(problems, fmt.Sprintf("unknown target verdict %q", a.TargetVerdict))
		a.TargetVerdict = "realistic"
	}
	if a.Headline == "" {
		problems = append(problems, "no headline")
	}
	return problems
}

// WeeklyMinutesByDiscipline summarises where training time actually went.
func WeeklyMinutesByDiscipline(acts []Activity, since time.Time) map[string]int {
	total := map[string]int{}
	weeks := math.Max(1, time.Since(since).Hours()/(24*7))
	for _, a := range acts {
		if a.StartTime.Before(since) {
			continue
		}
		total[a.Sport] += a.DurationS / 60
	}
	out := map[string]int{}
	for k, v := range total {
		out[k] = int(float64(v) / weeks)
	}
	return out
}

// SortCompliance orders weeks oldest-first, which is how a trend reads.
func SortCompliance(cs []Compliance) {
	sort.Slice(cs, func(i, j int) bool { return cs[i].WeekStart < cs[j].WeekStart })
}
