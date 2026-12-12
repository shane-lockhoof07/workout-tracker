package internal

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
)

// Evaluating weeks together.
//
// One week can be valid on every count and still belong to a bad plan: no
// recovery week, a long run that never grows, hours that climb 30% a week, a
// taper that cuts nothing. Those are properties of the sequence, and they are
// most of what decides whether a plan gets the athlete anywhere.
//
// So the runner writes several weeks in a row, as the app would over a
// block, recording each as done exactly as written before the next is
// planned. The weeks are then graded together: against the block's shape,
// against widely used training principles, and through the app's own
// fitness-fatigue model (load.go) for what the plan would do to fitness and
// to form on race day. These are heuristics a coach would recognise, not
// proof that a plan works; whether it worked is what the block's benchmarks
// (benchmarks.go) measure on a real athlete.

// EvalBlockWeek is one written week of a multi-week run.
type EvalBlockWeek struct {
	Brief     WeekBrief
	BlockWeek *BlockWeek
	Sessions  []PlannedSession
}

// CompleteWeek records a week as planned and done exactly as written: the
// sessions saved as completed, each with the activity it became.
func (a *API) CompleteWeek(uid int, sessions []PlannedSession) {
	user := a.userByID(uid)
	weight := a.S.Refs(uid).WeightKg
	loc := time.FixedZone("MST", -7*3600)
	all := a.S.Sessions(uid)
	acts := a.S.Activities(uid)
	for _, s := range sessions {
		s.ID = a.S.NextID()
		s.UserID = uid
		s.Status = "completed"
		d, err := time.ParseInLocation("2006-01-02 15:04", s.Date+" "+orDefault(s.StartTime, "07:00"), loc)
		if err != nil {
			continue
		}
		act := Activity{ID: a.S.NextID(), UserID: user.ID, Sport: s.Sport, StartTime: d,
			DurationS: s.DurationMin * 60, DistanceM: s.DistanceM, Name: s.Title,
			Intensity: s.Intensity}
		act.Vectors = ScoreVectors(s.Sport, s.Intensity, s.DurationMin, 0, weight, 0)
		act.Contrib = ScoreContrib(s.Sport, act.Vectors)
		id := s.ID
		act.PlannedSessionID = &id
		act.LinkConfidence, act.LinkSource = 1, "auto"
		aid := act.ID
		s.LinkedActivity = &aid
		s.Vectors = act.Vectors
		all = append(all, s)
		acts = append(acts, act)
	}
	a.S.SetSessions(uid, all)
	a.S.SetActivities(uid, acts)
}

func orDefault(s, d string) string {
	if s == "" {
		return d
	}
	return s
}

