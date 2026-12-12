package internal

import (
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"
)

// Changing a week in conversation, in three quick steps (adjust.go does the
// work):
//
//  1. read:  the model turns the message into changes, and the athlete is
//     shown what it understood. Nothing has moved yet.
//  2. apply: they agree, and Go makes the changes at once.
//  3. write: the model rewrites the sessions whose work changed, while the
//     athlete looks at the new week.
//
// A small model can read "a bigger week" as a smaller one. Step 1 is what
// makes that a wrong sentence to correct instead of a wrong week.

// Empty is whether an adjustment changes nothing.
func (w WeekAdjust) Empty() bool {
	return len(w.FreeDays) == 0 && len(w.AvoidSports) == 0 && len(w.Sports) == 0 &&
		(w.Volume == "" || w.Volume == "same") && !w.NoHard && len(w.DayLimits) == 0 &&
		len(w.Moves) == 0 && len(w.Remove) == 0
}

var sportNouns = map[string]string{"run": "running", "bike": "cycling", "swim": "swimming",
	"strength": "strength work", "ruck": "rucking", "hike": "hiking"}

// Describe says what the adjustment will do, a line a change, in words the
// athlete can agree with or correct.
func (w WeekAdjust) Describe(sessions []PlannedSession) []string {
	day := func(d string) string {
		t, err := time.Parse("2006-01-02", d)
		if err != nil {
			return d
		}
		return t.Format("Monday Jan 2")
	}
	noun := func(s string) string {
		if n := sportNouns[strings.ToLower(s)]; n != "" {
			return n
		}
		return s
	}
	var out []string
	say := func(f string, args ...any) { out = append(out, fmt.Sprintf(f, args...)) }
	switch w.Volume {
	case "much_less":
		say("Cut the week to about half")
	case "less":
		say("Make the week about a quarter smaller")
	case "more":
		say("Make the week bigger, by about 15%%")
	}
	if w.NoHard {
		say("Make every session easy")
	}
	for _, d := range w.FreeDays {
		say("Keep %s free", day(d))
	}
	for _, l := range w.DayLimits {
		if l.Minutes > 0 {
			say("At most %d minutes on %s", l.Minutes, day(l.Date))
		}
	}
	for _, s := range w.AvoidSports {
		say("No %s this week", noun(s))
	}
	for _, c := range w.Sports {
		say("%s %s", map[string]string{"less": "Less", "more": "More"}[c.Change], noun(c.Sport))
	}
	for _, m := range w.Moves {
		if m.Session >= 1 && m.Session <= len(sessions) {
			s := sessions[m.Session-1]
			say("Move “%s” from %s to %s", s.Title, day(s.Date), day(m.To))
		}
	}
	for _, n := range w.Remove {
		if n >= 1 && n <= len(sessions) {
			say("Remove “%s” on %s", sessions[n-1].Title, day(sessions[n-1].Date))
		}
	}
	return out
}

// readMessage is a brief's request, with any answers given to questions.
func readMessage(b WeekBrief) string {
	msg := strings.TrimSpace(b.AthleteRequest)
	for _, a := range b.Answers {
		msg += fmt.Sprintf("\nAsked %q, the athlete answered: %s", a.Question, a.Answer)
	}
	return strings.TrimSpace(msg)
}

// ReadWeekRequest reads what the athlete typed about a week as changes to
// it, without making them.
func (a *API) ReadWeekRequest(uid int, setup *weekPlanSetup, brief WeekBrief) (*WeekAdjust, []string, error) {
	red := NewRedactor(a.S.Users(), uid, a.RedactPII)
	redactWeekFreeText(red, &brief)
	brief.PreviousProposal = red.RedactSessions(brief.PreviousProposal)
	sessions := startingWeek(setup, brief)
	adj, err := a.Planner.ReadRequest(adjustRequest(brief, sessions, readMessage(brief)))
	if err != nil {
		return nil, nil, err
	}
	said := adj.Describe(sessions)
	for i := range said {
		said[i] = red.Restore(said[i])
	}
	adj.Reply = red.Restore(adj.Reply)
	adj.Question = red.Restore(adj.Question)
	return adj, said, nil
}

