package internal

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
)

// Validation for model-designed training blocks.
//
// The model designs the arc; this checks it against the constraints that are
// not matters of judgment — ramp rate, recovery spacing, taper shape, dates.
//
// These are advisory, like the sequence rules: a block that trips one is shown
// with a warning, not rejected. The reason is the same. A model that knows the
// athlete is coming off a layoff might legitimately hold volume flat for four
// weeks, which trips "no recovery week in the first four" for a good reason.
// Blocking it would substitute a rule's judgment for the model's, and the rule
// knows less.
//
// The exception is structural damage — a week with negative hours, weeks out of
// order, a taper that never ends. Those are not judgment calls, they are a
// malformed plan, and RepairBlock fixes them silently because there is nothing
// for a human to decide.

// BlockWarning is one advisory finding about a block.
type BlockWarning struct {
	Week     int    `json:"week,omitempty"`
	Rule     string `json:"rule"`
	Severity string `json:"severity"` // mild | moderate | strong
	Message  string `json:"message"`
}

// MaxWeeklyRampPct is how fast weekly volume may rise before the load starts
// outrunning connective-tissue adaptation. Ten percent is the number usually
// quoted; the evidence behind it is thin, but the direction is not. It was 8%
// for a margin, which held a trained athlete coming back from a race under
// the volume they had held weeks before; the recovery weeks every block keeps
// are the margin now.
const MaxWeeklyRampPct = 10.0

// ValidateBlock checks a designed block and returns advisory warnings.
func ValidateBlock(b TrainingBlock, ev *Event, user User) []BlockWarning {
	var out []BlockWarning
	if len(b.Weeks) == 0 {
		return []BlockWarning{{
			Rule: "empty_block", Severity: "strong",
			Message: "The block has no weeks.",
		}}
	}

	weeks := b.Weeks

	// Ramp rate. Compared against the biggest non-recovery week of the
	// previous four, not just the last one: a recovery week is a deliberate
	// dip, and so is the first week back from a hunt or an illness — and
	// returning to a load held a fortnight ago is not a ramp. Measured
	// against the week just before, a block that dropped for a hunt and came
	// back to its earlier level read as a 23% jump.
	for i, w := range weeks {
		if w.Recovery || w.Phase == PhaseTaper {
			continue
		}
		lastBuild := 0.0
		for j := i - 1; j >= 0 && j >= i-4; j-- {
			if weeks[j].Recovery || weeks[j].Phase == PhaseTaper {
				continue
			}
			lastBuild = math.Max(lastBuild, weeks[j].Hours)
		}
		if lastBuild > 0 && w.Hours > lastBuild {
			rise := (w.Hours - lastBuild) / lastBuild * 100
			// A tenth of an hour of slack: hours are kept to the tenth, and
			// two roundings can turn an 8% step into a 9% one.
			if rise > MaxWeeklyRampPct && w.Hours > lastBuild*(1+MaxWeeklyRampPct/100)+0.1001 {
				sev := "moderate"
				if rise > MaxWeeklyRampPct*2 {
					sev = "strong"
				}
				out = append(out, BlockWarning{
					Week: w.Index, Rule: "ramp_rate", Severity: sev,
					Message: fmt.Sprintf(
						"Week %d rises %.0f%% over the biggest recent build week (%.1fh to %.1fh). "+
							"Above about %.0f%% the load outpaces tendon and bone.",
						w.Index, rise, lastBuild, w.Hours, MaxWeeklyRampPct),
				})
			}
		}
	}

	// Recovery spacing. Four weeks of unbroken build is the usual limit; five
	// is where most people start accumulating rather than absorbing.
	consecutive := 0
	for _, w := range weeks {
		if w.Recovery || w.Phase == PhaseTaper {
			consecutive = 0
			continue
		}
		consecutive++
		if consecutive == 5 {
			out = append(out, BlockWarning{
				Week: w.Index, Rule: "recovery_spacing", Severity: "moderate",
				Message: fmt.Sprintf(
					"Weeks %d-%d are five consecutive build weeks with no down week.",
					w.Index-4, w.Index),
			})
		}
	}

	// Taper. Present, right length, and actually reducing volume. A block
	// that stops on the way to a distant event has not reached its taper.
	arcs := blockArcs(weeks)
	final := arcs[len(arcs)-1]
	if ev != nil && ev.Date <= addDays(weeks[len(weeks)-1].WeekStart, 7) {
		want := taperWeeks(ev)
		got := 0
		for _, w := range final {
			if w.Phase == PhaseTaper {
				got++
			}
		}
		if want > 0 && got == 0 {
			out = append(out, BlockWarning{
				Rule: "taper_missing", Severity: "strong",
				Message: fmt.Sprintf(
					"No taper before %s. This event usually wants %d week(s).",
					ev.Name, want),
			})
		} else if got > 0 && got != want {
			out = append(out, BlockWarning{
				Rule: "taper_length", Severity: "mild",
				Message: fmt.Sprintf(
					"Taper is %d week(s); %d is typical for this event. "+
						"Fine if deliberate.", got, want),
			})
		}

		// A taper that does not reduce volume is not a taper.
		peak := 0.0
		for _, w := range final {
			peak = math.Max(peak, w.Hours)
		}
		for _, w := range final {
			if w.Phase == PhaseTaper && peak > 0 && w.Hours > peak*0.85 {
				out = append(out, BlockWarning{
					Week: w.Index, Rule: "taper_volume", Severity: "moderate",
					Message: fmt.Sprintf(
						"Week %d is tapering but holds %.1fh against a %.1fh peak. "+
							"Volume should come down; intensity should not.",
						w.Index, w.Hours, peak),
				})
				break
			}
		}
	}

	// Volume against what this athlete actually does. A block averaging well
	// above their typical week is the single most common way a plan gets
	// abandoned.
	if user.TypicalWeeklyHours > 0 {
		total, n := 0.0, 0
		for _, w := range weeks {
			total += w.Hours
			n++
		}
		if n > 0 {
			avg := total / float64(n)
			if avg > user.TypicalWeeklyHours*1.35 {
				out = append(out, BlockWarning{
					Rule: "volume_vs_history", Severity: "moderate",
					Message: fmt.Sprintf(
						"The block averages %.1fh a week against a typical %.1fh. "+
							"That is a large step up to hold for %d weeks.",
						avg, user.TypicalWeeklyHours, n),
				})
			}
		}
	}

	for _, arc := range arcs {
		out = append(out, validateVolumeShape(arc)...)
		out = append(out, validatePhaseOrder(arc)...)
	}
	return out
}

