package internal

import (
	"fmt"
	"math"
	"sort"
	"sync"
	"time"
)

// Weekly plan revision.
//
// The plan is written all the way to the event up front, which makes it
// visible and commitable. The cost of that is drift: week twelve was written
// assuming weeks one through eleven went as planned, and they rarely do.
//
// So each weekly assessment asks whether the remaining weeks should change,
// and the default answer is no. A plan revised every Sunday is not a plan —
// the athlete stops believing any of it, which is worse than a slightly stale
// programme. The prompt says so and the validation below enforces the parts
// that are not matters of judgment.

// PlanRevision is what the model returns.
type PlanRevision struct {
	NeedsRevision  bool           `json:"needs_revision"`
	Reason         string         `json:"reason"`
	Severity       string         `json:"severity"` // none | minor | significant | major
	Revisions      []WeekRevision `json:"revisions,omitempty"`
	TargetAdvice   string         `json:"target_advice,omitempty"`
	AthleteMessage string         `json:"athlete_message"`

	Provider string  `json:"provider,omitempty"`
	Model    string  `json:"model,omitempty"`
	CostUSD  float64 `json:"cost_usd,omitempty"`
	Stubbed  bool    `json:"stubbed"`

	// Applied records what actually happened after validation, which is not
	// always what was asked for.
	Applied     int      `json:"weeks_applied"`
	Regenerated int      `json:"weeks_regenerated"`
	Rejected    []string `json:"rejected,omitempty"`
	GeneratedAt string   `json:"generated_at,omitempty"`
	// Pending counts week changes held for approval rather than applied.
	Pending int `json:"weeks_pending,omitempty"`
	// PendingApproval is the active block's proposal awaiting a decision,
	// attached when the revision is read. Not stored on the revision.
	PendingApproval *PlanRevision `json:"pending_approval,omitempty"`
}

// WeekRevision is one week's change.
type WeekRevision struct {
	WeekStart  string   `json:"week_start"`
	Hours      *float64 `json:"hours,omitempty"`
	Recovery   *bool    `json:"recovery,omitempty"`
	Focus      string   `json:"focus,omitempty"`
	Why        string   `json:"why"`
	Regenerate bool     `json:"regenerate"`
}

// RevisionBrief is what the model sees.
type RevisionBrief struct {
	Event          map[string]any   `json:"event,omitempty"`
	WeeksToEvent   int              `json:"weeks_to_event,omitempty"`
	Assessment     map[string]any   `json:"latest_assessment,omitempty"`
	Compliance     []map[string]any `json:"recent_weeks"`
	Recovery       map[string]any   `json:"recovery,omitempty"`
	DisciplineGaps []map[string]any `json:"discipline_status,omitempty"`
	CurrentWeek    string           `json:"current_week"`
	RemainingWeeks []map[string]any `json:"remaining_weeks"`
	// What the athlete has actually been doing, planned or not. Compliance
	// says whether the plan was followed; this says whether they trained.
	// Without it, a month of unmatched training looked like a month off.
	VolumeTrend []map[string]any `json:"volume_trend,omitempty"`
	// RecentHours is the average weekly hours over the last four complete
	// weeks in the disciplines this plan trains. Revisions cannot cut a
	// non-recovery week much below it.
	RecentHours float64 `json:"recent_weekly_hours_in_plan_disciplines,omitempty"`
	// PostRace says the recent weeks follow a race, so their low volume and
	// missed sessions are its rest, not what the athlete can do.
	PostRace string `json:"post_race,omitempty"`
	// Preferences are the athlete's standing instructions; revisions honour
	// them rather than recommending what they have ruled out.
	Preferences  *PlanPreferences   `json:"athlete_preferences,omitempty"`
	Availability []WeekAvailability `json:"weekly_availability,omitempty"`
	// BlockIntent is what the athlete wants this block to do, in their
	// words, so a revision keeps serving it.
	BlockIntent string `json:"block_intent,omitempty"`
	// PastEventReviews are how their latest events went (event_review.go).
	PastEventReviews []map[string]any `json:"past_event_reviews,omitempty"`
	// Priorities and SeasonOutline are the goal timeline, as in the week and
	// the assessment: what leads now, and what leads later.
	Priorities    *WeekFocus      `json:"priorities,omitempty"`
	SeasonOutline []OutlineWindow `json:"season_outline,omitempty"`
	Note          string          `json:"note,omitempty"`
}

