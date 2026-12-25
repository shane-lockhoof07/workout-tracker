package internal

import (
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
)

// Fitting a week round what the athlete asked to add.
//
// A request is an addition: it never costs a planned session unless the
// athlete says to swap one. What is planned has a purpose, so the week is
// weighed as a whole instead: a session that now shares its day with a test
// in the same sport finds another day, hard work beside a test moves or is
// eased, and easy time is trimmed when the week outgrows what it is for.
// Every one of these is read back with the request, and the athlete can ask
// for the rest of the week to be left as it was.

// SessionShift is a planned session given another day to make room.
type SessionShift struct {
	Session int    `json:"session"`
	To      string `json:"to"`
	Start   string `json:"start"`
	Why     string `json:"why"`
}

// SessionTrim is an easy session shortened to make room.
type SessionTrim struct {
	Session int    `json:"session"`
	Minutes int    `json:"minutes"`
	Why     string `json:"why"`
}

const (
	// fitGrowth is how far past the larger of its target and its present
	// length a week may grow before easy time is trimmed. A recovery or taper
	// week has less to give.
	fitGrowth       = 1.10
	fitGrowthRested = 1.0
	// A trim takes at most this share of a session, from at most this many.
	fitTrimShare = 0.3
	fitTrims     = 3
)

// anchor is a session the week is fitted round: a test, or added hard work.
type anchor struct {
	date, sport, name string
	test              bool
}

