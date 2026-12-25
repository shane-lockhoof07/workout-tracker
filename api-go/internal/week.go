package internal

import (
	"fmt"
	"maps"
	"sort"
	"time"
)

// Generating one week of sessions.
//
// Two cases share this path, and keeping them together is deliberate — the
// difference between them is a property of the brief, not a different code
// path:
//
//   - A week inside a block. The block already decided the hours, the phase
//     and the focus; this fills in the sessions.
//   - A maintenance week. Nobody is training for anything. The target is
//     whatever they have actually been doing, held steady.
//
// The second case is the one that is easy to get wrong. Maintenance is not a
// small build: it wants frequency over duration, one quality session rather
// than three, and it must not quietly drop swimming, which decays fastest of
// the three disciplines.

// WeekBrief is what the model gets to write a week.
type WeekBrief struct {
	WeekStart string `json:"week_start"`
	Mode      string `json:"mode"` // block | maintenance

	// Block context, present only when building toward an event.
	Phase       string         `json:"phase,omitempty"`
	TargetHours float64        `json:"target_hours,omitempty"`
	Focus       string         `json:"focus,omitempty"`
	Recovery    bool           `json:"recovery_week,omitempty"`
	WeekIndex   int            `json:"week_index,omitempty"`
	TotalWeeks  int            `json:"total_weeks,omitempty"`
	Event       map[string]any `json:"event,omitempty"`
	// BlockIntent is what the athlete wants the whole block to do, in their
	// words (TrainingBlock.Intent). It holds every week of the block, where
	// AthleteRequest is this week's ask.
	BlockIntent string `json:"block_intent,omitempty"`

	// Maintenance context.
	MaintenanceHours float64 `json:"maintenance_hours,omitempty"`

	Experience   string           `json:"experience,omitempty"`
	RecentByDisc []map[string]any `json:"recent_training"`
	// LastWeek is what was planned, with how each turned out.
	LastWeek []map[string]any `json:"last_week,omitempty"`
	// LastWeekActual is what was actually recorded — including sessions that
	// were never planned. Without it the model sees a plan and its statuses
	// but not the training: it cannot tell that an "easy" run was run hard,
	// or that a missed swim was replaced by an unplanned ride.
	LastWeekActual []map[string]any `json:"last_week_actual,omitempty"`
	// Compliance over the recent block, so a pattern is visible rather than
	// just one week's outcome.
	Compliance []map[string]any `json:"recent_compliance,omitempty"`
	// ThisWeekSoFar is what has already happened in the week being planned —
	// sessions done, sessions missed, and unplanned training — when the week
	// is already underway.
	//
	// Regenerating on a Wednesday is not the same request as regenerating on
	// a Sunday. Without this the model rewrites days that have already been
	// lived, and the athlete sees Monday's completed run replaced by a plan
	// for Monday.
	ThisWeekSoFar []map[string]any `json:"this_week_so_far,omitempty"`
	// VolumeTrend is weekly hours across the lookback window, so the model can
	// see whether the athlete is building, holding, or sliding. recent_training
	// describes current form over eight weeks; this describes the shape of the
	// season.
	VolumeTrend []map[string]any `json:"volume_trend,omitempty"`
	// PlanFrom is the first day still to be planned. Empty when the whole
	// week is ahead.
	PlanFrom string `json:"plan_from,omitempty"`
	// DaysRemaining counts the days from PlanFrom to the end of the week,
	// so the model can size the week to what is left rather than to seven
	// days it does not have.
	DaysRemaining int `json:"days_remaining,omitempty"`
	// Disciplines says which specific disciplines this athlete's calendar
	// does not justify — rucking without a hunt, swimming without a
	// triathlon. Empty when everything is justified.
	Disciplines *DisciplineGuidance `json:"discipline_guidance,omitempty"`
	// UpcomingEvents is everything on the calendar ahead of this week,
	// whether or not a training block has been built for any of it.
	//
	// Mode is decided by the block, not by the events — a week with no block
	// is a maintenance week. But saying "no event on the calendar" to someone
	// with a 70.3 twelve weeks out is false, and it produces a week that
	// ignores the thing they are actually training for. The model needs to
	// know the difference between "nothing to train for" and "something to
	// train for that nobody has planned yet".
	UpcomingEvents []map[string]any `json:"upcoming_events,omitempty"`
	// PastEventReviews are how their latest events went, in their words, so
	// the next plan learns from them (event_review.go).
	PastEventReviews []map[string]any `json:"past_event_reviews,omitempty"`
	// Goals are the athlete's current goals — what they are training toward
	// beyond any one event: a strength number, a body-composition change, a
	// skill, a habit. Past and inactive goals are left out.
	//
	// They are what lets the planner decide the week's shape itself rather
	// than following a fixed template: someone whose only goal is a first
	// pull-up and someone with a 70.3 in twelve weeks need different weeks
	// even at the same hours, and nothing else in the brief says which this
	// is.
	Goals []map[string]any `json:"goals,omitempty"`
	// CanAsk says the athlete is at the screen and can answer questions
	// before the week is saved. False when weeks are written unattended
	// (filling a block, the weekly revision), where a question would have
	// nobody to answer it and the model must decide on its own.
	CanAsk bool `json:"can_ask,omitempty"`
	// Background marks a week written with nobody waiting for it, so its
	// model calls queue behind the ones somebody is.
	Background bool `json:"-"`
	// Call is who the week's model calls are for (call_log.go).
	Call Call `json:"-"`
	// Conversation is the chat before AthleteRequest, for reading it
	// (plan_chat.go).
	Conversation []ChatTurn `json:"-"`
	// Answers are the athlete's replies to questions the planner asked on
	// an earlier round, paired with the questions. They are as strong as
	// AthleteRequest: the planner asked because it could not tell.
	Answers []WeekAnswer `json:"answers_to_your_questions,omitempty"`
	// ReferenceWorkouts are sessions from the coach's library chosen for
	// this athlete and this week, as models of how a session should be
	// written. See library.go.
	ReferenceWorkouts []map[string]any `json:"reference_workouts,omitempty"`
	// Library is every workout in it that suits this athlete and week, for a
	// session to use whole (menu.go). Not sent to the planner as it is.
	Library []LibraryWorkout `json:"-"`
	// Training is what the logged workouts say about the next ones
	// (progress.go). Nil when there is nothing to go on.
	Training *TrainingState `json:"-"`
	// Priorities is how this week divides between the athlete's objectives —
	// which leads, each one's phase and share of the hours, the hours by
	// sport, and the rules for how they coexist. Computed in Go from dates
	// and priorities (timeline.go); the model writes sessions to it.
	Priorities *WeekFocus `json:"priorities,omitempty"`
	// SeasonOutline is the timeline from this week on, as windows, so the
	// model can see where the week sits in the season.
	SeasonOutline []OutlineWindow `json:"season_outline,omitempty"`
	// AthleteRequest is what the athlete typed into the generate dialog —
	// "fewer swims, more bikes", "keep Saturday free", "my knee is sore".
	// Their own words rather than a parsed intent: the model reads nuance
	// that a set of toggles would throw away, and "I'd like to swim less
	// while my shoulder settles" says more than swim_count: 1.
	AthleteRequest string `json:"athlete_request,omitempty"`
	// PreviousProposal is a week already shown to the athlete that they have
	// asked to change. Present only when iterating; without it the model
	// rewrites from scratch and discards everything they did not object to.
	PreviousProposal []PlannedSession `json:"previous_proposal,omitempty"`
	// Corrections are what Go's checks found wrong with PreviousProposal,
	// in numbers: hours off the target, sessions outside the windows, time
	// off the priorities split. Set only on the one revision pass
	// (corrections.go).
	Corrections []string `json:"corrections,omitempty"`
	// Benchmarks are field tests the block schedules this week, each to be
	// written as its own session with test_kind set (benchmarks.go).
	Benchmarks []map[string]any `json:"benchmarks,omitempty"`
	// Performance is what the athlete's tests say about intensity — power,
	// pace and load zones — so sessions can be prescribed in numbers. Only
	// what has been measured is present; `missing` lists the rest.
	Performance map[string]any `json:"performance,omitempty"`
	// Preferences are the athlete's standing instructions — session-count
	// bounds per discipline and notes in their own words. They hold every
	// week, unlike AthleteRequest, which is this week's ask.
	Preferences  *PlanPreferences  `json:"athlete_preferences,omitempty"`
	Availability []DayAvailability `json:"days"`
	Venues       []map[string]any  `json:"venues"`
	Units        string            `json:"units"`
	Note         string            `json:"note,omitempty"`
}