// blockArcs splits a block into its builds: a new one starts after a taper,
// or where the weeks begin building toward something else. A block with a 10k
// in the middle of a marathon build is two arcs, and "returns to base after a
// later phase" is exactly right in the second.
func blockArcs(weeks []BlockWeek) [][]BlockWeek {
	var out [][]BlockWeek
	from := 0
	for i := 1; i < len(weeks); i++ {
		if (weeks[i-1].Phase == PhaseTaper && weeks[i].Phase != PhaseTaper) ||
			weeks[i-1].TowardKey != weeks[i].TowardKey {
			out = append(out, weeks[from:i])
			from = i
		}
	}
	return append(out, weeks[from:])
}

// validatePhaseOrder checks one build's phases: base before build before peak
// before taper. Going backwards is almost always a mistake.
func validatePhaseOrder(weeks []BlockWeek) []BlockWarning {
	var out []BlockWarning
	order := map[BlockPhase]int{
		PhaseBase: 0, PhaseBuild: 1, PhasePeak: 2, PhaseTaper: 3,
	}
	highest := -1
	for _, w := range weeks {
		if w.Recovery {
			continue // a recovery week sits inside whatever phase it interrupts
		}
		rank, ok := order[w.Phase]
		if !ok {
			continue
		}
		if rank < highest {
			out = append(out, BlockWarning{
				Week: w.Index, Rule: "phase_order", Severity: "mild",
				Message: fmt.Sprintf(
					"Week %d returns to %s after a later phase.", w.Index, w.Phase),
			})
			break
		}
		highest = rank
	}

	return out
}