// adjustChat is the conversation's turn for a week laid out by Go. It
// reports false when it cannot take the turn, and the older chat should.
func (a *API) adjustChat(w http.ResponseWriter, uid int, req ChatRequest) bool {
	if len(req.Sessions) == 0 {
		return false
	}
	day, err := time.Parse("2006-01-02", req.Sessions[0].Date)
	if err != nil {
		return false
	}
	ws, _ := WeekBounds(day)
	setup, err := a.prepareWeekPlan(uid, ws.Format("2006-01-02"))
	if err != nil {
		return false
	}
	// What is done, or on a day gone by, is not up for change, but goes back
	// with the rest: applying a plan replaces the whole week.
	var live, rest []PlannedSession
	today := setup.now.Format("2006-01-02")
	for _, s := range req.Sessions {
		if s.Status == "planned" && s.Date >= today && !s.Archived {
			live = append(live, s)
		} else {
			rest = append(rest, s)
		}
	}
	if len(live) == 0 {
		return false
	}
	SortSessions(live) // the numbers the model was given
	brief := setup.brief
	brief.AthleteRequest = strings.TrimSpace(req.Message)
	brief.PreviousProposal = live
	reply := func(r ChatMessage, sessions []PlannedSession, extra ChatResponse) {
		r.Role = "assistant"
		extra.Reply, extra.Sessions = r, sessions
		writeJSON(w, 200, extra)
	}
	red := NewRedactor(a.S.Users(), uid, a.RedactPII)

	switch {
	case len(req.Write) > 0:
		redactWeekFreeText(red, &brief)
		want := map[int]bool{}
		for _, id := range req.Write {
			want[id] = true
		}
		var idx []int
		for i, s := range live {
			if want[s.ID] {
				idx = append(idx, i)
			}
		}
		out := red.RedactSessions(append([]PlannedSession(nil), live...))
		res, _, err := a.WriteSessions(brief, out, idx)
		if err != nil {
			log.Printf("writing changed sessions failed, keeping the built-in text: %v", err)
			reply(ChatMessage{}, req.Sessions, ChatResponse{})
			return true
		}
		out = restoreSessions(red, out)
		reply(ChatMessage{}, append(out, rest...), ChatResponse{CostUSD: res.CostUSD})

	case req.Adjust != nil:
		ch := ApplyAdjust(brief, live, *req.Adjust, setup.kept, setup.shifts)
		a.finishProposal(uid, setup, ch.Sessions)
		score, warnings := EvaluateWeek(weekSessionsWith(setup.kept, ch.Sessions), RuleContext{Shifts: setup.shifts})
		var write []int
		for _, i := range ch.Rewrite {
			write = append(write, ch.Sessions[i].ID)
		}
		changes := diffWeek(live, ch.Sessions)
		text := "Done. Here is the week with that change."
		if len(changes) == 0 {
			text = "The week already fits that, so nothing has moved."
		}
		all := append(ch.Sessions, rest...)
		reply(ChatMessage{Text: text, Proposal: &PlanResponse{Path: 3, Provider: "app", Model: "structure",
			Sessions: all, Warnings: warnings, QualityScore: score, Changes: changes, Summary: text}},
			all, ChatResponse{Write: write})

	default:
		adj, said, err := a.ReadWeekRequest(uid, setup, brief)
		if err != nil {
			log.Printf("reading the message failed, using the older chat: %v", err)
			return false
		}
		if !adj.Empty() && len(said) > 0 {
			reply(ChatMessage{Text: "This is what I understood. Shall I make the change?"}, req.Sessions,
				ChatResponse{Understood: said, Adjust: adj, CostUSD: adj.CostUSD})
			return true
		}
		text := strings.TrimSpace(adj.Question)
		if text == "" {
			text = strings.TrimSpace(adj.Reply)
		}
		if text == "" {
			text = "I didn't find a change to make in that. You can ask for a lighter or bigger week, days off, " +
				"more or less of a sport, or to move or drop a session."
		}
		reply(ChatMessage{Text: text}, req.Sessions, ChatResponse{CostUSD: adj.CostUSD})
	}
	return true
}

// diffWeek lists what changed between two versions of a week's sessions.
func diffWeek(before, after []PlannedSession) []PlanChange {
	was := map[int]PlannedSession{}
	for _, s := range before {
		was[s.ID] = s
	}
	when := func(s PlannedSession) string {
		t, err := time.Parse("2006-01-02", s.Date)
		if err != nil {
			return s.Date
		}
		return t.Format("Mon") + " " + s.StartTime
	}
	var out []PlanChange
	still := map[int]bool{}
	for _, s := range after {
		old, ok := was[s.ID]
		still[s.ID] = true
		if !ok {
			out = append(out, PlanChange{Kind: "added", Session: s.Title, To: when(s)})
			continue
		}
		if old.Sport != s.Sport {
			out = append(out, PlanChange{Kind: "swapped", Session: old.Title, From: old.Sport, To: s.Sport})
		}
		if old.Date != s.Date || old.StartTime != s.StartTime {
			out = append(out, PlanChange{Kind: "moved", Session: s.Title, From: when(old), To: when(s)})
		}
		if old.DurationMin != s.DurationMin {
			kind := "shortened"
			if s.DurationMin > old.DurationMin {
				kind = "lengthened"
			}
			out = append(out, PlanChange{Kind: kind, Session: s.Title, From: fmt.Sprintf("%d min", old.DurationMin),
				To: fmt.Sprintf("%d min", s.DurationMin)})
		}
		if old.Intensity != s.Intensity {
			out = append(out, PlanChange{Kind: "eased", Session: s.Title, From: old.Intensity, To: s.Intensity})
		}
	}
	for _, s := range before {
		if !still[s.ID] {
			out = append(out, PlanChange{Kind: "dropped", Session: s.Title, From: when(s), To: "removed"})
		}
	}
	return out
}