// ValidateRevision enforces what is not a matter of judgment.
//
// The model is editing a live plan, so the checks here are stricter than
// elsewhere: a rejected revision leaves the week as written, which is always a
// safe outcome. Rejections are returned rather than silently dropped, because
// a model repeatedly asking to do something it is not allowed to do is a
// signal worth seeing.
func ValidateRevision(rev *PlanRevision, block *TrainingBlock, currentWeek string,
	ev *Event) []string {

	var rejected []string
	if rev == nil || block == nil {
		return nil
	}

	// Index the plan's weeks by date.
	byWeek := map[string]*BlockWeek{}
	for i := range block.Weeks {
		byWeek[block.Weeks[i].WeekStart] = &block.Weeks[i]
	}

	// Taper weeks are off limits. Their length and shape come from the event,
	// not from how training has gone, and cutting the taper to recover lost
	// fitness is the most common way to arrive at a race tired.
	taperCount := 0
	for _, w := range block.Weeks {
		if w.Phase == PhaseTaper {
			taperCount++
		}
	}

	var kept []WeekRevision
	for _, r := range rev.Revisions {
		w, ok := byWeek[r.WeekStart]
		if !ok {
			rejected = append(rejected, fmt.Sprintf(
				"%s: not a week in this plan", r.WeekStart))
			continue
		}
		// The current week is being lived. Changing it retroactively is
		// disorienting and achieves nothing.
		if r.WeekStart <= currentWeek {
			rejected = append(rejected, fmt.Sprintf(
				"%s: already started or past", r.WeekStart))
			continue
		}
		if w.Phase == PhaseTaper {
			rejected = append(rejected, fmt.Sprintf(
				"%s: taper weeks are fixed by the event", r.WeekStart))
			continue
		}
		if w.Phase == PhaseRecovery {
			rejected = append(rejected, fmt.Sprintf(
				"%s: the easy week after a race is fixed by the race", r.WeekStart))
			continue
		}
		// A week whose sessions are already done is history.
		if w.Generated && r.WeekStart < currentWeek {
			rejected = append(rejected, fmt.Sprintf(
				"%s: already completed", r.WeekStart))
			continue
		}

		// Bound the volume change. Beyond the ramp either direction the model
		// is redesigning rather than adjusting, and it was asked to adjust.
		if r.Hours != nil {
			old := w.Hours
			want := *r.Hours
			if want < 0 {
				rejected = append(rejected, fmt.Sprintf(
					"%s: negative hours", r.WeekStart))
				continue
			}
			if old > 0 {
				maxUp := old * (1 + MaxWeeklyRampPct/100)
				// Nor above the ramp from the weeks before it. Bounding a
				// raise only against the week's own old hours let a +8%
				// nudge turn a 15% step from the previous week into a 24%
				// one. A week already steeper than the ramp is not raised.
				if w.Phase != PhaseTaper && !w.Recovery {
					if c := rampCeiling(block.Weeks, w.Index); c > 0 {
						maxUp = math.Min(maxUp, math.Max(old, c))
					}
				}
				// Down is allowed further than up: backing off is always
				// safe, and an athlete who cannot complete the plan needs a
				// real reduction, not a 8% trim.
				//
				// Half of the week as designed, not only half of what it
				// holds now. Against current hours alone the floor moved
				// down with every revision, and successive weekly cuts —
				// each within bounds — compounded to a third of the design.
				minDown := math.Max(old, w.DesignedHours) * maxRevisionCut
				if want > maxUp {
					// Rounded down to the tenth, but never below the week's
					// current hours: holding a raise must not become a cut.
					clamped := math.Max(old, math.Floor(maxUp*10)/10)
					// Reported only when the clamp changes what is shown:
					// "6.2h clamped to 6.2h" read as a bug.
					if round1(want) != clamped {
						rejected = append(rejected, fmt.Sprintf(
							"%s: %.1fh exceeds the ramp, held at %.1fh",
							r.WeekStart, want, clamped))
					}
					r.Hours = &clamped
				} else if want < minDown {
					clamped := round1(minDown)
					rejected = append(rejected, fmt.Sprintf(
						"%s: %.1fh more than halves the week, clamped to %.1fh",
						r.WeekStart, want, clamped))
					r.Hours = &clamped
				}
			}
		}
		kept = append(kept, r)
	}
	rev.Revisions = kept

	// A model that returns revisions while saying none are needed is
	// contradicting itself; trust the revisions, since that is the specific
	// claim rather than the summary one.
	if len(kept) > 0 && !rev.NeedsRevision {
		rev.NeedsRevision = true
	}
	if len(kept) == 0 && rev.NeedsRevision && rev.Severity != "major" {
		// Everything was rejected, so nothing is actually changing.
		rev.NeedsRevision = false
		rev.Severity = "none"
	}
	return rejected
}

