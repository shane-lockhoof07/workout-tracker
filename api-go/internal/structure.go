package internal

import (
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"time"
)

// The split planner: Go decides the week's structure, a model writes it up.
//
// Hours, the split between sports, spacing and windows are arithmetic, and
// models get arithmetic wrong: the evaluation's largest losses, for every
// model tried, were hours and the sports split. So here Go fixes each
// session's day, time, sport, length and intensity, and the model is left
// with what it is good at — reading what the athlete typed (adjust.go) and
// writing a workout worth doing inside each slot (write.go).
//
// The structure is deterministic: the same brief gives the same week.

// What a session is for. The writer is told; the templates are keyed on it.
const (
	purposeLong    = "long"
	purposeQuality = "quality"
	purposeEasy    = "easy"
	purposeMain    = "main_lift"
	purposeSupport = "support"
	purposeTest    = "test"
)

// slotSession is a session with what it is for.
type slotSession struct {
	PlannedSession
	purpose string
}

// typicalMinutes is an ordinary session's length by sport, used to turn a
// sport's minutes into a number of sessions.
var typicalMinutes = map[string]int{
	"run": 45, "bike": 60, "swim": 40, "strength": 45, "ruck": 60, "hike": 75,
}

const (
	// qualityShare caps the endurance time that is not easy.
	qualityShare = 0.2
	// longRatio is how much longer the long session is than the sport's
	// other sessions.
	longRatio = 1.7
	// longStep caps the long session's growth on last week's.
	longStep = 1.2
	// shortestSession is the least worth getting changed for.
	shortestSession = 20
	// sharpenDays is how close to an event hard work may still be done.
	sharpenDays = 4
)

func round5(m float64) int { return int(math.Round(m/5)) * 5 }

// usefulMinutes is the shortest session of a sport worth an experienced
// athlete's while when the week is light.
func usefulMinutes(sport string) int {
	switch sport {
	case "bike":
		return 45
	case "run", "swim":
		return 30
	}
	return 30
}

// StructureWeek lays out a week from the brief: which sports on which days,
// for how long, how hard and what for. kept is what the week already holds.
func StructureWeek(b WeekBrief, kept []PlannedSession, shifts map[string]Shift) []PlannedSession {
	total := evalTargetHours(b) * 60
	if total <= 0 {
		total = 5 * 60
	}
	// With no block to have cut it, a taper week's target is ordinary
	// training volume. Race week wants about half.
	if b.Phase == "" && tapering(b) {
		total *= 0.6
	}
	shares := structureShares(b)
	if len(shares) == 0 {
		return nil
	}

	// What is done already counts toward the week's split, not its hours:
	// the target is scaled to the days left.
	keptBy, keptTotal := map[string]float64{}, 0.0
	for _, s := range kept {
		if s.Status != "missed" && !s.Archived {
			keptBy[s.Sport] += float64(s.DurationMin)
			keptTotal += float64(s.DurationMin)
		}
	}
	mins := map[string]float64{}
	sum := 0.0
	for sport, sh := range shares {
		m := math.Max(0, sh*(total+keptTotal)-keptBy[sport])
		mins[sport] = m
		sum += m
	}
	for sport := range mins {
		if sum > 0 {
			mins[sport] *= total / sum
		}
	}

	lead := leadObjective(b)
	leadSport := ""
	if lead != nil {
		leadSport = lead.main
	}
	if leadSport == "" || mins[leadSport] < shortestSession {
		leadSport = largest(mins)
	}

	// The brick's run comes out of the week's running.
	brick := brickWeek(b) && mins["bike"] >= 45 && mins["run"] >= 45
	if brick {
		mins["run"] -= 15
	}
	heavy := heavyDaysLeft(b, kept)
	var slots, lifting []slotSession
	for _, sport := range sortedKeys(mins) {
		if mins[sport] < shortestSession*0.6 {
			continue
		}
		ss := sportSessions(b, sport, leadSport, mins[sport], sum, kept)
		if sport == "strength" && heavy > 0 {
			lifting = ss
			continue
		}
		slots = append(slots, ss...)
	}
	capEasy(b, slots)
	if heavy > 0 {
		slots = addHeavyDays(b, slots, lifting, mins["strength"], total, heavy, kept)
	}
	if brick {
		addBrick(slots)
	}
	return placeSessions(b, slots, kept, shifts, nil, nil, nil)
}

