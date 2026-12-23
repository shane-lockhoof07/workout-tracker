package internal

import "sort"

// sessionOrder sorts sessions by day, then by start time within the day.
func sessionOrder(s []PlannedSession) {
	sort.SliceStable(s, func(i, j int) bool {
		return s[i].Date+s[i].StartTime < s[j].Date+s[j].StartTime
	})
}

// todaySessions is every session on the day, whatever its status. A workout
// done this morning still belongs on today's card: seeing it ticked off is
// half the point, and hiding it would make a finished day look empty.
func todaySessions(sessions []PlannedSession, today string) []PlannedSession {
	out := []PlannedSession{}
	for _, s := range sessions {
		if s.Date == today {
			out = append(out, s)
		}
	}
	sessionOrder(out)
	return out
}

// upcomingSessions is the next few planned sessions after today. Today's
// sessions have their own card, so repeating them here would push the rest
// of the week off the list.
func upcomingSessions(sessions []PlannedSession, today string, n int) []PlannedSession {
	out := []PlannedSession{}
	for _, s := range sessions {
		if s.Date > today && s.Status == "planned" {
			out = append(out, s)
		}
	}
	sessionOrder(out)
	if len(out) > n {
		out = out[:n]
	}
	return out
}

// dashboardGoals orders current goals the way the Goals page does: priority
// first, then the nearest deadline, with undated goals last.
func dashboardGoals(goals []Goal) []Goal {
	out := append([]Goal{}, goals...)
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Priority != out[j].Priority {
			return out[i].Priority < out[j].Priority
		}
		di, dj := out[i].TargetDate, out[j].TargetDate
		if di == "" {
			di = "9999"
		}
		if dj == "" {
			dj = "9999"
		}
		return di < dj
	})
	return out
}
