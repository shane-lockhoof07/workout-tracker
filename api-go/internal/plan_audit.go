package internal

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Can this athlete's plan actually prepare them for their triathlon?
//
// The planner is only as good as what it is given and what it is allowed to
// write. Both failed quietly: a block revised down to 3.5-hour weeks for a
// 70.3, sessions prescribed by feel because no test value ever reached the
// planner, compliance reading zero because nothing linked. Each looked like
// "the AI wrote a bad week". None was visible until a week came out wrong.
//
// The audit checks, without a model call, the things a good triathlon build
// needs and that can be checked mechanically: enough runway and available
// time; references to prescribe intensity from; recent training in every
// discipline; data good enough to judge compliance; and a plan whose volume,
// long sessions, swim frequency, bricks and taper reach what the distance
// asks. Every finding says what would fix it.
//
// It cannot judge whether a session is well written. It can say whether the
// structure is there for a good plan to exist at all, which is the question
// to answer before spending model calls on a block.

// raceProfile is what a distance asks of a build, for an athlete aiming to
// finish strongly rather than to podium. Conservative floors drawn from
// typical age-group programmes, not targets.
type raceProfile struct {
	Label        string
	MinWeeks     int     // runway for a proper build
	PeakHours    float64 // biggest week should reach at least this
	LongRideMin  int     // longest ride by the peak
	LongRunMin   int     // longest run by the peak
	SwimsPerWeek float64 // in build and peak weeks
}

var raceProfiles = map[string]raceProfile{
	"triathlon_sprint":  {"sprint triathlon", 6, 4, 75, 45, 2},
	"triathlon_olympic": {"Olympic triathlon", 8, 6, 120, 70, 2},
	"triathlon_70.3":    {"70.3", 12, 8, 180, 100, 2},
	"triathlon_140.6":   {"Ironman", 20, 13, 300, 150, 3},
}

// Audit statuses, worst last.
const (
	AuditPass = "pass"
	// AuditInfo is an opportunity, not a problem: it never affects the
	// verdict. Missing tests are reported this way — they only ever add
	// precision to a plan, and their absence must not make one look worse.
	AuditInfo    = "info"
	AuditUnknown = "unknown"
	AuditWarn    = "warn"
	AuditFail    = "fail"
)

// AuditCheck is one finding.
type AuditCheck struct {
	Area   string `json:"area"` // inputs | plan | sessions
	ID     string `json:"id"`
	Status string `json:"status"`
	Title  string `json:"title"`
	Detail string `json:"detail"`
	Fix    string `json:"fix,omitempty"`
}

// PlanAudit is the result for one athlete and event.
type PlanAudit struct {
	EventID   int    `json:"event_id,omitempty"`
	EventName string `json:"event_name,omitempty"`
	Distance  string `json:"distance,omitempty"`
	WeeksOut  int    `json:"weeks_out,omitempty"`
	// RecommendedPeakHours is what the block should peak at: the distance's
	// demand, capped by what the runway can safely reach.
	RecommendedPeakHours float64 `json:"recommended_peak_hours,omitempty"`
	// Candidate is true when this graded an unsaved block or week.
	Candidate bool `json:"candidate,omitempty"`
	// Verdict: ready | at_risk | not_ready | not_assessed.
	Verdict string       `json:"verdict"`
	Summary string       `json:"summary"`
	Checks  []AuditCheck `json:"checks"`
}

// recommendedPeak is the biggest training week this athlete should build to:
// what the distance asks, capped by what their baseline can safely ramp to
// in the training weeks still ahead. Returns the reason alongside.
func recommendedPeak(in AuditInput, prof raceProfile) (float64, string) {
	ws := mustWeekStart(in.Now)
	baseline := TrainingBaselineHours(in.Activities, planDisciplines(in.Event), ws, 4)
	steps := 0
	if in.Block == nil && in.Event != nil {
		// Nothing planned yet: the steps a block from today would have.
		if b, err := BuildBlock(User{}, in.Event, 1, 1, in.Now); err == nil {
			steps = buildWeeksAfterFirst(b)
		}
	}
	if in.Block != nil {
		cur := ws.Format("2006-01-02")
		for _, w := range in.Block.Weeks {
			if w.WeekStart > cur && w.Phase != PhaseTaper && !w.Recovery {
				steps++
			}
		}
	}
	reach := ReachablePeakHours(baseline, steps)
	if baseline > 0 && reach < prof.PeakHours {
		return reach, fmt.Sprintf("the most a %.1fh/week baseline reaches in %d build week(s) at a safe ramp; a %s would ideally peak at %.0fh",
			baseline, steps, prof.Label, prof.PeakHours)
	}
	return prof.PeakHours, fmt.Sprintf("a %s wants about %.0fh", prof.Label, prof.PeakHours)
}