// autoApplyHoursPct is how far a revision may move a week's hours on a block
// whose peak the athlete set before it needs their approval.
const autoApplyHoursPct = 10.0

// SplitForApproval takes out of a revision the changes that need the
// athlete's approval, and returns them.
//
// Only for blocks whose peak the athlete chose. A revision is a model reading
// last week's numbers; a peak typed in by the athlete is a decision. The
// revision used to apply over it automatically — so an assessment written
// for an old, smaller plan ("do not write a 5+ hour week") could cut a
// deliberate 12-hour build in half the following Sunday. Small adjustments
// — focus, emphasis, hours within ±10% — still apply; anything larger, or
// turning a training week into a recovery week, waits for a yes.
func SplitForApproval(rev *PlanRevision, block *TrainingBlock) []WeekRevision {
	if rev == nil || block == nil || !block.PeakSetByAthlete {
		return nil
	}
	byWeek := map[string]BlockWeek{}
	for _, w := range block.Weeks {
		byWeek[w.WeekStart] = w
	}
	var auto, held []WeekRevision
	for _, r := range rev.Revisions {
		w := byWeek[r.WeekStart]
		big := false
		if r.Hours != nil && w.Hours > 0 &&
			math.Abs(*r.Hours-w.Hours)/w.Hours*100 > autoApplyHoursPct {
			big = true
		}
		if r.Recovery != nil && *r.Recovery && !w.Recovery {
			big = true
		}
		if big {
			held = append(held, r)
		} else {
			auto = append(auto, r)
		}
	}
	rev.Revisions = auto
	return held
}

// rampCeiling is the most week `index` (1-based) may hold without ramping
// past MaxWeeklyRampPct over the biggest non-recovery training week of the
// four before it — the same baseline the block validator uses. Zero when
// there is no such week.
func rampCeiling(weeks []BlockWeek, index int) float64 {
	best := 0.0
	for _, w := range weeks {
		if w.Index >= index || w.Index < index-4 || w.Recovery || w.Phase == PhaseTaper {
			continue
		}
		best = math.Max(best, w.Hours)
	}
	if best == 0 {
		return 0
	}
	return best * (1 + MaxWeeklyRampPct/100)
}

// maxRevisionCut is the lowest share of a week's designed hours a revision
// may leave it at.
const maxRevisionCut = 0.5

// recentVolumeFloorShare is how far below the athlete's actual recent volume
// a revision may set a non-recovery week.
const recentVolumeFloorShare = 0.9