// brickWeek is a week in which a triathlete should run off the bike: the
// build and peak of a race, not base, recovery or taper.
func brickWeek(b WeekBrief) bool {
	if b.Recovery || tapering(b) || !briefIsMultisport(&b, nil) {
		return false
	}
	if b.Phase != "" {
		return b.Phase == string(PhaseBuild) || b.Phase == string(PhasePeak)
	}
	l := leadObjective(b)
	return l != nil && (l.Phase == ObjBuild || l.Phase == ObjPeak)
}

// addBrick puts a short run on the end of the longest easy ride. It stays
// one session, as the rest of the app expects (isBrick).
func addBrick(slots []slotSession) {
	at := -1
	for i, s := range slots {
		if s.Sport == "bike" && s.Intensity == "easy" && s.TestKind == "" && s.DurationMin >= 40 &&
			(at < 0 || s.DurationMin > slots[at].DurationMin) {
			at = i
		}
	}
	if at < 0 {
		return
	}
	s := &slots[at]
	s.DurationMin += min(25, max(10, round5(float64(s.DurationMin)/4)))
	s.Description = "brick" // marks it; writeTemplate writes it
}

// structureShares is the week's time by sport: the goal timeline's split,
// or recent training where there is none, without unjustified sports.
func structureShares(b WeekBrief) map[string]float64 {
	out := map[string]float64{}
	if b.Priorities != nil {
		for d, v := range b.Priorities.SportShares {
			out[d] = v
		}
	}
	if len(out) == 0 {
		for _, d := range b.RecentByDisc {
			disc, _ := d["discipline"].(string)
			m, _ := d["weekly_minutes"].(int)
			if preferenceDisciplines[disc] && m > 0 {
				out[disc] = float64(m)
			}
		}
		if b.Disciplines != nil {
			for _, d := range b.Disciplines.Discouraged {
				delete(out, d)
			}
		}
	}
	if len(out) == 0 {
		out = map[string]float64{"run": 0.7, "strength": 0.3}
	}
	total := 0.0
	for _, v := range out {
		total += v
	}
	for d := range out {
		out[d] /= total
	}
	return out
}

func largest(m map[string]float64) string {
	best := ""
	for _, k := range sortedKeys(m) {
		if best == "" || m[k] > m[best] {
			best = k
		}
	}
	return best
}

func beginner(b WeekBrief) bool { return strings.HasPrefix(strings.ToLower(b.Experience), "new") }

// tapering is a taper week, the block's or the leading goal's.
func tapering(b WeekBrief) bool {
	if b.Phase != "" {
		return b.Phase == string(PhaseTaper)
	}
	l := leadObjective(b)
	return l != nil && l.Phase == ObjTaper
}