// AuditInput is everything the audit reads. Gathered by the handler so the
// audit itself is a pure function and testable without a store.
type AuditInput struct {
	Event             *Event
	Block             *TrainingBlock
	Sessions          []PlannedSession
	Activities        []Activity
	Refs              AthleteRefs
	Tests             []TestResult
	Availability      []WeekAvailability
	Compliance        []Compliance
	PlannerConfigured bool
	// SplitWeeks says Go plans the weeks and a model only words them, so a
	// missing one costs text, not training.
	SplitWeeks bool
	Now        time.Time
	// Preferences are the athlete's standing instructions. A frequency they
	// have capped is their decision, not a gap in the plan.
	Preferences *PlanPreferences
}

// AuditPlan runs every check.
func AuditPlan(in AuditInput) PlanAudit {
	out := PlanAudit{Checks: []AuditCheck{}}
	ev := in.Event
	if ev == nil {
		out.Verdict = "not_assessed"
		out.Summary = "No upcoming triathlon to assess a plan against."
		return out
	}
	out.EventID, out.EventName = ev.ID, ev.Name
	prof, ok := raceProfiles[ev.Kind]
	if !ok {
		out.Verdict = "not_assessed"
		out.Summary = fmt.Sprintf("%s is not a triathlon; this check covers triathlon builds only.", ev.Name)
		return out
	}
	out.Distance = prof.Label
	if d, err := time.Parse("2006-01-02", ev.Date); err == nil {
		out.WeeksOut = int(math.Floor(d.Sub(in.Now).Hours() / 24 / 7))
	}

	add := func(c AuditCheck) { out.Checks = append(out.Checks, c) }

	out.RecommendedPeakHours, _ = recommendedPeak(in, prof)
	auditInputs(in, prof, out.WeeksOut, add)
	auditBlock(in, prof, add)
	auditSessions(in, prof, add)

	out.Verdict, out.Summary = auditVerdict(out.Checks, prof)
	return out
}

