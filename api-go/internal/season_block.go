package internal

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

// Laying a block out from the goal timeline.
//
// A block used to be the weeks before one event. An athlete with a deadlift
// to hit in March and a half Ironman in August, or a 10k in the middle of a
// marathon build, got an arc that climbed straight through the first date as
// if it were an ordinary week: no taper into it, no easy week after, and
// hours that peaked for the wrong thing.
//
// So a block is one or more legs. Each leg is the build toward one dated
// objective that leads the week it falls in (timeline.go decides that, from
// dates, priorities and the athlete's own choice), and ends in that
// objective's taper. After an event the next leg opens with an easy week.
// A single event gives a single leg, which is the block it always was.

// blockLeg is the build toward one dated objective.
type blockLeg struct {
	Key   string
	Name  string
	Date  string // the day it is aimed at
	End   string // the last day of a multi-day event
	Taper int
	// Event says it is a calendar event, which is recovered from. A goal's
	// test day is not.
	Event bool
}

// blockPlan is everything the layout needs.
type blockPlan struct {
	Start         time.Time
	Legs          []blockLeg
	StartingHours float64
	PeakHours     float64
	// PeakSet says the athlete typed the peak, so the last leg reaches it
	// whatever the ramp. Otherwise every leg peaks at what it can reach.
	PeakSet bool
	// Free is the hours the athlete can train in each week, by week start.
	Free map[string]float64
	// Busy names smaller events inside the block, by week start: a good week
	// to make the recovery week.
	Busy map[string]string
	// Recover is the easy weeks a race just before the block still owes,
	// RecoverFrom its name and RecoverPeak the volume before its taper.
	Recover     int
	RecoverFrom string
	RecoverPeak float64
	// Normal is the volume the first leg climbs back to at the full ramp
	// when it opens after a race: the athlete's usual week.
	Normal float64
}

const (
	// recoveryEvery is the usual spacing of recovery weeks.
	recoveryEvery = 4
	// recoveryShare is a recovery week's hours against the week it replaces.
	recoveryShare = 0.7
	// movedRecoveryShare: a recovery week moves off its usual place, by one
	// week, only for a week clearly shorter of time.
	movedRecoveryShare = 0.8
	// busyWeekShare is how much of a week's free time counts when it holds a
	// smaller event.
	busyWeekShare = 0.5
	// reopenShare is where the leg after a race opens, against the peak
	// before it.
	reopenShare = 0.85
	// squeezedShare: a training week with less free time than this share of
	// its planned hours is a recovery week in all but name, so it is one.
	squeezedShare = 0.7
	// afterRaceHours is an easy week after a race, against the peak.
	afterRaceHours = 0.4
)

// blockSlackWeeks is how far past the limit a block runs to finish what it
// started: a plan that stops a week before the race helps nobody.
const blockSlackWeeks = 3

// minLegWeeks is the least time worth starting on something beyond the limit.
const minLegWeeks = 4

// blockWeeks is how many of the n weeks to its last date a block plans.
func blockWeeks(n int) int {
	if n <= MaxBlockWeeks+blockSlackWeeks {
		return n
	}
	return MaxBlockWeeks
}

// weeksUntil counts the weeks from a week start up to and including the one
// a date falls in. A Sunday is the first day of its week, so a Sunday race
// belongs to the week that ends the day before.
func weeksUntil(from time.Time, date string) (int, error) {
	d, err := time.Parse("2006-01-02", date)
	if err != nil {
		return 0, err
	}
	return int(math.Ceil(d.Sub(from).Hours() / (24 * 7))), nil
}