// sportSessions divides one sport's minutes into sessions.
func sportSessions(b WeekBrief, sport, leadSport string, mins, total float64,
	kept []PlannedSession) []slotSession {

	isLead := sport == leadSport
	typical := float64(typicalMinutes[sport])
	taper := tapering(b)
	if taper {
		typical *= 0.7 // a taper keeps the sessions and shortens them
	}
	n := int(math.Round(mins / typical))
	switch {
	case sport == "strength":
	case beginner(b):
		// Frequency before length: two short runs beat one long one.
		n = int(math.Round(mins / 30))
	case mins < 100:
		// Someone trained already has the frequency. Cutting a light week
		// into half-hour pieces gave a 70.3 finisher a 20-minute spin and two
		// 25-minute swims; fewer sessions of a useful length serve them better.
		n = int(mins / float64(usefulMinutes(sport)))
	}
	most := 3
	if isLead {
		most = 4
		if mins > 270 {
			most = 5
		}
	}
	if sport == "strength" && !isLead {
		most = 2
		if mins > 150 {
			most = 3
		}
	}
	n = min(max(n, 1), most)
	if m := mostSessions(b, sport); m > 0 && sport == "strength" {
		n = min(n, m)
	}
	if b.Preferences != nil {
		done := 0
		for _, s := range kept {
			if s.Sport == sport && s.Status != "missed" {
				done++
			}
		}
		if f, ok := b.Preferences.SessionsPerWeek[sport]; ok {
			if f.Max > 0 {
				n = min(n, max(0, f.Max-done))
			}
			n = max(n, atLeast(b, sport, f.Min, done))
		}
	}
	if n <= 0 {
		return nil
	}

	mk := func(d float64, intensity, purpose string, key bool) slotSession {
		return slotSession{PlannedSession{Sport: sport, DurationMin: max(round5(d), shortestSession),
			Intensity: intensity, Key: key}, purpose}
	}
	var out []slotSession

	// A benchmark test has a fixed length and takes the place of the
	// sport's quality work.
	tested := false
	for _, bm := range b.Benchmarks {
		kind := TestKind(fmt.Sprint(bm["test_kind"]))
		p, ok := ProtocolFor(kind)
		if !ok || benchmarkSport[kind] != sport {
			continue
		}
		out = append(out, slotSession{benchmarkSession(kind, p), purposeTest})
		mins -= float64(benchmarkDuration[kind])
		n--
		tested = true
	}
	if tested && (n <= 0 || mins < shortestSession) {
		return out
	}

	if sport == "strength" {
		for i := 0; i < n; i++ {
			intensity, purpose := "moderate", purposeSupport
			// Strength with a real share of the week has a main lift, whether
			// or not it leads.
			if (isLead && i < 2 || i == 0 && mins >= 100) && !b.Recovery && !taper && !tested && !maxLiftWeek(b) {
				purpose = purposeMain
				if i == 0 {
					intensity = "hard"
				}
			}
			if b.Recovery || taper {
				intensity = "easy"
			}
			out = append(out, mk(mins/float64(n), intensity, purpose, purpose == purposeMain && i == 0))
		}
		return out
	}

	// Endurance: one long session in the lead sport, at most one quality
	// session a sport, and everything else easy.
	quality := 0.0
	if !tested && !beginner(b) && n >= 2 {
		switch {
		case b.Recovery:
			if isLead {
				quality = 30 // a touch of pace, not a workout
			}
		case isLead:
			quality = math.Min(60, math.Max(30, mins*0.3))
		case mins >= 70:
			quality = math.Min(50, math.Max(30, mins*0.35))
		}
		if taper {
			quality = math.Min(quality, 35)
		}
	}
	if quality > 0 {
		intensity := "hard"
		if b.Recovery || !isLead {
			intensity = "moderate"
		}
		out = append(out, mk(quality, intensity, purposeQuality, isLead))
		mins -= quality
		n--
	}
	long := 0.0
	if isLead && n >= 2 && !taper {
		long = mins * longRatio / (float64(n-1) + longRatio)
	} else if isLead && n == 1 {
		long = mins
	}
	if long > 0 {
		if last := lastLong(b, sport); last > 0 && long > last*longStep && n >= 2 {
			// The rest of the time goes to the other sessions, as long as
			// this one stays the longest.
			long = math.Max(last*longStep, mins*1.3/(float64(n-1)+1.3))
		}
		out = append(out, mk(long, "easy", purposeLong, !b.Recovery && !taper))
		mins -= math.Max(long, 0)
		n--
	}
	for i := 0; i < n && mins >= shortestSession*0.6; i++ {
		out = append(out, mk(mins/float64(n), "easy", purposeEasy, false))
	}
	return out
}

