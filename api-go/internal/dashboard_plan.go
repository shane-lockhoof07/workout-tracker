package internal

import (
	"fmt"
	"math"
	"time"
)

// The dashboard's longer view: the days ahead, where this week sits in the
// whole plan, and the few body numbers worth watching, each with the range it
// should be read against.

// DashboardDay is one column of the days ahead. A day with nothing on it is
// still a column: a rest day is part of the plan.
type DashboardDay struct {
	Date     string           `json:"date"`
	Sessions []PlannedSession `json:"sessions"`
	// Activities are the recordings behind the sessions already done.
	Activities []Activity `json:"activities"`
}

// dashboardDays is today, whatever its sessions' status, and the days after it
// with what is still to do.
func dashboardDays(sessions []PlannedSession, acts []Activity, today string, n int) []DashboardDay {
	out := []DashboardDay{{today, todaySessions(sessions, today), []Activity{}}}
	for _, s := range out[0].Sessions {
		for _, a := range acts {
			if s.LinkedActivity != nil && a.ID == *s.LinkedActivity {
				out[0].Activities = append(out[0].Activities, a)
			}
		}
	}
	for i := 1; i < n; i++ {
		d := DashboardDay{addDays(today, i), []PlannedSession{}, []Activity{}}
		for _, s := range todaySessions(sessions, d.Date) {
			if s.Status != "missed" {
				d.Sessions = append(d.Sessions, s)
			}
		}
		out = append(out, d)
	}
	return out
}

// PlanWeek is one week of the timeline.
type PlanWeek struct {
	WeekStart  string `json:"week_start"`
	Phase      string `json:"phase,omitempty"` // "" before the plan began
	Recovery   bool   `json:"recovery,omitempty"`
	Focus      string `json:"focus,omitempty"`
	Toward     string `json:"toward,omitempty"`
	PlannedMin int    `json:"planned_min"`
	DoneMin    int    `json:"done_min"`
	Current    bool   `json:"current,omitempty"`
}

// PlanEvent is an event to mark on the timeline.
type PlanEvent struct {
	Name     string `json:"name"`
	Date     string `json:"date"`
	Priority string `json:"priority"`
}

// DashboardPlan is where the athlete is in the whole plan.
type DashboardPlan struct {
	Phase string `json:"phase"`
	// PhaseWeek of PhaseWeeks is how far into this phase they are, and Week of
	// Total how far into the plan.
	PhaseWeek  int `json:"phase_week"`
	PhaseWeeks int `json:"phase_weeks"`
	Week       int `json:"week"`
	Total      int `json:"total"`
	// Focus is what the phase is for, and ThisWeek anything that sets this
	// week apart from it.
	Focus    string      `json:"focus"`
	ThisWeek string      `json:"this_week,omitempty"`
	Toward   string      `json:"toward,omitempty"`
	Next     string      `json:"next,omitempty"`
	NextFrom string      `json:"next_from,omitempty"`
	Weeks    []PlanWeek  `json:"weeks"`
	Events   []PlanEvent `json:"events"`
}

// phaseFocus says what each phase is for.
var phaseFocus = map[BlockPhase]string{
	PhaseBase:     "Build your engine. Mostly easy training, done often, so harder work later has something to stand on.",
	PhaseBuild:    "Get race-ready. Harder sessions at the efforts your race will ask for, with easy days between.",
	PhasePeak:     "The hardest weeks, closest to the real thing. Sleep and easy days matter most here.",
	PhaseTaper:    "Arrive fresh. Less training, same sharpness. The fitness is already made, so don't add any.",
	PhaseRecovery: "Absorb what you've done. Easy movement only, before the next build starts.",
}

// planHistory is how many weeks before this one the timeline shows.
const planHistory = 6