// FloorRevisionToRecentVolume stops a revision cutting a week below what the
// athlete is actually doing.
//
// The failure it prevents: weeks of training that did not match the plan
// read as 0% compliance, the revision concluded the plan was too big, and cut
// it — to below the volume the athlete was doing anyway, unplanned. A plan
// smaller than reality does not help anyone complete it; it just stops
// describing their training. Cuts are still allowed down to this floor, and
// recovery and taper weeks are exempt, since being below normal volume is
// what they are for.
//
// recentHours is the athlete's average weekly hours in the disciplines the
// plan trains. Zero disables the floor — no data is not a reason to clamp.
func FloorRevisionToRecentVolume(rev *PlanRevision, block *TrainingBlock,
	recentHours float64) []string {

	if rev == nil || block == nil || recentHours <= 0 {
		return nil
	}
	byWeek := map[string]BlockWeek{}
	for _, w := range block.Weeks {
		byWeek[w.WeekStart] = w
	}
	floor := round1(recentHours * recentVolumeFloorShare)

	var notes []string
	for i := range rev.Revisions {
		r := &rev.Revisions[i]
		w, ok := byWeek[r.WeekStart]
		if !ok || r.Hours == nil || w.Phase == PhaseTaper {
			continue
		}
		recovery := w.Recovery
		if r.Recovery != nil {
			recovery = *r.Recovery
		}
		want := *r.Hours
		if recovery || want >= w.Hours || want >= floor {
			continue
		}
		// Never raise a week through this path: it only stops a cut. A week
		// already below the floor stays where it is.
		clamped := math.Min(w.Hours, floor)
		notes = append(notes, fmt.Sprintf(
			"%s: %.1fh is below the %.1fh/week the athlete is actually doing, held at %.1fh",
			r.WeekStart, want, recentHours, clamped))
		r.Hours = &clamped
	}
	return notes
}

// ApplyRevision writes accepted changes into the block.
//
// Returns the weeks whose sessions need regenerating, which the caller does
// afterwards — regeneration is model calls, and this function should stay
// cheap and testable.
func ApplyRevision(block *TrainingBlock, rev *PlanRevision) []string {
	if block == nil || rev == nil {
		return nil
	}
	byWeek := map[string]*BlockWeek{}
	for i := range block.Weeks {
		// Record the design before the first revision changes it, so every
		// later revision is bounded against where the week started.
		if block.Weeks[i].DesignedHours == 0 {
			block.Weeks[i].DesignedHours = block.Weeks[i].Hours
		}
		byWeek[block.Weeks[i].WeekStart] = &block.Weeks[i]
	}

	var regen []string
	for i := range rev.Revisions {
		r := &rev.Revisions[i]
		w, ok := byWeek[r.WeekStart]
		if !ok {
			continue
		}
		changed := false
		if r.Hours != nil && round1(*r.Hours) != w.Hours {
			w.Hours = round1(*r.Hours)
			// Round the echo too: this record is what the UI renders, and
			// "7.6000000000000005h" reads as a bug even though it is not.
			rounded := w.Hours
			r.Hours = &rounded
			changed = true
		}
		if r.Recovery != nil && *r.Recovery != w.Recovery {
			w.Recovery = *r.Recovery
			changed = true
		}
		if r.Focus != "" && r.Focus != w.Focus {
			w.Focus = r.Focus
			changed = true
		}
		if r.Why != "" {
			w.Note = r.Why
		}
		// Regenerate when asked, or when the volume moved enough that the
		// existing sessions no longer add up to the week.
		if r.Regenerate || changed {
			regen = append(regen, r.WeekStart)
			w.Generated = false
		}
		rev.Applied++
	}

	// Peak hours may have moved.
	peak := 0.0
	for _, w := range block.Weeks {
		if w.Hours > peak {
			peak = w.Hours
		}
	}
	block.PeakHours = peak
	return regen
}

