package internal

import (
	"fmt"
	"sort"
	"time"
)

// Sequence rules are ADVISORY. Nothing here refuses an arrangement or blocks a
// user action — violations lower a quality score and surface as warnings.
// Severity controls how loudly the UI complains and how strongly the solver
// avoids the violation. See docs/training-model.md §3, Sequence rules.

type Severity string

const (
	Mild     Severity = "mild"
	Moderate Severity = "moderate"
	Strong   Severity = "strong"
)

type SequenceRule struct {
	Name     string
	Severity Severity
	Weight   float64
	// Check returns a message when the rule is violated by the session at
	// index i within the ordered week, or "" when satisfied.
	Check func(sessions []PlannedSession, i int, ctx RuleContext) string
}

// RuleContext carries the surrounding state a rule may need.
type RuleContext struct {
	Shifts map[string]Shift // date -> shift
}

func isQuality(s PlannedSession) bool {
	return s.Intensity == "hard" || s.Intensity == "max"
}

func isEndurance(s PlannedSession) bool {
	switch s.Sport {
	case "run", "bike", "swim", "ruck", "hike":
		return true
	}
	return false
}

func hoursBetween(a, b PlannedSession) float64 {
	ta, e1 := time.Parse("2006-01-02 15:04", a.Date+" "+a.StartTime)
	tb, e2 := time.Parse("2006-01-02 15:04", b.Date+" "+b.StartTime)
	if e1 != nil || e2 != nil {
		return 999
	}
	d := tb.Sub(ta).Hours()
	if d < 0 {
		d = -d
	}
	return d
}