// lastLong is the longest session of a sport last week, in minutes.
func lastLong(b WeekBrief, sport string) float64 {
	best := 0.0
	for _, s := range b.LastWeek {
		if sp, _ := s["sport"].(string); sp != sport {
			continue
		}
		if d, ok := s["duration_min"].(int); ok {
			best = math.Max(best, float64(d))
		}
	}
	// After a recovery week, the recent longest says more than last week.
	for _, d := range b.RecentByDisc {
		if sp, _ := d["discipline"].(string); sp == sport {
			v, _ := d["longest_session"].(string)
			best = math.Max(best, durationMinutes(v))
		}
	}
	return best
}

// durationMinutes reads "50:00" or "1:05:00".
func durationMinutes(s string) float64 {
	var h, m, sec int
	if strings.Count(s, ":") == 2 {
		fmt.Sscanf(s, "%d:%d:%d", &h, &m, &sec)
	} else {
		fmt.Sscanf(s, "%d:%d", &m, &sec)
	}
	return float64(h*60 + m)
}

// capEasy keeps endurance mostly easy: while more than a fifth of it is
// harder, the quality session furthest from the lead becomes easy. Tests
// count as the hard work they are.
func capEasy(b WeekBrief, slots []slotSession) {
	for {
		total, hard, at := 0, 0, -1
		for i, s := range slots {
			if !enduranceSports[s.Sport] {
				continue
			}
			total += s.DurationMin
			if s.Intensity == "easy" {
				continue
			}
			hard += s.DurationMin
			if s.purpose == purposeQuality && (at < 0 || !s.Key) {
				at = i
			}
		}
		// The lead's own quality session stays whatever the share.
		if float64(hard) <= qualityShare*float64(total) || at < 0 || slots[at].Key {
			return
		}
		slots[at].Intensity, slots[at].purpose = "easy", purposeEasy
	}
}

// --- placement ---------------------------------------------------------------

type startSlot struct {
	date, start string
	end         int     // minutes after midnight the window closes
	usual       bool    // a time the athlete says they usually train
	off         float64 // what another time costs, for an athlete who has said
}

// placeSessions gives each session a day and a time. It starts from a
// greedy layout and improves it one move at a time until no move helps, on
// a cost built from the app's own sequence rules. stay, when set, is where
// each session was before: moving from there costs, so a change to a plan
// the athlete has read disturbs as little of it as it can. pin, when set, is
// a date a session has been asked onto; limit is the most minutes a date
// can hold.
func placeSessions(b WeekBrief, slots []slotSession, kept []PlannedSession,
	shifts map[string]Shift, stay, pin []string, limit map[string]int) []PlannedSession {

	starts := weekStarts(b)
	if len(starts) == 0 || len(slots) == 0 {
		return nil
	}
	// Most constrained first: key and long sessions have the fewest homes.
	order := make([]int, len(slots))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(x, y int) bool {
		a, c := slots[order[x]], slots[order[y]]
		if a.Key != c.Key {
			return a.Key
		}
		return a.DurationMin > c.DurationMin
	})
	p := &placer{b: b, kept: kept, shifts: shifts, starts: starts, stay: stay, pin: pin, limit: limit}
	for _, d := range b.UpcomingEvents {
		if date, _ := d["date"].(string); date >= b.WeekStart && date <= addDays(b.WeekStart, 8) {
			p.events = append(p.events, date)
			p.maxes = maxLiftDates(b)
		}
	}
	at := make([]int, len(slots))
	for i := range at {
		at[i] = -1
	}
	for _, i := range order {
		at[i] = p.best(slots, at, i)
	}
	for pass := 0; pass < 12; pass++ {
		cost, changed := p.cost(slots, at), false
		for _, i := range order {
			old := at[i]
			if j := p.best(slots, at, i); j != old {
				at[i] = j
				if c := p.cost(slots, at); c < cost-1e-9 {
					cost, changed = c, true
				} else {
					at[i] = old
				}
			}
			for k := range slots {
				at[i], at[k] = at[k], at[i]
				if c := p.cost(slots, at); c < cost-1e-9 {
					cost, changed = c, true
				} else {
					at[i], at[k] = at[k], at[i]
				}
			}
		}
		if !changed {
			break
		}
	}
	out := p.sessions(slots, at)
	SortSessions(out)
	return out
}