// WeekQuestion is something the planner needs the athlete to answer before
// it can write a week it is confident in. Same shape as onboarding's, so the
// interface renders both the same way.
type WeekQuestion struct {
	ID       string   `json:"id"`
	Question string   `json:"question"`
	Why      string   `json:"why,omitempty"`
	Options  []string `json:"options,omitempty"`
}

// WeekAnswer is one answered question, sent back with the next round.
type WeekAnswer struct {
	Question string `json:"question"`
	Answer   string `json:"answer"`
}

// DayAvailability is one day's windows, as the model sees them.
type DayAvailability struct {
	Date    string   `json:"date"`
	Weekday string   `json:"weekday"`
	Windows []string `json:"windows"`
	Note    string   `json:"note,omitempty"`
}

// BuildWeekBrief assembles everything needed to write one week. feedback is
// what the athlete said about their logged workouts, by activity.
func BuildWeekBrief(weekStart string, user User, block *TrainingBlock,
	bw *BlockWeek, ev *Event, acts []Activity, lastWeek []PlannedSession,
	shifts map[string]Shift, blocks []CalendarBlock, now time.Time,
	feedback map[int]workoutFeedback) WeekBrief {

	b := WeekBrief{WeekStart: weekStart, Units: user.Units, Experience: user.Experience}

	if bw != nil {
		b.Mode = "block"
		b.Phase = string(bw.Phase)
		b.TargetHours = bw.Hours
		b.Focus = bw.Focus
		b.Recovery = bw.Recovery
		b.WeekIndex = bw.Index
		if block != nil {
			b.TotalWeeks = len(block.Weeks)
			b.BlockIntent = block.Intent
		}
		if ev != nil {
			weeksOut := 0
			if d, err := time.Parse("2006-01-02", ev.Date); err == nil {
				if ws, err2 := time.Parse("2006-01-02", weekStart); err2 == nil {
					weeksOut = int(d.Sub(ws).Hours() / 24 / 7)
				}
			}
			b.Event = map[string]any{
				"name": ev.Name, "kind": ev.Kind, "date": ev.Date,
				"weeks_away": weeksOut,
			}
		}
	} else {
		// Maintenance: the target is what they have been doing, not what some
		// default thinks they should. Their own trailing average is the only
		// honest answer to "how much is normal for this person".
		b.Mode = "maintenance"
		b.MaintenanceHours = maintenanceHours(acts, user, now)
		b.Note = "No training block covers this week. Hold current fitness " +
			"rather than build. If upcoming_events is not empty, say so in the " +
			"summary: the athlete has something to train for and no plan built " +
			"toward it yet."
	}

	b.RecentByDisc = summariseTrainingByDiscipline(acts, user, now)

	// Last week's actual sessions, so the model progresses rather than
	// restarts. Without this every generated week looks like week one.
	for _, s := range lastWeek {
		m := map[string]any{
			"date": s.Date, "sport": s.Sport, "duration_min": s.DurationMin,
			"intensity": s.Intensity, "title": s.Title, "status": s.Status,
			"key": s.Key,
		}
		// The planned distance, so a "modified" swim can be read against the
		// distance recorded in last_week_actual rather than guessed at.
		if s.DistanceM > 0 {
			m["distance"] = FormatDistance(s.DistanceM, s.Sport)
		}
		// Say whether a status came from a matched activity or from the
		// athlete saying so — "completed" means something different when
		// nothing was recorded against it.
		if s.LinkedActivity != nil {
			m["matched_activity"] = true
		} else if isDoneStatus(s.Status) {
			m["marked_by_hand"] = true
		}
		// The athlete's own reason, where they gave one. "Missed, was ill" and
		// "missed, no time" call for opposite responses next week, and nothing
		// else in the brief can tell them apart.
		if s.StatusNote != "" {
			m["reason"] = s.StatusNote
		}
		// How the workout felt, in their words: the numbers say a session was
		// done as planned, not that it left them wrecked or wanting more.
		if s.LinkedActivity != nil {
			feedback[*s.LinkedActivity].addTo(m)
		}
		b.LastWeek = append(b.LastWeek, m)
	}

	// What was actually recorded in the week just gone, planned or not.
	//
	// Sessions carry a status, but a status is a verdict rather than the
	// evidence behind it. "modified" does not say whether they went harder or
	// shorter, and an unplanned ride does not appear in the plan at all — yet
	// both change what next week should be.
	if prevStart, err := time.Parse("2006-01-02", weekStart); err == nil {
		from := prevStart.AddDate(0, 0, -7)
		linked := map[int]bool{}
		for _, s := range lastWeek {
			if s.LinkedActivity != nil {
				linked[*s.LinkedActivity] = true
			}
		}
		for _, a := range acts {
			if a.StartTime.Before(from) || !a.StartTime.Before(prevStart) {
				continue
			}
			m := map[string]any{
				"date":         LocalDate(a.StartTime),
				"sport":        a.Sport,
				"duration_min": a.DurationS / 60,
				"intensity":    a.Intensity,
				"name":         a.Name,
				"planned":      linked[a.ID] || a.PlannedSessionID != nil,
			}
			if a.DistanceM > 0 {
				m["distance"] = FormatDistance(a.DistanceM, a.Sport)
			}
			if a.AvgHR > 0 {
				m["avg_hr"] = a.AvgHR
			}
			if a.ElevGainM > 0 {
				m["elevation_gain_ft"] = int(MetresToFeet(a.ElevGainM))
			}
			// A planned one has its feedback on its session in last_week.
			if !linked[a.ID] {
				feedback[a.ID].addTo(m)
			}
			b.LastWeekActual = append(b.LastWeekActual, m)
		}
	}

	b.Availability = dayWindows(weekStart, user, shifts, blocks)

	// Venues with what each is good and bad for, which is what actually stops
	// the model putting intervals on an indoor trainer.
	//
	// Only the sports in play. The full catalogue was a quarter of the brief,
	// and most of it described disciplines this athlete is not doing — ruck
	// venues for someone the same brief tells not to ruck. Every irrelevant
	// token is one the model reads before it can start writing.
	relevant := map[string]bool{}
	for _, d := range b.RecentByDisc {
		if disc, _ := d["discipline"].(string); disc != "" {
			relevant[disc] = true
		}
	}
	// Whatever the block is built around, even if they have not done it
	// recently — a 70.3 needs pool venues from the first week.
	if ev != nil {
		for _, se := range ev.SubEvents {
			relevant[se.Discipline] = true
		}
	}
	for _, s := range lastWeek {
		relevant[s.Sport] = true
	}
	// Discouraged disciplines are dropped by pruneVenues once the guidance is
	// known — it is assigned after this function returns.
	//
	// An empty set means we know nothing yet; send everything rather than
	// leave the model with no venue to choose.
	sendAll := len(relevant) == 0

	for _, v := range Venues {
		if !sendAll && !relevant[v.Sport] {
			continue
		}
		m := map[string]any{
			"id": v.ID, "label": v.Label, "sport": v.Sport,
			"preferred": v.Preference == 1, "indoor": v.Indoor,
		}
		if len(v.GoodFor) > 0 {
			m["good_for"] = v.GoodFor
		}
		if len(v.PoorFor) > 0 {
			m["poor_for"] = v.PoorFor
		}
		if v.Note != "" {
			m["note"] = v.Note
		}
		b.Venues = append(b.Venues, m)
	}
	return b
}