// Rules is the active rule set. In production this is a database table so the
// weights are tunable from the UI; here it is a slice for the demo.
var Rules = []SequenceRule{
	{
		Name: "48h_between_quality", Severity: Strong, Weight: 1.0,
		Check: func(ss []PlannedSession, i int, _ RuleContext) string {
			if i == 0 || !isQuality(ss[i]) || !isEndurance(ss[i]) {
				return ""
			}
			for j := i - 1; j >= 0; j-- {
				if isQuality(ss[j]) && isEndurance(ss[j]) {
					if h := hoursBetween(ss[j], ss[i]); h < 48 {
						return fmt.Sprintf("only %.0fh after %s — quality sessions want 48h apart", h, ss[j].Title)
					}
					break
				}
			}
			return ""
		},
	},
	{
		Name: "lift_after_key_run", Severity: Strong, Weight: 0.9,
		Check: func(ss []PlannedSession, i int, _ RuleContext) string {
			if ss[i].Sport != "strength" {
				return ""
			}
			for j := i + 1; j < len(ss); j++ {
				if ss[j].Key && isEndurance(ss[j]) {
					if h := hoursBetween(ss[i], ss[j]); h < 24 {
						return fmt.Sprintf("heavy lifting %.0fh before %s — lift after key sessions, not before", h, ss[j].Title)
					}
					break
				}
			}
			return ""
		},
	},
	{
		Name: "long_after_easy", Severity: Moderate, Weight: 0.8,
		Check: func(ss []PlannedSession, i int, _ RuleContext) string {
			if ss[i].DurationMin < 100 || i == 0 {
				return ""
			}
			prev := ss[i-1]
			if hoursBetween(prev, ss[i]) < 30 && (isQuality(prev) || prev.DurationMin >= 90) {
				return fmt.Sprintf("long session follows %s with little recovery", prev.Title)
			}
			return ""
		},
	},
	{
		Name: "72h_between_max_strength", Severity: Strong, Weight: 0.9,
		Check: func(ss []PlannedSession, i int, _ RuleContext) string {
			if ss[i].Sport != "strength" || ss[i].Intensity != "max" {
				return ""
			}
			for j := i - 1; j >= 0; j-- {
				if ss[j].Sport == "strength" && ss[j].Intensity == "max" {
					if h := hoursBetween(ss[j], ss[i]); h < 72 {
						return fmt.Sprintf("only %.0fh since the last max-effort lift", h)
					}
					break
				}
			}
			return ""
		},
	},
	{
		Name: "post_night_shift_recovery", Severity: Strong, Weight: 1.0,
		Check: func(ss []PlannedSession, i int, ctx RuleContext) string {
			s := ss[i]
			if !s.Key {
				return ""
			}
			// A night shift ending the morning of this session leaves no
			// meaningful recovery before a key effort.
			prevDay := ""
			if d, err := time.Parse("2006-01-02", s.Date); err == nil {
				prevDay = d.AddDate(0, 0, -1).Format("2006-01-02")
			}
			if sh, ok := ctx.Shifts[prevDay]; ok && sh.ShiftType == "night12" {
				if s.StartTime < "11:00" {
					return "key session shortly after a night shift ends — quality will be poor and injury risk higher"
				}
			}
			return ""
		},
	},
	{
		// Hard work on a 12-hour shift day.
		//
		// The window may exist — a day shift leaves an early morning, a night
		// shift leaves the middle of the day — but a quality session wedged
		// against twelve hours on your feet is one that gets skipped, done
		// badly, or done at a cost that shows up later in the week. Sequencing
		// is worth sacrificing to avoid it: a well-spaced plan nobody follows
		// is worth less than a compromised one they do.
		Name: "hard_session_on_shift_day", Severity: Strong, Weight: 1.1,
		Check: func(ss []PlannedSession, i int, ctx RuleContext) string {
			s := ss[i]
			if s.Intensity != "hard" && s.Intensity != "max" {
				return ""
			}
			sh, ok := ctx.Shifts[s.Date]
			if !ok || !isWorkingShift(sh.ShiftType) {
				return ""
			}
			return fmt.Sprintf(
				"%s session on a %s day — hard work either side of a twelve-hour "+
					"shift is rarely completed as written",
				s.Intensity, shiftLabel(sh.ShiftType))
		},
	},
	{
		// Long sessions on a shift day, for the same reason but on duration
		// rather than intensity. Two hours is where a session stops fitting
		// around a shift and starts competing with sleep.
		Name: "long_session_on_shift_day", Severity: Moderate, Weight: 0.9,
		Check: func(ss []PlannedSession, i int, ctx RuleContext) string {
			s := ss[i]
			if s.DurationMin < longOnShiftMin {
				return ""
			}
			sh, ok := ctx.Shifts[s.Date]
			if !ok || !isWorkingShift(sh.ShiftType) {
				return ""
			}
			return fmt.Sprintf(
				"%d min session on a %s day — long work around a twelve-hour "+
					"shift comes out of sleep",
				s.DurationMin, shiftLabel(sh.ShiftType))
		},
	},
	{
		// Total load across a shift day, so three "easy" hours does not slip
		// through by being no single long or hard session.
		Name: "shift_day_total_load", Severity: Mild, Weight: 0.6,
		Check: func(ss []PlannedSession, i int, ctx RuleContext) string {
			s := ss[i]
			sh, ok := ctx.Shifts[s.Date]
			if !ok || !isWorkingShift(sh.ShiftType) {
				return ""
			}
			// Only report once per day, on the first session of it.
			for j := 0; j < i; j++ {
				if ss[j].Date == s.Date {
					return ""
				}
			}
			total := 0
			for _, x := range ss {
				if x.Date == s.Date {
					total += x.DurationMin
				}
			}
			if total <= shiftDayTotalMin {
				return ""
			}
			return fmt.Sprintf(
				"%d min planned across a %s day — more than a twelve-hour shift "+
					"leaves room for",
				total, shiftLabel(sh.ShiftType))
		},
	},
	{
		// Two sessions in the same slot is a genuine collision rather than a
		// preference. It still does not block — but it must be visible and it
		// must cost score, otherwise a week can report 100% while unusable.
		Name: "session_overlap", Severity: Strong, Weight: 1.2,
		Check: func(ss []PlannedSession, i int, _ RuleContext) string {
			if i == 0 {
				return ""
			}
			prev := ss[i-1]
			if prev.Date != ss[i].Date {
				return ""
			}
			gap := minutesBetween(prev.StartTime, ss[i].StartTime)
			if gap < prev.DurationMin {
				if gap <= 0 {
					return fmt.Sprintf("overlaps %s — both start at %s", prev.Title, ss[i].StartTime)
				}
				return fmt.Sprintf("starts %dmin after %s begins, which runs %dmin",
					gap, prev.Title, prev.DurationMin)
			}
			return ""
		},
	},
	{
		Name: "no_consecutive_rest_middle", Severity: Mild, Weight: 0.5,
		Check: func(ss []PlannedSession, i int, _ RuleContext) string {
			if i == 0 {
				return ""
			}
			if hoursBetween(ss[i-1], ss[i]) > 60 {
				return "two clear days without training mid-week back-loads the remaining stimulus"
			}
			return ""
		},
	},
}