type placer struct {
	b      WeekBrief
	kept   []PlannedSession
	shifts map[string]Shift
	starts []startSlot
	events []string
	maxes  map[string]bool // the events that are max lifts
	stay   []string
	pin    []string
	limit  map[string]int // most minutes on a date
}

// weekStarts lists the times a session could start: civilised hours inside
// the day's windows where there are any, the window's own start where not. The
// athlete's usual times, if they have given any, come first in their day.
func weekStarts(b WeekBrief) []startSlot {
	var out []startSlot
	for _, d := range b.Availability {
		if d.Date < b.PlanFrom {
			continue
		}
		weekend := d.Weekday == "Saturday" || d.Weekday == "Sunday"
		usual := usualTimes(b).on(weekend)
		for _, w := range d.Windows {
			var from, to string
			if _, err := fmt.Sscanf(w, "%5s–%5s", &from, &to); err != nil {
				continue
			}
			for _, m := range usual {
				if m >= clock(from) && m+shortestWindow <= clock(to) {
					out = append(out, startSlot{date: d.Date, start: hhmm(m), end: clock(to), usual: true})
				}
			}
		}
		others := len(out)
		for _, w := range d.Windows {
			var from, to string
			if _, err := fmt.Sscanf(w, "%5s–%5s", &from, &to); err != nil {
				continue
			}
			f, e := clock(from), clock(to)
			prefs := weekdayStarts
			if weekend {
				prefs = weekendStarts
			}
			any := false
			for _, m := range prefs {
				if m >= f && m+shortestWindow <= e {
					any = true
					if !slices.Contains(usual, m) {
						out = append(out, startSlot{date: d.Date, start: hhmm(m), end: e, off: offTimeCost(m, usual)})
					}
				}
			}
			if (!any || f < 6*60 && e < 8*60) && !slices.Contains(usual, f) {
				out = append(out, startSlot{date: d.Date, start: hhmm(f), end: e, off: offTimeCost(f, usual)})
			}
		}
		// The nearest to a usual time first; with none given, all cost nothing
		// and keep their order.
		sort.SliceStable(out[others:], func(i, j int) bool { return out[others+i].off < out[others+j].off })
	}
	return out
}

func clock(s string) int {
	var h, m int
	fmt.Sscanf(s, "%d:%d", &h, &m)
	return h*60 + m
}

func hhmm(m int) string { return fmt.Sprintf("%02d:%02d", m/60, m%60) }

// best is the start that costs least for session i, the others fixed.
func (p *placer) best(slots []slotSession, at []int, i int) int {
	old, pick, low := at[i], 0, math.Inf(1)
	for j := range p.starts {
		at[i] = j
		if c := p.cost(slots, at); c < low-1e-9 {
			pick, low = j, c
		}
	}
	at[i] = old
	return pick
}

func (p *placer) sessions(slots []slotSession, at []int) []PlannedSession {
	// What one session uses, the week's others leave alone while there is
	// something else.
	b := withRecent(p.b)
	dates := make([]string, len(slots))
	for i := range slots {
		if at[i] >= 0 {
			dates[i] = p.starts[at[i]].date
		}
	}
	turns := heavyTurns(b, slots, dates, p.kept)
	var out []PlannedSession
	for i, s := range slots {
		if at[i] < 0 {
			continue
		}
		st := p.starts[at[i]]
		ps := s.PlannedSession
		ps.Date, ps.StartTime = st.date, st.start
		// A session longer than the window is cut to it.
		if room := st.end - clock(st.start); ps.DurationMin > room && ps.TestKind == "" {
			ps.DurationMin = room / 5 * 5
		}
		if ps.Title == "" {
			ps.Recipe = or(ps.Recipe, turns[i])
			writeTemplate(b, s.purpose, &ps)
			for _, pick := range strings.Split(ps.Recipe, ";") {
				b.Training.Recent[pick] = pick != ""
			}
		}
		out = append(out, ps)
	}
	return out
}