// dayWindows lists each day of the week and when training can happen.
func dayWindows(weekStart string, user User, shifts map[string]Shift,
	blocks []CalendarBlock) []DayAvailability {

	start, err := time.Parse("2006-01-02", weekStart)
	if err != nil {
		return nil
	}
	end := start.AddDate(0, 0, 6)
	windows := Availability(start, end, user, shifts, blocks)

	byDate := map[string][]string{}
	for _, w := range windows {
		byDate[w.Date] = append(byDate[w.Date], w.Start+"–"+w.End)
	}

	var out []DayAvailability
	for d := start; !d.After(end); d = d.AddDate(0, 0, 1) {
		key := d.Format("2006-01-02")
		day := DayAvailability{
			Date: key, Weekday: d.Format("Monday"), Windows: byDate[key],
		}
		if len(day.Windows) == 0 {
			day.Windows = []string{}
			day.Note = "no training time"
		}
		// Say what the shift means, not just that there is one. The windows
		// around a twelve-hour shift look usable and are not: that time
		// competes with sleep, and a model reading only "night shift" will
		// happily plan a tempo ride into it.
		switch shifts[key].ShiftType {
		case "night12":
			day.Note = "NIGHT SHIFT — 12 hours. Easy and short only, or rest."
		case "day12":
			day.Note = "DAY SHIFT — 12 hours. Easy and short only, or rest."
		case "pto":
			day.Note = "off work — full day available"
		}
		out = append(out, day)
	}
	return out
}