// EvaluateWeek scores an arrangement and collects its warnings. It never
// rejects: the caller always gets a usable result plus an honest assessment.
func EvaluateWeek(sessions []PlannedSession, ctx RuleContext) (float64, []Warning) {
	ordered := append([]PlannedSession(nil), sessions...)
	sort.Slice(ordered, func(i, j int) bool {
		return ordered[i].Date+ordered[i].StartTime < ordered[j].Date+ordered[j].StartTime
	})

	var warnings []Warning
	penalty := 0.0
	maxPenalty := 0.0

	for _, r := range Rules {
		// Each rule can fire once per session; normalise so a week with more
		// sessions is not automatically scored worse.
		maxPenalty += r.Weight
		fired := false
		for i := range ordered {
			if msg := r.Check(ordered, i, ctx); msg != "" {
				warnings = append(warnings, Warning{
					Rule: r.Name, Severity: string(r.Severity),
					Message: msg, Date: ordered[i].Date,
				})
				if !fired {
					penalty += r.Weight
					fired = true
				}
			}
		}
	}

	score := 1.0
	if maxPenalty > 0 {
		score = 1.0 - penalty/maxPenalty
	}
	if score < 0 {
		score = 0
	}
	return round2(score), warnings
}

// AvailabilityWindow is a span on a given day where training can happen.
type AvailabilityWindow struct {
	Date  string
	Start string
	End   string
}

// Availability derives training windows from work hours, shifts, and calendar
// blocks.
//
// The busy window is deliberately wider than the shift itself: getting ready,
// commuting, and winding down are real, and planning a session into them
// produces a schedule nobody follows.
//
//	Day shift    works 07:00-19:00, unavailable 06:00-20:00 → early only
//	Night shift  works 19:00-07:00, unavailable 18:00-08:00 → midday only
//	Desk job     unavailable 09:00-17:00 → before or after
func Availability(from, to time.Time, u User, shifts map[string]Shift, blocks []CalendarBlock) []AvailabilityWindow {
	byDate := map[string][]CalendarBlock{}
	for _, b := range blocks {
		byDate[b.Date] = append(byDate[b.Date], b)
	}

	// Outer bounds of a civilised training day. Nothing is scheduled outside
	// these regardless of how free the calendar looks.
	const dayStart, dayEnd = "04:30", "21:30"

	var out []AvailabilityWindow
	for d := from; !d.After(to); d = d.AddDate(0, 0, 1) {
		key := d.Format("2006-01-02")
		var busy [][2]string

		switch sh := shifts[key]; sh.ShiftType {
		case "day12":
			// Works 07:00-19:00; unavailable 06:00-20:00.
			busy = append(busy, [2]string{"06:00", "20:00"})
		case "night12":
			// Works 19:00-07:00; unavailable 18:00 through 08:00 the next
			// morning. The morning half belongs to this date.
			busy = append(busy, [2]string{dayStart, "08:00"})
			busy = append(busy, [2]string{"18:00", dayEnd})
		case "pto":
			// Free.
		default:
			// A night shift the previous evening runs into this morning.
			prev := d.AddDate(0, 0, -1).Format("2006-01-02")
			if p, ok := shifts[prev]; ok && p.ShiftType == "night12" {
				busy = append(busy, [2]string{dayStart, "08:00"})
			}
			// Ordinary working hours on weekdays for non-shift users.
			isWeekend := d.Weekday() == time.Saturday || d.Weekday() == time.Sunday
			if !isWeekend && !u.ShiftWorker && u.WorkStart != "" && u.WorkEnd != "" {
				busy = append(busy, [2]string{u.WorkStart, u.WorkEnd})
			}
		}

		for _, b := range byDate[key] {
			if b.Busy {
				busy = append(busy, [2]string{b.StartTime, b.EndTime})
			}
		}

		for _, w := range subtractBusy(key, dayStart, dayEnd, busy) {
			// A window shorter than half an hour is not a training slot.
			if minutesBetween(w.Start, w.End) >= 30 {
				out = append(out, w)
			}
		}
	}
	return out
}

// subtractBusy carves busy spans out of a day, returning what is left.
func subtractBusy(date, start, end string, busy [][2]string) []AvailabilityWindow {
	free := []AvailabilityWindow{{date, start, end}}
	for _, b := range busy {
		var next []AvailabilityWindow
		for _, w := range free {
			// No overlap.
			if b[1] <= w.Start || b[0] >= w.End {
				next = append(next, w)
				continue
			}
			if b[0] > w.Start {
				next = append(next, AvailabilityWindow{date, w.Start, b[0]})
			}
			if b[1] < w.End {
				next = append(next, AvailabilityWindow{date, b[1], w.End})
			}
		}
		free = next
	}
	return free
}

func minutesBetween(a, b string) int {
	ta, e1 := time.Parse("15:04", a)
	tb, e2 := time.Parse("15:04", b)
	if e1 != nil || e2 != nil {
		return 0
	}
	return int(tb.Sub(ta).Minutes())
}