// layoutBlock lays out the weeks of every leg, at most limit of them.
func layoutBlock(p blockPlan, limit int) []BlockWeek {
	var weeks []BlockWeek
	level := p.StartingHours // where the next leg opens
	recovery := p.Recover    // easy weeks owed for the last race
	recoverFrom := p.RecoverFrom
	lastPeak := p.RecoverPeak
	normal := p.Normal // where the next leg climbs back to at the full ramp
	for li, leg := range p.Legs {
		if len(weeks) >= limit {
			break
		}
		cursor := p.Start.AddDate(0, 0, 7*len(weeks))
		total, err := weeksUntil(cursor, leg.Date)
		if err != nil || total < 1 {
			continue // too close to the one before to be a build of its own
		}
		ease := min(recovery, max(0, total-leg.Taper-1))
		total -= ease
		taper := min(leg.Taper, total-1)
		build := total - taper

		for i := 0; i < ease; i++ {
			weeks = append(weeks, BlockWeek{
				WeekStart: p.Start.AddDate(0, 0, 7*len(weeks)).Format("2006-01-02"),
				Phase:     PhaseRecovery, Recovery: true, Hours: round1(lastPeak * afterRaceHours),
				Focus: "Recover from " + recoverFrom, Toward: leg.Name, TowardKey: leg.Key,
				Note: "Easy movement only. The next build starts once this one has been absorbed."})
		}
		first := len(weeks)
		at := func(i int) string { return p.Start.AddDate(0, 0, 7*(first+i-1)).Format("2006-01-02") }
		down := recoveryWeeks(build, at, p)

		// The hours this leg climbs to: what was asked, or as much of it as
		// the steps in the leg allow.
		steps := 0
		for i := 2; i <= build; i++ {
			if !down[i] {
				steps++
			}
		}
		open := math.Min(level, p.PeakHours)
		peak := p.PeakHours
		if lastLeg := li == len(p.Legs)-1; !(lastLeg && p.PeakSet) && len(p.Legs) > 1 {
			peak = math.Min(peak, math.Max(open, ReachablePeakHours(open, steps)))
		}

		// Never all the way to the peak: the build after it is what makes the
		// peak a peak, and a leg that got there in base would hold it flat.
		back := math.Min(normal, peak*reopenShare)
		fast := catchUpSteps(open, back, steps)

		step := 0
		for i := 1; i <= total; i++ {
			w := BlockWeek{WeekStart: at(i), Toward: leg.Name, TowardKey: leg.Key}
			if i > build {
				// Volume drops sharply while intensity is kept: the point is
				// freshness, not detraining.
				w.Phase = PhaseTaper
				w.Hours = round1(peak * math.Max(0.4, 1-0.25*float64(i-build)))
				w.Focus = "Sharpen and freshen"
				w.Note = "Volume down, intensity kept. Resist adding work — the fitness is already made."
				weeks = append(weeks, capToFree(w, p))
				continue
			}
			progress := float64(i-1) / math.Max(float64(build-1), 1)
			// Up by the same percentage each training week, and held level
			// through a recovery week. Climbing by the calendar instead made
			// the first week back a double step, past the ramp it must keep.
			w.Recovery = down[i]
			if i > 1 && !w.Recovery {
				step++
			}
			w.Hours = round1(climbBack(open, back, peak, step, steps, fast))
			if w.Recovery {
				w.Hours = round1(w.Hours * recoveryShare)
			}
			switch {
			case progress < 0.4:
				w.Phase = PhaseBase
				w.Focus = "Aerobic volume"
				w.Note = "Mostly easy. The engine is built here, and it is built slowly."
			case progress < 0.8:
				w.Phase = PhaseBuild
				w.Focus = "Race-specific intensity"
			default:
				w.Phase = PhasePeak
				w.Focus = "Highest specific load"
				w.Note = "The hardest weeks of the block. Recovery matters more than usual."
			}
			if fast > 0 && step <= fast && i > 1 && w.Phase == PhaseBase {
				w.Focus = "Back to normal volume"
				w.Note = fmt.Sprintf("Climbing back to the %.1f hours you held before %s, "+
					"as fast as the ramp allows. The fitness is still there; the volume is not yet.",
					back, recoverFrom)
			}
			if w.Recovery {
				w.Focus = "Recovery week"
				w.Note = "Deliberately light. Adaptation happens now, not during the hard weeks."
			}
			weeks = append(weeks, capToFree(w, p))
		}

		level = math.Max(p.StartingHours, peak*reopenShare)
		lastPeak = peak
		recovery, recoverFrom, normal = 0, leg.Name, 0
		if leg.Event {
			normal = peak
			recovery = recoveryAfter(leg.Taper)
			// The rest of a multi-day event is not training time either.
			if n := daysBetween(leg.Date, leg.End); n > 0 {
				recovery += (n + 6) / 7
			}
		}
	}
	if len(weeks) > limit {
		weeks = weeks[:limit]
	}
	for i := range weeks {
		weeks[i].Index = i + 1
		if b := p.Busy[weeks[i].WeekStart]; b != "" {
			weeks[i].Note = strings.TrimSpace(weeks[i].Note + " " + b + " is this week.")
		}
	}
	return weeks
}

// recoveryAfter is the easy weeks after a race with a taper this long.
func recoveryAfter(taper int) int {
	if taper >= 3 {
		return 2
	}
	return 1
}