// maintenanceHours is the weekly volume that holds current fitness.
//
// Their own trailing 8-week average, which is by definition the load their
// current fitness sits on. Nudged toward their stated typical week when the
// recent window is unusually low — a fortnight off with a cold should not
// permanently reset what "normal" means.
func maintenanceHours(acts []Activity, user User, now time.Time) float64 {
	since := now.AddDate(0, 0, -56)
	mins := 0
	for _, a := range acts {
		if !a.StartTime.Before(since) {
			mins += a.DurationS / 60
		}
	}
	recent := float64(mins) / 60 / 8

	typical := user.TypicalWeeklyHours
	switch {
	case recent <= 0 && typical > 0:
		return typical
	case recent <= 0:
		return 4
	case typical > 0 && recent < typical*0.6:
		// Well below normal: split the difference rather than locking in a
		// dip, but do not jump straight back to full volume either.
		return round1((recent + typical) / 2)
	default:
		return round1(recent)
	}
}

// WeekResult is what the model returns.
type WeekResult struct {
	Sessions []PlannedSession `json:"sessions"`
	Summary  string           `json:"summary"`
	Notes    []string         `json:"notes,omitempty"`
	// Questions the planner wants answered. With sessions, the week is its
	// best guess and the answers refine it; without, it could not write a
	// sensible week until it knows.
	Questions []WeekQuestion `json:"questions,omitempty"`
	Provider  string         `json:"provider,omitempty"`
	Model     string         `json:"model,omitempty"`
	CostUSD   float64        `json:"cost_usd,omitempty"`
	Stubbed   bool           `json:"stubbed"`
	// StubReason says why the built-in generator was used instead of a model.
	//
	// The fallback exists so a planner outage still produces a usable week,
	// but a silent fallback is worse than a failure: the athlete gets "ruck 34
	// min / moderate ruck for 34 minutes" where they expected a written
	// session, with nothing to explain it. Earlier in this project the same
	// silence hid a schema bug for hours behind plausible-looking output.
	StubReason string `json:"stub_reason,omitempty"`
	// Corrections are what Go's checks found wrong with the model's first
	// week; Revised says the model's revision was better and is this week.
	Corrections []string `json:"corrections,omitempty"`
	Revised     bool     `json:"revised,omitempty"`
	// Templated counts sessions the split planner's writer left on their
	// built-in text (write.go).
	Templated int `json:"templated,omitempty"`
}

// ValidateWeekSessions checks and repairs a model-written week.
//
// Dates outside the week and durations of zero are structural errors, fixed
// silently. Everything else — sessions outside an available window, too many
// key sessions — is left alone and surfaced by EvaluateWeek as a warning,
// because those can be deliberate.
func ValidateWeekSessions(sessions []PlannedSession, weekStart string) ([]PlannedSession, []string) {
	return validateWeekSessionsFrom(sessions, weekStart, "")
}

// validateWeekSessionsFrom is ValidateWeekSessions with a floor on the dates
// it will accept.
//
// planFrom is the first day still to be planned when a week is regenerated
// mid-week. The brief tells the model not to plan into days that have already
// passed; this makes it true regardless, because a session dated last Monday
// would otherwise replace training the athlete already did.
func validateWeekSessionsFrom(sessions []PlannedSession, weekStart, planFrom string) ([]PlannedSession, []string) {
	start, err := time.Parse("2006-01-02", weekStart)
	if err != nil {
		return sessions, nil
	}
	end := start.AddDate(0, 0, 6)
	var problems []string
	var out []PlannedSession

	for _, s := range sessions {
		d, derr := time.Parse("2006-01-02", s.Date)
		if derr != nil || d.Before(start) || d.After(end) {
			// A session outside the week it belongs to would silently land in
			// another week's calendar; drop rather than move, because which
			// day was meant is a guess.
			problems = append(problems, fmt.Sprintf(
				"dropped %q: date %q is outside the week", s.Title, s.Date))
			continue
		}
		if planFrom != "" && s.Date < planFrom {
			problems = append(problems, fmt.Sprintf(
				"dropped %q: %s has already passed", s.Title, s.Date))
			continue
		}
		if s.DurationMin <= 0 {
			problems = append(problems, fmt.Sprintf(
				"dropped %q: no duration", s.Title))
			continue
		}
		if s.StartTime == "" {
			s.StartTime = "06:00"
		}
		if s.Intensity == "" {
			s.Intensity = "easy"
		}
		out = append(out, s)
	}
	return out, problems
}

// SortSessions orders sessions by date then start time, which is the order
// every view expects.
func SortSessions(s []PlannedSession) {
	sort.SliceStable(s, func(i, j int) bool {
		if s[i].Date != s[j].Date {
			return s[i].Date < s[j].Date
		}
		return s[i].StartTime < s[j].StartTime
	})
}

