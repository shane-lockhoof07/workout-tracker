package internal

// Which events and goals are still live.
//
// Everything the planner reasons from used to read the athlete's whole
// calendar, past included. The clearest symptom: a hunt from last autumn
// went on justifying rucking indefinitely, because "has a hunt" never asked
// "has a hunt still ahead". Past events also crowded the onboarding profile
// and the readiness page, where a race from March showed as "-240 days out".
//
// An event that has happened is kept on record — targets, assessments and
// history hang off it — but it stops shaping anything. These helpers are the
// one definition of "over" that every reader shares.

// eventIsPast reports whether an event's last day is before today. A
// multi-day event (a week-long hunt) is current until its end date passes,
// not just its start.
func eventIsPast(e Event, today string) bool {
	last := e.Date
	if e.EndDate > last {
		last = e.EndDate
	}
	return last != "" && last < today
}

// currentEvents drops events that are over. today is YYYY-MM-DD.
func currentEvents(events []Event, today string) []Event {
	out := make([]Event, 0, len(events))
	for _, e := range events {
		if !eventIsPast(e, today) {
			out = append(out, e)
		}
	}
	return out
}

// goalIsPast reports whether a goal's moment has gone: its target date has
// passed, or the event it was tied to is over. A goal with no date and no
// event ("squat bodyweight") is open-ended and never past.
func goalIsPast(g Goal, today string, eventsByID map[int]Event) bool {
	if g.TargetDate != "" && g.TargetDate < today {
		return true
	}
	if g.EventID != nil {
		if e, ok := eventsByID[*g.EventID]; ok && eventIsPast(e, today) {
			return true
		}
	}
	return false
}

// currentGoals keeps the active goals that are not past.
func currentGoals(goals []Goal, events []Event, today string) []Goal {
	byID := make(map[int]Event, len(events))
	for _, e := range events {
		byID[e.ID] = e
	}
	out := make([]Goal, 0, len(goals))
	for _, g := range goals {
		if g.Active && !goalIsPast(g, today, byID) {
			out = append(out, g)
		}
	}
	return out
}

// liveEvents is the athlete's events that are not over yet.
func (a *API) liveEvents(uid int) []Event {
	return currentEvents(a.S.Events(uid), a.S.Now().Format("2006-01-02"))
}

// liveGoals is the athlete's active goals that are not over yet.
func (a *API) liveGoals(uid int) []Goal {
	return currentGoals(a.S.Goals(uid), a.S.Events(uid), a.S.Now().Format("2006-01-02"))
}

// goalsForBrief reduces goals to what a model planning training needs: what
// they want, how much it matters, by when, and how far along they are.
//
// Goals are the athlete's intent in their own words — "carry 25 kg up 3,000
// ft", "first pull-up", "lose 5 lb without losing bike power" — and they
// are often the only place the planner learns about anything that is not a
// race. Without them a strength or body-composition goal had no way into the
// week at all.
func goalsForBrief(goals []Goal, events []Event) []map[string]any {
	if len(goals) == 0 {
		return nil
	}
	names := map[int]string{}
	for _, e := range events {
		names[e.ID] = e.Name
	}
	out := make([]map[string]any, 0, len(goals))
	for _, g := range goals {
		m := map[string]any{"name": g.Name, "priority": g.Priority}
		if g.Kind != "" {
			m["kind"] = g.Kind
		}
		if g.Discipline != "" {
			m["discipline"] = g.Discipline
		}
		if g.Description != "" {
			m["description"] = g.Description
		}
		if g.TargetDate != "" {
			m["target_date"] = g.TargetDate
		}
		if g.EventID != nil && names[*g.EventID] != "" {
			m["for_event"] = names[*g.EventID]
		}
		if g.TargetValue != 0 {
			m["current"] = g.CurrentValue
			m["target"] = g.TargetValue
			if g.Unit != "" {
				m["unit"] = g.Unit
			}
		}
		out = append(out, m)
	}
	return out
}
