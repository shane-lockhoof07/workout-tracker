package internal

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Reading a message with tools (PLANNER_ADJUST=tools).
//
// The usual reading (adjust.go) is one reply with every change in it. Here the
// model makes the changes one at a time and is shown the week each leads to,
// so it can see and undo a mistake. What comes out is the same WeekAdjust: Go
// still makes the changes, and the athlete still agrees to them first.

const (
	adjustTurns = 10
	// adjustWait is when to stop starting turns: somebody is waiting.
	adjustWait = 3 * time.Minute
	carryOn    = "Carry on: finish the changes, then reply."
	// notDone is said once to a model that claims a change it didn't make.
	// Only its next reply is heard, so it is asked for all of it.
	notDone = "Nothing has changed: you said it had, but the draft has no changes. If I asked for a change, " +
		"make it with the tools now. If it isn't clear which, ask. If it can't be made, say so. " +
		"Then answer my whole message again, including anything you can't do."
)

// readChanges reads what a message asks for, by whichever way is set.
func (a *API) readChanges(b WeekBrief, sessions, kept []PlannedSession, shifts map[string]Shift, msg string) (*WeekAdjust, error) {
	client, req := a.Planner.For(b.Call), adjustRequest(b, sessions, msg)
	if a.ReadWithTools {
		d := &weekDraft{b: b, sessions: sessions, kept: kept, shifts: shifts}
		adj, err := d.read(func(msgs []ToolMessage) (ToolMessage, float64, error) { return client.AdjustTurn(req, msgs) })
		if err == nil || a.NoReadFallback {
			return adj, err
		}
		log.Printf("reading the message with tools failed, reading it in one call: %v", err)
	}
	return client.ReadRequest(req)
}

// weekDraft is the changes so far.
type weekDraft struct {
	b              WeekBrief
	sessions, kept []PlannedSession
	shifts         map[string]Shift
	adj            WeekAdjust
}

// read runs the conversation to its end.
func (d *weekDraft) read(turn func([]ToolMessage) (ToolMessage, float64, error)) (*WeekAdjust, error) {
	var msgs []ToolMessage
	cost, said, nudged, started := 0.0, "", false, time.Now()
	claimed := "" // what it said it did, when it was told that it hadn't
	for n := 0; n < adjustTurns && time.Since(started) < adjustWait; n++ {
		m, usd, err := turn(msgs)
		cost += usd
		if err != nil {
			return nil, err
		}
		m.Role = "assistant"
		msgs = append(msgs, m)
		if s := strings.TrimSpace(m.Content); s != "" {
			said = s
		}
		for _, c := range m.ToolCalls {
			msgs = append(msgs, ToolMessage{Role: "tool", ToolName: c.Function.Name, Content: d.do(c.Function.Name, c.Function.Arguments)})
		}
		switch {
		case d.adj.Question != "":
		case len(m.ToolCalls) > 0:
			continue
		case said == "" && d.untouched() && !nudged:
			// Some models say their answer beside their last calls and then
			// nothing. One that has neither said nor done anything is told once.
			nudged = true
			msgs = append(msgs, ToolMessage{Role: "user", Content: carryOn})
			continue
		case claimed == "" && d.untouched() && claimsDone(said) && n+1 < adjustTurns:
			claimed, said = said, ""
			msgs = append(msgs, ToolMessage{Role: "user", Content: notDone})
			continue
		}
		if said == "" {
			said = claimed // which honestReply won't let through
		}
		out := d.adj
		out.CostUSD, out.Reply = cost, said
		// Small models often ask in words instead of with the tool.
		if out.Question == "" && d.untouched() && strings.HasSuffix(said, "?") && honestReply(&out) == said {
			out.Question = said
		}
		return &out, nil
	}
	return nil, errors.New("the model did not finish")
}

// untouched is whether nothing is to change.
func (d *weekDraft) untouched() bool { return d.adj.Empty() && len(d.adj.Workouts) == 0 }

type toolArgs map[string]any

func (a toolArgs) str(k string) string {
	switch v := a[k].(type) {
	case string:
		return strings.TrimSpace(v)
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	}
	return ""
}

func (a toolArgs) num(k string) float64 {
	f, _ := strconv.ParseFloat(a.str(k), 64)
	return f
}

func (a toolArgs) yes(k string) bool {
	b, _ := a[k].(bool)
	return b || strings.EqualFold(a.str(k), "true")
}

