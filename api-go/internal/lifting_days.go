package internal

import "sort"

// Heavy days for an athlete who lifts to get stronger.
//
// Strength is a small share of most weeks, and one heavy day split into short
// pieces does not move three lifts. So when a max is what the lifting is for,
// an ordinary week gets two heavy days long enough to do, each on a different
// lift. The time comes from the week's easy endurance: its key and long
// sessions, and its hours, stay as they were.

const (
	// heavyDays is how many a week holds, across all the lifts.
	heavyDays = 2
	// heavyMinutes is room to warm up, do five hard sets with three minutes'
	// rest, and two accessories. Below leastHeavy the sets no longer fit.
	heavyMinutes = 45
	leastHeavy   = 30
	// mostLifting is the share of the week borrowed time can take lifting to.
	mostLifting = 1.0 / 3
)

// heavyDaysLeft is how many heavy days the week still needs: none unless the
// athlete lifts for a max, nor in a week that is light, holds an event, or
// tests the lifts.
func heavyDaysLeft(b WeekBrief, kept []PlannedSession) int {
	if strengthStyle(b) != StrengthMax || b.Recovery || tapering(b) {
		return 0
	}
	for _, bm := range b.Benchmarks {
		if k, _ := bm["test_kind"].(string); benchmarkSport[TestKind(k)] == "strength" {
			return 0
		}
	}
	for _, ev := range b.UpcomingEvents {
		if d, _ := ev["date"].(string); d >= b.WeekStart && d < addDays(b.WeekStart, 7) {
			return 0
		}
	}
	n := heavyDays
	for _, s := range kept {
		if s.Sport != "strength" || s.Status == "missed" || s.Archived {
			continue
		}
		if s.TestKind != "" {
			return 0
		}
		if s.Key {
			n--
		}
	}
	return max(n, 0)
}

// addHeavyDays gives the week its strength sessions, heavy of them heavy,
// taking what time they lack from the easy endurance sessions in slots. usual
// is the strength the week would have had, from mins minutes: it says how many
// sessions the athlete's preferences and the week allow. Where the time cannot
// be found there are fewer heavy days, and with none the week is as usual.
func addHeavyDays(b WeekBrief, slots, usual []slotSession, mins, total float64, heavy int,
	kept []PlannedSession) []slotSession {

	most, least := len(usual), 1
	if most == 0 { // the athlete's most is done already
		return slots
	}
	most = max(most, heavy)
	if m := mostSessions(b, "strength"); m > 0 {
		most = min(most, m)
	}
	if b.Preferences != nil {
		if f, ok := b.Preferences.SessionsPerWeek["strength"]; ok {
			done := 0
			for _, s := range kept {
				if s.Sport == "strength" && s.Status != "missed" {
					done++
				}
			}
			if f.Max > 0 {
				most = min(most, f.Max-done)
			}
			least = max(least, atLeast(b, "strength", f.Min, done))
		}
	}
	spare := 0
	for _, s := range slots {
		spare += easySpare(s)
	}
	n, room := most, 0.0
	for heavy = min(heavy, n); heavy > 0; {
		want := float64(heavy*heavyMinutes + (n-heavy)*usefulMinutes("strength"))
		want = min(want, max(mins, float64(round5(total*mostLifting))))
		room = max(mins, min(want, mins+float64(spare)))
		if room >= float64(heavy*leastHeavy+(n-heavy)*shortestSession) {
			break
		}
		if n > least { // one session fewer, before one less heavy
			n--
			heavy = min(heavy, n)
		} else {
			heavy--
		}
	}
	if heavy <= 0 {
		return append(slots, usual...)
	}
	trimEasy(slots, round5(room-mins))

	long, short := room/float64(n), room/float64(n)
	if n > heavy && long < heavyMinutes {
		short = (room - float64(heavy*heavyMinutes)) / float64(n-heavy)
		short = min(float64(usefulMinutes("strength")), max(shortestSession, short))
		long = (room - short*float64(n-heavy)) / float64(heavy)
	}
	for i := range n {
		s := slotSession{PlannedSession{Sport: "strength", DurationMin: round5(short), Intensity: "moderate"}, purposeSupport}
		if i < heavy {
			s = slotSession{PlannedSession{Sport: "strength", DurationMin: round5(long), Intensity: "hard", Key: true}, purposeMain}
		}
		slots = append(slots, s)
	}
	return slots
}

// easySpare is what an easy endurance session can give up and still be worth
// doing. Nothing else in the week gives any.
func easySpare(s slotSession) int {
	if s.purpose != purposeEasy || s.Key || s.TestKind != "" || !enduranceSports[s.Sport] {
		return 0
	}
	return max(0, s.DurationMin-usefulMinutes(s.Sport)) / 5 * 5
}

// trimEasy takes minutes off the easy sessions, always from the longest.
func trimEasy(slots []slotSession, minutes int) {
	for ; minutes >= 5; minutes -= 5 {
		at := -1
		for i, s := range slots {
			if easySpare(s) >= 5 && (at < 0 || s.DurationMin > slots[at].DurationMin) {
				at = i
			}
		}
		if at < 0 {
			return
		}
		slots[at].DurationMin -= 5
	}
}

// heavyTurns shares the tested lifts out between the week's heavy days, by
// day: one a goal names first, then the next that has not had a day this
// week. The weeks carry on where the last left off. It returns the pick for
// each new heavy session, as its recipe.
func heavyTurns(b WeekBrief, slots []slotSession, dates []string, kept []PlannedSession) map[int]string {
	if strengthStyle(b) != StrengthMax {
		return nil
	}
	used := map[string]bool{}
	for _, s := range kept {
		if s.Status != "missed" {
			used[picked(s.Recipe, "main")] = true
		}
	}
	var days []int
	for i, s := range slots {
		switch {
		case s.purpose != purposeMain || dates[i] == "":
		case s.Title == "":
			days = append(days, i)
		default: // written already: a week being adjusted
			used[picked(s.Recipe, "main")] = true
		}
	}
	sort.SliceStable(days, func(x, y int) bool { return dates[days[x]] < dates[days[y]] })
	out := map[int]string{}
	for _, i := range days {
		for _, l := range mainLifts(b, heavyDays*weekTurn(b)) {
			if id := (move{name: l.name}).id(); !used[id] {
				out[i], used[id] = "main="+id, true
				break
			}
		}
	}
	return out
}

// fixedLifts is whether the heavy day's lift is the rotation's to choose
// rather than the model's.
func fixedLifts(b WeekBrief) bool { return strengthStyle(b) == StrengthMax && len(lifts(b)) > 0 }