// BuildRevisionBrief assembles the inputs for a revision decision.
func BuildRevisionBrief(block TrainingBlock, ev *Event, assessment *ReadinessAssessment,
	compliance []Compliance, brief ReadinessBrief, currentWeek string,
	avail []WeekAvailability, now time.Time) RevisionBrief {

	var rb RevisionBrief
	rb.CurrentWeek = currentWeek
	rb.BlockIntent = block.Intent

	if ev != nil {
		weeks := 0
		if d, err := time.Parse("2006-01-02", ev.Date); err == nil {
			weeks = int(d.Sub(now).Hours() / 24 / 7)
		}
		rb.Event = map[string]any{
			"name": ev.Name, "kind": ev.Kind, "date": ev.Date,
			"priority": ev.Priority,
		}
		rb.WeeksToEvent = weeks
	}

	// The assessment that just ran — its verdict is the main input to whether
	// the plan should change.
	if assessment != nil {
		rb.Assessment = map[string]any{
			"verdict":        assessment.TargetVerdict,
			"confidence":     assessment.Confidence,
			"headline":       assessment.Headline,
			"assessment":     assessment.Assessment,
			"limiter":        assessment.Limiter,
			"limiter_reason": assessment.LimiterReason,
		}
		var recs []map[string]any
		for _, r := range assessment.Recommendations {
			recs = append(recs, map[string]any{
				"discipline": r.Discipline, "action": r.Action,
				"why": r.Why, "impact": r.Impact,
			})
		}
		if len(recs) > 0 {
			rb.Assessment["recommendations"] = recs
		}
	}

	for _, c := range compliance {
		rb.Compliance = append(rb.Compliance, complianceFacts(c))
	}

	for _, d := range brief.Disciplines {
		rb.DisciplineGaps = append(rb.DisciplineGaps, map[string]any{
			"discipline":     d.Discipline,
			"readiness":      d.Readiness,
			"fitness_ratio":  d.FitnessRatio,
			"trend_per_week": d.TrendPerWeek,
			"weekly_minutes": d.WeeklyMinutes,
		})
	}
	// Recovery markers: the one input that can override everything else.
	// Deteriorating HRV means back off regardless of what the plan says.
	rb.Recovery = map[string]any{
		"hrv_7d_avg":             brief.Recovery.HRV7d,
		"hrv_baseline":           brief.Recovery.HRVBaseline,
		"sleep_7d_avg_h":         brief.Recovery.Sleep7d,
		"projected_race_day_tsb": brief.Recovery.ProjectedTSB,
	}

	// Only weeks still ahead. The past is not revisable and including it
	// invites the model to try.
	for _, w := range block.Weeks {
		if w.WeekStart <= currentWeek {
			continue
		}
		m := map[string]any{
			"week_start": w.WeekStart, "index": w.Index,
			"phase": string(w.Phase), "hours": w.Hours,
			"recovery": w.Recovery, "focus": w.Focus,
			"sessions_written": w.Generated,
		}
		if w.Toward != "" {
			m["toward"] = w.Toward
		}
		if w.Phase == PhaseTaper {
			m["fixed"] = "taper — not revisable"
		}
		if w.Phase == PhaseRecovery {
			m["fixed"] = "recovering from a race — not revisable"
		}
		rb.RemainingWeeks = append(rb.RemainingWeeks, m)
	}

	rb.Availability = avail
	rb.Note = "Only weeks after " + currentWeek + " can be changed. " +
		"Taper weeks, and the easy week after a race, are fixed by the event."
	return rb
}

// revisionVolumeWeeks is how many weeks of volume trend a revision sees.
const revisionVolumeWeeks = 6

