package internal

import (
	"fmt"
	"log"
	"math"
	"sort"
	"strings"
)

// Checking a model-written week against the numbers.
//
// Go computes the week's hours, the athlete's windows and the split between
// sports before the model writes anything. A model, a small local one most of
// all, does not always keep to them: the first runs of the evaluation set had
// 4.5 hours written for a beginner with 1.3 to spare, and weeks that gave the
// leading goal's sport a fraction of the time its priorities asked for.
//
// So the week comes back to Go, which measures it. Where it is off by more
// than judgment would explain, the model gets the week back once with what is
// wrong, in numbers, and revises it. Go keeps whichever version measures
// better: a revision that made things worse is thrown away.
//
// Only what Go can measure is corrected here. Whether the week honours "keep
// Saturday free" is the athlete's words, and stays the model's to read.

// maxCorrections bounds the list sent back: past a handful, the model fixes
// the first few and the rest is noise.
const maxCorrections = 8

// Thresholds past which a week is corrected. Looser than the evaluation's
// full marks: the point is to catch a week that is plainly off, not to
// argue with a model's reasonable choice.
const (
	correctHoursOff = 0.2  // hours more than 20% from the target
	correctSplitOff = 0.15 // 15% of the week's time in the wrong sport
	correctSportOff = 0.1  // a sport named when 10 points off its share
)

// weekCorrections measures a proposed week and says what to fix, with a
// measure of how far off it is overall (0 is nothing to fix). Sessions are
// as the planner returned them.
func (a *API) weekCorrections(uid int, setup *weekPlanSetup, brief WeekBrief,
	proposed []PlannedSession) ([]string, float64) {

	sessions, problems := validateWeekSessionsFrom(clonePlanned(proposed), setup.weekStart, brief.PlanFrom)
	if len(sessions) == 0 {
		return nil, 0
	}
	var out []string
	bad := 0.0

	for _, p := range problems {
		out = append(out, p)
		bad += 0.2
	}

	if target := evalTargetHours(brief); target > 0 {
		hours := sessionHours(sessions)
		if off := math.Abs(hours-target) / target; off > correctHoursOff {
			out = append(out, fmt.Sprintf("The week holds %.1f hours of training; it should hold about %.1f "+
				"(%.1f–%.1f). Change durations or the number of sessions to land in that range.",
				hours, target, target*0.9, target*1.1))
			bad += off
		}
	}

	windows := map[string][]string{}
	for _, d := range brief.Availability {
		windows[d.Date] = d.Windows
	}
	for _, s := range sessions {
		if startsInWindow(s, windows[s.Date]) {
			continue
		}
		name := strings.TrimSpace(s.Title)
		if name == "" {
			name = s.Sport
		}
		if len(windows[s.Date]) == 0 {
			out = append(out, fmt.Sprintf("%q on %s: the athlete has no time to train that day. "+
				"Move it to a day with a window, or drop it.", name, s.Date))
		} else {
			out = append(out, fmt.Sprintf("%q on %s starts at %s, outside the athlete's windows (%s). "+
				"Move it into one.", name, s.Date, s.StartTime, strings.Join(windows[s.Date], ", ")))
		}
		bad += 1.0 / float64(len(sessions))
	}

	if brief.Priorities != nil && len(brief.Priorities.SportShares) > 0 {
		week := weekSessionsWith(setup.kept, sessions)
		if tvd := shareDistance(week, brief.Priorities.SportShares); tvd > correctSplitOff {
			out = append(out, splitCorrection(week, brief.Priorities.SportShares))
			bad += tvd
		}
	}

	_, warnings := a.finishProposal(uid, setup, clonePlanned(sessions))
	for _, w := range warnings {
		if w.Rule == "focus_share" {
			continue // the split above says it in numbers
		}
		if w.Severity == "strong" || w.Rule == "preference_frequency" {
			out = append(out, w.Message)
			bad += 0.2
		}
	}

	if len(out) > maxCorrections {
		out = out[:maxCorrections]
	}
	return out, math.Round(bad*1000) / 1000
}