// catchUpSteps is how many steps at the full ramp it takes to climb from open
// back to normal; zero when there is nothing to climb back to.
func catchUpSteps(open, normal float64, steps int) int {
	if normal <= open || open <= 0 {
		return 0
	}
	n := int(math.Ceil(math.Log(normal/open) / math.Log(1+MaxWeeklyRampPct/100)))
	return min(n, steps)
}

// climbBack is the hours at one step of a build that opens after a race:
// back to the athlete's normal week at the full ramp over the first fast
// steps, then evenly on to the peak. A trained athlete's fitness outlasts a
// fortnight's rest; spreading the whole climb evenly from the trough kept them
// below their usual week for two months.
func climbBack(open, normal, peak float64, step, steps, fast int) float64 {
	if fast <= 0 {
		return climb(open, peak, step, steps)
	}
	if step <= fast {
		return math.Min(normal, open*math.Pow(1+MaxWeeklyRampPct/100, float64(step)))
	}
	return climb(normal, peak, step-fast, steps-fast)
}

// climb is the hours at one step of a build.
func climb(open, peak float64, step, steps int) float64 {
	if steps < 1 || open <= 0 {
		return peak
	}
	return open * math.Pow(peak/open, float64(step)/float64(steps))
}

// recoveryWeeks picks the recovery weeks of a leg's build (1-based).
//
// Every fourth week, so the body absorbs the previous three, except the last
// one: that is the peak, and the one thing it must not be is a recovery week.
// A neighbour clearly shorter of time takes the role instead. A week of
// night shifts or a small race is already disrupted, and putting the recovery
// beside it would cost two weeks instead of one.
func recoveryWeeks(build int, weekStart func(int) string, p blockPlan) map[int]bool {
	room := func(i int) float64 {
		ws := weekStart(i)
		free, ok := p.Free[ws]
		if !ok {
			free = 21 // three hours a day: nothing known against it
		}
		if p.Busy[ws] != "" {
			free *= busyWeekShare
		}
		return free
	}
	out := map[int]bool{}
	for last := 0; last+recoveryEvery < build; {
		pick := last + recoveryEvery
		limit := room(pick) * movedRecoveryShare
		for _, c := range []int{pick - 1, pick + 1} {
			if c < build && room(c) < limit && room(c) < room(pick) {
				pick = c
			}
		}
		out[pick] = true
		last = pick
	}
	return out
}

// capToFree holds a week to the hours the athlete has.
func capToFree(w BlockWeek, p blockPlan) BlockWeek {
	free, ok := p.Free[w.WeekStart]
	if !ok || w.Hours <= free {
		return w
	}
	if w.Phase != PhaseTaper && !w.Recovery && free < w.Hours*squeezedShare {
		w.Recovery = true
		w.Focus = "Recovery week"
	}
	w.Hours = round1(free)
	w.Note = fmt.Sprintf("Held to the %.1f hours you have free.", w.Hours)
	return w
}

// legFor is the leg for an objective.
func legFor(o Objective) blockLeg {
	l := blockLeg{Key: o.Key, Name: o.Name, Date: o.Date, End: o.EndDate,
		Taper: o.TaperWeeks, Event: o.Source == "event"}
	if l.End < l.Date {
		l.End = l.Date
	}
	return l
}

// seasonLegs is the dated objectives a block builds toward, in date order:
// each one that leads the week it falls in. endKey ends the block at that
// objective; empty ends it at the last one that matters most.
//
// An A objective ends the block if there is one, so a C race a month after it
// does not stretch the plan past what the athlete is peaking for.
func seasonLegs(objs []Objective, start time.Time, choices []FocusChoice, endKey string) []blockLeg {
	var legs []blockLeg
	end := -1
	endIsA := false
	for _, o := range byDate(objs) {
		n, err := weeksUntil(start, o.Date)
		if err != nil || n < 1 {
			continue
		}
		if o.Key == endKey {
			return append(legs, legFor(o))
		}
		if n > maxOutlineWeeks {
			continue
		}
		f := FocusForWeek(objs, start.AddDate(0, 0, 7*(n-1)), choices)
		if len(f.Objectives) == 0 || f.Objectives[0].Key != o.Key || f.Objectives[0].Role != "primary" {
			continue
		}
		// One the block only reaches the edge of is left for the next block:
		// carrying on to it would cut short the build before it.
		if len(legs) > 0 && n > blockWeeks(n) {
			prev, _ := weeksUntil(start, legs[len(legs)-1].Date)
			if MaxBlockWeeks-prev < minLegWeeks {
				break
			}
		}
		isA := strings.EqualFold(o.Priority, "A")
		// Anything past six months is only planned toward if it is an A.
		if n > blockWeeks(n) && !isA {
			continue
		}
		legs = append(legs, legFor(o))
		if isA || !endIsA {
			end, endIsA = len(legs)-1, endIsA || isA
		}
		if n > blockWeeks(n) {
			break // the block stops on the way to this one
		}
	}
	if endKey != "" {
		return nil
	}
	return legs[:end+1]
}