func auditInputs(in AuditInput, prof raceProfile, weeksOut int, add func(AuditCheck)) {
	// The planner itself.
	if !in.PlannerConfigured && in.SplitWeeks {
		add(AuditCheck{Area: "inputs", ID: "planner", Status: AuditWarn,
			Title:  "No AI connected",
			Detail: "The plan and its workouts are complete, but their text is the built-in kind and typed requests cannot be read.",
			Fix:    "An admin adds a model provider under Admin > AI."})
	} else if !in.PlannerConfigured {
		add(AuditCheck{Area: "inputs", ID: "planner", Status: AuditFail,
			Title:  "No model configured",
			Detail: "Weeks are written by the built-in generator, which cannot tailor a triathlon build.",
			Fix:    "An admin adds a model provider under Admin > AI."})
	}

	// Runway.
	switch {
	case weeksOut >= prof.MinWeeks:
		add(AuditCheck{Area: "inputs", ID: "runway", Status: AuditPass,
			Title:  "Enough time to build",
			Detail: fmt.Sprintf("%d weeks out; a %s build wants about %d.", weeksOut, prof.Label, prof.MinWeeks)})
	case weeksOut >= prof.MinWeeks*2/3:
		add(AuditCheck{Area: "inputs", ID: "runway", Status: AuditWarn,
			Title: "Short runway",
			Detail: fmt.Sprintf("%d weeks out against the ~%d a %s build usually takes. "+
				"There is time to finish well, not to build much fitness.", weeksOut, prof.MinWeeks, prof.Label),
			Fix: "Prioritise the long ride and the brick; accept a finish-focused goal."})
	default:
		add(AuditCheck{Area: "inputs", ID: "runway", Status: AuditFail,
			Title: "Very short runway",
			Detail: fmt.Sprintf("%d weeks out; a %s build usually takes ~%d. "+
				"No plan can add much in this window.", weeksOut, prof.Label, prof.MinWeeks),
			Fix: "Plan to get to the start line healthy; consider a later race for a time goal."})
	}

	// Available time across the remaining weeks.
	if len(in.Availability) > 0 {
		hours := make([]float64, 0, len(in.Availability))
		noLong := 0
		for _, w := range in.Availability {
			hours = append(hours, w.TrainableHours)
			if w.LongSessionDays == 0 {
				noLong++
			}
		}
		sort.Float64s(hours)
		median := hours[len(hours)/2]
		st, title := AuditPass, "Enough time available"
		fix := ""
		if median < prof.PeakHours {
			st, title = AuditWarn, "Availability is tight"
			fix = "Free up a long weekend window, or accept a lower peak."
			if median < prof.PeakHours*0.7 {
				st, title = AuditFail, "Not enough training time available"
			}
		}
		add(AuditCheck{Area: "inputs", ID: "availability", Status: st, Title: title,
			Detail: fmt.Sprintf("A typical remaining week has %.1fh usable; a %s build peaks around %.0fh.",
				median, prof.Label, prof.PeakHours), Fix: fix})
		if noLong > len(in.Availability)/3 {
			add(AuditCheck{Area: "inputs", ID: "long_windows", Status: AuditWarn,
				Title: "Few days for a long ride",
				Detail: fmt.Sprintf("%d of %d remaining weeks have no day with a 3-hour window. "+
					"The long ride and brick need one.", noLong, len(in.Availability)),
				Fix: "Mark a weekend day free, or a day off shift, in those weeks."})
		}
	}

	// Test references: what intensity can be prescribed from.
	perf := BuildPerformanceProfile(in.Refs, in.Tests, "imperial", in.Now)
	ref := func(disc, id, test string) {
		m, ok := perf[disc].(map[string]any)
		switch {
		case !ok:
			add(AuditCheck{Area: "inputs", ID: id, Status: AuditInfo,
				Title: fmt.Sprintf("Optional: %s targets", disc),
				Detail: fmt.Sprintf("%s sessions are written by effort, as they always have been. "+
					"A test would add exact pace or power targets to them.", capitalise(disc)),
				Fix: "Log a " + test + " to add targets."})
		case m["stale"] == true:
			add(AuditCheck{Area: "inputs", ID: id, Status: AuditInfo,
				Title:  fmt.Sprintf("Optional: retest %s", disc),
				Detail: fmt.Sprintf("Last tested %v (%v days ago).", m["tested"], m["age_days"]),
				Fix:    "Retest with a " + test + "."})
		default:
			detail := ""
			for _, k := range []string{"css", "ftp_w", "threshold_pace"} {
				if v, ok := m[k]; ok {
					detail = fmt.Sprintf("%v, tested %v.", v, m["tested"])
				}
			}
			add(AuditCheck{Area: "inputs", ID: id, Status: AuditPass,
				Title: fmt.Sprintf("%s reference available", capitalise(disc)), Detail: detail})
		}
	}
	ref("swim", "ref_swim", "CSS test")
	ref("bike", "ref_bike", "20-minute FTP test")
	ref("run", "ref_run", "30-minute threshold run or time trial")

	// Recent training in each discipline, over the last four complete weeks.
	ws, _ := WeekBounds(in.Now)
	from := ws.AddDate(0, 0, -28).Format("2006-01-02")
	to := ws.Format("2006-01-02")
	count := map[string]int{}
	mins := map[string]int{}
	lastAct := ""
	for _, a := range in.Activities {
		d := LocalDate(a.StartTime)
		if d > lastAct {
			lastAct = d
		}
		if d < from || d >= to {
			continue
		}
		count[a.Sport]++
		mins[a.Sport] += a.DurationS / 60
	}
	for _, disc := range []string{"swim", "bike", "run"} {
		perWeek := float64(count[disc]) / 4
		switch {
		case count[disc] == 0:
			add(AuditCheck{Area: "inputs", ID: "recent_" + disc, Status: AuditFail,
				Title:  fmt.Sprintf("No %s in four weeks", disc),
				Detail: "The plan has to start this discipline from nothing.",
				Fix:    fmt.Sprintf("Get two short %s sessions in this week, before anything long.", disc)})
		case perWeek < 1:
			add(AuditCheck{Area: "inputs", ID: "recent_" + disc, Status: AuditWarn,
				Title: fmt.Sprintf("Infrequent %s", disc),
				Detail: fmt.Sprintf("%d %s session(s) in four weeks (%.0f min/week).",
					count[disc], disc, float64(mins[disc])/4),
				Fix: "Frequency first: two short sessions a week beat one long one."})
		default:
			add(AuditCheck{Area: "inputs", ID: "recent_" + disc, Status: AuditPass,
				Title: fmt.Sprintf("Training %s regularly", disc),
				Detail: fmt.Sprintf("%.1f sessions a week, %.0f min/week.",
					perWeek, float64(mins[disc])/4)})
		}
	}

	// Data feeding the plan.
	if lastAct == "" {
		add(AuditCheck{Area: "inputs", ID: "sync", Status: AuditFail,
			Title: "No recorded activities", Detail: "Nothing to plan from or check against.",
			Fix: "Connect Garmin and run a sync."})
	} else if d, err := time.Parse("2006-01-02", lastAct); err == nil &&
		in.Now.Sub(d) > 4*24*time.Hour {
		add(AuditCheck{Area: "inputs", ID: "sync", Status: AuditWarn,
			Title:  "Activities may not be syncing",
			Detail: fmt.Sprintf("The most recent recorded activity is %s.", lastAct),
			Fix:    "Check the Garmin connection and run a sync."})
	}

	// Compliance quality. Off-plan weeks are training the plan cannot see,
	// which is what drove the revisions to cut the plan.
	offPlan, judged := 0, 0
	for _, c := range in.Compliance {
		if c.Planned == 0 {
			continue
		}
		judged++
		if c.OffPlan {
			offPlan++
		}
	}
	if judged >= 2 && offPlan*2 >= judged {
		add(AuditCheck{Area: "inputs", ID: "off_plan", Status: AuditWarn,
			Title: "Training mostly off-plan",
			Detail: fmt.Sprintf("%d of the last %d planned weeks were trained without matching the plan. "+
				"The weekly review cannot tell whether the plan fits.", offPlan, judged),
			Fix: "Review link suggestions on the schedule, or regenerate weeks to match the days you actually train."})
	}
}