// StubWeek generates a week without a model.
//
// The fallback when no planner is configured or the call fails. It is
// deliberately plain: it distributes the target hours across the disciplines
// the athlete already trains, places sessions in real availability windows,
// and respects the 48-hour spacing rule. What it cannot do is write a session
// worth reading — "45 min easy" rather than a described workout — which is
// exactly the difference a model makes here.
func StubWeek(b WeekBrief) *WeekResult {
	hours := b.TargetHours
	if hours <= 0 {
		hours = b.MaintenanceHours
	}
	if hours <= 0 {
		hours = 5
	}
	if b.Recovery {
		hours *= 0.7
	}
	// A week already underway gets what is left of it, not a whole week
	// packed into the remaining days — the planner evaluation caught this
	// fallback putting 6.5 hours into three days.
	if b.PlanFrom != "" && b.DaysRemaining > 0 && b.DaysRemaining < 7 {
		hours = hours * float64(b.DaysRemaining) / 7
	}

	// Share out by what they actually do, so a swimmer does not get handed a
	// running week.
	share := map[string]float64{}
	total := 0.0
	for _, d := range b.RecentByDisc {
		disc, _ := d["discipline"].(string)
		mins, _ := d["weekly_minutes"].(int)
		if disc == "" || mins <= 0 {
			continue
		}
		share[disc] = float64(mins)
		total += float64(mins)
	}
	// When the goal timeline has split the week, follow its split: it is
	// what the athlete is training for, where recent training is only what
	// they happened to do.
	if b.Priorities != nil && len(b.Priorities.SportShares) > 0 {
		share, total = map[string]float64{}, 0
		for d, v := range b.Priorities.SportShares {
			share[d] = v
			total += v
		}
	}
	// Drop disciplines the athlete's calendar does not justify.
	//
	// The share is derived from recent training, and recent training carries
	// whatever the last plan prescribed — so an athlete who was handed rucks
	// by mistake keeps being handed rucks, and the fallback quietly launders
	// the original error into a habit. The brief already says which
	// disciplines are unjustified; the built-in generator has to honour it
	// the same way the model is asked to.
	if b.Disciplines != nil {
		for _, d := range b.Disciplines.Discouraged {
			if v, ok := share[d]; ok {
				delete(share, d)
				total -= v
			}
		}
	}

	if total <= 0 {
		// Nothing usable left. Fall back to a general aerobic mix, minus
		// anything still discouraged.
		share = map[string]float64{"run": 3, "bike": 2, "swim": 1}
		if b.Disciplines != nil {
			for _, d := range b.Disciplines.Discouraged {
				delete(share, d)
			}
		}
		total = 0
		for _, v := range share {
			total += v
		}
		if total <= 0 {
			share, total = map[string]float64{"run": 1}, 1
		}
	}

	// Days with the most room first, so long sessions land where they fit.
	type slot struct {
		date    string
		window  string
		minutes int
	}
	var slots []slot
	for _, d := range b.Availability {
		best, bestMin := "", 0
		for _, w := range d.Windows {
			var s, e string
			if _, err := fmt.Sscanf(w, "%5s–%5s", &s, &e); err != nil {
				continue
			}
			if m := minutesBetween(s, e); m > bestMin {
				best, bestMin = s, m
			}
		}
		if bestMin >= 30 {
			slots = append(slots, slot{d.Date, best, bestMin})
		}
	}
	if len(slots) == 0 {
		return &WeekResult{Stubbed: true, Model: "deterministic",
			Summary: "No availability this week — nothing was scheduled."}
	}

	var sessions []PlannedSession
	budget := int(hours * 60)
	i := 0
	// Disciplines in a fixed order, so the same brief always gives the same
	// week: map order would deal out the days differently on every call.
	discs := make([]string, 0, len(share))
	for d := range share {
		discs = append(discs, d)
	}
	sort.Strings(discs)
	for _, disc := range discs {
		weight := share[disc]
		discMin := int(float64(budget) * weight / total)
		if discMin < 20 {
			continue
		}
		// Two or three sessions per discipline rather than one long one:
		// frequency holds fitness better, which matters most in maintenance.
		n := 2
		if discMin > 180 {
			n = 3
		}
		// Too little for two sessions is still one: a small share is a
		// discipline being kept alive, not one to drop.
		if discMin/n < 20 {
			n = 1
		}
		per := discMin / n
		for k := 0; k < n && i < len(slots); k++ {
			s := slots[i%len(slots)]
			i++
			dur := per
			if dur > s.minutes {
				dur = s.minutes
			}
			if dur < 20 {
				continue
			}
			intensity := "easy"
			if k == 0 && !b.Recovery {
				intensity = "moderate"
			}
			sessions = append(sessions, PlannedSession{
				Date: s.date, StartTime: usualStart(b, s.date, dur, s.window), Sport: disc,
				DurationMin: dur, Intensity: intensity,
				Title:       fmt.Sprintf("%s %d min", disc, dur),
				Description: fmt.Sprintf("%s %s for %d minutes.", intensity, disc, dur),
				Key:         k == 0 && !b.Recovery,
			})
		}
	}

	summary := fmt.Sprintf("Generated %d sessions (~%.1fh) without a model.",
		len(sessions), hours)
	if b.Mode == "maintenance" {
		summary += " Maintenance week held at recent volume."
	}
	return &WeekResult{
		Sessions: sessions, Summary: summary, Stubbed: true,
		Model: "deterministic",
		Notes: []string{"Generated by the built-in planner — sessions are outlines, not written workouts."},
	}
}

// GenerateWeekInput is everything needed to write one week, resolved by the
// caller so the generator itself does no store lookups. Filling a whole block
// means calling this many times, and re-reading the store each time would be
// both slow and subtly wrong — sessions written for week 3 must be visible as
// "last week" when week 4 is generated.
type GenerateWeekInput struct {
	WeekStart  string
	User       User
	Block      *TrainingBlock
	BlockWeek  *BlockWeek
	Event      *Event
	Activities []Activity
	LastWeek   []PlannedSession
	// Existing is what the week already holds. Work that is done, or on a
	// day gone by, is planned around.
	Existing []PlannedSession
	Shifts   map[string]Shift
	Blocks   []CalendarBlock
	Now      time.Time
	// Call groups this week's model calls with a larger run's. Unset, the
	// week is a run of its own.
	Call Call
}