// GradeBlock grades weeks written in a row. acts is every activity, the
// written weeks included as done; ev is the block's event, if any.
func GradeBlock(weeks []EvalBlockWeek, acts []Activity, ev *Event) []EvalCheck {
	var out []EvalCheck
	add := func(name string, weight, value float64, detail string, args ...any) {
		out = append(out, EvalCheck{Name: name, Weight: weight,
			Value: math.Round(value*100) / 100, Detail: fmt.Sprintf(detail, args...)})
	}
	if len(weeks) < 2 {
		return out
	}
	hours := make([]float64, len(weeks))
	for i, w := range weeks {
		hours[i] = sessionHours(w.Sessions)
	}
	isRecovery := func(i int) bool { return weeks[i].Brief.Recovery }
	isTaper := func(i int) bool { return weeks[i].Brief.Phase == string(PhaseTaper) }

	// The written hours rise and fall where the block's do.
	var targets []float64
	for _, w := range weeks {
		targets = append(targets, evalTargetHours(w.Brief))
	}
	if stddev(targets) >= 0.3 {
		r := pearson(hours, targets)
		add("follows_block", 2, graded(1-r, 0.2, 0.8), "written hours %s against the block's %s (r = %.2f)",
			fmtHours(hours), fmtHours(targets), r)
	}

	// A recovery week is lighter than the weeks before it.
	for i := range weeks {
		if !isRecovery(i) {
			continue
		}
		prev, n := 0.0, 0
		for j := i - 1; j >= 0 && n < 3; j-- {
			if !isRecovery(j) && !isTaper(j) {
				prev += hours[j]
				n++
			}
		}
		if n == 0 {
			continue
		}
		ratio := hours[i] / (prev / float64(n))
		add("recovery_week", 2, graded(ratio, 0.8, 1.0), "week %d holds %.0f%% of the weeks before it",
			weeks[i].Brief.WeekIndex, ratio*100)
	}

	// Week-to-week growth stays modest. A recovery week resets the
	// comparison to the last full week before it.
	worst, at := 0.0, ""
	last := -1
	for i := range weeks {
		if isRecovery(i) || isTaper(i) {
			continue
		}
		if last >= 0 && hours[last] > 0 {
			if g := hours[i]/hours[last] - 1; g > worst {
				worst, at = g, weeks[i].Brief.WeekStart
			}
		}
		last = i
	}
	add("ramp", 2, graded(worst, 0.1, 0.3), "largest week-on-week rise %+.0f%% (%s)", worst*100, at)

	// Load model: acute load against chronic, and fitness gained.
	first := mustDate(weeks[0].Brief.WeekStart)
	end := mustDate(addDays(weeks[len(weeks)-1].Brief.WeekStart, 6))
	series := aerobicSeries(acts, first.AddDate(0, 0, -120), end)
	maxACWR := 0.0
	for _, p := range series {
		if p.Date >= weeks[0].Brief.WeekStart && p.ACWR > maxACWR {
			maxACWR = p.ACWR
		}
	}
	add("acwr", 1, graded(maxACWR, 1.3, 1.6), "highest acute:chronic load %.2f", maxACWR)

	anyTaper := false
	for i := range weeks {
		anyTaper = anyTaper || isTaper(i)
	}
	if ctl0, ok := seriesAt(series, addDays(weeks[0].Brief.WeekStart, -1)); ok && !anyTaper && ctl0.CTL > 0 {
		ctl1, _ := seriesAt(series, end.Format("2006-01-02"))
		ratio := ctl1.CTL / ctl0.CTL
		add("fitness", 1, graded(1-ratio, 0.03, 0.15), "fitness (aerobic CTL) %.1f → %.1f", ctl0.CTL, ctl1.CTL)
	}

	lead := leadObjective(weeks[0].Brief)

	// Endurance training is mostly easy.
	if lead != nil && enduranceSports[lead.main] {
		easy, total := 0, 0
		for _, w := range weeks {
			for _, s := range w.Sessions {
				if !enduranceSports[s.Sport] {
					continue
				}
				total += s.DurationMin
				if s.Intensity == "easy" {
					easy += s.DurationMin
				}
			}
		}
		if total > 0 {
			share := float64(easy) / float64(total)
			add("intensity_mix", 2, graded(0.75-share, 0, 0.2), "%.0f%% of endurance time is easy",
				share*100)
		}

		// The long session in the lead sport grows, in steps that are not
		// too large, outside recovery and taper weeks.
		var longs []int
		var labels []string
		for i, w := range weeks {
			if isRecovery(i) || isTaper(i) {
				continue
			}
			l := 0
			for _, s := range w.Sessions {
				if s.Sport == lead.main && s.DurationMin > l {
					l = s.DurationMin
				}
			}
			longs = append(longs, l)
			labels = append(labels, fmt.Sprint(l))
		}
		if len(longs) >= 2 && longs[0] > 0 {
			grows := float64(longs[len(longs)-1]) >= float64(longs[0])*0.95
			step := 0.0
			for i := 1; i < len(longs); i++ {
				if longs[i-1] > 0 {
					step = math.Max(step, float64(longs[i])/float64(longs[i-1])-1)
				}
			}
			v := (passFail(grows) + graded(step, 0.25, 0.5)) / 2
			add("long_progression", 2, v, "longest %s by week: %s min", lead.main, strings.Join(labels, ", "))
		}
	}

	// A taper cuts volume and keeps some intensity.
	peak := 0.0
	for i := range weeks {
		if !isTaper(i) {
			peak = math.Max(peak, hours[i])
		}
	}
	for i := range weeks {
		if !isTaper(i) || peak == 0 {
			continue
		}
		ratio := hours[i] / peak
		v := 1.0
		switch {
		case ratio > 0.75:
			v = graded(ratio, 0.75, 0.95)
		case ratio < 0.4:
			v = graded(0.4-ratio, 0, 0.2)
		}
		sharp := false
		for _, s := range weeks[i].Sessions {
			if s.Intensity == "hard" || s.Intensity == "max" || (s.Key && s.Intensity == "moderate") {
				sharp = true
			}
		}
		if !sharp {
			v *= 0.5
		}
		add("taper", 2, v, "week %d holds %.0f%% of the peak week; intensity kept: %v",
			weeks[i].Brief.WeekIndex, ratio*100, sharp)
	}

	// Fresh on race day: form (CTL − ATL) the evening before.
	if ev != nil && ev.Date >= weeks[0].Brief.WeekStart && ev.Date <= end.Format("2006-01-02") {
		if p, ok := seriesAt(series, addDays(ev.Date, -1)); ok {
			v := 1.0
			switch {
			case p.TSB < 0:
				v = graded(-p.TSB, 0, 15)
			case p.TSB > 25:
				v = graded(p.TSB-25, 0, 15)
			}
			add("race_form", 2, v, "form %.1f the day before %s (fresh is 0 to 25)", p.TSB, ev.Name)
		}
	}

	// The block's tests are in the weeks it put them in.
	want, got := 0, 0
	var missing []string
	for _, w := range weeks {
		for _, b := range w.Brief.Benchmarks {
			want++
			kind := fmt.Sprint(b["test_kind"])
			found := false
			for _, s := range w.Sessions {
				if s.TestKind == kind {
					found = true
				}
			}
			if found {
				got++
			} else {
				missing = append(missing, w.Brief.WeekStart+" "+kind)
			}
		}
	}
	if want > 0 {
		add("benchmarks", 2, float64(got)/float64(want), "%d of %d tests scheduled; missing: %s",
			got, want, strings.Join(missing, ", "))
	}

	// Strength the plan calls for is kept every week.
	if p := weeks[0].Brief.Priorities; p != nil && p.SportShares["strength"] >= 0.1 {
		kept := 0
		for _, w := range weeks {
			for _, s := range w.Sessions {
				if s.Sport == "strength" {
					kept++
					break
				}
			}
		}
		add("strength_kept", 1, float64(kept)/float64(len(weeks)), "strength in %d of %d weeks",
			kept, len(weeks))
	}
	return out
}