// RepairBlock fixes structural problems in a model-designed block.
//
// Distinct from validation on purpose: these are not judgment calls a user
// could weigh, they are a malformed plan. Weeks out of order, negative hours,
// a missing date — none of those represent a coaching decision, so they are
// corrected quietly and the count is reported rather than shown as advice.
func RepairBlock(b *TrainingBlock, startWeek string, weekCount int) int {
	fixed := 0

	// Order by index, and renumber densely. A model that skips or repeats an
	// index would otherwise leave weeks that never match a date.
	sort.SliceStable(b.Weeks, func(i, j int) bool {
		return b.Weeks[i].Index < b.Weeks[j].Index
	})

	// Drop anything past the event: weeks after race day are not a plan.
	if weekCount > 0 && len(b.Weeks) > weekCount {
		b.Weeks = b.Weeks[:weekCount]
		fixed++
	}

	cur := startWeek
	for i := range b.Weeks {
		w := &b.Weeks[i]
		if w.Index != i+1 {
			w.Index = i + 1
			fixed++
		}
		// Dates are Go's to assign — the model reasons in week numbers, and a
		// date it invents is one more thing that can be wrong.
		if w.WeekStart != cur {
			w.WeekStart = cur
			fixed++
		}
		cur = addDays(cur, 7)

		if w.Hours < 0 {
			w.Hours = 0
			fixed++
		}
		// A blank phase breaks the UI's grouping; base is the safe default.
		if w.Phase == "" {
			w.Phase = PhaseBase
			fixed++
		}
		// A week the model describes as a down week is one. Unflagged, a
		// "deliberate down week to absorb the load" read as a build week that
		// sagged, then made the week after it look like a 36% jump. Only the
		// model's own words count here — inferring it from hours alone would
		// hide a week that was cut by mistake.
		if !w.Recovery && w.Phase != PhaseTaper && describesDownWeek(w.Focus+" "+w.Note) {
			w.Recovery = true
			fixed++
		}
	}

	if b.PeakHours <= 0 {
		for _, w := range b.Weeks {
			b.PeakHours = math.Max(b.PeakHours, w.Hours)
		}
		fixed++
	}
	return fixed
}

// addDays shifts a YYYY-MM-DD date. An unparseable date is returned unchanged
// rather than becoming the zero date, which would silently move a whole block
// to the year 1.
func addDays(date string, n int) string {
	t, err := time.Parse("2006-01-02", date)
	if err != nil {
		return date
	}
	return t.AddDate(0, 0, n).Format("2006-01-02")
}

// buildSagPct is how far a non-recovery training week may fall below the
// biggest training week before it before the arc is said to be sagging.
const buildSagPct = 15.0