// GenerateOneWeek writes a single week, falling back to the built-in generator
// when no planner is configured or the call fails.
//
// Returns the sessions unscored and unsaved — assigning ids, venues and
// vectors is the caller's job, because a caller filling twenty weeks needs to
// do it once at the end rather than per week.
func (a *API) GenerateOneWeek(in GenerateWeekInput) (*WeekResult, []string) {
	in.Event = a.weekEvent(in.User.ID, in.BlockWeek, in.Event)
	feedback := feedbackByActivity(a.workoutLogs(in.User.ID))
	brief := BuildWeekBrief(in.WeekStart, in.User, in.Block, in.BlockWeek,
		in.Event, in.Activities, in.LastWeek, in.Shifts, in.Blocks, in.Now, feedback)
	brief.Compliance = complianceSummary(a.complianceFor(in.User.ID, PlanningLookbackWeeks))
	brief.VolumeTrend = summariseVolumeTrend(in.Activities, in.WeekStart, PlanningLookbackWeeks)
	events, goals := a.liveEvents(in.User.ID), a.liveGoals(in.User.ID)
	brief.Disciplines = disciplineGuidanceOrNil(events, goals...)
	brief.Performance = a.performanceFor(in.User.ID, in.User)
	brief.Preferences = a.preferencesFor(in.User.ID)
	pruneVenues(&brief)
	brief.UpcomingEvents = upcomingEventsFor(events, in.WeekStart)
	brief.PastEventReviews = a.pastEventReviews(in.User.ID)
	brief.Goals = goalsForBrief(goals, events)
	a.attachFocus(in.User.ID, &brief)
	a.attachBenchmarks(in.User.ID, &brief, in.BlockWeek)
	a.attachLibrary(&brief, in.Event)

	// A week already under way is planned from today, around what is done.
	today, weekEnd := in.Now.Format("2006-01-02"), addDays(in.WeekStart, 6)
	var kept []PlannedSession
	for _, s := range in.Existing {
		if isDoneStatus(s.Status) || s.Date < today {
			kept = append(kept, s)
		}
	}
	brief.Benchmarks = withoutKeptTests(brief.Benchmarks, kept)
	brief.Training = a.trainingState(in.User.ID, in.User, in.Block, in.WeekStart, in.LastWeek, kept)
	if today > in.WeekStart && today <= weekEnd {
		brief.PlanFrom = today
		brief.DaysRemaining = daysBetweenDates(today, weekEnd) + 1
		brief.ThisWeekSoFar = summariseWeekSoFar(in.Existing, in.Activities, in.WeekStart, today, feedback)
		brief.Availability = markPastDaysUnavailable(brief.Availability, today)
	}

	brief.Background = true
	brief.Call = in.Call
	// The same path as the week dialog: the same planner, and the same
	// correction pass.
	setup := &weekPlanSetup{user: in.User, weekStart: in.WeekStart, weekEnd: weekEnd, block: in.Block,
		bw: in.BlockWeek, ev: in.Event, kept: kept, inWeek: in.Existing, brief: brief, shifts: in.Shifts,
		now: in.Now, events: events, goals: goals}
	result := a.runWeekGeneration(in.User.ID, setup, brief)
	// Nobody is at the screen to answer: a week written unattended decides
	// for itself, so any questions are dropped.
	result.Questions = nil

	sessions, problems := validateWeekSessionsFrom(result.Sessions, in.WeekStart, brief.PlanFrom)
	result.Sessions = sessions

	// Advisory, like every other planning rule: the athlete may have asked for
	// the session, and one inappropriate discipline is not a reason to discard
	// an otherwise good week. Surfacing it is enough.
	problems = append(problems,
		UnjustifiedSessions(sessions, events, goals...)...)

	return result, problems
}

// FillBlockResult reports what filling a block produced.
type FillBlockResult struct {
	WeeksFilled  int              `json:"weeks_filled"`
	WeeksSkipped int              `json:"weeks_skipped"`
	Sessions     []PlannedSession `json:"-"`
	CostUSD      float64          `json:"cost_usd"`
	Stubbed      bool             `json:"stubbed"`
	Problems     []string         `json:"problems,omitempty"`
	// PerWeek is a short summary per week, so a caller can show progress
	// without re-deriving it from the sessions.
	PerWeek []FilledWeek `json:"weeks"`
}

// FilledWeek summarises one generated week.
type FilledWeek struct {
	WeekStart string  `json:"week_start"`
	Index     int     `json:"index"`
	Phase     string  `json:"phase"`
	Sessions  int     `json:"sessions"`
	Hours     float64 `json:"hours"`
	Summary   string  `json:"summary,omitempty"`
	Failed    bool    `json:"failed,omitempty"`
}

// complianceSummary reduces compliance records to what a planner needs.
//
// The full struct carries vectors and per-status counts; a model writing next
// week needs the shape of recent adherence, not the arithmetic behind it. One
// pattern matters most: someone at 60% for three weeks needs a smaller plan,
// not the same plan again.
func complianceSummary(cs []Compliance) []map[string]any {
	out := make([]map[string]any, 0, len(cs))
	for _, c := range cs {
		out = append(out, complianceFacts(c))
	}
	return out
}

// complianceFacts is one week of compliance as a model reads it. Shared by
// the week brief and the revision brief so the two never describe the same
// week differently.
func complianceFacts(c Compliance) map[string]any {
	m := map[string]any{
		"week_start":     c.WeekStart,
		"completion_pct": round1(c.CompliancePct),
		"planned":        c.Planned,
		"completed":      c.Completed,
		"missed":         c.Missed,
		// What was asked for against what was actually done, in hours. The
		// session tally alone read a ten-hour week of unmatched training as
		// "0 completed", and the revision cut the plan accordingly.
		"planned_hours": round1(float64(c.PlannedMinutes) / 60),
		"actual_hours":  round1(float64(c.ActualMinutes) / 60),
	}
	// Done, just not as prescribed — still done. Omitting it made a week of
	// modified sessions look like a week of nothing.
	if c.Modified > 0 {
		m["modified"] = c.Modified
	}
	if c.Substituted > 0 {
		m["substituted"] = c.Substituted
	}
	if c.NotMotivated > 0 {
		m["missed_not_motivated"] = c.NotMotivated
	}
	if c.Unplanned > 0 {
		m["unplanned_sessions"] = c.Unplanned
		m["unplanned_hours"] = round1(float64(c.UnplannedMinutes) / 60)
	}
	if len(c.MinutesBySport) > 0 {
		m["actual_minutes_by_sport"] = c.MinutesBySport
	}
	if c.KeySessions > 0 {
		m["key_sessions"] = fmt.Sprintf("%d/%d", c.KeySessionsHit, c.KeySessions)
	}
	// Whether they did more or less than asked, which completion percent
	// alone cannot say.
	if c.LoadRatio > 0 {
		m["load_vs_planned"] = round2(c.LoadRatio)
	}
	if c.OffPlan {
		m["off_plan"] = true
	}
	return m
}