// cost is how bad a layout is. The sequence rules weigh most; the rest is
// what a coach does without being asked: long sessions at the weekend, a
// rest day, hard days apart, one thing a day where there is room.
func (p *placer) cost(slots []slotSession, at []int) float64 {
	week := make([]PlannedSession, 0, len(slots)+len(p.kept))
	c := 0.0
	byDay := map[string][]int{}
	for i, s := range slots {
		if at[i] < 0 {
			continue
		}
		st := p.starts[at[i]]
		ps := s.PlannedSession
		ps.Date, ps.StartTime, ps.Title = st.date, st.start, s.Sport
		week = append(week, ps)
		byDay[st.date] = append(byDay[st.date], i)

		if over := ps.DurationMin - (st.end - clock(st.start)); over > 0 {
			c += 5 + float64(over)/10
		}
		day := mustDate(st.date).Weekday()
		if s.purpose == purposeLong && day != time.Saturday && day != time.Sunday {
			c += 1.5 + float64(ps.DurationMin)/120
		}
		if m := clock(st.start); (m < 5*60+30 || m > 19*60+30) && !st.usual {
			c += 0.6
		}
		// Where a session already is, it may stay.
		if st.off > 0 && !(i < len(p.stay) && p.stay[i] == st.date+" "+st.start) {
			c += st.off
		}
		if p.stay != nil && i < len(p.stay) && p.stay[i] != "" {
			if p.stay[i] != st.date+" "+st.start {
				c += 1.0
			}
			if p.stay[i][:10] != st.date {
				c += 1.5
			}
		}
		if i < len(p.pin) && p.pin[i] != "" && p.pin[i] != st.date {
			c += 100
		}
		for _, ev := range p.events {
			out := daysBetween(st.date, ev)
			if p.maxes[ev] {
				c += maxLiftCost(ps, out)
			}
			switch {
			case out == 0:
				c += 50 // race day holds the race
			case out < 0:
				c += 4 // and the day after, recovery
				if s.Intensity != "easy" {
					c += 10
				}
			case out == 1 && (ps.DurationMin > 30 || s.Sport == "strength"):
				c += 12
			case out <= sharpenDays && (isQuality(ps) || s.Sport == "strength" && out <= 2):
				c += 6
			}
		}
		if sh, ok := p.shifts[st.date]; ok && isWorkingShift(sh.ShiftType) {
			c += 1 + float64(ps.DurationMin)/60
			if s.Key {
				c += 4
			}
		}
	}
	for date, m := range p.limit {
		mins := 0
		for _, i := range byDay[date] {
			mins += slots[i].DurationMin
		}
		if mins > m {
			c += 10 + float64(mins-m)/10
		}
	}
	// A day the athlete has seen empty may be one they asked to keep free.
	if p.stay != nil {
		used := map[string]bool{}
		for _, st := range p.stay {
			if st != "" {
				used[st[:10]] = true
			}
		}
		for date := range byDay {
			if !used[date] {
				c += 3
			}
		}
	}
	for _, idx := range byDay {
		if len(idx) == 1 {
			continue
		}
		c += 1.2 * float64(len(idx)-1)
		if len(idx) > 2 {
			c += 8
		}
		seen := map[string]bool{}
		mins := 0
		for _, i := range idx {
			if seen[slots[i].Sport] {
				c += 6
			}
			seen[slots[i].Sport] = true
			mins += slots[i].DurationMin
		}
		if mins > 120 {
			c += float64(mins-120) / 40
		}
	}
	// A rest day, when the whole week is being planned.
	if p.b.PlanFrom == "" && len(byDay) == 7 {
		c += 4
	}
	week = append(week, p.kept...)
	SortSessions(week)
	for i := range week {
		for _, r := range Rules {
			if r.Check(week, i, RuleContext{Shifts: p.shifts}) != "" {
				c += 8 * r.Weight
			}
		}
		// Hard days next to each other, whatever the sport.
		for j := i + 1; j < len(week); j++ {
			if isQuality(week[i]) && isQuality(week[j]) && daysBetween(week[i].Date, week[j].Date) <= 1 {
				c += 2.5
			}
			if week[i].Sport == "strength" && week[j].Sport == "strength" &&
				daysBetween(week[i].Date, week[j].Date) <= 1 {
				c += 3
			}
			if week[i].Sport == week[j].Sport && daysBetween(week[i].Date, week[j].Date) == 1 {
				c += 0.5
			}
		}
	}
	return c
}