// byDate is the dated objectives with training of their own, soonest first.
func byDate(objs []Objective) []Objective {
	var out []Objective
	for _, o := range objs {
		if o.Date == "" || len(o.Mix) == 0 {
			continue
		}
		i := len(out)
		for i > 0 && out[i-1].Date > o.Date {
			i--
		}
		out = append(out[:i], append([]Objective{o}, out[i:]...)...)
	}
	return out
}

// busyWeeks names the events that do not lead a leg, by the week they are in.
func busyWeeks(objs []Objective, legs []blockLeg) map[string]string {
	leads := map[string]bool{}
	for _, l := range legs {
		leads[l.Key] = true
	}
	out := map[string]string{}
	for _, o := range objs {
		if o.Source != "event" || leads[o.Key] {
			continue
		}
		d, err := time.Parse("2006-01-02", o.Date)
		if err != nil {
			continue
		}
		ws, _ := WeekBounds(d)
		out[ws.Format("2006-01-02")] = o.Name
	}
	return out
}

// seasonBlock wraps the laid-out weeks in a block: its name, its dates and
// the event it is judged against.
func seasonBlock(user User, p blockPlan, now time.Time) (TrainingBlock, error) {
	b := TrainingBlock{UserID: user.ID, StartDate: p.Start.Format("2006-01-02"), Status: "active",
		CreatedAt: now.Format(time.RFC3339), PeakHours: p.PeakHours}
	if len(p.Legs) == 0 {
		// Nothing dated: a four-week cycle, long enough to have a shape and
		// short enough not to pretend at precision.
		p.Legs = []blockLeg{{Date: p.Start.AddDate(0, 0, 27).Format("2006-01-02")}}
		b.Weeks = layoutBlock(p, 4)
		b.Name = "4-week block"
		b.EndDate = addDays(b.StartDate, 27)
		return b, nil
	}
	last := p.Legs[len(p.Legs)-1]
	n, err := weeksUntil(p.Start, last.Date)
	if err != nil {
		return b, fmt.Errorf("%s has an unusable date: %w", last.Name, err)
	}
	if n < 1 {
		return b, fmt.Errorf("%s has already passed", last.Name)
	}
	// Beyond about six months the later weeks are guesswork. The block stops
	// there, still building, and the next one is planned when it is closer.
	b.Weeks = layoutBlock(p, blockWeeks(n))
	weeks := len(b.Weeks)
	b.Name = fmt.Sprintf("%s — %d weeks", last.Name, weeks)
	b.EndDate = last.Date
	b.Note = fmt.Sprintf("%d weeks to %s, ending with a %d-week taper.", weeks, last.Name,
		countPhase(b.Weeks, last.Key, PhaseTaper))
	if n > weeks {
		b.Name = fmt.Sprintf("Toward %s — first %d weeks", last.Name, weeks)
		b.EndDate = addDays(b.Weeks[weeks-1].WeekStart, 6)
		b.PeakHours = 0 // the biggest week it gets to, not the one beyond it
		for _, w := range b.Weeks {
			b.PeakHours = math.Max(b.PeakHours, w.Hours)
		}
		b.Note = fmt.Sprintf("The first %d of %d weeks to %s. Build the rest when it is closer.",
			weeks, n, last.Name)
	}
	var on []string
	seen := map[string]bool{last.Key: true}
	for _, w := range b.Weeks {
		if !seen[w.TowardKey] {
			seen[w.TowardKey] = true
			on = append(on, w.Toward)
		}
	}
	if len(on) > 0 {
		b.Note += " On the way: " + strings.Join(on, ", ") + "."
	}
	for _, l := range p.Legs {
		if id, ok := eventKeyID(l.Key); ok && l.Event {
			b.EventID = &id
		}
	}
	return b, nil
}