// validateVolumeShape checks that the block's volume actually builds.
//
// The ramp check only looks upward. Nothing looked at a block going the
// wrong way — and successive weekly revisions took one from 9h build weeks
// to 3.5h, leaving a 9.8h taper as the biggest week of the plan, without a
// single warning. A block whose hours fall through the build, or whose
// taper outweighs its training, is not a periodised plan whatever its phase
// labels say.
func validateVolumeShape(weeks []BlockWeek) []BlockWarning {
	var out []BlockWarning

	trainingPeak, taperMax := 0.0, 0.0
	peakWeek := 0
	for _, w := range weeks {
		if w.Phase == PhaseTaper {
			taperMax = math.Max(taperMax, w.Hours)
			continue
		}
		if w.Hours > trainingPeak {
			trainingPeak, peakWeek = w.Hours, w.Index
		}
	}

	// The taper must come down from the biggest training week. The existing
	// taper_volume rule compares against the block's overall peak, which a
	// taper that is itself the peak satisfies trivially.
	if taperMax > 0 && trainingPeak > 0 && taperMax >= trainingPeak {
		out = append(out, BlockWarning{
			Rule: "taper_exceeds_build", Severity: "strong",
			Message: fmt.Sprintf(
				"The taper holds %.1fh but the biggest training week is %.1fh "+
					"(week %d). A taper is a reduction from the peak; this one is "+
					"the hardest week of the plan.", taperMax, trainingPeak, peakWeek),
		})
	}

	// Non-recovery training weeks well below the taper: the arc has been cut
	// out from under the race.
	if taperMax > 0 {
		low := 0
		first := 0
		for _, w := range weeks {
			if w.Phase == PhaseTaper || w.Recovery || w.Phase == PhaseBase {
				continue
			}
			if w.Hours < taperMax*0.75 {
				low++
				if first == 0 {
					first = w.Index
				}
			}
		}
		if low > 0 {
			out = append(out, BlockWarning{
				Week: first, Rule: "build_below_taper", Severity: "strong",
				Message: fmt.Sprintf(
					"%d build/peak week(s), from week %d, sit under three-quarters "+
						"of the taper's %.1fh. Build weeks should be the biggest in "+
						"the block.", low, first, taperMax),
			})
		}
	}

	// A sag through the training phases: a non-recovery week well below the
	// biggest one before it. Reported once, at the first sag.
	runningMax := 0.0
	for _, w := range weeks {
		if w.Phase == PhaseTaper {
			break
		}
		if w.Recovery {
			continue
		}
		if runningMax > 0 && w.Hours < runningMax*(1-buildSagPct/100) &&
			w.Phase != PhaseBase {
			out = append(out, BlockWarning{
				Week: w.Index, Rule: "build_sags", Severity: "moderate",
				Message: fmt.Sprintf(
					"Week %d (%s, %.1fh) is %.0f%% below an earlier %.1fh training "+
						"week without being a recovery week. Volume should rise "+
						"toward the peak, not fall.", w.Index, w.Phase, w.Hours,
					(1-w.Hours/runningMax)*100, runningMax),
			})
			break
		}
		runningMax = math.Max(runningMax, w.Hours)
	}

	// The biggest training week should be in build or peak. A block that
	// peaks in base has front-loaded its volume.
	for _, w := range weeks {
		if w.Index == peakWeek && w.Phase == PhaseBase && peakWeek > 0 {
			hasLater := false
			for _, x := range weeks {
				if x.Phase == PhaseBuild || x.Phase == PhasePeak {
					hasLater = true
				}
			}
			if hasLater {
				out = append(out, BlockWarning{
					Week: w.Index, Rule: "peak_in_base", Severity: "moderate",
					Message: fmt.Sprintf(
						"The biggest training week (%.1fh) is week %d, in base. "+
							"Build and peak weeks should carry more.", w.Hours, w.Index),
				})
			}
		}
	}
	return out
}

// describesDownWeek reports whether a week's own description says it is a
// recovery week.
func describesDownWeek(text string) bool {
	t := strings.ToLower(text)
	for _, m := range []string{"down week", "recovery week", "deload", "absorb", "reset week", "rest week"} {
		if strings.Contains(t, m) {
			return true
		}
	}
	return false
}

// ValidateBlockStart checks where a block begins against what the athlete
// has actually been doing.
//
// The ramp checks only compare weeks inside the block, so a block could open
// at twice the athlete's recent volume and pass every one of them — the
// first week is never compared to anything. That is the riskiest step in the
// plan: the body has adapted to the last month, not to the design.
//
// baseline is TrainingBaselineHours — the plan's own disciplines in full,
// other training at half credit. Zero skips the check: no data is not a
// reason to warn. Only the first training week from `from` onward is
// judged, so a block already under way is checked on what is next, not on
// a week already lived.
func ValidateBlockStart(weeks []BlockWeek, baseline float64, from string) []BlockWarning {
	if baseline <= 0 {
		return nil
	}
	for _, w := range weeks {
		if w.WeekStart < from || w.Recovery || w.Phase == PhaseTaper {
			continue
		}
		rise := (w.Hours - baseline) / baseline * 100
		if rise <= MaxWeeklyRampPct {
			return nil
		}
		sev := "moderate"
		if rise > MaxWeeklyRampPct*3 {
			sev = "strong"
		}
		return []BlockWarning{{
			Week: w.Index, Rule: "start_above_baseline", Severity: sev,
			Message: fmt.Sprintf(
				"Week %d opens at %.1fh against the %.1fh/week you have been doing "+
					"(swim, bike and run in full, other training at half) — %.0f%% more. "+
					"The first week is the biggest step in the plan; ease into it "+
					"and watch for anything that aches.",
				w.Index, w.Hours, baseline, rise),
		}}
	}
	return nil
}
