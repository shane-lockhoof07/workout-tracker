package internal

import (
	"fmt"
	"math"
	"time"
)

// Where each goal is heading. What an athlete would do today says little about
// a race months off, so this carries the training on to the day, two ways:
// kept as it has been, and as the plan has it.

const (
	// trendPast is how many weeks back the trend line starts.
	trendPast = 12
	// taperHold is how many days fitness counts as kept, so that a taper reads
	// as arriving fresh and not as getting slower.
	taperHold = 21
	// planReach is how many weeks past the plan's end its last weeks are
	// carried on. Beyond that there is no plan to speak of.
	planReach = 8
	// closeEnough is the share of the goal time that is as good as there: the
	// projection is no finer than this.
	closeEnough = 0.01
	// maxTimeGain is as much as a leg's time is projected to improve. The rule
	// from training to time has no ceiling of its own, and promised ten minutes
	// off a half marathon in a season.
	maxTimeGain = 0.06
	// trendMoved is the change in projected time over four weeks that counts.
	trendMoved = 0.005
)

// GoalTrend is a timed goal's heading, in finish times.
type GoalTrend struct {
	TodayS int `json:"today_s"`
	// SameS is the time on the day if training stays as it has been, and PlanS
	// if the plan is followed, 0 when the plan doesn't reach the event.
	SameS     int         `json:"same_s"`
	PlanS     int         `json:"plan_s,omitempty"`
	GoalS     int         `json:"goal_s,omitempty"`
	Direction string      `json:"direction"` // up (getting faster) | flat | down
	Points    []GoalPoint `json:"points"`
	Legs      []TrendLeg  `json:"legs"`
}

// GoalPoint is one week on the line. Past weeks have only Past; this week has
// all of them, so the lines join.
type GoalPoint struct {
	Date  string `json:"date"`
	PastS int    `json:"past_s,omitempty"`
	SameS int    `json:"same_s,omitempty"`
	PlanS int    `json:"plan_s,omitempty"`
}

// TrendLeg is one sport's part: its time today, on the day, and wanted, with
// the minutes a week it gets now and at the height of the plan.
type TrendLeg struct {
	Sport  string `json:"sport"`
	TodayS int    `json:"today_s"`
	DayS   int    `json:"day_s"`
	GoalS  int    `json:"goal_s,omitempty"`

	NowMin  int `json:"now_min"`
	PlanMin int `json:"plan_min,omitempty"`
}

// fitnessPaths is discipline fitness by date: what it was, and where it goes.
type fitnessPaths struct {
	today            string
	past, same, plan map[string]map[string]float64
	planEnds         string // the last day the plan is carried to; "" without one
	planned          func(weekStart string) map[string]float64
}

// planPeak is a sport's best four weeks in the plan up to a day, in minutes a
// week. One big week is not what it builds to.
func (p fitnessPaths) planPeak(sport, day string) int {
	d, _ := time.Parse("2006-01-02", p.today)
	ws, _ := WeekBounds(d)
	var weeks []float64
	best := 0.0
	for ; ws.Format("2006-01-02") <= day; ws = ws.AddDate(0, 0, 7) {
		weeks = append(weeks, p.planned(ws.Format("2006-01-02"))[sport])
		last := weeks[max(0, len(weeks)-4):]
		sum := 0.0
		for _, m := range last {
			sum += m
		}
		best = math.Max(best, sum/float64(len(last)))
	}
	return int(math.Round(best))
}