// RecentDisciplineHours is the average weekly hours over the complete weeks
// before weekStart, counting only the given disciplines (every sport when
// none are given).
//
// Restricted to the plan's disciplines because walking is not triathlon
// training: counting an afternoon stroll toward "what they are actually
// doing" would floor a swim/bike/run plan at hours the athlete never swam,
// rode or ran.
func RecentDisciplineHours(acts []Activity, disciplines []string,
	weekStart time.Time, weeks int) float64 {

	if weeks <= 0 {
		return 0
	}
	want := map[string]bool{}
	for _, d := range disciplines {
		want[d] = true
	}
	from := weekStart.AddDate(0, 0, -7*weeks).Format("2006-01-02")
	to := weekStart.Format("2006-01-02")
	mins := 0
	for _, a := range acts {
		d := LocalDate(a.StartTime)
		if d < from || d >= to || a.Sport == sportWalk {
			continue
		}
		if len(want) > 0 && !want[a.Sport] {
			continue
		}
		mins += a.DurationS / 60
	}
	return round1(float64(mins) / 60 / float64(weeks))
}

// otherSportCredit is how much of an hour of non-plan training — hiking,
// rucking, hunting — counts toward a triathlete's starting volume. Half: it
// builds the aerobic base and the tendons a build ramps from, but it is not
// swimming, riding or running.
const otherSportCredit = 0.5

// TrainingBaselineHours is the weekly volume a new block should build from:
// the plan's own disciplines in full, everything else at half credit,
// averaged over the four complete weeks before weekStart.
//
// Walks do not count at all; they came in as hikes when this was written.
//
// Counting walking in full started a 70.3 block from ten hours of "training"
// that was four hours of swim, bike and run. Counting it not at all started
// one from two hours for someone hiking eight a week, throwing away the base
// they actually have. Neither is right; this is between them, and the brief
// still tells the model the split.
func TrainingBaselineHours(acts []Activity, disciplines []string,
	weekStart time.Time, weeks int) float64 {

	if weeks <= 0 {
		return 0
	}
	inPlan := map[string]bool{}
	for _, d := range disciplines {
		inPlan[d] = true
	}
	from := weekStart.AddDate(0, 0, -7*weeks).Format("2006-01-02")
	to := weekStart.Format("2006-01-02")
	mins := 0.0
	for _, a := range acts {
		d := LocalDate(a.StartTime)
		if d < from || d >= to || a.Sport == sportWalk {
			continue
		}
		m := float64(a.DurationS / 60)
		if len(inPlan) > 0 && !inPlan[a.Sport] {
			m *= otherSportCredit
		}
		mins += m
	}
	return round1(mins / 60 / float64(weeks))
}

const (
	// postRaceWindowWeeks is how long after a race the four weeks before a
	// date still hold its taper, the race and the rest after it.
	postRaceWindowWeeks = 6
	// preTaperWeeks are the weeks before a taper that describe the athlete's
	// training; the best preTaperBest of them count, so a week lost to
	// travel or a hunt does not set the level.
	preTaperWeeks = 6
	preTaperBest  = 4
)

// RecentRace is the latest A or B race whose week began no more than
// postRaceWindowWeeks before weekStart, and not after it.
func RecentRace(events []Event, weekStart time.Time) *Event {
	var out *Event
	for i := range events {
		e := events[i]
		if e.Priority != "A" && e.Priority != "B" {
			continue
		}
		if e.Kind == "hunt" || e.Kind == "strength" {
			continue // no taper behind it worth reading through
		}
		d, err := time.Parse("2006-01-02", e.Date)
		if err != nil {
			continue
		}
		rw, _ := WeekBounds(d)
		if rw.After(weekStart) || !rw.Add(7*postRaceWindowWeeks*24*time.Hour).After(weekStart) {
			continue
		}
		if out == nil || e.Date > out.Date {
			out = &e
		}
	}
	return out
}

