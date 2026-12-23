package internal

import (
	"fmt"
	"sort"
	"strings"
)

// Changing a week from the athlete's words.
//
// The model's whole job is to read a message into a small set of changes;
// Go makes them and re-lays the week around them. The reply is a few dozen
// tokens rather than a rewritten week, so it is quick, and a change can
// only touch what it names.

// WeekAdjust is a message read as changes to a week.
type WeekAdjust struct {
	FreeDays    []string      `json:"free_days"`    // dates with no training
	AvoidSports []string      `json:"avoid_sports"` // none this week
	Sports      []SportChange `json:"sport_changes"`
	Volume      string        `json:"volume"` // much_less | less | same | more
	NoHard      bool          `json:"no_hard"`
	DayLimits   []DayLimit    `json:"day_limits"`
	Moves       []SessionMove `json:"moves"`
	Remove      []int         `json:"remove"` // session numbers
	// Workouts are the sessions whose content is to change, and Picks what
	// changes in them, from each one's menu (a second, short call).
	Workouts []int          `json:"change_workouts,omitempty"`
	Picks    []SessionPicks `json:"picks,omitempty"`
	// Add is sessions and tests to put in (additions.go). Ease, Shift and
	// Trim are what Go changes to fit them in (fit.go), unless the athlete
	// said to leave the rest of the week alone. Note is what to know about it.
	Add      []SessionAdd   `json:"add,omitempty"`
	KeepRest bool           `json:"keep_rest,omitempty"`
	Ease     []SessionEase  `json:"ease,omitempty"`
	Shift    []SessionShift `json:"shift,omitempty"`
	Trim     []SessionTrim  `json:"trim,omitempty"`
	Note     string         `json:"note,omitempty"`
	// Skipped is what was asked for and cannot be done, to tell the athlete.
	Skipped  []string `json:"skipped,omitempty"`
	Question string   `json:"question,omitempty"`
	// Reply answers a message that asks something instead of for a change.
	Reply   string  `json:"reply,omitempty"`
	CostUSD float64 `json:"cost_usd"`
}

// SessionPicks is menu options for one session, numbered as in the request.
type SessionPicks struct {
	Session int      `json:"n"`
	Picks   []string `json:"picks"`
}

type SportChange struct {
	Sport  string `json:"sport"`
	Change string `json:"change"` // less | more
}

type DayLimit struct {
	Date    string `json:"date"`
	Minutes int    `json:"minutes"`
}

type SessionMove struct {
	Session int    `json:"session"`
	To      string `json:"to"`
}

// AdjustRequest is what the model reads a message against.
type AdjustRequest struct {
	Message  string           `json:"message"`
	Days     []string         `json:"days"` // "2026-12-13 Sunday"
	Sessions []map[string]any `json:"sessions"`
	// Conversation is what was said before Message, oldest first.
	Conversation []ChatTurn `json:"conversation,omitempty"`
}

func adjustRequest(b WeekBrief, sessions []PlannedSession, msg string) AdjustRequest {
	r := AdjustRequest{Message: msg, Conversation: b.Conversation}
	days := map[string]string{}
	for _, d := range b.Availability {
		days[d.Date] = d.Weekday
		r.Days = append(r.Days, d.Date+" "+d.Weekday)
	}
	for i, s := range sessions {
		m := map[string]any{"n": i + 1, "date": s.Date, "day": days[s.Date],
			"sport": s.Sport, "minutes": s.DurationMin, "intensity": s.Intensity, "title": s.Title}
		if names := exerciseNames(s); len(names) > 0 {
			m["exercises"] = strings.Join(names, ", ")
		}
		r.Sessions = append(r.Sessions, m)
	}
	return r
}

// AdjustedWeek is the week after a change.
type AdjustedWeek struct {
	Sessions []PlannedSession
	// Rewrite is the sessions whose work changed, so their text must too.
	Rewrite []int
	// Picked is the ones whose content was asked for.
	Picked []int
	Notes  []string
}

// substitutes are what takes the place of a sport that is out, kindest to a
// sore leg first.
var substitutes = []string{"bike", "swim", "strength", "run"}

