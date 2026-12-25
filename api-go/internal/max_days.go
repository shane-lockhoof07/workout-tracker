package internal

// Room for lifting around the days that decide it: the last days of a week
// already under way, and the days before a max-lift event.

// beforeMaxDays is how many days before a max-lift event stay easy, with no
// lifting. A max wants rested legs and back more than one more session.
const beforeMaxDays = 2

// maxLiftDates is the strength events a brief knows of, by date.
func maxLiftDates(b WeekBrief) map[string]bool {
	out := map[string]bool{}
	for _, ev := range b.UpcomingEvents {
		if kind, _ := ev["kind"].(string); kind == "strength" {
			if d, _ := ev["date"].(string); d != "" {
				out[d] = true
			}
		}
	}
	return out
}

// maxLiftWeek is whether the athlete goes for their maxes this week.
func maxLiftWeek(b WeekBrief) bool {
	for d := range maxLiftDates(b) {
		if d >= b.WeekStart && d < addDays(b.WeekStart, 7) {
			return true
		}
	}
	return false
}

// openDays counts the days that can still hold a session, where only part of
// the week is being planned, and 7 where all of it is.
func openDays(b WeekBrief) int {
	if b.PlanFrom == "" {
		return 7
	}
	days := map[string]bool{}
	for _, st := range weekStarts(b) {
		days[st.date] = true
	}
	return len(days)
}

// mostSessions is how many of a sport the days left have room for. Late in a
// week the athlete's "at least" can ask for more than that, and it put two
// short lifting sessions on one afternoon; one proper session serves them
// better. Lifting also wants a day between. In a week of maxes, the event is
// one of its lifting days. 0 is no limit.
func mostSessions(b WeekBrief, sport string) int {
	most := 0
	if d := openDays(b); d < 7 {
		most = max(1, d)
		if sport == "strength" {
			most = max(1, (d+1)/2)
		}
	}
	if sport == "strength" && maxLiftWeek(b) && (most == 0 || most > 2) {
		most = 2
	}
	return most
}

// atLeast is how many more of a sport the athlete's minimum asks for, as far
// as the days left can hold them.
func atLeast(b WeekBrief, sport string, minimum, done int) int {
	n := minimum - done
	if most := mostSessions(b, sport); most > 0 {
		n = min(n, most)
	}
	return n
}

// maxLiftCost is what a session costs in the days before a max-lift event,
// out days away. An easy, short one costs nothing.
func maxLiftCost(s PlannedSession, out int) float64 {
	if out < 1 || out > beforeMaxDays {
		return 0
	}
	c := 0.0
	if s.Sport == "strength" || s.Intensity != "easy" {
		c += 40
	}
	if s.DurationMin > 60 {
		c += 6
	}
	return c
}