func countPhase(weeks []BlockWeek, key string, ph BlockPhase) int {
	n := 0
	for _, w := range weeks {
		if w.TowardKey == key && w.Phase == ph {
			n++
		}
	}
	return n
}

// eventKeyID reads the event id out of an objective key.
func eventKeyID(key string) (int, bool) {
	s, ok := strings.CutPrefix(key, "event:")
	if !ok {
		return 0, false
	}
	id, err := strconv.Atoi(s)
	return id, err == nil
}

// legDisciplines is the sports a block trains, across everything it builds
// toward. Nil means every sport counts.
func legDisciplines(keys []string, events []Event, goals []Goal) []string {
	seen := map[string]bool{}
	var out []string
	for _, k := range keys {
		var got []string
		for i := range events {
			if fmt.Sprintf("event:%d", events[i].ID) == k {
				got = planDisciplines(&events[i])
			}
		}
		for _, g := range goals {
			if fmt.Sprintf("goal:%d", g.ID) == k && g.Discipline != "" {
				got = []string{g.Discipline}
			}
		}
		if len(got) == 0 {
			return nil
		}
		for _, d := range got {
			if !seen[d] {
				seen[d] = true
				out = append(out, d)
			}
		}
	}
	return out
}

// volumeDisciplines is the sports whose hours count in full toward the
// volume a block plans from: its legs' and those of the athlete's other A and
// B events and goals, which the weeks train too. Counting only the lead
// leg's put a triathlete's swimming and riding at half credit in a block
// toward a 100k, though the weeks it wrote held all three.
// today drops events and goals that are over.
func volumeDisciplines(keys []string, events []Event, goals []Goal, today string) []string {
	out := legDisciplines(keys, events, goals)
	if out == nil {
		return nil // a leg with no sport of its own: everything counts
	}
	seen := map[string]bool{}
	for _, d := range out {
		seen[d] = true
	}
	add := func(ds ...string) {
		for _, d := range ds {
			if d != "" && !seen[d] {
				seen[d] = true
				out = append(out, d)
			}
		}
	}
	live := currentEvents(events, today)
	for i := range live {
		if live[i].Priority == "A" || live[i].Priority == "B" {
			add(planDisciplines(&live[i])...)
		}
	}
	for _, g := range currentGoals(goals, events, today) {
		if g.Active && (g.Priority == "A" || g.Priority == "B") {
			add(g.Discipline)
		}
	}
	return out
}

// blockKeys is the objectives a block's weeks build toward.
func blockKeys(b TrainingBlock) []string {
	var out []string
	seen := map[string]bool{}
	for _, w := range b.Weeks {
		if w.TowardKey != "" && !seen[w.TowardKey] {
			seen[w.TowardKey] = true
			out = append(out, w.TowardKey)
		}
	}
	return out
}

// blockDisciplines is the sports an existing block trains. One from before
// blocks had legs is judged by its event.
func (a *API) blockDisciplines(uid int, b TrainingBlock, ev *Event) []string {
	if keys := blockKeys(b); len(keys) > 0 {
		return volumeDisciplines(keys, a.S.Events(uid), a.S.Goals(uid), a.S.Now().Format("2006-01-02"))
	}
	return planDisciplines(ev)
}

// weekEvent is the event a block week is building toward: its leg's, or the
// block's own when the leg is a goal or the block predates legs. Nil once
// that event has passed.
func (a *API) weekEvent(uid int, bw *BlockWeek, ev *Event) *Event {
	if bw == nil {
		return ev
	}
	if id, ok := eventKeyID(bw.TowardKey); ok && (ev == nil || ev.ID != id) {
		for _, e := range a.S.Events(uid) {
			if e.ID == id {
				cp := e
				return &cp
			}
		}
	}
	if ev != nil && ev.Date < bw.WeekStart {
		return nil
	}
	return ev
}

// agreePhases makes the timeline and the block name the same phase.
//
// The timeline reads an objective's phase off its distance alone; the block
// knows how many weeks there really are and divides those. Twelve weeks out
// from a half Ironman the first says "build" and the second says "base", and
// a week told both is told nothing.
func agreePhases(f *WeekFocus, bw *BlockWeek) {
	if f == nil || bw == nil || len(f.Objectives) == 0 || f.Objectives[0].Key != bw.TowardKey ||
		f.Objectives[0].Role != "primary" {
		return
	}
	f.Objectives = append([]FocusEntry(nil), f.Objectives...)
	f.Objectives[0].Phase = string(bw.Phase)
}