// Reflow re-places sessions into available windows, preferring arrangements
// that satisfy the sequence rules. It ALWAYS returns an arrangement — when the
// best it can find scores poorly it says so and suggests escalation rather
// than withholding the result.
func Reflow(sessions []PlannedSession, windows []AvailabilityWindow, ctx RuleContext) SolveResult {
	// Order by how constrained each session is: key and long sessions first,
	// since they have the fewest viable slots.
	work := append([]PlannedSession(nil), sessions...)
	sort.SliceStable(work, func(i, j int) bool {
		if work[i].Key != work[j].Key {
			return work[i].Key
		}
		return work[i].DurationMin > work[j].DurationMin
	})

	type slot struct {
		date, start string
		used        bool
	}
	var slots []slot
	for _, w := range windows {
		slots = append(slots, slot{w.Date, w.Start, false})
	}

	placed := make([]PlannedSession, 0, len(work))
	for _, s := range work {
		best, bestScore := -1, -1.0
		for i, sl := range slots {
			if sl.used {
				continue
			}
			// Does the session fit the window?
			var winEnd string
			for _, w := range windows {
				if w.Date == sl.date && w.Start == sl.start {
					winEnd = w.End
					break
				}
			}
			if minutesBetween(sl.start, winEnd) < s.DurationMin {
				continue
			}

			cand := s
			cand.Date, cand.StartTime = sl.date, sl.start
			trial := append(append([]PlannedSession(nil), placed...), cand)
			sc, _ := EvaluateWeek(trial, ctx)
			// Prefer keeping a session near its original day, all else equal.
			if sl.date == s.Date {
				sc += 0.05
			}
			// Steer demanding work off shift days.
			//
			// The rules already penalise this through EvaluateWeek, but each
			// fires once per week — so with two hard sessions on shift days,
			// moving only the first shows no further gain and the second
			// stays put. An explicit per-slot preference makes every move
			// count, and it is worth more than day stickiness: better to
			// shift a session by a day than to leave it somewhere it will
			// not be done.
			if sh, ok := ctx.Shifts[sl.date]; ok && isWorkingShift(sh.ShiftType) {
				if s.Intensity == "hard" || s.Intensity == "max" {
					sc -= 0.30
				}
				if s.DurationMin >= longOnShiftMin {
					sc -= 0.20
				}
				if s.Key {
					sc -= 0.10
				}
			}
			if sc > bestScore {
				best, bestScore = i, sc
			}
		}
		if best >= 0 {
			slots[best].used = true
			s.Date, s.StartTime = slots[best].date, slots[best].start
		}
		// A session with no viable slot keeps its original placement rather
		// than being dropped — the user decides what to do with it.
		placed = append(placed, s)
	}

	sort.Slice(placed, func(i, j int) bool {
		return placed[i].Date+placed[i].StartTime < placed[j].Date+placed[j].StartTime
	})

	score, warnings := EvaluateWeek(placed, ctx)
	res := SolveResult{
		Sessions: placed, QualityScore: score, Warnings: warnings,
	}

	const escalateBelow = 0.70
	switch {
	case score >= 0.95:
		res.Explanation = "Rescheduled cleanly — no sequence conflicts."
	case score >= escalateBelow:
		res.Explanation = fmt.Sprintf("Rescheduled with %d advisory warning(s). The week still works.", len(warnings))
	default:
		res.SuggestEscalate = true
		res.EscalateReason = "The sessions fit, but the resulting order compromises the week's structure."
		res.Explanation = fmt.Sprintf(
			"Best arrangement scores %.0f%%. It's usable, but a full replan could restructure the week rather than just moving things.",
			score*100)
	}
	return res
}

// Thresholds for what a twelve-hour shift day can absorb.
//
// Deliberately generous rather than strict: these are advisory, and the point
// is to catch the plan that asks for a two-hour tempo ride before a night
// shift, not to police a 50-minute easy run someone genuinely wants to do.
const (
	// longOnShiftMin is where a session stops fitting around a shift and
	// starts competing with sleep.
	longOnShiftMin = 120
	// shiftDayTotalMin bounds everything planned on a shift day, so several
	// easy sessions cannot add up to a hard day by another name.
	shiftDayTotalMin = 150
)

// isWorkingShift reports whether a shift type means twelve hours at work.
//
// "off" and "pto" are shift records too — they say the person is free, and
// treating them as work would suppress training on exactly the days that have
// the most room for it.
func isWorkingShift(shiftType string) bool {
	return shiftType == "day12" || shiftType == "night12"
}

// shiftLabel names a shift for a warning message.
func shiftLabel(shiftType string) string {
	switch shiftType {
	case "day12":
		return "day-shift"
	case "night12":
		return "night-shift"
	default:
		return "shift"
	}
}
