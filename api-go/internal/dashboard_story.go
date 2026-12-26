package internal

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
)

// The dashboard's takeaways: what the numbers mean, in words, worked out here
// so that the page never has to be read by someone who knows what CTL is. The
// cut-offs are judgement, and are listed in docs/training-model.md.

// Tones a takeaway can have. The page colours by these and nothing else, so
// two colours cannot disagree about the same thing.
const (
	toneGood  = "good"
	toneInfo  = "info"  // worth knowing, nothing to do
	toneWatch = "watch" // keep an eye on it
	toneAct   = "act"   // change something
)

// Takeaway is one card's message: what is going on, then what to do about it.
type Takeaway struct {
	Tone     string `json:"tone"`
	Headline string `json:"headline"`
	Detail   string `json:"detail,omitempty"`
}

// DashboardWeek is this week against its plan.
type DashboardWeek struct {
	Takeaway
	Planned int `json:"planned"`
	Done    int `json:"done"`
	Missed  int `json:"missed"`
	// Left is still to come. Unmarked is from a day gone by, and neither done
	// nor missed yet: a sync or the athlete will say.
	Left        int `json:"left"`
	Unmarked    int `json:"unmarked"`
	DoneMin     int `json:"done_min"`
	PlannedMin  int `json:"planned_min"`
	LeftMin     int `json:"left_min"`
	KeyDone     int `json:"key_done"`
	KeySessions int `json:"key_sessions"`
	// Sports is the time trained and planned in each, the most planned first.
	Sports []SportTime `json:"sports"`
}

// SportTime is one sport's share of the week.
type SportTime struct {
	Sport      string `json:"sport"`
	DoneMin    int    `json:"done_min"`
	PlannedMin int    `json:"planned_min"`
}

// sportTimes splits a week's training and plan by sport.
func sportTimes(week []PlannedSession, acts []Activity, from, to string) []SportTime {
	by := map[string]*SportTime{}
	at := func(sport string) *SportTime {
		if by[sport] == nil {
			by[sport] = &SportTime{Sport: sport}
		}
		return by[sport]
	}
	for _, s := range week {
		at(s.Sport).PlannedMin += s.DurationMin
	}
	for _, a := range acts {
		if d := LocalDate(a.StartTime); d >= from && d <= to && a.Sport != sportWalk {
			at(a.Sport).DoneMin += a.DurationS / 60
		}
	}
	out := []SportTime{}
	for _, t := range by {
		out = append(out, *t)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.PlannedMin != b.PlannedMin {
			return a.PlannedMin > b.PlannedMin
		}
		if a.DoneMin != b.DoneMin {
			return a.DoneMin > b.DoneMin
		}
		return a.Sport < b.Sport
	})
	return out
}

// WeekBar is one week of the planned-against-done chart.
type WeekBar struct {
	WeekStart  string `json:"week_start"`
	PlannedMin int    `json:"planned_min"`
	DoneMin    int    `json:"done_min"`
	Current    bool   `json:"current,omitempty"`
}

// DashboardTrend is the last weeks against their plans.
type DashboardTrend struct {
	Takeaway
	Weeks []WeekBar `json:"weeks"`
}

// LoadArea is one part of the body and how its last seven days compare with
// what it is used to.
type LoadArea struct {
	Vector string `json:"vector"`
	Name   string `json:"name"`
	Tone   string `json:"tone"`
	Level  string `json:"level"`
	// Percent is the last seven days against the four-week average: 20 is a
	// fifth more. It is ACWR said another way.
	Percent int `json:"percent"`
}

// DashboardLoad is how hard the athlete is pushing.
type DashboardLoad struct {
	Takeaway
	Areas []LoadArea `json:"areas"`
}

// GoalNote says what an event's readiness means.
type GoalNote struct {
	EventID int    `json:"event_id"`
	Tone    string `json:"tone"`
	Status  string `json:"status"`
	// Gap explains the status, and Help says what to do.
	Gap  string `json:"gap,omitempty"`
	Help string `json:"help,omitempty"`
	// Hours is the training each sport gets a week now, and what the goal needs.
	Hours []SportNeed `json:"hours"`
}

// SportNeed is a sport's weekly minutes: the average now, and what the event's
// distance and goal time ask for. DistanceMin is what the distance alone does.
type SportNeed struct {
	Sport       string `json:"sport"`
	NowMin      int    `json:"now_min"`
	NeedMin     int    `json:"need_min"`
	DistanceMin int    `json:"distance_min"`
}