// --- templates ---------------------------------------------------------------

// writeTemplate gives a session its title and description from its parts:
// complete without a model, and what the athlete gets at once while one is
// still writing.
func writeTemplate(b WeekBrief, purpose string, s *PlannedSession) {
	brick := isBrick(*s)
	fillRecipe(b, s)
	parts := sessionParts(b, *s)
	name := map[string]string{"run": "run", "bike": "ride", "swim": "swim", "ruck": "ruck",
		"hike": "hike"}[s.Sport]
	mainSet := ""
	for _, p := range parts {
		if p.Part == "main set" {
			mainSet = p.Set
		}
	}
	switch {
	case libraryPick(b, *s) != nil && !brick:
		s.Title = libraryPick(b, *s).Title
	case s.Sport == "strength" && purpose == purposeMain:
		s.Title = "Main lift"
		if n := mainLiftName(b, *s); n != "" {
			s.Title = "Heavy " + strings.ToLower(n)
		}
	case s.Sport == "strength":
		s.Title = "Full-body strength"
	case purpose == purposeQuality && (strings.Contains(mainSet, "×") || strings.Contains(mainSet, "ladder")):
		s.Title = strings.ToUpper(name[:1]) + name[1:] + ": " + mainSet[:strings.Index(mainSet, " (")]
	case purpose == purposeQuality:
		s.Title = fmt.Sprintf("Tempo %s", name)
	case purpose == purposeLong:
		s.Title = fmt.Sprintf("Long %s", name)
	default:
		s.Title = fmt.Sprintf("Easy %s", name)
	}
	if brick {
		s.Title = fmt.Sprintf("Brick: %s + %d min run", strings.ToLower(s.Title[:1])+s.Title[1:],
			brickMinutes(s.DurationMin))
	}
	s.Description = partsText(parts, nil)
	s.Blocks = strengthBlocks(b, *s)
	if s.Sport == "swim" && s.TestKind == "" {
		s.DistanceM = swimMetres(b, *s) // matched on distance: rest at the wall is not a shorter swim
	}
	if s.Venue == "" || s.Sport == "run" {
		s.Venue = sessionVenue(b, *s)
	}
	s.Rationale = map[string]string{
		purposeLong: "The week's long session: endurance for the goal.", purposeQuality: "The week's harder work in this sport.",
		purposeMain: "Heavy practice of the lift that matters.", purposeSupport: "Keeps strength while other work leads.",
	}[purpose]
	if s.Rationale == "" {
		s.Rationale = "Easy volume that the harder days rest on."
	}
	if brick {
		s.Rationale = "Teaches your legs to run straight off the bike, as you will on race day."
	}
}

// sessionPurpose reads a session's purpose back from how it is planned.
func sessionPurpose(s PlannedSession, longest bool) string {
	switch {
	case s.TestKind != "":
		return purposeTest
	case s.Sport == "strength" && s.Key:
		return purposeMain
	case s.Sport == "strength":
		return purposeSupport
	case s.Intensity != "easy":
		return purposeQuality
	case s.Key || longest:
		return purposeLong
	}
	return purposeEasy
}