// dashboardPlan lays the active block out as a timeline, with the weeks before
// it for scale. It is nil without a block that covers today.
func dashboardPlan(b *TrainingBlock, events []Event, acts []Activity, trend DashboardTrend, now time.Time) *DashboardPlan {
	if b == nil {
		return nil
	}
	today := now.Format("2006-01-02")
	at := -1
	for i, w := range b.Weeks {
		if d := daysBetween(w.WeekStart, today); d >= 0 && d < 7 {
			at = i
		}
	}
	if at < 0 {
		return nil
	}
	cur := b.Weeks[at]
	same := func(w BlockWeek) bool { return w.Phase == cur.Phase && w.Toward == cur.Toward }
	first, last := at, at
	for first > 0 && same(b.Weeks[first-1]) {
		first--
	}
	for last < len(b.Weeks)-1 && same(b.Weeks[last+1]) {
		last++
	}
	p := &DashboardPlan{Phase: string(cur.Phase), PhaseWeek: at - first + 1, PhaseWeeks: last - first + 1,
		Week: at + 1, Total: len(b.Weeks), Focus: phaseFocus[cur.Phase], Toward: cur.Toward, Events: []PlanEvent{}}
	if cur.Recovery && cur.Phase != PhaseRecovery {
		p.ThisWeek = "This is a lighter week on purpose. Adaptation happens now."
	}
	if last < len(b.Weeks)-1 {
		p.Next, p.NextFrom = string(b.Weeks[last+1].Phase), b.Weeks[last+1].WeekStart
	}

	planned := map[string]int{} // what past weeks held, where it is known
	for _, w := range trend.Weeks {
		planned[w.WeekStart] = w.PlannedMin
	}
	inBlock := map[string]BlockWeek{}
	for _, w := range b.Weeks {
		inBlock[w.WeekStart] = w
	}
	ws, _ := WeekBounds(now)
	for i := -planHistory; i < len(b.Weeks)-at; i++ {
		from := ws.AddDate(0, 0, 7*i).Format("2006-01-02")
		w := PlanWeek{WeekStart: from, PlannedMin: planned[from], Current: i == 0}
		if bw, ok := inBlock[from]; ok {
			w.Phase, w.Recovery, w.Focus, w.Toward = string(bw.Phase), bw.Recovery, bw.Focus, bw.Toward
			if w.PlannedMin == 0 || i > 0 {
				w.PlannedMin = int(math.Round(bw.Hours * 60))
			}
		}
		if i <= 0 {
			w.DoneMin = trainedMinutes(acts, from, addDays(from, 6))
		}
		p.Weeks = append(p.Weeks, w)
	}
	for _, e := range events {
		if e.Date >= today {
			p.Events = append(p.Events, PlanEvent{e.Name, e.Date, e.Priority})
		}
	}
	return p
}

// Gauge is one body number, as its distance from the athlete's own average.
// Positions run from 0 to 1 with that average always at 0.5; GoodFrom to GoodTo is where to be, and both are
// 0 on a number that has no such range.
type Gauge struct {
	Key      string  `json:"key"`
	Label    string  `json:"label"`
	Value    string  `json:"value"`
	Level    string  `json:"level"`
	Tone     string  `json:"tone"`
	At       float64 `json:"at"`
	GoodFrom float64 `json:"good_from"`
	GoodTo   float64 `json:"good_to"`
	// Note says what the number is and what this value of it means.
	Note string `json:"note"`
}

// signedPct writes a share as a change, "+8%", and no change as "0%".
func signedPct(v float64) string {
	if n := int(math.Round(v * 100)); n != 0 {
		return fmt.Sprintf("%+d%%", n)
	}
	return "0%"
}

// signedMin writes hours as a change in minutes.
func signedMin(h float64) string {
	if n := int(math.Round(h * 60)); n != 0 {
		return fmt.Sprintf("%+d min", n)
	}
	return "0 min"
}

// onScale is where v falls between lo and hi, from 0 to 1.
func onScale(v, lo, hi float64) float64 {
	if hi <= lo {
		return 0.5
	}
	return round2(math.Max(0, math.Min(1, (v-lo)/(hi-lo))))
}

const (
	// The bands of freshness, as a share of fitness: the load units have no
	// meaning of their own, so -20 is a lot for one athlete and little for
	// another.
	freshTired  = -0.30
	freshWork   = -0.10
	freshRested = 0.05
	freshStale  = 0.25
	// fitnessMoved is the change over four weeks that counts as a trend.
	fitnessMoved = 0.05
	// fitnessUsual is how far from the six-month average is still usual.
	fitnessUsual = 0.10
)