func fitWeek(b WeekBrief, sessions, kept []PlannedSession, shifts map[string]Shift, adj *WeekAdjust) {
	adj.Ease, adj.Shift, adj.Trim, adj.Note = nil, nil, nil, ""
	if adj.KeepRest {
		return
	}
	chosen := map[int]bool{} // the athlete has said what happens to these
	week := append([]PlannedSession(nil), sessions...)
	var anchors []anchor
	for _, m := range adj.Moves {
		if m.Session < 1 || m.Session > len(week) {
			continue
		}
		s := &week[m.Session-1]
		s.Date, chosen[m.Session] = m.To, true
		if s.TestKind != "" {
			anchors = append(anchors, anchor{m.To, s.Sport, s.Title, true})
		}
	}
	gone := map[int]bool{}
	for _, n := range adj.Remove {
		gone[n] = true
	}
	for _, s := range adj.Add {
		gone[s.Replaces] = true
		if s.Hard {
			anchors = append(anchors, anchor{s.Date, s.Sport, addName(s), s.isTest()})
		}
	}
	if len(adj.Add) == 0 && len(anchors) == 0 {
		return
	}
	for i, s := range week {
		if gone[i+1] || slices.Contains(adj.AvoidSports, s.Sport) || slices.Contains(adj.FreeDays, s.Date) {
			gone[i+1] = true // handled elsewhere: not part of the fit
		}
	}

	// The week as slots, the added sessions after the planned ones. Each
	// starts where it is; the open times of the week follow.
	p := &placer{b: b, kept: kept, shifts: shifts}
	for _, d := range b.UpcomingEvents {
		if date, _ := d["date"].(string); date >= b.WeekStart && date <= addDays(b.WeekStart, 8) {
			p.events = append(p.events, date)
		}
	}
	long := 0 // the longest endurance session: what the week is built on
	for i, s := range week {
		if !gone[i+1] && s.TestKind == "" && isEndurance(s) && (long == 0 || s.DurationMin > week[long-1].DurationMin) {
			long = i + 1
		}
	}
	var slots []slotSession
	var at []int
	place := func(s PlannedSession, purpose string) {
		p.starts = append(p.starts, startSlot{date: s.Date, start: s.StartTime, end: clock(s.StartTime) + s.DurationMin})
		slots, at = append(slots, slotSession{s, purpose}), append(at, len(slots))
	}
	for i, s := range week {
		purpose := sessionPurpose(s, false)
		if i+1 == long && purpose == purposeEasy && s.DurationMin >= 60 {
			purpose = purposeLong
		}
		place(s, purpose)
		if gone[i+1] {
			at[i] = -1
		}
	}
	there := append([]PlannedSession(nil), kept...)
	for i, s := range week {
		if !gone[i+1] {
			there = append(there, s)
		}
	}
	for _, a := range adj.Add {
		ps, purpose := addedSession(b, a, nil, there)
		there = append(there, ps)
		place(ps, purpose)
	}
	open := len(p.starts)
	p.starts = append(p.starts, weekStarts(b)...)

	cost := func() float64 {
		c := p.cost(slots, at)
		for i := range week {
			if at[i] < 0 || slots[i].TestKind != "" {
				continue
			}
			for _, a := range anchors {
				// Tired legs spoil a test: nothing long or heavy on its day or
				// the day before.
				d := daysBetween(p.starts[at[i]].date, a.date)
				if a.test && (d == 0 || d == 1) && (slots[i].DurationMin >= 60 || slots[i].Sport == "strength") {
					c += 6
				}
			}
		}
		return c
	}
	near := func(date string) *anchor {
		for i, a := range anchors {
			if d := daysBetween(date, a.date); d >= -1 && d <= 1 {
				return &anchors[i]
			}
		}
		return nil
	}
	// move finds session i the best other day, or -1.
	move := func(i int, fits func(string) bool) (int, float64) {
		was, best, low := at[i], -1, math.Inf(1)
		for j := open; j < len(p.starts); j++ {
			st := p.starts[j]
			f, e := clock(st.start), clock(st.start)+slots[i].DurationMin
			if st.date == p.starts[was].date || slices.Contains(adj.FreeDays, st.date) || e > st.end || !fits(st.date) {
				continue
			}
			free := true
			for k := range slots {
				if k != i && at[k] >= 0 && p.starts[at[k]].date == st.date {
					o := clock(p.starts[at[k]].start)
					free = free && (e <= o || f >= o+slots[k].DurationMin) && slots[k].Sport != slots[i].Sport
				}
			}
			at[i] = j
			if c := cost() + 2.5; free && c < low-1e-9 { // 2.5: what moving costs in a layout too
				best, low = j, c
			}
		}
		at[i] = was
		return best, low
	}
	shift := func(i, j int, why string) {
		at[i] = j
		adj.Shift = append(adj.Shift, SessionShift{i + 1, p.starts[j].date, p.starts[j].start, why})
	}
	rested := b.Recovery || tapering(b)

	for i, s := range week {
		if gone[i+1] || chosen[i+1] || s.TestKind != "" {
			continue
		}
		if isQuality(s) && !adj.NoHard {
			a := near(s.Date)
			if a == nil {
				continue
			}
			for k := range anchors {
				if anchors[k].test && anchors[k].sport == s.Sport {
					a = &anchors[k]
				}
			}
			// The test is the week's hard work in its own sport. Other hard
			// work keeps its place in the week if there is a day for it.
			if !(a.test && a.sport == s.Sport) && !rested {
				j, _ := move(i, func(d string) bool {
					if near(d) != nil {
						return false
					}
					for k := range week {
						if k != i && at[k] >= 0 && isQuality(slots[k].PlannedSession) {
							if n := daysBetween(p.starts[at[k]].date, d); n >= -1 && n <= 1 {
								return false
							}
						}
					}
					return true
				})
				if j >= 0 {
					shift(i, j, "to keep it clear of the "+a.name)
					continue
				}
			}
			why := fmt.Sprintf("the %s is close by", a.name)
			if a.test && a.sport == s.Sport {
				why = fmt.Sprintf("the %s is the week's hard %s", a.name, strings.TrimPrefix(addName(SessionAdd{Sport: s.Sport, Hard: true}), "hard "))
			}
			adj.Ease = append(adj.Ease, SessionEase{i + 1, why})
			slots[i].Intensity, slots[i].Key, slots[i].purpose = "easy", false, purposeEasy
			continue
		}
		for _, a := range anchors {
			if !a.test || a.sport != s.Sport || a.date != s.Date {
				continue
			}
			stay := cost()
			if j, c := move(i, func(string) bool { return true }); j >= 0 && c < stay {
				shift(i, j, "so it does not share a day with the "+a.name)
			}
			break
		}
	}

	// What the week is for sets how much it can hold.
	before, now := 0, 0
	for i, s := range sessions {
		before += s.DurationMin
		if !gone[i+1] {
			now += s.DurationMin
		}
	}
	for _, s := range slots[len(week):] {
		now += s.DurationMin
	}
	grow := fitGrowth
	if rested {
		grow = fitGrowthRested
	}
	limit := int(math.Max(evalTargetHours(b)*60, float64(before)) * grow)
	if now <= limit || adj.Volume != "" && adj.Volume != "same" {
		return
	}
	var easy []int
	for i, s := range slots[:len(week)] {
		if !gone[i+1] && !chosen[i+1] && i+1 != long && !s.Key && s.TestKind == "" && s.Intensity == "easy" &&
			isEndurance(s.PlannedSession) && s.DurationMin > shortestSession {
			easy = append(easy, i)
		}
	}
	sort.SliceStable(easy, func(x, y int) bool { return slots[easy[x]].DurationMin > slots[easy[y]].DurationMin })
	for _, i := range easy {
		if now <= limit || len(adj.Trim) == fitTrims {
			break
		}
		d := slots[i].DurationMin
		to := max(round5(float64(d)*(1-fitTrimShare)), shortestSession, round5(float64(d-(now-limit))))
		if d-to < 10 { // not worth changing a session for
			continue
		}
		now -= d - to
		adj.Trim = append(adj.Trim, SessionTrim{i + 1, to, "to make room"})
	}
	if now > limit {
		adj.Note = fmt.Sprintf("This makes the week %.1f hours, up from %.1f.", float64(now)/60, float64(before)/60)
	}
}