// needWeeks is how many weeks the training now is averaged over.
const needWeeks = 6

// sportNeeds sets the hours an athlete really trains beside the hours the
// readiness model asks for. Unlike the fitness ratio it can be checked against
// the calendar; what it leaves out is that one sport also builds others.
func sportNeeds(e EventReadiness, acts []Activity, today string) []SportNeed {
	out := []SportNeed{}
	if len(e.Lifts) > 0 {
		return out
	}
	demand := map[string]float64{}
	for _, d := range e.Disciplines {
		demand[d.Discipline] = d.TargetDemand
	}
	week := eventWeekMin(e.Event)
	for _, sport := range Disciplines {
		if week[sport] <= 0 {
			continue
		}
		n := SportNeed{Sport: sport, DistanceMin: int(math.Round(week[sport]))}
		n.NeedMin = n.DistanceMin
		if demand[sport] > 0 {
			n.NeedMin = int(math.Round(week[sport] * demand[sport]))
		}
		for _, a := range acts {
			d := LocalDate(a.StartTime)
			if d > addDays(today, -7*needWeeks) && d <= today && (a.Sport == sport || sport == "ruck" && a.Sport == "hike") {
				n.NowMin += a.DurationS
			}
		}
		n.NowMin = int(math.Round(float64(n.NowMin) / 60 / needWeeks))
		out = append(out, n)
	}
	return out
}

const (
	// trendWeeks is how many weeks the chart shows, and trendJudged how many
	// finished ones the verdict looks back over.
	trendWeeks  = 8
	trendJudged = 4
	// followedWell and followedHalf are the shares of planned sessions done
	// that read as following the plan, and as mostly not.
	followedWell = 0.75
	followedHalf = 0.5

	// The bands of ACWR the page has always coloured by.
	loadHigh   = 1.3
	loadRaised = 1.15
	loadLight  = 0.8

	// goalGapSoon is how many days out a large gap to the goal is a problem
	// rather than the work still to do.
	goalGapSoon = 84

	// One night varies more than a week does, so it takes a bigger drop.
	nightHRVDrop   = 0.15
	shortNightH    = 6.0
	shorterNightH  = 1.5
	shorterSleep7d = 0.75
)

// plural is "1 session" or "3 sessions".
func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

// hoursText is minutes as hours, without a needless ".0".
func hoursText(min int) string {
	return strings.TrimSuffix(fmt.Sprintf("%.1f", float64(min)/60), ".0") + " h"
}

// whenText is a day as someone would say it.
func whenText(date, today string) string {
	switch daysBetween(today, date) {
	case 0:
		return "today"
	case 1:
		return "tomorrow"
	}
	return "on " + weekday(date)
}

func weekday(date string) string {
	d, err := time.Parse("2006-01-02", date)
	if err != nil {
		return date
	}
	return d.Weekday().String()
}