// dashboardGauges reads the load model and the watch against the athlete's own
// normal. series must reach back further than the six months it is judged on:
// the averages start from zero and take about six weeks to mean anything. Each
// note says what the number is, then what this value of it means.
func dashboardGauges(series []LoadPoint, load DashboardLoad, metrics []DailyMetric, now time.Time) []Gauge {
	out := []Gauge{}
	since, monthAgo := now.AddDate(0, 0, -180).Format("2006-01-02"), now.AddDate(0, 0, -28).Format("2006-01-02")
	var latest, then LoadPoint
	sum, days := 0.0, 0.0
	for _, p := range series {
		if p.Vector != "aerobic_load" || p.Date < since {
			continue
		}
		sum, days = sum+p.CTL, days+1
		if p.Date <= monthAgo {
			then = p
		}
		latest = p
	}
	if usual := sum / math.Max(1, days); usual >= 1 && latest.CTL > 0 {
		off := latest.CTL/usual - 1
		g := Gauge{Key: "fitness", Label: "Fitness", Value: signedPct(off), At: onScale(off, -0.5, 0.5),
			Note: "How much training your body is used to, built over about six weeks, against your 6-month average. "}
		switch {
		case latest.CTL > then.CTL*(1+fitnessMoved):
			g.Tone, g.Level = toneGood, "Rising"
		case latest.CTL < then.CTL*(1-fitnessMoved):
			g.Tone, g.Level = toneWatch, "Fading"
		default:
			g.Tone, g.Level = toneInfo, "Holding steady"
		}
		switch {
		case off > fitnessUsual:
			g.Note += "You're fitter than usual, and can take more training than you could then."
		case off < -fitnessUsual:
			g.Note += "You're less fit than usual, so build back up a little each week."
		default:
			g.Note += "You're about as fit as usual."
		}
		out = append(out, g)

		form := latest.TSB / latest.CTL
		f := Gauge{Key: "freshness", Label: "Freshness", Value: signedPct(form), At: onScale(form, -0.6, 0.6),
			GoodFrom: onScale(freshTired, -0.6, 0.6), GoodTo: onScale(freshRested, -0.6, 0.6),
			Note: "Your fitness minus this week's tiredness. "}
		switch {
		case form < freshTired:
			f.Tone, f.Level = toneAct, "Very tired"
			f.Note += "You're far more tired than you're used to. Take an easy day or two."
		case form < freshWork:
			f.Tone, f.Level = toneGood, "Tired from good work"
			f.Note += "This much tiredness is normal while building. Keep the easy days easy."
		case form <= freshRested:
			f.Tone, f.Level = toneGood, "Balanced"
			f.Note += "The two are about even, so you can train as planned."
		case form <= freshStale:
			f.Tone, f.Level = toneInfo, "Fresh"
			f.Note += "You're rested: right for race day or a hard session."
		default:
			f.Tone, f.Level = toneInfo, "Very rested"
			f.Note += "You've trained little lately. If that goes on, fitness fades."
		}
		out = append(out, f)
	}

	what := map[string]string{
		"aerobic_load":     "Work for your heart and lungs, from all training.",
		"structural_lower": "Pounding on your legs, from running, rucking and leg work.",
		"neuromuscular":    "Strain from heavy lifting, sprints and hard intervals.",
	}
	for _, a := range load.Areas {
		v := float64(a.Percent) / 100
		reading := "That is a safe amount to keep improving on."
		switch {
		case v > loadHigh-1:
			reading = "A jump this big makes injury likelier, so ease off."
		case v > loadRaised-1:
			reading = "That is fine for a week or two, but don't add more on top."
		case v < loadLight-1:
			reading = "That is a light week: fine for a rest, but it won't build much."
		}
		out = append(out, Gauge{Key: a.Vector, Label: a.Name, Value: signedPct(v), Level: a.Level, Tone: a.Tone,
			At: onScale(v, -0.6, 0.6), GoodFrom: onScale(loadLight-1, -0.6, 0.6), GoodTo: onScale(loadRaised-1, -0.6, 0.6),
			Note: what[a.Vector] + " Your last 7 days against your 4-week average. " + reading})
	}

	rec := recoveryFrom(metrics)
	if rec.Nights >= hrvMinDays && rec.HRV7d > 0 {
		off := rec.HRV7d/rec.HRVBaseline - 1
		g := Gauge{Key: "hrv", Label: "Recovery (HRV)", Value: signedPct(off), At: onScale(off, -0.3, 0.3),
			GoodFrom: onScale(-hrvDropShare, -0.3, 0.3), GoodTo: 1, Tone: toneGood, Level: "Normal for you",
			Note: fmt.Sprintf("How much your heartbeat varies overnight; it drops when you're tired, ill or stressed. %.0f ms this week, usually %.0f. ",
				rec.HRV7d, rec.HRVBaseline)}
		switch {
		case off < -hrvDropShare:
			g.Tone, g.Level = toneAct, "Below your normal"
			g.Note += "That is low enough to matter: go easier until it comes back."
		case off > hrvDropShare:
			g.Level = "Better than your normal"
			g.Note += "Your body is recovering well."
		default:
			g.Note += "That is within your normal ups and downs."
		}
		out = append(out, g)
	}
	if usual, nights := usualSleep(metrics); nights >= hrvMinDays && rec.Sleep7d > 0 {
		g := Gauge{Key: "sleep", Label: "Sleep", Value: signedMin(rec.Sleep7d - usual), At: onScale(rec.Sleep7d-usual, -2.5, 2.5),
			GoodFrom: onScale(math.Max(7, usual-shorterSleep7d)-usual, -2.5, 2.5), GoodTo: 1, Tone: toneGood, Level: "Enough",
			Note: fmt.Sprintf("When your body rebuilds. %.1f h a night this week, usually %.1f. ", rec.Sleep7d, usual)}
		switch {
		case rec.Sleep7d < usual-shorterSleep7d:
			g.Tone, g.Level = toneAct, "Less than usual"
			g.Note += "You're short, so hard sessions will feel harder and do less."
		case rec.Sleep7d < 7:
			g.Tone, g.Level = toneWatch, "A bit short"
			g.Note += "Under 7 hours, extra training costs more than it builds."
		default:
			g.Note += "That is enough to recover from your training."
		}
		out = append(out, g)
	}
	return out
}

// usualSleep is the average night over the last 60 days, and how many there were.
func usualSleep(metrics []DailyMetric) (float64, int) {
	slept, nights := 0.0, 0
	for _, m := range metrics[max(0, len(metrics)-60):] {
		if m.SleepH > 0 {
			slept += m.SleepH
			nights++
		}
	}
	if nights == 0 {
		return 0, 0
	}
	return slept / float64(nights), nights
}