func auditBlock(in AuditInput, prof raceProfile, add func(AuditCheck)) {
	b := in.Block
	if b == nil || len(b.Weeks) == 0 {
		add(AuditCheck{Area: "plan", ID: "block", Status: AuditFail,
			Title:  "No training block for this race",
			Detail: "Weeks are generated as maintenance, not as a build toward it.",
			Fix:    "Build a block from Goals & Events."})
		return
	}

	// Structural warnings from the validator, at their own severity.
	strong, moderate := []string{}, []string{}
	ws := mustWeekStart(in.Now)
	checks := append(ValidateBlock(*b, in.Event, User{}), ValidateBlockStart(b.Weeks,
		TrainingBaselineHours(in.Activities, planDisciplines(in.Event), ws, 4),
		ws.Format("2006-01-02"))...)
	for _, w := range checks {
		switch w.Severity {
		case "strong":
			strong = append(strong, w.Message)
		case "moderate":
			moderate = append(moderate, w.Message)
		}
	}
	if len(strong) > 0 {
		add(AuditCheck{Area: "plan", ID: "block_shape", Status: AuditFail,
			Title: "Block is out of shape", Detail: strings.Join(strong, " "),
			Fix: "Rebuild the block; set the peak hours explicitly."})
	} else if len(moderate) > 0 {
		add(AuditCheck{Area: "plan", ID: "block_shape", Status: AuditWarn,
			Title: "Block has shape warnings", Detail: strings.Join(moderate, " ")})
	} else {
		add(AuditCheck{Area: "plan", ID: "block_shape", Status: AuditPass,
			Title: "Block builds and tapers cleanly"})
	}

	// Peak volume against what the distance asks — or, when the runway is
	// too short to get there safely, against what it can reach. Telling an
	// athlete eight weeks out to "rebuild with a higher peak" than the ramp
	// allows is advice to get hurt.
	peak := 0.0
	for _, w := range b.Weeks {
		if w.Phase != PhaseTaper {
			peak = math.Max(peak, w.Hours)
		}
	}
	target, why := recommendedPeak(in, prof)
	switch {
	case peak >= target*0.9:
		add(AuditCheck{Area: "plan", ID: "peak_volume", Status: AuditPass,
			Title:  "Peak volume is right",
			Detail: fmt.Sprintf("Biggest training week %.1fh against a %.1fh target (%s).", peak, target, why)})
	case peak >= target*0.7:
		add(AuditCheck{Area: "plan", ID: "peak_volume", Status: AuditWarn,
			Title:  "Peak volume is light",
			Detail: fmt.Sprintf("Biggest training week %.1fh against a %.1fh target (%s).", peak, target, why),
			Fix:    fmt.Sprintf("Rebuild with the peak set to about %.1fh.", target)})
	default:
		add(AuditCheck{Area: "plan", ID: "peak_volume", Status: AuditFail,
			Title:  "Peak volume is far too low",
			Detail: fmt.Sprintf("Biggest training week %.1fh against a %.1fh target (%s). This plan will not prepare you for the distance.", peak, target, why),
			Fix:    fmt.Sprintf("Rebuild with the peak set to about %.1fh.", target)})
	}
	if peak > target*1.15 && target < prof.PeakHours {
		add(AuditCheck{Area: "plan", ID: "peak_reach", Status: AuditWarn,
			Title:  "Peak may be more than the runway allows",
			Detail: fmt.Sprintf("Biggest training week %.1fh; from your current baseline the weeks left reach about %.1fh at a safe ramp.", peak, target),
			Fix:    "Expect ramp warnings; hold the peak lower if anything starts to ache."})
	}

	// Remaining weeks against what the athlete already does.
	recent := RecentDisciplineHours(in.Activities, planDisciplines(in.Event),
		mustWeekStart(in.Now), 4)
	if recent > 0 {
		cur, _ := WeekBounds(in.Now)
		curS := cur.Format("2006-01-02")
		under := 0
		for _, w := range b.Weeks {
			if w.WeekStart <= curS || w.Recovery || w.Phase == PhaseTaper {
				continue
			}
			if w.Hours < recent*recentVolumeFloorShare {
				under++
			}
		}
		if under > 0 {
			add(AuditCheck{Area: "plan", ID: "below_actual", Status: AuditWarn,
				Title: "Plan is smaller than your training",
				Detail: fmt.Sprintf("%d upcoming training week(s) are below the %.1fh/week of swim/bike/run you already do.",
					under, recent),
				Fix: "Rebuild the block; it has been revised below reality."})
		}
	}
}