// projectFitness carries fitness on to the last date. planned is the plan's
// minutes a sport for a week, or nil where it has none.
func projectFitness(acts []Activity, planned func(weekStart string) map[string]float64, planEnds, last string, now time.Time) fitnessPaths {
	p := fitnessPaths{today: now.Format("2006-01-02"), past: map[string]map[string]float64{},
		same: map[string]map[string]float64{}, plan: map[string]map[string]float64{}, planEnds: planEnds, planned: planned}
	for _, f := range ComputeDisciplineFitness(acts, now.AddDate(0, 0, -300), now) {
		if p.past[f.Date] == nil {
			p.past[f.Date] = map[string]float64{}
		}
		p.past[f.Date][f.Discipline] = f.Fitness
	}
	// What a day has held on average, over the weeks the hours are shown for.
	usual := map[string]float64{}
	from := addDays(p.today, -7*lateWeeks)
	for _, a := range acts {
		if d := LocalDate(a.StartTime); d > from && d <= p.today {
			for disc, v := range a.Contrib {
				usual[disc] += v / (7 * lateWeeks)
			}
		}
	}
	carry := func(into map[string]map[string]float64, until string, daily func(date string) map[string]float64) {
		fit := map[string]float64{}
		for d, v := range p.past[p.today] {
			fit[d] = v
		}
		for i := 0; ; i++ {
			date := addDays(p.today, i)
			if date > until {
				return
			}
			next := map[string]float64{}
			if i > 0 {
				today := daily(date)
				for _, d := range Disciplines {
					fit[d] += ewmaAlpha(decayDays[d]) * (today[d] - fit[d])
				}
			}
			for d, v := range fit {
				next[d] = v
			}
			into[date] = next
		}
	}
	carry(p.same, last, func(string) map[string]float64 { return usual })
	if planEnds != "" {
		weeks := map[string]map[string]float64{}
		carry(p.plan, min(last, planEnds), func(date string) map[string]float64 {
			d, _ := time.Parse("2006-01-02", date)
			ws, _ := WeekBounds(d)
			key := ws.Format("2006-01-02")
			if weeks[key] == nil {
				weeks[key] = weekFitness(planned(key))
			}
			return weeks[key]
		})
	}
	return p
}

// at is a path's fitness on a date, holding the best of the last weeks.
func (p fitnessPaths) at(path map[string]map[string]float64, date, sport string) float64 {
	best := path[date][sport]
	for i := 1; i <= taperHold; i++ {
		d := addDays(date, -i)
		if d < p.today {
			break
		}
		best = math.Max(best, path[d][sport])
	}
	return best
}

// goalTrend projects an event's finish time, or is nil for one without a
// predicted time. It turns training into time the way targetDemand turns time
// into training: 1% of time for each demandPerGap% of the distance's training.
func goalTrend(e EventReadiness, acts []Activity, p fitnessPaths) *GoalTrend {
	if e.Overall.PredictedTimeS <= 0 || len(e.Disciplines) == 0 {
		return nil
	}
	need := requiredFitness(e.Event)
	demand := func(fit float64, sport string) float64 {
		if need[sport] <= 0 {
			return 1
		}
		return math.Min(maxDemand, fit/need[sport])
	}
	fixed := e.Overall.PredictedTimeS // transitions, once the legs are off
	for _, d := range e.Disciplines {
		if d.PredictedTimeS <= 0 {
			return nil
		}
		fixed -= d.PredictedTimeS
	}
	leg := func(d Readiness, fit float64) float64 {
		now := demand(p.past[p.today][d.Discipline], d.Discipline)
		change := (now + demandPerGap - 1) / (demand(fit, d.Discipline) + demandPerGap - 1)
		return float64(d.PredictedTimeS) * math.Max(1-maxTimeGain, change)
	}
	total := func(fit func(sport string) float64) int {
		sum := float64(fixed)
		for _, d := range e.Disciplines {
			sum += leg(d, fit(d.Discipline))
		}
		return int(math.Round(sum))
	}
	past := func(date string) int { return total(func(s string) float64 { return p.past[date][s] }) }
	same := func(date string) int { return total(func(s string) float64 { return p.at(p.same, date, s) }) }
	plan := func(date string) int { return total(func(s string) float64 { return p.at(p.plan, date, s) }) }

	day := e.Event.Date
	t := &GoalTrend{TodayS: e.Overall.PredictedTimeS, SameS: same(day), GoalS: e.Overall.TargetTimeS, Points: []GoalPoint{}, Legs: []TrendLeg{}}
	planned := p.planEnds != "" && day <= p.planEnds
	if planned {
		t.PlanS = plan(day)
	}
	for w := -trendPast; w < 0; w++ {
		if date := addDays(p.today, 7*w); p.past[date] != nil {
			t.Points = append(t.Points, GoalPoint{Date: date, PastS: past(date)})
		}
	}
	for date := p.today; ; date = min(addDays(date, 7), day) {
		pt := GoalPoint{Date: date, SameS: same(date)}
		if date == p.today {
			pt.PastS = t.TodayS
		}
		if planned {
			pt.PlanS = plan(date)
		}
		t.Points = append(t.Points, pt)
		if date >= day {
			break
		}
	}
	for _, d := range e.Disciplines {
		path := p.same
		if planned {
			path = p.plan
		}
		l := TrendLeg{Sport: d.Discipline, TodayS: d.PredictedTimeS, GoalS: d.TargetTimeS,
			DayS: int(math.Round(leg(d, p.at(path, day, d.Discipline)))), NowMin: usualMinutes(acts, d.Discipline, p.today)}
		if planned {
			l.PlanMin = p.planPeak(d.Discipline, day)
		}
		t.Legs = append(t.Legs, l)
	}
	t.Direction = "flat"
	if before := past(addDays(p.today, -28)); float64(t.TodayS) < float64(before)*(1-trendMoved) {
		t.Direction = "up"
	} else if float64(t.TodayS) > float64(before)*(1+trendMoved) {
		t.Direction = "down"
	}
	return t
}