// PreRaceHours is the weekly volume before ev's taper began: the best
// preTaperBest of the preTaperWeeks before it. weekly gives the hours of the
// week starting on its argument.
func PreRaceHours(ev Event, weekly func(ws time.Time) float64) float64 {
	d, err := time.Parse("2006-01-02", ev.Date)
	if err != nil {
		return 0
	}
	rw, _ := WeekBounds(d)
	taperStart := rw.AddDate(0, 0, -7*taperWeeks(&ev))
	var hours []float64
	for i := 1; i <= preTaperWeeks; i++ {
		hours = append(hours, weekly(taperStart.AddDate(0, 0, -7*i)))
	}
	sort.Sort(sort.Reverse(sort.Float64Slice(hours)))
	sum := 0.0
	for _, h := range hours[:preTaperBest] {
		sum += h
	}
	return round1(sum / preTaperBest)
}

// ReferenceHours is the weekly volume to plan from at weekStart: the last
// four weeks, or, in the weeks after a race, where training resumes after it
// (reopenShare of the volume before its taper) when that is more. The race is
// returned whenever the weeks follow one, whichever number is larger.
//
// The four weeks after a race are the taper, the race and the rest: the least
// the athlete trains all season. Planning from them started a new block at
// six hours, in base, two weeks after a six-hour 70.3. credit counts other
// sports at half, as TrainingBaselineHours does; without it only the plan's
// disciplines count, as RecentDisciplineHours does.
func ReferenceHours(acts []Activity, disciplines []string, events []Event,
	weekStart time.Time, credit bool) (float64, *Event) {

	measure := RecentDisciplineHours
	if credit {
		measure = TrainingBaselineHours
	}
	recent := measure(acts, disciplines, weekStart, 4)
	race := RecentRace(events, weekStart)
	if race == nil {
		return recent, nil
	}
	pre := PreRaceHours(*race, func(ws time.Time) float64 {
		return measure(acts, disciplines, ws.AddDate(0, 0, 7), 1)
	})
	return math.Max(recent, round1(pre*reopenShare)), race
}

// postRaceNote tells the revision that the recent weeks follow a race.
func postRaceNote(race *Event) string {
	if race == nil {
		return ""
	}
	return fmt.Sprintf("%s was on %s. The weeks since are its recovery and the "+
		"weeks before were its taper: low completion, missed sessions, walking, hiking "+
		"and other sports in that time are expected rest, not a sign the plan is too big "+
		"or that runs are being replaced. Do not cut volume for them. "+
		"recent_weekly_hours_in_plan_disciplines is already where training resumes "+
		"after the race, from the weeks before its taper.", race.Name, race.Date)
}

// ReachablePeakHours is the biggest week a build can safely reach from a
// baseline in the given number of non-recovery build weeks, at the ramp the
// block validator allows.
func ReachablePeakHours(baseline float64, buildWeeks int) float64 {
	if baseline <= 0 || buildWeeks <= 0 {
		return baseline
	}
	return round1(baseline * math.Pow(1+MaxWeeklyRampPct/100, float64(buildWeeks)))
}

// planDisciplines is the sports a block trains, taken from its event.
func planDisciplines(ev *Event) []string {
	if ev == nil {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, se := range ev.SubEvents {
		if se.Discipline != "" && !seen[se.Discipline] {
			seen[se.Discipline] = true
			out = append(out, se.Discipline)
		}
	}
	return out
}

// storeRevision keeps the last revision decision per user.
//
// In memory rather than the store: it is a note about what just happened, read
// once on the dashboard, and rebuilt every week. Persisting it would mean a
// schema change for something that is stale in seven days.
type RevisionStore struct {
	mu   sync.RWMutex
	last map[int]*PlanRevision
}

// NewRevisionStore creates the per-user store of revision decisions.
func NewRevisionStore() *RevisionStore {
	return &RevisionStore{last: map[int]*PlanRevision{}}
}

func (r *RevisionStore) put(uid int, rev *PlanRevision) {
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := *rev
	r.last[uid] = &cp
}

func (r *RevisionStore) get(uid int) *PlanRevision {
	r.mu.RLock()
	defer r.mu.RUnlock()
	rev, ok := r.last[uid]
	if !ok {
		return nil
	}
	cp := *rev
	return &cp
}