func capitalise(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func mustWeekStart(t time.Time) time.Time {
	ws, _ := WeekBounds(t)
	return ws
}

// longSessionGrowth is how fast a long session can safely lengthen per
// build week.
const longSessionGrowth = 0.10

// isBrick recognises a brick from how sessions are written: there is no
// brick sport, so it is a bike session whose title or description says so.
func isBrick(s PlannedSession) bool {
	if s.Sport != "bike" {
		return false
	}
	t := strings.ToLower(s.Title + " " + s.Description)
	return strings.Contains(t, "brick") || strings.Contains(t, "off the bike")
}

func auditSessions(in AuditInput, prof raceProfile, add func(AuditCheck)) {
	b := in.Block
	if b == nil {
		return
	}
	phase := map[string]BlockWeek{}
	for _, w := range b.Weeks {
		phase[w.WeekStart] = w
	}
	type wk struct {
		swims, bricks int
	}
	weeks := map[string]*wk{}
	longRide, longRun := 0, 0
	// Targets are only expected where a test supplied them, and only in
	// sessions still ahead — weeks written before the test proved nothing.
	tested := map[string]bool{}
	perf := BuildPerformanceProfile(in.Refs, in.Tests, "imperial", in.Now)
	for _, d := range []string{"swim", "bike", "run"} {
		if perf[d] != nil {
			tested[d] = true
		}
	}
	today := in.Now.Format("2006-01-02")
	numeric, prescribable := 0, 0
	for _, s := range in.Sessions {
		d, err := time.Parse("2006-01-02", s.ComplianceDate())
		if err != nil {
			continue
		}
		ws, _ := WeekBounds(d)
		bw, ok := phase[ws.Format("2006-01-02")]
		if !ok || bw.Phase == PhaseTaper || bw.Phase == PhaseBase || bw.Recovery {
			continue
		}
		w := weeks[bw.WeekStart]
		if w == nil {
			w = &wk{}
			weeks[bw.WeekStart] = w
		}
		switch s.Sport {
		case "swim":
			w.swims++
		case "bike":
			longRide = max(longRide, s.DurationMin)
			if isBrick(s) {
				w.bricks++
			}
		case "run":
			longRun = max(longRun, s.DurationMin)
		}
		if tested[s.Sport] && s.Date >= today && s.Status == "planned" &&
			s.Intensity != "easy" {
			// Easy sessions are held to feel by design; it is the quality
			// work that a pace or power target sharpens.
			prescribable++
			if hasNumericTarget(s.Description) {
				numeric++
			}
		}
	}

	if len(weeks) == 0 {
		add(AuditCheck{Area: "sessions", ID: "sessions", Status: AuditUnknown,
			Title:  "No build-phase sessions written yet",
			Detail: "Long sessions, swim frequency and bricks are checked once build weeks are generated."})
		return
	}

	// Weeks still to come before the taper, after the last written one: how
	// much room the long sessions have left to grow.
	lastWritten, lastTraining := "", ""
	for ws := range weeks {
		if ws > lastWritten {
			lastWritten = ws
		}
	}
	for _, w := range b.Weeks {
		if w.Phase != PhaseTaper && w.WeekStart > lastTraining {
			lastTraining = w.WeekStart
		}
	}
	weeksLeft := 0
	if lastTraining > lastWritten {
		weeksLeft = daysBetweenDates(lastWritten, lastTraining) / 7
	}

	long := func(id, what string, got, want int) {
		detail := fmt.Sprintf("Longest %s in the written build weeks: %s; a %s wants ~%s by the peak.",
			what, FormatDuration(got*60), prof.Label, FormatDuration(want*60))
		if got >= want {
			add(AuditCheck{Area: "sessions", ID: id, Status: AuditPass,
				Title: fmt.Sprintf("Long %s reaches the distance", what), Detail: detail})
			return
		}
		// Judge the trajectory, not the current week: a long run of 50
		// minutes in week five is normal; one that cannot reach the target
		// at a safe ~10% a week before the taper is not.
		reachable := float64(got) * math.Pow(1+longSessionGrowth, float64(weeksLeft))
		if weeksLeft == 0 {
			// Every build week is already written: there is no growth left,
			// only what the written plan holds.
			detail = fmt.Sprintf("The written plan runs to the taper and its longest %s is %s; a %s wants ~%s by the peak.",
				what, FormatDuration(got*60), prof.Label, FormatDuration(want*60))
		}
		switch {
		case got > 0 && reachable >= float64(want):
			add(AuditCheck{Area: "sessions", ID: id, Status: AuditPass,
				Title:  fmt.Sprintf("Long %s is on track", what),
				Detail: detail + fmt.Sprintf(" %d build week(s) remain to get there.", weeksLeft)})
		case got > 0 && reachable >= float64(want)*0.85:
			add(AuditCheck{Area: "sessions", ID: id, Status: AuditWarn,
				Title:  fmt.Sprintf("Long %s will be tight", what),
				Detail: detail + growthNote(reachable, weeksLeft, "At a safe ~10%%/week it reaches about %s in the %d week(s) left."),
				Fix:    fmt.Sprintf("Make sure the long %s grows every non-recovery week from here.", what)})
		default:
			add(AuditCheck{Area: "sessions", ID: id, Status: AuditFail,
				Title:  fmt.Sprintf("Long %s cannot reach the distance safely", what),
				Detail: detail + growthNote(reachable, weeksLeft, "Growing ~10%%/week it reaches only about %s in the %d week(s) left."),
				Fix:    fmt.Sprintf("Rebuild with the long %s growing from this week; accept a shorter peak %s and a finish-focused race.", what, what)})
		}
	}
	long("long_ride", "ride", longRide, prof.LongRideMin)
	long("long_run", "run", longRun, prof.LongRunMin)

	swims, bricks := 0, 0
	for _, w := range weeks {
		swims += w.swims
		bricks += w.bricks
	}
	n := float64(len(weeks))
	swimTarget := prof.SwimsPerWeek
	chosen := false
	if in.Preferences != nil {
		if f, ok := in.Preferences.SessionsPerWeek["swim"]; ok && f.Max > 0 && float64(f.Max) < swimTarget {
			swimTarget, chosen = float64(f.Max), true
		}
	}
	if avg := float64(swims) / n; chosen && avg >= swimTarget {
		add(AuditCheck{Area: "sessions", ID: "swim_frequency", Status: AuditPass,
			Title:  "Swim frequency follows your preference",
			Detail: fmt.Sprintf("%.1f swims a week in build, at your chosen maximum of %.0f.", avg, swimTarget)})
	} else if avg < swimTarget {
		add(AuditCheck{Area: "sessions", ID: "swim_frequency", Status: AuditWarn,
			Title:  "Too few swims",
			Detail: fmt.Sprintf("%.1f swims a week in build; a %s wants %.0f or more. Swim fitness decays fastest.", avg, prof.Label, prof.SwimsPerWeek),
			Fix:    "Add a short technique swim rather than lengthening the existing ones."})
	} else {
		add(AuditCheck{Area: "sessions", ID: "swim_frequency", Status: AuditPass,
			Title: "Swim frequency is enough", Detail: fmt.Sprintf("%.1f swims a week in build.", avg)})
	}
	if float64(bricks) < n/2 {
		add(AuditCheck{Area: "sessions", ID: "bricks", Status: AuditWarn,
			Title:  "Too few bricks",
			Detail: fmt.Sprintf("%d brick(s) across %d build week(s). Running off the bike is the most race-specific session there is.", bricks, len(weeks)),
			Fix:    "A 15–20 minute run straight off the long ride, most build weeks."})
	} else {
		add(AuditCheck{Area: "sessions", ID: "bricks", Status: AuditPass,
			Title: "Bricks are in the plan", Detail: fmt.Sprintf("%d across %d build week(s).", bricks, len(weeks))})
	}

	if prescribable > 0 {
		share := float64(numeric) / float64(prescribable)
		if share < 0.5 {
			add(AuditCheck{Area: "sessions", ID: "intensity_targets", Status: AuditWarn,
				Title: "Upcoming sessions ignore your test values",
				Detail: fmt.Sprintf("Only %.0f%% of upcoming quality sessions in tested disciplines name a pace or power.",
					share*100),
				Fix: "Regenerate those weeks; new weeks are written with your zones."})
		} else {
			add(AuditCheck{Area: "sessions", ID: "intensity_targets", Status: AuditPass,
				Title:  "Sessions use your test values",
				Detail: fmt.Sprintf("%.0f%% of upcoming quality sessions in tested disciplines name a pace or power.", share*100)})
		}
	}
}

// hasNumericTarget reports whether a description prescribes a power or pace.
func hasNumericTarget(desc string) bool {
	d := strings.ToLower(desc)
	for _, marker := range []string{" w ", " w)", " w,", "w ftp", "% ftp", "/100", "/mi", "/km", "watts"} {
		if strings.Contains(d, marker) {
			return true
		}
	}
	// "190–205 W" at the end of a line.
	return strings.Contains(d+"\n", " w\n")
}

func auditVerdict(checks []AuditCheck, prof raceProfile) (string, string) {
	var fails, warns []string
	for _, c := range checks {
		switch c.Status {
		case AuditFail:
			fails = append(fails, strings.ToLower(c.Title))
		case AuditWarn:
			warns = append(warns, strings.ToLower(c.Title))
		}
	}
	switch {
	case len(fails) > 0:
		return "not_ready", fmt.Sprintf(
			"As things stand this will not produce a good %s plan: %s. Fix these first; "+
				"regenerating weeks will not.", prof.Label, strings.Join(fails, "; "))
	case len(warns) >= 3:
		return "at_risk", fmt.Sprintf(
			"A workable %s plan is possible, but it is held back by: %s.",
			prof.Label, strings.Join(warns, "; "))
	case len(warns) > 0:
		return "ready", fmt.Sprintf(
			"The inputs and plan support a good %s build. Worth addressing: %s.",
			prof.Label, strings.Join(warns, "; "))
	}
	return "ready", fmt.Sprintf("The inputs and plan support a good %s build.", prof.Label)
}

// auditEvent picks the race to audit: the one named, else the active
// block's, else the next triathlon.
func (a *API) auditEvent(uid int, idStr string) (*Event, *TrainingBlock) {
	var block *TrainingBlock
	blocks := a.S.TrainingBlocks(uid)
	for i := range blocks {
		if blocks[i].Status == "active" {
			block = &blocks[i]
		}
	}
	events := a.S.Events(uid)
	today := a.S.Now().Format("2006-01-02")
	pick := func(match func(Event) bool) *Event {
		var best *Event
		for _, e := range events {
			if e.Date < today || !match(e) {
				continue
			}
			if best == nil || e.Date < best.Date {
				cp := e
				best = &cp
			}
		}
		return best
	}
	var ev *Event
	if id, err := strconv.Atoi(idStr); err == nil {
		ev = pick(func(e Event) bool { return e.ID == id })
	} else if block != nil && block.EventID != nil {
		ev = pick(func(e Event) bool { return e.ID == *block.EventID })
	}
	if ev == nil {
		ev = pick(func(e Event) bool { _, ok := raceProfiles[e.Kind]; return ok })
	}
	// Only the block built for this race counts as its plan.
	if block != nil && (ev == nil || block.EventID == nil || *block.EventID != ev.ID) {
		block = nil
	}
	return ev, block
}

// planAudit serves GET /api/plan/audit[?event_id=] for the saved plan, and
// POST /api/plan/audit with a candidate — a previewed block, a proposed
// week — to grade it before anything is saved.
//
// The POST is what makes live validation possible: a block design or a week
// proposal can be checked against the same rules as the saved plan, so a bad
// one is caught on screen rather than discovered in week eight.
func (a *API) planAudit(w http.ResponseWriter, r *http.Request) {
	uid := userID(r)
	var cand struct {
		Block     *TrainingBlock   `json:"block"`
		WeekStart string           `json:"week_start"`
		Sessions  []PlannedSession `json:"sessions"`
	}
	if r.Method == http.MethodPost {
		if err := json.NewDecoder(io.LimitReader(r.Body, maxJobRequestBytes)).Decode(&cand); err != nil {
			writeJSON(w, 400, map[string]string{"error": "bad candidate"})
			return
		}
	}

	eventID := r.URL.Query().Get("event_id")
	if cand.Block != nil && cand.Block.EventID != nil && eventID == "" {
		eventID = strconv.Itoa(*cand.Block.EventID)
	}
	ev, block := a.auditEvent(uid, eventID)
	if cand.Block != nil && len(cand.Block.Weeks) > 0 {
		b := *cand.Block
		block = &b
	}
	now := a.S.Now()

	sessions := a.sessionsLive(uid)
	if cand.WeekStart != "" && len(cand.Sessions) > 0 {
		sessions = withCandidateWeek(sessions, cand.WeekStart, cand.Sessions, now)
	} else if cand.Block != nil {
		// A new block clears future planned sessions when saved; grading it
		// against the old block's sessions would judge the wrong plan.
		today := now.Format("2006-01-02")
		var kept []PlannedSession
		for _, s := range sessions {
			if s.Date <= today || s.Status != "planned" {
				kept = append(kept, s)
			}
		}
		sessions = kept
	}

	var user User
	for _, u := range a.S.Users() {
		if u.ID == uid {
			user = u
		}
	}
	in := AuditInput{
		Event: ev, Block: block,
		Sessions:          sessions,
		Activities:        a.activitiesLive(uid),
		Refs:              a.S.Refs(uid),
		Tests:             a.testsLive(uid),
		Compliance:        a.complianceFor(uid, 4),
		PlannerConfigured: a.Planner != nil,
		SplitWeeks:        a.SplitWeeks,
		Now:               now,
		Preferences:       a.preferencesFor(uid),
	}
	if ev != nil {
		ws, _ := WeekBounds(now)
		if end, err := time.Parse("2006-01-02", ev.Date); err == nil && end.After(ws) {
			in.Availability = SummariseAvailability(ws, end, user,
				a.S.Shifts(uid), a.S.Blocks(uid))
		}
	}
	res := AuditPlan(in)
	res.Candidate = cand.Block != nil || len(cand.Sessions) > 0
	writeJSON(w, 200, res)
}

// withCandidateWeek replaces a week's still-to-come planned sessions with a
// proposal, the way saving it would: completed work and days already passed
// are kept.
func withCandidateWeek(sessions []PlannedSession, weekStart string,
	proposal []PlannedSession, now time.Time) []PlannedSession {

	d, err := time.Parse("2006-01-02", weekStart)
	if err != nil {
		return sessions
	}
	ws, we := WeekBounds(d)
	from, to := ws.Format("2006-01-02"), we.Format("2006-01-02")
	today := now.Format("2006-01-02")
	var out []PlannedSession
	for _, s := range sessions {
		inWeek := s.Date >= from && s.Date <= to
		if inWeek && !isDoneStatus(s.Status) && s.Date >= today {
			continue
		}
		out = append(out, s)
	}
	for _, s := range proposal {
		s.Status = "planned"
		out = append(out, s)
	}
	return out
}

// growthNote explains how far a long session can still grow — or nothing,
// when every build week is already written and there is no growth left.
func growthNote(reachable float64, weeksLeft int, format string) string {
	if weeksLeft == 0 {
		return ""
	}
	return " " + fmt.Sprintf(format, FormatDuration(int(reachable)*60), weeksLeft)
}