// trendGap says where a timed goal is heading, in place of where it is today.
func (n *GoalNote) trendGap(e EventReadiness, t *GoalTrend) {
	n.Trend = t
	near := e.DaysOut <= goalGapSoon
	there := func(s int) bool { return float64(s) <= float64(t.GoalS)*(1+closeEnough) }
	best := t.SameS
	if t.PlanS > 0 {
		best = t.PlanS
		n.Gap = fmt.Sprintf("Follow the plan and you're heading for about %s on the day. Keep training as you have been: about %s.",
			aboutTime(t.PlanS), aboutTime(t.SameS))
	} else {
		n.Gap = fmt.Sprintf("Keep training as you have been and you're heading for about %s on the day. Your plan doesn't reach this far yet.", aboutTime(t.SameS))
	}
	switch {
	case t.GoalS <= 0:
		n.Tone, n.Status = toneInfo, "Heading for "+aboutTime(best)
		n.Gap += " Set a goal time to see if that is enough."
	case there(t.SameS):
		n.Tone, n.Status = toneGood, "On track"
	case there(best):
		n.Tone, n.Status = toneGood, "On track with the plan"
	case t.PlanS == 0:
		n.Tone, n.Status = toneInfo, "Not planned yet"
	default:
		n.Tone, n.Status = toneInfo, "Heading "+gapText(best-t.GoalS)+" short"
		if near {
			n.Tone = toneWatch
		}
	}
}

// goalPaths projects fitness to the last event, with the active block's hours
// split by sport the way the season outline splits them.
func (a *API) goalPaths(uid int, acts []Activity, block *TrainingBlock, now time.Time) fitnessPaths {
	last := now.Format("2006-01-02")
	var training []Activity
	for _, x := range acts {
		if isTraining(x) {
			training = append(training, x)
		}
	}
	acts = training
	events := a.liveEvents(uid)
	for _, e := range events {
		last = max(last, e.Date)
	}
	if block == nil || len(block.Weeks) == 0 {
		return projectFitness(acts, nil, "", last, now)
	}
	prefs := a.S.Preferences(uid)
	objs := BuildObjectives(events, a.liveGoals(uid), prefs)
	hours := map[string]float64{}
	tail := 0.0
	for i, w := range block.Weeks {
		hours[w.WeekStart] = w.Hours
		if i >= len(block.Weeks)-4 {
			tail += w.Hours / float64(min(4, len(block.Weeks)))
		}
	}
	end := block.Weeks[len(block.Weeks)-1].WeekStart
	return projectFitness(acts, func(ws string) map[string]float64 {
		h, ok := hours[ws]
		if !ok {
			h = tail
		}
		start, _ := time.Parse("2006-01-02", ws)
		out := map[string]float64{}
		if len(objs) == 0 {
			return out
		}
		f := FocusForWeek(objs, start, prefs.FocusChoices)
		agreePhases(&f, block.CurrentWeek(ws))
		for sport, share := range f.SportShares {
			out[sport] = h * 60 * share
		}
		return out
	}, addDays(end, 6+7*planReach), last, now)
}
