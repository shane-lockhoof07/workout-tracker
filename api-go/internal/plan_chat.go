package internal

import (
	"fmt"
	"log"
	"net/http"
	"regexp"
	"slices"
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
		len(w.Moves) == 0 && len(w.Remove) == 0 && len(w.Picks) == 0 &&
		len(w.Add) == 0 && len(w.Ease) == 0 && len(w.Shift) == 0 && len(w.Trim) == 0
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
	for _, s := range w.Add {
		out = append(out, describeAdd(s, sessions))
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
	for _, m := range w.Shift {
		if m.Session >= 1 && m.Session <= len(sessions) {
			s := sessions[m.Session-1]
			say("Move “%s” from %s to %s, %s", s.Title, day(s.Date), day(m.To), m.Why)
		}
	}
	for _, t := range w.Trim {
		if t.Session >= 1 && t.Session <= len(sessions) {
			s := sessions[t.Session-1]
			say("Shorten “%s” on %s from %d to %d min, %s", s.Title, day(s.Date), s.DurationMin, t.Minutes, t.Why)
		}
	}
	for _, e := range w.Ease {
		if e.Session >= 1 && e.Session <= len(sessions) {
			s := sessions[e.Session-1]
			on := s.Date
			for _, m := range w.Moves {
				if m.Session == e.Session {
					on = m.To
				}
			}
			say("Make “%s” on %s easy, as %s", s.Title, day(on), e.Why)
		}
	}
	return out
}

var asksToDrop = regexp.MustCompile(`(?i)\b(drop|remov|delet|skip|cancel|scrap|lose|miss|cut|take|leave|without|instead|no|not)\w*\b`)

// keepFreed keeps the sessions of a day that is to be free, for the app to move
// to other days. "Can't train Sunday through Tuesday" was read as those days
// free and their sessions dropped too, which cost most of the week. When the
// message has a word for dropping, they go as read.
func keepFreed(sessions []PlannedSession, msg string, adj *WeekAdjust) {
	if asksToDrop.MatchString(msg) {
		return
	}
	adj.Remove = slices.DeleteFunc(adj.Remove, func(n int) bool {
		return n >= 1 && n <= len(sessions) && slices.Contains(adj.FreeDays, sessions[n-1].Date)
	})
}

// readRequest reads a message about a week: the changes to its shape, then,
// if it asks for other content in some sessions, which.
func (a *API) readRequest(b WeekBrief, sessions, kept []PlannedSession, shifts map[string]Shift, msg string) (*WeekAdjust, error) {
	adj, err := a.Planner.For(b.Call).ReadRequest(adjustRequest(b, sessions, msg))
	if err != nil {
		return nil, err
	}
	keepFreed(sessions, msg, adj)
	if q := whichSession(b, sessions, msg, adj); q != "" {
		return &WeekAdjust{Question: q, CostUSD: adj.CostUSD}, nil
	}
	adj.Picks = nil // only from the menu below
	cleanAdds(b, sessions, kept, adj)
	fitWeek(b, sessions, kept, shifts, adj)
	req := RepickRequest{Message: msg, Conversation: b.Conversation}
	seen := map[int]bool{}
	var at []int // week numbers: the request counts from 1, as in WriteSessions
	for _, n := range adj.Workouts {
		if n < 1 || n > len(sessions) || seen[n] || slices.Contains(adj.Remove, n) {
			continue
		}
		seen[n] = true
		s := sessions[n-1]
		if menu := fullMenu(b, s); len(menu) > 0 {
			at = append(at, n)
			req.Sessions = append(req.Sessions, ChooseSlot{N: len(at), Sport: s.Sport, Minutes: s.DurationMin,
				Intensity: s.Intensity, Purpose: purposeText[sessionPurpose(s, false)], Choices: menu})
		}
	}
	defer writeAfresh(b, sessions, adj) // however the choosing goes
	if len(req.Sessions) == 0 {
		return adj, nil
	}
	res, err := a.Planner.For(b.Call).Repick(req)
	if err != nil { // the rest of what they asked still stands
		log.Printf("choosing what to change in a workout failed: %v", err)
		return adj, nil
	}
	adj.CostUSD += res.CostUSD
	for _, p := range res.Sessions {
		if p.N < 1 || p.N > len(at) || !seen[at[p.N-1]] {
			continue
		}
		n := at[p.N-1]
		seen[n] = false
		// Only what makes a difference.
		if s := sessions[n-1]; len(pickChanges(b, s, p.Picks)) > 0 {
			adj.Picks = append(adj.Picks, SessionPicks{n, p.Picks})
		}
	}
	return adj, nil
}

// suggestInstead is what to offer when a message changed nothing: requests the
// app can carry out, about the sessions the message named or, failing that,
// the ones written in an older way (outOfDate). Replacing a session builds a
// new one the way the app writes it now, so it gets there even when changing
// what is in the old one cannot. When the message named no session by number
// but was about making one, the sports in the athlete's own words say which.
func suggestInstead(b WeekBrief, live []PlannedSession, adj *WeekAdjust) []string {
	var out []string
	offer := func(s PlannedSession) {
		noun := map[string]string{"bike": "ride", "strength": "strength session"}[s.Sport]
		if noun == "" {
			noun = s.Sport
		}
		line := fmt.Sprintf("Replace “%s” on %s with a new %s", s.Title, dayName(s.Date), noun)
		if s.TestKind == "" && len(out) < 2 && !slices.Contains(out, line) {
			out = append(out, line)
		}
	}
	for _, n := range adj.Workouts {
		if n >= 1 && n <= len(live) {
			offer(live[n-1])
		}
	}
	if len(adj.Workouts) == 0 && adj.Reply == canMakeText {
		for _, s := range talkedAbout(b, live) {
			offer(s)
		}
	}
	if len(adj.Workouts) == 0 {
		for _, s := range live {
			if outOfDate(b, s) {
				offer(s)
			}
		}
	}
	return append(out, "I need an easier week", "Why is the week built this way?")
}

var sportWords = map[string]*regexp.Regexp{
	"swim": regexp.MustCompile(`(?i)\b(swim\w*|pool)\b`), "run": regexp.MustCompile(`(?i)\brun(s|ning)?\b`),
	"bike":     regexp.MustCompile(`(?i)\b(bike|biking|ride|cycl\w*)\b`),
	"strength": regexp.MustCompile(`(?i)\b(strength|lift\w*|gym)\b`),
	"ruck":     regexp.MustCompile(`(?i)\bruck\w*\b`), "hike": regexp.MustCompile(`(?i)\bhik\w*\b`),
}

// talkedAbout is the sessions of the sport the athlete last named, in this
// message or, for "can you make a new one?", an earlier one.
func talkedAbout(b WeekBrief, live []PlannedSession) []PlannedSession {
	said := []string{b.AthleteRequest}
	for i := len(b.Conversation) - 1; i >= 0; i-- {
		if t := b.Conversation[i]; t.Role == "user" {
			said = append(said, t.Text)
		}
	}
	for _, text := range said {
		var out []PlannedSession
		for _, s := range live {
			if re := sportWords[s.Sport]; re != nil && re.MatchString(text) {
				out = append(out, s)
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	return nil
}

// writeAfresh offers to write again, the way the app writes it now, a session
// the athlete asked to change that was written in an older way: a swim given
// only as time, before swims were sets of repeats. Nothing on its menu may
// differ from what it would get, but writing it afresh is still the change
// they asked for.
func writeAfresh(b WeekBrief, sessions []PlannedSession, adj *WeekAdjust) {
	for _, n := range adj.Workouts {
		if n < 1 || n > len(sessions) || slices.Contains(adj.Remove, n) || !outOfDate(b, sessions[n-1]) ||
			slices.ContainsFunc(adj.Picks, func(p SessionPicks) bool { return p.Session == n }) {
			continue
		}
		adj.Picks = append(adj.Picks, SessionPicks{Session: n})
	}
}

// outOfDate is whether a session was written before the app built that kind
// of workout from parts: a swim with no distance, which every swim the app
// writes now has, or a session with no recipe where it could have one. A
// coach's workout and a test are as they are meant to be.
func outOfDate(b WeekBrief, s PlannedSession) bool {
	if s.TestKind != "" || libraryPick(b, s) != nil {
		return false
	}
	if s.Sport == "swim" {
		return s.DistanceM == 0
	}
	if s.Recipe != "" {
		return false
	}
	fillRecipe(b, &s)
	return s.Recipe != ""
}

// understood is what an adjustment will do, in words, its picks included.
func understood(b WeekBrief, sessions []PlannedSession, adj *WeekAdjust) []string {
	out := adj.Describe(sessions)
	for _, p := range adj.Picks {
		if p.Session < 1 || p.Session > len(sessions) {
			continue
		}
		s := sessions[p.Session-1]
		day := s.Date
		if t, err := time.Parse("2006-01-02", s.Date); err == nil {
			day = t.Format("Monday")
		}
		changes := strings.Join(pickChanges(b, s, p.Picks), ", ")
		switch {
		case changes == "" && outOfDate(b, s):
			out = append(out, fmt.Sprintf("Write “%s” on %s afresh, %s", s.Title, day, afreshText(s)))
			continue
		case changes == "":
			continue
		}
		if asPlanned(b, s) {
			out = append(out, fmt.Sprintf("In “%s” on %s: %s", s.Title, day, changes))
		} else { // written by hand, or before workouts were built from parts
			out = append(out, fmt.Sprintf("Write “%s” on %s afresh, with %s", s.Title, day, changes))
		}
	}
	return out
}

// afreshText says how a session written afresh will read.
func afreshText(s PlannedSession) string {
	if s.Sport == "swim" {
		return "as sets of repeats at a target pace, with rest between them"
	}
	return "built from the app's own workouts"
}

// asPlanned is whether a session is still what its recipe makes.
func asPlanned(b WeekBrief, s PlannedSession) bool {
	return s.Recipe != "" && (s.Sport != "strength" ||
		slices.Equal(exerciseNames(s), exerciseNames(PlannedSession{Blocks: strengthBlocks(b, s)})))
}

// pickChanges says what picks would change in a session: "reverse lunge
// instead of goblet squat".
func pickChanges(b WeekBrief, s PlannedSession, picks []string) []string {
	after := s
	fillRecipe(b, &s)
	if !applyPicks(b, &after, picks) || after.Recipe == s.Recipe {
		return nil
	}
	name := func(s PlannedSession, slot string) string {
		id := choice(b, s, slot)
		for _, o := range optionsFor(b, s, slot) {
			if o.ID == id {
				what, _, _ := strings.Cut(o.What, ", needs: ")
				return what
			}
		}
		return ""
	}
	var out []string
	same := asPlanned(b, s)
	for _, slot := range slotsOf(b, after) {
		was, now := picked(s.Recipe, slot), picked(after.Recipe, slot)
		switch {
		case now == was || now == "" || now == ownWorkout && was == "":
		case now == ownWorkout:
			out = append(out, "the app's own workout instead of the library's")
		case slot == "session" || was == "" || !same:
			out = append(out, name(after, slot))
		default:
			out = append(out, name(after, slot)+" instead of "+name(s, slot))
		}
	}
	return out
}

// exerciseNames are a strength session's exercises, in order.
func exerciseNames(s PlannedSession) []string {
	var out []string
	for _, b := range s.Blocks {
		for _, e := range b.Exercises {
			out = append(out, e.Name)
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
	adj, err := a.readRequest(brief, sessions, setup.kept, setup.shifts, readMessage(brief))
	if err != nil {
		return nil, nil, err
	}
	said := understood(brief, sessions, adj)
	if len(said) == 0 {
		adj.Reply = honestReply(adj)
	} else { // the list says what will happen; add only what it leaves out
		adj.Reply = strings.TrimSpace(strings.Join(adj.Skipped, " ") + " " + adj.Note)
	}
	for i := range said {
		said[i] = red.Restore(said[i])
	}
	adj.Reply = red.Restore(adj.Reply)
	adj.Question = red.Restore(adj.Question)
	return adj, said, nil
}

// adjustChat is the conversation's turn for a week laid out by Go. It
// reports false when it cannot take the turn, and the older chat should.
func (a *API) adjustChat(w http.ResponseWriter, c Call, req ChatRequest) bool {
	uid := c.UserID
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
	brief.Call = c
	brief.AthleteRequest = strings.TrimSpace(req.Message)
	brief.PreviousProposal = live
	red := NewRedactor(a.S.Users(), uid, a.RedactPII)
	brief.Conversation = conversation(req.History, red.Text)
	reply := func(r ChatMessage, sessions []PlannedSession, extra ChatResponse) {
		r.Role = "assistant"
		extra.Reply, extra.Sessions = r, sessions
		writeJSON(w, 200, extra)
	}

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
		for i := range ch.Sessions {
			if ch.Sessions[i].ID == 0 { // added: the browser and the calendar tell sessions apart by id
				ch.Sessions[i].ID = a.S.NextID()
			}
		}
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
			text := "This is what I understood. Shall I make the change?"
			if len(adj.Ease)+len(adj.Shift)+len(adj.Trim) > 0 {
				text += " If you would rather I left the other sessions as they are, or changed them another way, just say so."
			}
			if adj.Reply != "" {
				text = adj.Reply + " " + text
			}
			if q := strings.TrimSpace(adj.Question); q != "" {
				text += " One question about the rest: " + q
			}
			reply(ChatMessage{Text: text}, req.Sessions,
				ChatResponse{Understood: said, Adjust: adj, CostUSD: adj.CostUSD})
			return true
		}
		text := strings.TrimSpace(adj.Question)
		var offer []string
		if text == "" { // not waiting on an answer, so say what could be asked instead
			offer = suggestInstead(brief, live, adj)
			text = strings.TrimSpace(adj.Reply)
		}
		if text == "" {
			text = noChangeText
		}
		reply(ChatMessage{Text: text}, req.Sessions, ChatResponse{CostUSD: adj.CostUSD, Suggestions: offer})
	}
	return true
}

// contentChange says what is different inside a session.
func contentChange(old, now PlannedSession) PlanChange {
	out := PlanChange{Kind: "changed", Session: old.Title}
	was, is := exerciseNames(old), exerciseNames(now)
	without := func(list, other []string) string {
		var left []string
		for _, n := range list {
			if !slices.Contains(other, n) {
				left = append(left, n)
			}
		}
		return strings.Join(left, ", ")
	}
	out.From, out.To = without(was, is), without(is, was)
	if out.From == "" || out.To == "" {
		out.From, out.To = "", ""
		if old.Title != now.Title {
			out.From, out.To = old.Title, now.Title
		}
	}
	return out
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
		if old.Sport == s.Sport && old.DurationMin == s.DurationMin && old.Intensity == s.Intensity && old.Recipe != s.Recipe {
			out = append(out, contentChange(old, s))
		}
	}
	for _, s := range before {
		if !still[s.ID] {
			out = append(out, PlanChange{Kind: "dropped", Session: s.Title, From: when(s), To: "removed"})
		}
	}
	return out
}