// upcomingEventsFor summarises what the athlete has ahead of a given week.
//
// Independent of whether a training block exists: a block is a plan, an event
// is a fact, and the brief needs the fact even when nobody has made the plan.
// Past events are dropped — they carry no information for next week — and the
// list is capped because a model writing one week does not need a five-year
// calendar.
func upcomingEventsFor(events []Event, weekStart string) []map[string]any {
	start, err := time.Parse("2006-01-02", weekStart)
	if err != nil {
		return nil
	}

	type dated struct {
		ev Event
		d  time.Time
	}
	var future []dated
	for _, e := range events {
		d, err := time.Parse("2006-01-02", e.Date)
		if err != nil || eventIsPast(e, weekStart) {
			continue
		}
		future = append(future, dated{e, d})
	}
	sort.Slice(future, func(i, j int) bool { return future[i].d.Before(future[j].d) })

	const maxEvents = 5
	out := make([]map[string]any, 0, maxEvents)
	for i, f := range future {
		if i >= maxEvents {
			break
		}
		days := int(f.d.Sub(start).Hours() / 24)
		out = append(out, map[string]any{
			"name": f.ev.Name, "kind": f.ev.Kind, "date": f.ev.Date,
			"priority":   f.ev.Priority,
			"days_away":  days,
			"weeks_away": days / 7,
		})
		// What the athlete wrote about it — "drawing a late-season elk tag",
		// "hilly, usually hot" — which is often what decides how to train.
		if f.ev.Notes != "" {
			out[len(out)-1]["notes"] = f.ev.Notes
		}
		if f.ev.EndDate != "" && f.ev.EndDate != f.ev.Date {
			out[len(out)-1]["end_date"] = f.ev.EndDate
		}
		if days < 0 {
			out[len(out)-1]["in_progress"] = true
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// PlanningLookbackWeeks is how far back the week planner looks.
//
// Twenty weeks rather than four: a month shows whether last week went well,
// but not whether the athlete has been building for a season or grinding
// through the same 60% compliance since June. Long-running patterns — a
// discipline quietly dropped, volume that never actually ramps, the same day
// missed every week — only become visible over a block-length window, and
// they are exactly what should change the next week.
const PlanningLookbackWeeks = 20

// volumeTrendDetailWeeks is how many of the most recent weeks carry a
// per-sport breakdown. Beyond this the weekly hours alone carry the trend.
const volumeTrendDetailWeeks = 8

// summariseWeekSoFar describes the part of the week that has already happened.
//
// Regenerating mid-week is a different request from regenerating on a Sunday:
// Monday's completed run is history, Tuesday's missed swim is information, and
// neither should be rewritten. Without this the model was handed a blank seven
// days and planned over training the athlete had already done.
func summariseWeekSoFar(sessions []PlannedSession, acts []Activity,
	weekStart, today string, feedback map[int]workoutFeedback) []map[string]any {

	weekEnd := addDays(weekStart, 6)
	linked := map[int]bool{}

	var out []map[string]any
	for _, s := range sessions {
		if s.Date < weekStart || s.Date > weekEnd || s.Date >= today {
			continue
		}
		m := map[string]any{
			"date": s.Date, "sport": s.Sport, "title": s.Title,
			"duration_min": s.DurationMin, "intensity": s.Intensity,
			"status": s.Status,
		}
		if s.Key {
			m["key"] = true
		}
		if s.StatusNote != "" {
			m["reason"] = s.StatusNote
		}
		if s.LinkedActivity != nil {
			linked[*s.LinkedActivity] = true
			feedback[*s.LinkedActivity].addTo(m)
		}
		out = append(out, m)
	}

	// Training they chose to do that was never planned. It still costs them
	// something, and a week planned as though it did not happen is too big.
	//
	// An activity that reconciliation has not matched yet may well be the
	// session listed above it — same sport, same day. Rather than guess (which
	// is the linker's job, not this summary's), it is flagged so the model
	// does not read one session as two and size the rest of the week down.
	plannedSameDay := map[string]bool{}
	for _, m := range out {
		d, _ := m["date"].(string)
		sp, _ := m["sport"].(string)
		plannedSameDay[d+"|"+sp] = true
	}
	for _, a := range acts {
		d := LocalDate(a.StartTime)
		if d < weekStart || d > weekEnd || d >= today || linked[a.ID] {
			continue
		}
		m := map[string]any{
			"date": d, "sport": a.Sport, "title": a.Name,
			"duration_min": a.DurationS / 60,
			"status":       "unplanned",
		}
		if plannedSameDay[d+"|"+a.Sport] {
			m["note"] = "may be the planned session above, not yet matched"
		}
		feedback[a.ID].addTo(m)
		out = append(out, m)
	}

	sort.Slice(out, func(i, j int) bool {
		di, _ := out[i]["date"].(string)
		dj, _ := out[j]["date"].(string)
		return di < dj
	})
	if len(out) == 0 {
		return nil
	}
	return out
}

// markPastDaysUnavailable closes the days that have already gone.
//
// The days stay in the list — the model should see that Monday existed and
// what happened on it — but with no windows and a note, so nothing gets
// planned into a day the athlete cannot train on any more.
func markPastDaysUnavailable(days []DayAvailability, today string) []DayAvailability {
	for i := range days {
		if days[i].Date >= today {
			continue
		}
		days[i].Windows = []string{}
		days[i].Note = "already passed — do not plan anything here"
	}
	return days
}

// summariseVolumeTrend describes weekly hours across the lookback window.
//
// Deliberately separate from recent_training, which covers eight weeks because
// it is describing current *form* — widening that would dilute the volume
// estimate with last season and produce weeks sized for a fitness the athlete
// no longer has.
//
// This answers a different question: is the athlete building, holding, or
// sliding? Four weeks cannot tell those apart. Twenty can, and the answer
// should change what next week looks like — someone whose volume has been
// flat since June does not need another flat week.
func summariseVolumeTrend(acts []Activity, weekStart string, weeks int) []map[string]any {
	start, err := time.Parse("2006-01-02", weekStart)
	if err != nil || weeks <= 0 {
		return nil
	}

	// Bucket by the Sunday that opens each week, so the buckets line up with
	// every other week boundary in the app.
	mins := map[string]int{}
	byDisc := map[string]map[string]int{}
	for _, a := range acts {
		d, err := time.ParseInLocation("2006-01-02", LocalDate(a.StartTime), time.Local)
		if err != nil {
			continue
		}
		ws, _ := WeekBounds(d)
		key := ws.Format("2006-01-02")
		if a.Sport != sportWalk { // listed below, but not training hours
			mins[key] += a.DurationS / 60
		}
		if byDisc[key] == nil {
			byDisc[key] = map[string]int{}
		}
		byDisc[key][a.Sport] += a.DurationS / 60
	}

	var out []map[string]any
	for i := weeks; i >= 1; i-- {
		ws := start.AddDate(0, 0, -7*i).Format("2006-01-02")
		m, ok := mins[ws]
		if !ok {
			// A week with nothing recorded is itself information — a gap, not
			// an absence of data — so it is reported rather than skipped.
			out = append(out, map[string]any{"week_start": ws, "hours": 0.0})
			continue
		}
		entry := map[string]any{
			"week_start": ws,
			"hours":      round1(float64(m) / 60),
		}
		// Per-sport detail only for the recent weeks. Twenty weeks of it was a
		// third of the entire brief, and the older half answers a question
		// hours alone already answer — whether the athlete is building or
		// sliding. What they were doing five months ago in what proportion
		// does not change next week.
		if i <= volumeTrendDetailWeeks {
			if d := byDisc[ws]; len(d) > 0 {
				entry["minutes_by_sport"] = d
			}
		}
		out = append(out, entry)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// perWeekGenerationCostUSD is what one generated week has been costing.
//
// Derived from observed spend rather than the token budget: the WEEK route is
// Sonnet at high effort, and adaptive thinking means a call routinely uses
// most of its 8,000-token budget, billed as output. Roughly $0.10 a week at
// current rates.
//
// A rough number is the point. Nobody needs four decimal places to decide
// whether to fill twenty-six weeks; they need to know it is dollars and not
// cents before they click, which is the thing that was missing when a single
// onboarding quietly spent several dollars.
const perWeekGenerationCostUSD = 0.10

// EstimateFillCost is roughly what filling a block will cost.
func EstimateFillCost(weeks int) float64 {
	if weeks <= 0 {
		return 0
	}
	return round2(float64(weeks) * perWeekGenerationCostUSD)
}

// pruneVenues drops venues for disciplines the athlete's calendar does not
// justify.
//
// Runs after Disciplines is set, which is after BuildWeekBrief returns. Sending
// ruck venues to someone the same brief tells not to ruck is contradictory as
// well as wasteful.
func pruneVenues(b *WeekBrief) {
	if b.Disciplines == nil || len(b.Disciplines.Discouraged) == 0 {
		return
	}
	drop := map[string]bool{}
	for _, d := range b.Disciplines.Discouraged {
		drop[d] = true
	}
	kept := b.Venues[:0]
	for _, v := range b.Venues {
		if sp, _ := v["sport"].(string); drop[sp] {
			continue
		}
		kept = append(kept, v)
	}
	b.Venues = kept
}

// redactWeekFreeText strips identity from the parts of a week brief the
// athlete wrote: event names and notes, goals, their request, and their
// answers. Everything else in the brief is numbers and dates.
func redactWeekFreeText(red *Redactor, b *WeekBrief) {
	for i := range b.UpcomingEvents {
		b.UpcomingEvents[i] = red.RedactMap(b.UpcomingEvents[i])
	}
	for i := range b.PastEventReviews {
		b.PastEventReviews[i] = red.RedactMap(b.PastEventReviews[i])
	}
	for i := range b.Goals {
		b.Goals[i] = red.RedactMap(b.Goals[i])
	}
	for i := range b.ReferenceWorkouts {
		b.ReferenceWorkouts[i] = red.RedactMap(b.ReferenceWorkouts[i])
	}
	b.Library = append([]LibraryWorkout(nil), b.Library...)
	for i := range b.Library {
		w := &b.Library[i]
		w.Title, w.Description, w.Notes = red.Text(w.Title), red.Text(w.Description), red.Text(w.Notes)
	}
	redactFocus(red, b)
	b.Preferences = red.Preferences(b.Preferences)
	b.AthleteRequest = red.Text(b.AthleteRequest)
	b.BlockIntent = red.Text(b.BlockIntent)
	b.LastWeek = redactFeedback(red, b.LastWeek)
	b.LastWeekActual = redactFeedback(red, b.LastWeekActual)
	for i := range b.Answers {
		b.Answers[i].Question = red.Text(b.Answers[i].Question)
		b.Answers[i].Answer = red.Text(b.Answers[i].Answer)
	}
	b.LastWeek = redactFeedback(red, b.LastWeek)
	b.LastWeekActual = redactFeedback(red, b.LastWeekActual)
	b.ThisWeekSoFar = redactFeedback(red, b.ThisWeekSoFar)
}

// redactFeedback redacts the athlete's words on their workouts. The sessions
// are copied, not changed, as the unredacted brief is still the caller's.
func redactFeedback(red *Redactor, sessions []map[string]any) []map[string]any {
	if sessions == nil {
		return nil
	}
	out := make([]map[string]any, len(sessions))
	for i, m := range sessions {
		out[i] = m
		if f, ok := m["feedback"].(string); ok {
			out[i] = maps.Clone(m)
			out[i]["feedback"] = red.Text(f)
		}
	}
	return out
}

// restoreWeekQuestions puts real names back into the planner's questions,
// which are shown to the athlete as written.
func restoreWeekQuestions(red *Redactor, res *WeekResult) {
	for i := range res.Questions {
		q := &res.Questions[i]
		q.Question = red.Restore(q.Question)
		q.Why = red.Restore(q.Why)
		for j := range q.Options {
			q.Options[j] = red.Restore(q.Options[j])
		}
	}
	for i := range res.Notes {
		res.Notes[i] = red.Restore(res.Notes[i])
	}
}