// ApplyAdjust makes the changes and re-lays the week, moving as little else
// as it can.
func ApplyAdjust(b WeekBrief, sessions []PlannedSession, adj WeekAdjust, kept []PlannedSession,
	shifts map[string]Shift) AdjustedWeek {

	cleanAdds(b, sessions, kept, &adj)
	type item struct {
		slotSession
		stay, pin string
		dirty     bool
		picks     []string
		// picked is whether the athlete asked for its content to change:
		// with no picks, it is written afresh if it is out of date.
		picked bool
	}
	inWeek := map[string]bool{}
	for _, d := range b.Availability {
		if d.Date >= b.PlanFrom {
			inWeek[d.Date] = true
		}
	}
	longest := map[string]int{}
	for _, s := range sessions {
		longest[s.Sport] = max(longest[s.Sport], s.DurationMin)
	}
	items := make([]*item, 0, len(sessions))
	for _, s := range sessions {
		items = append(items, &item{slotSession: slotSession{s,
			sessionPurpose(s, s.Sport != "strength" && s.Key)}, stay: s.Date + " " + s.StartTime})
	}
	var notes []string
	note := func(f string, args ...any) { notes = append(notes, fmt.Sprintf(f, args...)) }

	for _, p := range adj.Picks {
		if p.Session >= 1 && p.Session <= len(items) {
			items[p.Session-1].picks = append(items[p.Session-1].picks, p.Picks...)
			items[p.Session-1].picked = true
		}
	}
	for _, m := range adj.Moves {
		if m.Session >= 1 && m.Session <= len(items) && inWeek[m.To] {
			items[m.Session-1].pin, items[m.Session-1].stay = m.To, ""
			note("Moved %q to %s.", items[m.Session-1].Title, m.To)
		}
	}
	gone := map[int]bool{}
	for _, n := range adj.Remove {
		if n >= 1 && n <= len(items) {
			gone[n-1] = true
			note("Removed %q.", items[n-1].Title)
		}
	}
	for _, e := range adj.Ease {
		if e.Session < 1 || e.Session > len(items) || items[e.Session-1].TestKind != "" {
			continue
		}
		it := items[e.Session-1]
		note("%s made easy: %s.", it.Title, e.Why)
		it.Intensity, it.Key, it.dirty, it.purpose = "easy", false, true, purposeEasy
		if it.Sport == "strength" {
			it.purpose = purposeSupport
		}
	}
	for _, t := range adj.Trim {
		if t.Session >= 1 && t.Session <= len(items) && items[t.Session-1].TestKind == "" &&
			t.Minutes >= shortestSession && t.Minutes < items[t.Session-1].DurationMin {
			it := items[t.Session-1]
			note("%s cut to %d min %s.", it.Title, t.Minutes, t.Why)
			it.DurationMin, it.dirty = t.Minutes, true
			if it.purpose == purposeLong {
				it.purpose = purposeEasy
			}
		}
	}
	for _, m := range adj.Shift {
		if m.Session >= 1 && m.Session <= len(items) && inWeek[m.To] && clock(m.Start) > 0 {
			it := items[m.Session-1]
			note("Moved %q to %s %s.", it.Title, m.To, m.Why)
			it.Date, it.StartTime = m.To, hhmm(clock(m.Start))
			it.stay, it.pin = m.To+" "+it.StartTime, m.To
		}
	}
	for _, s := range adj.Add {
		if s.Replaces > 0 {
			gone[s.Replaces-1] = true
		}
	}
	live := items[:0:0]
	for i, it := range items {
		if !gone[i] {
			live = append(live, it)
		}
	}
	items = live

	// Sports that are out: their time goes to the kindest sport the athlete
	// trains or is planned for, easy.
	avoid := map[string]bool{}
	for _, s := range adj.AvoidSports {
		if s = strings.ToLower(s); preferenceDisciplines[s] {
			avoid[s] = true
		}
	}
	trained := map[string]bool{}
	for _, d := range b.RecentByDisc {
		sp, _ := d["discipline"].(string)
		trained[sp] = true
	}
	for _, s := range sessions {
		trained[s.Sport] = true
	}
	sub := ""
	for _, s := range substitutes {
		if trained[s] && !avoid[s] {
			sub = s
			break
		}
	}
	// A brick without its run, or in a week with nothing hard, is a ride.
	for _, it := range items {
		if isBrick(it.PlannedSession) && (avoid["run"] || adj.NoHard) {
			it.DurationMin -= brickMinutes(it.DurationMin)
			note("%s: the run off the bike is dropped.", it.Title)
			it.Title, it.Description, it.dirty = "", "", true
		}
	}
	live = items[:0:0]
	for _, it := range items {
		if avoid[it.Sport] {
			if sub == "" || sub == "strength" {
				note("Dropped %q.", it.Title)
				continue
			}
			note("%s replaced with easy %s.", it.Title, sub)
			it.Title, it.Description = "", ""
			it.Sport, it.Intensity, it.Key, it.TestKind = sub, "easy", false, ""
			it.DistanceM = 0 // it was the old sport's
			it.purpose, it.dirty, it.Venue = purposeEasy, true, ""
		}
		live = append(live, it)
	}
	items = live

	// shortest finds a sport's least important session.
	shortest := func(match func(*item) bool) int {
		at := -1
		for i, it := range items {
			if !match(it) || it.TestKind != "" {
				continue
			}
			if at < 0 || (items[at].Key && !it.Key) ||
				(items[at].Key == it.Key && it.DurationMin < items[at].DurationMin) {
				at = i
			}
		}
		return at
	}
	var less, more []string
	for _, c := range adj.Sports {
		sp := strings.ToLower(c.Sport)
		if !preferenceDisciplines[sp] || avoid[sp] {
			continue
		}
		if c.Change == "less" {
			less = append(less, sp)
		} else if c.Change == "more" {
			more = append(more, sp)
		}
	}
	for _, sp := range less {
		at := shortest(func(it *item) bool { return it.Sport == sp })
		if at < 0 {
			continue
		}
		if len(more) > 0 {
			to := more[0]
			note("%s became easy %s.", items[at].Title, to)
			items[at].Sport, items[at].Intensity, items[at].Key = to, "easy", false
			items[at].DistanceM = 0
			items[at].purpose, items[at].dirty, items[at].Venue = purposeEasy, true, ""
			more = more[1:]
			continue
		}
		note("Dropped %q.", items[at].Title)
		items = append(items[:at], items[at+1:]...)
	}
	for _, sp := range more {
		at := shortest(func(it *item) bool { return it.Sport != sp && !it.Key })
		if at < 0 {
			continue
		}
		note("%s became easy %s.", items[at].Title, sp)
		items[at].Sport, items[at].Intensity, items[at].Key = sp, "easy", false
		items[at].DistanceM = 0
		items[at].purpose, items[at].dirty, items[at].Venue = purposeEasy, true, ""
	}

	if adj.NoHard {
		for _, it := range items {
			if it.Intensity != "easy" {
				note("%s made easy.", it.Title)
				it.Intensity, it.Key, it.TestKind, it.dirty = "easy", false, "", true
				it.purpose = purposeEasy
				if it.Sport == "strength" {
					it.purpose = purposeSupport
				}
			}
		}
	}
	if f := map[string]float64{"much_less": 0.5, "less": 0.75, "more": 1.15}[adj.Volume]; f > 0 {
		live = items[:0:0]
		for _, it := range items {
			if it.TestKind == "" {
				d := round5(float64(it.DurationMin) * f)
				if d < shortestSession {
					if !it.Key {
						note("Dropped %q.", it.Title)
						continue
					}
					d = shortestSession
				}
				it.dirty = it.dirty || d != it.DurationMin
				it.DurationMin = d
			}
			live = append(live, it)
		}
		items = live
		note("Week scaled to about %.0f%%.", f*100)
	}

	// Days taken away or shortened, then everything laid out again.
	nb := b
	nb.Availability = append([]DayAvailability(nil), b.Availability...)
	free := map[string]bool{}
	for _, d := range adj.FreeDays {
		free[d] = true
	}
	limit := map[string]int{}
	for _, l := range adj.DayLimits {
		if l.Minutes > 0 {
			limit[l.Date] = l.Minutes
		}
	}
	for i, d := range nb.Availability {
		if free[d.Date] {
			nb.Availability[i].Windows = nil
			note("%s kept free.", d.Weekday)
		}
	}

	slots := make([]slotSession, len(items))
	stay, pin := make([]string, len(items)), make([]string, len(items))
	for i, it := range items {
		slots[i], stay[i], pin[i] = it.slotSession, it.stay, it.pin
		slots[i].ID = i + 1 // to find it again after the layout sorts
	}
	var out []PlannedSession
	if adj.keepsLayout() {
		for _, s := range slots {
			out = append(out, s.PlannedSession)
		}
	} else {
		out = placeSessions(nb, slots, kept, shifts, stay, pin, limit)
	}
	// What is added goes on its own day, round what is there.
	for _, s := range adj.Add {
		var replaced *PlannedSession
		if s.Replaces > 0 {
			replaced = &sessions[s.Replaces-1]
		}
		ps, purpose := addedSession(b, s, replaced, append(append([]PlannedSession(nil), kept...), out...))
		if ps.PlanID == 0 && len(sessions) > 0 {
			ps.PlanID = sessions[0].PlanID
		}
		items = append(items, &item{slotSession: slotSession{ps, purpose}, dirty: !s.isTest()})
		ps.ID = len(items) // found again below; it has no id of its own yet
		out = append(out, ps)
		note("%s.", describeAdd(s, sessions))
	}
	if len(adj.Add) > 0 {
		SortSessions(out)
	}
	// A short day that still holds too much loses its least important work.
	for date, m := range limit {
		for {
			total, least, n := 0, -1, 0
			for i, s := range out {
				if s.Date != date {
					continue
				}
				total, n = total+s.DurationMin, n+1
				if least < 0 || (out[least].Key && !s.Key) ||
					(out[least].Key == s.Key && s.DurationMin < out[least].DurationMin) {
					least = i
				}
			}
			if total <= m || n < 2 {
				break
			}
			note("Dropped %q to fit the day.", out[least].Title)
			out = append(out[:least], out[least+1:]...)
		}
	}
	var changed []int
	for i := range out {
		it := items[out[i].ID-1]
		dirty := it.dirty || out[i].DurationMin != it.DurationMin
		if m, ok := limit[out[i].Date]; ok && out[i].DurationMin > m {
			if out[i].TestKind != "" { // a test cannot be cut short and still count
				it.purpose, out[i].TestKind, out[i].Intensity, out[i].Key = purposeEasy, "", "easy", false
			}
			out[i].DurationMin, dirty = max(m, 10), true
			note("%s cut to %d min.", out[i].Title, out[i].DurationMin)
		}
		out[i].ID = it.ID
		if it.picked && (applyPicks(b, &out[i], it.picks) || outOfDate(b, it.PlannedSession)) {
			note("Changed the content of %q.", out[i].Title)
			dirty = true
			changed = append(changed, i)
		}
		if dirty {
			writeTemplate(b, it.purpose, &out[i])
		}
	}
	res := AdjustedWeek{Sessions: out, Notes: notes, Picked: changed}
	for i := range out {
		before := false
		for _, s := range sessions {
			if s.Title == out[i].Title && s.Description == out[i].Description && s.DurationMin == out[i].DurationMin &&
				s.Sport == out[i].Sport {
				before = true
			}
		}
		if !before && out[i].TestKind == "" { // a test's text is its protocol
			res.Rewrite = append(res.Rewrite, i)
		}
	}
	sort.Ints(res.Rewrite)
	return res
}

// keepsLayout is whether an adjustment only adds or drops sessions, changes
// what is in them, or fits them round an addition as it was read back. The others then stay where they are: the athlete was not told that
// anything would move.
func (w WeekAdjust) keepsLayout() bool {
	w.Remove, w.Picks, w.Add, w.Ease, w.Shift, w.Trim = nil, nil, nil, nil, nil, nil
	return w.Empty()
}