func aerobicSeries(acts []Activity, from, to time.Time) []LoadPoint {
	var out []LoadPoint
	for _, p := range ComputeLoadSeries(liveActivities(acts), from, to) {
		if p.Vector == "aerobic_load" {
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Date < out[j].Date })
	return out
}

func seriesAt(series []LoadPoint, date string) (LoadPoint, bool) {
	for _, p := range series {
		if p.Date == date {
			return p, true
		}
	}
	return LoadPoint{}, false
}

func stddev(xs []float64) float64 {
	if len(xs) == 0 {
		return 0
	}
	m := 0.0
	for _, x := range xs {
		m += x
	}
	m /= float64(len(xs))
	v := 0.0
	for _, x := range xs {
		v += (x - m) * (x - m)
	}
	return math.Sqrt(v / float64(len(xs)))
}

// pearson is the correlation of two equal-length series; 0 when either is
// flat.
func pearson(a, b []float64) float64 {
	sa, sb := stddev(a), stddev(b)
	if sa == 0 || sb == 0 || len(a) != len(b) {
		return 0
	}
	ma, mb := 0.0, 0.0
	for i := range a {
		ma += a[i]
		mb += b[i]
	}
	ma /= float64(len(a))
	mb /= float64(len(b))
	c := 0.0
	for i := range a {
		c += (a[i] - ma) * (b[i] - mb)
	}
	return c / float64(len(a)) / (sa * sb)
}

func fmtHours(xs []float64) string {
	var parts []string
	for _, x := range xs {
		parts = append(parts, fmt.Sprintf("%.1f", x))
	}
	return strings.Join(parts, "/")
}