// listText joins names as a sentence does.
func listText(names []string) string {
	if len(names) < 2 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// aboutTime is a predicted time, to the minute once it is over an hour: the
// seconds would claim more than a prediction knows.
func aboutTime(s int) string {
	if s < 3600 {
		return FormatDuration(s)
	}
	m := int(math.Round(float64(s) / 60))
	return fmt.Sprintf("%d:%02d", m/60, m%60)
}

func weekOnly(sessions []PlannedSession, from, to string) []PlannedSession {
	var out []PlannedSession
	for _, s := range sessions {
		if d := s.ComplianceDate(); d >= from && d <= to {
			out = append(out, s)
		}
	}
	sessionOrder(out)
	return out
}

// trainedMinutes is the time trained from one day to another. A walk is not
// training done.
func trainedMinutes(acts []Activity, from, to string) int {
	sum := 0
	for _, a := range acts {
		if d := LocalDate(a.StartTime); d >= from && d <= to && a.Sport != sportWalk {
			sum += a.DurationS
		}
	}
	return sum / 60
}

// dashboardWeek says how this week is going against its plan.
func dashboardWeek(sessions []PlannedSession, acts []Activity, now time.Time) DashboardWeek {
	ws, we := WeekBounds(now)
	from, to, today := ws.Format("2006-01-02"), we.Format("2006-01-02"), now.Format("2006-01-02")
	w := DashboardWeek{DoneMin: trainedMinutes(acts, from, to)}
	plan := weekOnly(sessions, from, to)
	w.Sports = sportTimes(plan, acts, from, to)
	var next *PlannedSession // the key session still to come, else the first
	var missed []string
	for _, s := range plan {
		w.Planned++
		w.PlannedMin += s.DurationMin
		if s.Key {
			w.KeySessions++
		}
		switch {
		case isDoneStatus(s.Status):
			w.Done++
			if s.Key {
				w.KeyDone++
			}
		case s.Status == "missed":
			w.Missed++
			missed = append(missed, fmt.Sprintf("%s (%s)", s.Title, weekday(s.ComplianceDate())))
		case s.Date < today:
			w.Unmarked++
		default:
			w.Left++
			w.LeftMin += s.DurationMin
			if next == nil || s.Key && !next.Key {
				next = &s
			}
		}
	}

	due := w.Done + w.Missed
	share := 1.0
	if due > 0 {
		share = float64(w.Done) / float64(due)
	}
	switch {
	case w.Planned == 0:
		w.Takeaway = Takeaway{toneInfo, "Nothing planned this week", ""}
		if w.DoneMin > 0 {
			w.Detail = "You have trained " + hoursText(w.DoneMin) + " anyway."
		}
		return w
	case due == 0 && w.Unmarked > 0:
		w.Takeaway = Takeaway{toneInfo, "Nothing marked done yet", ""}
	case due == 0:
		w.Takeaway = Takeaway{toneInfo, "The week is just starting",
			fmt.Sprintf("%s planned, %s in all.", plural(w.Planned, "session"), hoursText(w.PlannedMin))}
	case w.Missed == 0 && w.Left == 0 && w.Unmarked == 0:
		w.Takeaway = Takeaway{toneGood, "Week complete", "You did every planned session."}
	case w.Missed == 0:
		w.Takeaway = Takeaway{toneGood, "On track", "Nothing missed so far."}
	case share >= followedWell:
		w.Takeaway = Takeaway{toneGood, "Mostly on track", ""}
	case share >= followedHalf:
		w.Takeaway = Takeaway{toneWatch, "Behind this week's plan", ""}
	default:
		w.Takeaway = Takeaway{toneAct, "Well behind this week's plan", ""}
	}
	var say []string
	if w.Detail != "" {
		say = append(say, w.Detail)
	}
	if n := len(missed); n > 0 {
		if n > 3 {
			missed = append(missed[:3], fmt.Sprintf("%d more", n-3))
		}
		text := "Missed: " + strings.Join(missed, ", ") + "."
		if w.Left > 0 {
			text += " Leave them; don't squeeze them in."
		}
		say = append(say, text)
	}
	if w.Unmarked > 0 {
		say = append(say, plural(w.Unmarked, "session")+" from earlier in the week not marked done or missed yet.")
	}
	if next != nil {
		what := "Next"
		if next.Key {
			what = "The one that matters most now"
		}
		say = append(say, fmt.Sprintf("%s: %s, %s.", what, next.Title, whenText(next.Date, today)))
	}
	w.Detail = strings.Join(say, " ")
	return w
}

// dashboardTrend compares the last weeks with their plans. weeks is from
// complianceFor, which leaves out a week that had no plan.
func dashboardTrend(weeks []Compliance, acts []Activity, this DashboardWeek, now time.Time) DashboardTrend {
	byStart := map[string]Compliance{}
	for _, c := range weeks {
		byStart[c.WeekStart] = c
	}
	var t DashboardTrend
	planned, done, plannedMin, doneMin, n := 0, 0, 0, 0, 0
	for i := trendWeeks - 1; i >= 0; i-- {
		ws, we := WeekBounds(now.AddDate(0, 0, -7*i))
		from := ws.Format("2006-01-02")
		bar := WeekBar{WeekStart: from, DoneMin: trainedMinutes(acts, from, we.Format("2006-01-02")), Current: i == 0}
		c, ok := byStart[from]
		bar.PlannedMin = c.PlannedMinutes
		if i == 0 { // the whole week's plan, not only the days gone by
			bar.PlannedMin = this.PlannedMin
		} else if ok && i <= trendJudged {
			n++
			planned += c.Planned
			done += c.Completed + c.Modified + c.Substituted
			plannedMin += c.PlannedMinutes
			doneMin += bar.DoneMin
		}
		t.Weeks = append(t.Weeks, bar)
	}
	if n < 2 {
		t.Takeaway = Takeaway{toneInfo, "Not enough planned weeks to judge yet",
			"After two finished weeks with a plan, this says how closely you follow it."}
		return t
	}
	share := float64(done) / float64(planned)
	t.Headline = fmt.Sprintf("You did %d of your last %d planned sessions", done, planned)
	hours := fmt.Sprintf("In the last %d planned weeks you trained %s a week; the plan asked for %s.",
		n, hoursText(doneMin/n), hoursText(plannedMin/n))
	switch {
	case share >= followedWell:
		t.Tone = toneGood
		t.Detail = hours + " That is close enough for the plan to work."
	case float64(doneMin) >= 0.9*float64(plannedMin):
		t.Tone = toneWatch
		t.Detail = hours + " The time is there, but not on the sessions planned, so the plan can't build as designed."
	case share >= followedHalf:
		t.Tone = toneWatch
		t.Detail = hours + " One or two more sessions a week would close the gap."
	default:
		t.Tone = toneAct
		t.Detail = hours + " Fitness only comes from the sessions you do: a smaller plan you finish beats a bigger one you don't."
	}
	if due := this.Done + this.Missed; due >= 3 && float64(this.Done)/float64(due) >= share+0.15 {
		t.Detail += fmt.Sprintf(" This week is better: %d of %d so far.", this.Done, due)
	}
	return t
}

// loadAreas are the parts of the load model the dashboard shows, in words.
var loadAreas = []struct{ vector, name string }{
	{"aerobic_load", "Heart & lungs"}, {"structural_lower", "Legs & joints"}, {"neuromuscular", "Strength & speed"},
}

// dashboardLoad compares the last seven days with what the athlete is used to.
func dashboardLoad(latest map[string]LoadPoint, easyWeek bool) DashboardLoad {
	d := DashboardLoad{Areas: []LoadArea{}}
	var high, raised []string
	light := 0
	for _, a := range loadAreas {
		p, ok := latest[a.vector]
		if !ok || p.ACWR <= 0 { // under two weeks of history, or nothing in four
			continue
		}
		area := LoadArea{Vector: a.vector, Name: a.name, Percent: int(math.Round((p.ACWR - 1) * 100))}
		switch {
		case p.ACWR >= loadHigh:
			area.Tone, area.Level = toneAct, "Much more than usual"
			high = append(high, strings.ToLower(a.name))
		case p.ACWR >= loadRaised:
			area.Tone, area.Level = toneWatch, "More than usual"
			raised = append(raised, strings.ToLower(a.name))
		case p.ACWR < loadLight:
			area.Tone, area.Level = toneInfo, "Less than usual"
			light++
		default:
			area.Tone, area.Level = toneGood, "About usual"
		}
		d.Areas = append(d.Areas, area)
	}
	switch {
	case len(d.Areas) == 0:
		d.Takeaway = Takeaway{toneInfo, "Not enough training to compare yet", ""}
	case len(high) > 0:
		d.Takeaway = Takeaway{toneAct, "You're doing much more than you're used to",
			"The jump is in " + listText(high) + ". Injuries are likelier after a jump like this, so keep the next few days easy and add nothing extra."}
	case len(raised) > 0:
		d.Takeaway = Takeaway{toneWatch, "You're building",
			"There is more than usual for " + listText(raised) + ". That is how fitness grows; just don't add sessions on top of the plan."}
	case light == len(d.Areas) && easyWeek:
		d.Takeaway = Takeaway{toneGood, "Lighter than usual, as planned", "This is an easy week. Let it be one."}
	case light == len(d.Areas):
		d.Takeaway = Takeaway{toneInfo, "Lighter than usual",
			"Fine for a rest, or before a race. If it goes on, fitness slowly fades."}
	default:
		d.Takeaway = Takeaway{toneGood, "Training about as hard as usual", "Safe to carry on with the plan."}
	}
	return d
}

// goalNotes explains each event's readiness. The score is how much of the
// training is in place; the status compares today's predicted result with the
// goal. They are different questions, and a page that showed both without
// saying so looked as if it contradicted itself.
func goalNotes(events []EventReadiness, sessions []PlannedSession, acts []Activity, today string) []GoalNote {
	out := []GoalNote{}
	for _, e := range events {
		if e.Insufficient {
			continue
		}
		n := GoalNote{EventID: e.Event.ID, Hours: sportNeeds(e, acts, today)}
		o := e.Overall
		switch {
		case len(e.Lifts) > 0:
			n.liftGap(e)
		case o.TargetTimeS > 0 && o.PredictedTimeS > 0:
			n.timeGap(e)
		case len(e.Event.SubEvents) == 0:
			n.untimed(e)
		default:
			n.Tone, n.Status = toneInfo, "No goal time"
			n.Gap = "Set a goal time to see how far off you are."
			if o.PredictedTimeS > 0 {
				n.Status = "About " + aboutTime(o.PredictedTimeS)
				n.Gap = "That is what you'd do today. " + n.Gap
			}
		}
		if len(e.Lifts) == 0 {
			n.Help = leverHelp(e, sessions, today)
		}
		out = append(out, n)
	}
	return out
}

// untimed is for an event with no clock, such as a hunt: the training is all
// there is to go by.
func (n *GoalNote) untimed(e EventReadiness) {
	n.Gap = "This isn't timed, so it goes by how much of the training is in place."
	switch score := e.Overall.Score; {
	case score >= 75:
		n.Tone, n.Status = toneGood, "In good shape"
	case score >= 55 || e.DaysOut > goalGapSoon:
		n.Tone, n.Status = toneInfo, "Building"
	default:
		n.Tone, n.Status = toneWatch, "A lot still to build"
	}
}

func (n *GoalNote) timeGap(e EventReadiness) {
	o := e.Overall
	gap := o.PredictedTimeS - o.TargetTimeS
	n.Gap = fmt.Sprintf("If you raced today: about %s. Goal: %s.", aboutTime(o.PredictedTimeS), FormatDuration(o.TargetTimeS))
	if gap <= 0 {
		n.Tone, n.Status = toneGood, "At goal pace"
		return
	}
	n.Status = gapText(gap) + " to find"
	n.Tone = gapTone(o.Trajectory, e.DaysOut)
	type leg struct {
		sport string
		gap   int
	}
	var legs []leg
	for _, d := range e.Disciplines {
		if g := d.PredictedTimeS - d.TargetTimeS; len(e.Disciplines) > 1 && d.TargetTimeS > 0 && d.PredictedTimeS > 0 && g >= 30 {
			legs = append(legs, leg{d.Discipline, g})
		}
	}
	sort.SliceStable(legs, func(i, j int) bool { return legs[i].gap > legs[j].gap })
	var parts []string
	for _, l := range legs {
		parts = append(parts, fmt.Sprintf("%s %s", l.sport, gapText(l.gap)))
	}
	if len(parts) > 0 {
		n.Gap += " The gap: " + strings.Join(parts, ", ") + "."
	}
}

func (n *GoalNote) liftGap(e EventReadiness) {
	var short, untested []string
	for _, l := range e.Lifts {
		switch now, goal := lb(l.CurrentKg), lb(l.GoalKg); {
		case l.CurrentKg <= 0:
			untested = append(untested, strings.ToLower(l.Lift))
		case now < goal:
			short = append(short, fmt.Sprintf("%s %d of %d lb", strings.ToLower(l.Lift), now, goal))
		}
	}
	switch {
	case len(short) > 0:
		n.Tone, n.Status = gapTone(e.Overall.Trajectory, e.DaysOut), plural(len(short), "lift")+" to go"
		n.Gap = "Your maxes now: " + strings.Join(short, ", ") + "."
	case len(untested) == len(e.Lifts):
		n.Tone, n.Status = toneInfo, "Not tested yet"
	default:
		n.Tone, n.Status = toneGood, "At your goals"
	}
	if len(untested) > 0 {
		n.Help = "Test your " + strings.Join(untested, ", ") + " to see how far off you are."
	} else if e.Overall.Trajectory == "behind" || e.Overall.Trajectory == "at_risk" {
		n.Help = "At a usual rate of gain, at least one lift falls short by the day. The heavy sessions are what moves it."
	}
}

func lb(kg float64) int { return int(math.Round(kg * 2.20462)) }

// gapTone colours the distance to a goal. A big gap a long way out is the work
// the plan is for, not a warning.
func gapTone(trajectory string, daysOut int) string {
	switch trajectory {
	case "ahead", "on_track":
		return toneGood
	case "at_risk":
		if daysOut <= goalGapSoon {
			return toneAct
		}
	}
	if daysOut > goalGapSoon {
		return toneInfo
	}
	return toneWatch
}

// gapText rounds a gap to what the prediction can support.
func gapText(s int) string {
	if s < 60 {
		return "under a minute"
	}
	m := int(math.Round(float64(s) / 60))
	if m < 60 {
		return fmt.Sprintf("%d min", m)
	}
	return fmt.Sprintf("%d h %d min", m/60, m%60)
}

// leverHelp says where training pays off most, why, and the next chance to.
func leverHelp(e EventReadiness, sessions []PlannedSession, today string) string {
	sport := e.BiggestLever
	if sport == "" && len(e.Disciplines) == 1 {
		sport = e.Disciplines[0].Discipline
	}
	if sport == "" {
		return ""
	}
	name := map[string]string{"run": "Running", "bike": "Cycling", "swim": "Swimming", "ruck": "Rucking", "hike": "Hiking"}[sport]
	if name == "" {
		name = capitalise(sport)
	}
	text := name + " is where more training helps most"
	if len(e.Disciplines) < 2 {
		text = name + " is what this comes down to"
	}
	weakest := true
	var own Readiness
	for _, d := range e.Disciplines {
		if d.Discipline == sport {
			own = d
		}
	}
	for _, d := range e.Disciplines {
		weakest = weakest && d.Score >= own.Score
	}
	if !weakest {
		// Not the least trained, so say why it still comes first.
		text += ": it takes up most of the race, so gains there save the most time"
	} else {
		switch own.Limiter {
		case "fitness":
			text += ": you haven't built enough of it yet"
		case "specificity":
			text += ": it has been a small part of your last 8 weeks"
		case "durability":
			text += ": at the current rate it won't be ready in time"
		}
	}
	text += "."
	for _, s := range upcomingSessions(sessions, today, len(sessions)) {
		if s.Sport == sport {
			return text + fmt.Sprintf(" Next one: %s, %s.", s.Title, whenOrDate(s.Date, today))
		}
	}
	return text
}

// whenOrDate names a day within the week, and dates one further off.
func whenOrDate(date, today string) string {
	if daysBetween(today, date) < 7 {
		return whenText(date, today)
	}
	d, err := time.Parse("2006-01-02", date)
	if err != nil {
		return "on " + date
	}
	return "on " + d.Format("Jan 2")
}

// recoveryNote says what last night and the last week mean for today, or nil
// when there is too little to compare. Sleep and HRV mean nothing alone: they
// are only worth a line next to the training they affect.
func recoveryNote(metrics []DailyMetric, todays []PlannedSession, today string) *Takeaway {
	rec := recoveryFrom(metrics)
	usual, nights := usualSleep(metrics)
	if nights < hrvMinDays {
		return nil
	}
	last := metrics[len(metrics)-1]
	if last.Date != today {
		last = DailyMetric{}
	}
	hrvKnown := rec.Nights >= hrvMinDays
	short := last.SleepH > 0 && (last.SleepH < shortNightH || last.SleepH < usual-shorterNightH)
	lowHRV := hrvKnown && last.HRVMs > 0 && float64(last.HRVMs) < rec.HRVBaseline*(1-nightHRVDrop)
	tired := hrvKnown && rec.HRV7d > 0 && rec.HRV7d < rec.HRVBaseline*(1-hrvDropShare)
	shortWeek := rec.Sleep7d > 0 && rec.Sleep7d < usual-shorterSleep7d

	hard := ""
	for _, s := range todays {
		if s.Status == "planned" && (s.Key || s.Intensity == "hard") {
			hard = s.Title
			break
		}
	}
	advice := " Take it easy today."
	if hard != "" {
		advice = fmt.Sprintf(" Ease off %s, or move it, if you feel it in the warm-up.", hard)
	}
	switch {
	case tired || shortWeek:
		why := "Your body's recovery signal (HRV) has been below normal all week."
		if shortWeek {
			why = fmt.Sprintf("You've averaged %.1f h of sleep this week; you usually get %.1f.", rec.Sleep7d, usual)
		}
		return &Takeaway{toneAct, "Run down this week",
			why + " If training feels harder than it should, this is probably why, not lost fitness." + advice}
	case short && lowHRV:
		return &Takeaway{toneAct, "Poor recovery last night",
			fmt.Sprintf("%.1f h of sleep, and your body hasn't bounced back.", last.SleepH) + advice}
	case short:
		return &Takeaway{toneWatch, "Short night",
			fmt.Sprintf("%.1f h of sleep; you usually get %.1f.", last.SleepH, usual) + advice}
	case lowHRV:
		return &Takeaway{toneWatch, "Not fully recovered", "You slept enough, but your recovery signal (HRV) was low last night." + advice}
	case last.SleepH > 0:
		return &Takeaway{toneGood, "Recovered", fmt.Sprintf("%.1f h of sleep, and nothing out of the ordinary.", last.SleepH)}
	}
	return nil // no reading for last night, and the week was normal
}