// splitCorrection names the sports furthest from their share, largest first.
func splitCorrection(week []PlannedSession, want map[string]float64) string {
	mins := map[string]float64{}
	total := 0.0
	for _, s := range week {
		if s.Status == "missed" || s.Archived {
			continue
		}
		mins[s.Sport] += float64(s.DurationMin)
		total += float64(s.DurationMin)
	}
	type gap struct {
		sport     string
		got, want float64
	}
	var gaps []gap
	seen := map[string]bool{}
	for sport, w := range want {
		seen[sport] = true
		gaps = append(gaps, gap{sport, mins[sport] / total, w})
	}
	for sport, m := range mins {
		if !seen[sport] {
			gaps = append(gaps, gap{sport, m / total, 0})
		}
	}
	sort.Slice(gaps, func(i, j int) bool {
		di, dj := math.Abs(gaps[i].got-gaps[i].want), math.Abs(gaps[j].got-gaps[j].want)
		if di != dj {
			return di > dj
		}
		return gaps[i].sport < gaps[j].sport
	})
	var parts []string
	for i, g := range gaps {
		// The week can be off across several sports with none of them off by
		// much: name the two furthest anyway, so the message is never empty.
		if math.Abs(g.got-g.want) < correctSportOff && (i >= 2 || len(parts) > 0) {
			continue
		}
		parts = append(parts, fmt.Sprintf("%s has %.0f%% of the time, the split asks for %.0f%%",
			g.sport, g.got*100, g.want*100))
	}
	return "The time by sport is off the priorities split: " + strings.Join(parts, "; ") +
		". Move time between sports to match it, keeping the leading goal's key sessions."
}

func clonePlanned(ss []PlannedSession) []PlannedSession {
	return append([]PlannedSession(nil), ss...)
}

// correctWeek sends a measurably-off week back to the model once, with what
// is wrong, and keeps whichever version measures better. The brief and the
// result are still redacted: names go back in after this.
func (a *API) correctWeek(uid int, setup *weekPlanSetup, brief WeekBrief, res *WeekResult,
	red *Redactor) *WeekResult {
	if a.Planner == nil {
		return res
	}
	if emptyWeek(brief, res) {
		return a.refillWeek(brief, res)
	}
	if a.NoWeekCorrections {
		return res
	}
	if len(res.Sessions) == 0 {
		return res
	}
	issues, bad := a.weekCorrections(uid, setup, brief, res.Sessions)
	if len(issues) == 0 {
		return res
	}
	// The checks read the kept sessions and the rules' messages too, which
	// are not redacted like the brief is.
	for i := range issues {
		issues[i] = red.Text(issues[i])
	}
	rb := brief
	rb.PreviousProposal = res.Sessions
	rb.Corrections = issues
	rb.CanAsk = false
	rev, err := a.Planner.For(rb.Call).GenerateWeek(rb)
	if err != nil || rev == nil || len(rev.Sessions) == 0 {
		if err != nil {
			log.Printf("week correction failed, keeping the first week: %v", err)
		}
		res.Corrections = issues
		return res
	}
	_, revBad := a.weekCorrections(uid, setup, brief, rev.Sessions)
	if revBad >= bad {
		res.CostUSD += rev.CostUSD
		res.Corrections = issues
		return res
	}
	rev.CostUSD += res.CostUSD
	rev.Questions = res.Questions
	rev.Corrections = issues
	rev.Revised = true
	return rev
}

// emptyWeek is a week with time to train that came back with no sessions and
// nothing asked: a model that wrote a summary and forgot the week.
func emptyWeek(brief WeekBrief, res *WeekResult) bool {
	return len(res.Sessions) == 0 && len(res.Questions) == 0 && evalTargetHours(brief) > 0
}

// refillWeek asks once more for a week that came back empty. If it is still
// empty, the result stays empty and the caller falls back to the built-in
// generator.
func (a *API) refillWeek(brief WeekBrief, res *WeekResult) *WeekResult {
	issue := fmt.Sprintf("The week came back with no sessions. The athlete has about %.1f hours "+
		"to train this week: write the sessions.", evalTargetHours(brief))
	rb := brief
	rb.Corrections = []string{issue}
	rb.CanAsk = false
	rev, err := a.Planner.For(rb.Call).GenerateWeek(rb)
	if err != nil || rev == nil || len(rev.Sessions) == 0 {
		if err != nil {
			log.Printf("empty week: asking again failed: %v", err)
		}
		res.Corrections = []string{issue}
		return res
	}
	rev.CostUSD += res.CostUSD
	rev.Corrections = []string{issue}
	rev.Revised = true
	return rev
}