// do carries out one call and answers with the week it leads to, or with
// what was wrong and nothing changed.
func (d *weekDraft) do(name string, raw json.RawMessage) string {
	a := toolArgs{}
	if len(raw) > 0 && json.Unmarshal(raw, &a) != nil {
		return "Error: the arguments must be a JSON object."
	}
	date, sport := a.str("date"), strings.ToLower(a.str("sport"))
	n := int(a.num("session"))
	bad := func() string {
		if slices.Contains([]string{"keep_free", "limit_day", "move_session", "add_session"}, name) {
			if !slices.ContainsFunc(d.b.Availability, func(v DayAvailability) bool { return v.Date == date && date >= d.b.PlanFrom }) {
				return fmt.Sprintf("Error: %q is not one of the days left in this week.", date)
			}
		}
		if slices.Contains([]string{"move_session", "remove_session", "change_workout"}, name) && (n < 1 || n > len(d.sessions)) {
			return fmt.Sprintf("Error: there is no session %d; they are numbered 1 to %d.", n, len(d.sessions))
		}
		if slices.Contains([]string{"leave_out_sport", "change_sport", "add_session"}, name) && !preferenceDisciplines[sport] {
			return fmt.Sprintf("Error: %q is not a sport of this app.", sport)
		}
		return ""
	}()
	if bad != "" {
		return bad
	}
	w := &d.adj
	switch name {
	case "keep_free":
		w.FreeDays = with(w.FreeDays, date)
	case "limit_day":
		m := int(a.num("minutes"))
		if m < 1 {
			return "Error: give the minutes there are, or use keep_free for none."
		}
		w.DayLimits = append(slices.DeleteFunc(w.DayLimits, func(l DayLimit) bool { return l.Date == date }), DayLimit{date, m})
	case "move_session":
		moved := len(w.Moves)
		w.Moves = slices.DeleteFunc(w.Moves, func(m SessionMove) bool { return m.Session == n })
		if d.sessions[n-1].Date != date {
			w.Moves = append(w.Moves, SessionMove{n, date})
		} else if len(w.Moves) == moved { // otherwise it goes back to its own day
			return fmt.Sprintf("Session %d is already on that day.", n)
		}
	case "remove_session":
		w.Remove = with(w.Remove, n)
	case "leave_out_sport":
		w.AvoidSports = with(w.AvoidSports, sport)
	case "change_sport":
		c := a.str("change")
		if c != "less" && c != "more" {
			return `Error: change is "less" or "more".`
		}
		w.Sports = append(slices.DeleteFunc(w.Sports, func(s SportChange) bool { return s.Sport == sport }), SportChange{sport, c})
	case "change_volume":
		v := a.str("volume")
		if v != "much_less" && v != "less" && v != "more" {
			return `Error: volume is "much_less", "less" or "more".`
		}
		w.Volume = v
	case "make_easy":
		w.NoHard = true
	case "add_session":
		add := SessionAdd{Date: date, Sport: sport, Test: a.str("test"), Miles: a.num("miles"), Minutes: int(a.num("minutes")),
			Hard: a.yes("hard"), Indoors: a.yes("indoors"), Replaces: int(a.num("instead_of"))}
		if add.isTest() { // named as cleanAdds names them, so the same one is known again
			add.Sport = addableTests[TestKind(add.Test)]
		} else {
			add.Test = "none"
		}
		// The same session again is a correction of it, not a second one. A test
		// and a session of its sport are two.
		w.Add = append(slices.DeleteFunc(w.Add, func(s SessionAdd) bool {
			return s.Date == add.Date && s.Sport == add.Sport && s.Test == add.Test
		}), add)
	case "change_workout":
		w.Workouts = with(w.Workouts, n)
		return fmt.Sprintf("Noted: the content of session %d will change to fit their message. Its day and length stay.", n)
	case "leave_rest_alone":
		w.KeepRest = true
	case "start_over":
		*w = WeekAdjust{}
		return "Every change is taken back. The week is as planned."
	case "ask":
		q := a.str("question")
		if q == "" {
			return "Error: give the question."
		}
		w.Question = q
		return "Asked."
	default:
		return "Error: there is no such tool."
	}
	return d.preview()
}

func with[T comparable](list []T, x T) []T {
	if slices.Contains(list, x) {
		return list
	}
	return append(list, x)
}

// preview is the week the changes lead to, as the app would lay it out.
func (d *weekDraft) preview() string {
	// The steps below settle additions and fit the week by changing what they
	// are given, so they get a copy.
	var adj WeekAdjust
	raw, _ := json.Marshal(d.adj)
	if err := json.Unmarshal(raw, &adj); err != nil {
		return "Done."
	}
	sessions := slices.Clone(d.sessions)
	cleanAdds(d.b, sessions, d.kept, &adj)
	fitWeek(d.b, sessions, d.kept, d.shifts, &adj)
	after := ApplyAdjust(d.b, sessions, adj, d.kept, d.shifts)
	var b strings.Builder
	if said := adj.Describe(sessions); len(said) > 0 {
		b.WriteString("Changes so far: " + strings.Join(said, "; ") + ".\n")
	}
	for _, s := range adj.Skipped {
		b.WriteString("Not possible: " + s + "\n")
	}
	b.WriteString("The week would be:\n")
	total := 0
	for _, day := range d.b.Availability {
		if day.Date < d.b.PlanFrom {
			continue
		}
		var on []string
		for _, s := range after.Sessions {
			if s.Date == day.Date {
				on = append(on, fmt.Sprintf("%s %d min %s (%s)", s.Sport, s.DurationMin, s.Intensity, s.Title))
				total += s.DurationMin
			}
		}
		if len(on) == 0 {
			on = []string{"free"}
		}
		fmt.Fprintf(&b, "- %s %s: %s\n", day.Date, day.Weekday, strings.Join(on, "; "))
	}
	fmt.Fprintf(&b, "%.1f hours in all.", float64(total)/60)
	return b.String()
}
