package internal

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Adding to a week from the athlete's words: an extra session, or a field
// test. The model names the sport or test and the day; Go builds the session and
// fits the rest of the week round it (fit.go). Nothing planned is replaced
// unless the athlete asks for a swap. All of it is read back before anything
// changes.

// SessionAdd is a session to put in the week.
type SessionAdd struct {
	Date  string `json:"date"`
	Sport string `json:"sport"`
	// Test is the protocol to run (a TestKind), or "none" for ordinary training.
	Test string `json:"test"`
	// Miles is a run time trial's distance. 0: not said.
	Miles   float64 `json:"miles"`
	Minutes int     `json:"minutes"` // 0: not said
	Hard    bool    `json:"hard"`
	Indoors bool    `json:"indoors"`
	// Replaces is the number of the planned session the athlete asked to swap
	// for this one. 0, the usual case, is none: it is added.
	Replaces int `json:"instead_of"`
}

// SessionEase is a hard session made easy because of what was added.
type SessionEase struct {
	Session int    `json:"session"`
	Why     string `json:"why"`
}

// addableTests are the tests that can be asked for by name, with the sport
// each is written as. The same list is in service-planner/app/split.py.
var addableTests = map[TestKind]string{
	TestFTP20: "bike", TestCSS: "swim", TestRunThresh: "run", TestCooper: "run",
	TestRunTT: "run", TestOneRM: "strength", TestRuckTT: "ruck",
}

const defaultTrialMiles = 3.1

// addedMinutes is how long an added session is when the athlete does not say.
var addedMinutes = map[string]int{"run": 40, "bike": 45, "swim": 30, "strength": 40, "ruck": 60, "hike": 60}

var indoorVenue = map[string]string{"bike": "trainer", "run": "treadmill"}

func (s SessionAdd) isTest() bool { return addableTests[TestKind(s.Test)] != "" }

// cleanAdds settles what the model asked to add against the week: which can
// be done, what is swapped, and which existing test only has to move.
// What cannot be done goes in Skipped, in words for the athlete. It can run
// twice on the same changes: they come back from the browser once agreed.
func cleanAdds(b WeekBrief, sessions, kept []PlannedSession, adj *WeekAdjust) {
	adj.Skipped = nil
	if len(adj.Add) == 0 {
		return
	}
	skip := func(f string, args ...any) { adj.Skipped = append(adj.Skipped, fmt.Sprintf(f, args...)) }
	open := map[string]bool{}
	for _, d := range b.Availability {
		open[d.Date] = d.Date >= b.PlanFrom
	}
	movedTo := map[int]string{}
	for _, m := range adj.Moves {
		movedTo[m.Session] = m.To
	}
	var out []SessionAdd
	taken := map[int]bool{}
	added := map[string]bool{}
	for _, s := range adj.Add {
		s.Sport = strings.ToLower(s.Sport)
		if s.Replaces < 0 || s.Replaces > len(sessions) || taken[s.Replaces] {
			s.Replaces = 0
		}
		if s.isTest() {
			s.Sport = addableTests[TestKind(s.Test)]
			s.Hard = true
		} else {
			s.Test = "none"
		}
		if TestKind(s.Test) != TestRunTT || s.Miles < 0 {
			s.Miles = 0
		} else if s.Miles == 0 {
			s.Miles = defaultTrialMiles
		}
		s.Miles = min(s.Miles, 26.2)
		if addedMinutes[s.Sport] == 0 {
			continue
		}
		name := addName(s)
		switch {
		case !open[s.Date]:
			skip("I can't add the %s: %s is not one of the days left in this week.", name, dayName(s.Date))
			continue
		case slices.Contains(adj.FreeDays, s.Date):
			skip("I left out the %s, because %s is to be kept free.", name, dayName(s.Date))
			continue
		case slices.Contains(adj.AvoidSports, s.Sport):
			skip("I left out the %s, because there is to be no %s this week.", name, sportNouns[s.Sport])
			continue
		}
		key := s.Date + s.Sport + s.Test
		if added[key] {
			continue
		}
		added[key] = true
		if s.isTest() {
			if done := slices.IndexFunc(kept, func(k PlannedSession) bool {
				return k.TestKind == s.Test && k.Status != "missed" && !k.Archived
			}); done >= 0 && TestKind(s.Test) != TestRunTT {
				skip("The %s is already in this week, on %s.", name, dayName(kept[done].Date))
				continue
			}
			// The week has this test already: it moves. Time trials differ in
			// distance, so another one is another test.
			have := slices.IndexFunc(sessions, func(p PlannedSession) bool {
				return p.TestKind == s.Test && (TestKind(s.Test) != TestRunTT || p.Title == requestedTest(s).Title)
			})
			if have >= 0 && !slices.Contains(adj.Remove, have+1) {
				switch {
				case sessions[have].Date == s.Date:
					skip("The %s is already on %s.", name, dayName(s.Date))
				case movedTo[have+1] == "":
					adj.Moves = append(adj.Moves, SessionMove{Session: have + 1, To: s.Date})
					movedTo[have+1] = s.Date
				}
				continue
			}
		} else {
			// "Recreate the swim" is a new one of the same length.
			if r := s.Replaces; s.Minutes <= 0 && r > 0 && sessions[r-1].Sport == s.Sport {
				s.Minutes = sessions[r-1].DurationMin
			}
			if s.Minutes <= 0 {
				s.Minutes = addedMinutes[s.Sport]
			}
			s.Minutes = min(max(round5(float64(s.Minutes)), shortestSession), 300)
		}
		if s.Replaces > 0 {
			taken[s.Replaces] = true
		}
		out = append(out, s)
	}
	adj.Add = out
	// A session that is swapped is gone: nothing else is done to it.
	isTaken := func(n int) bool { return taken[n] }
	adj.Remove = slices.DeleteFunc(adj.Remove, isTaken)
	adj.Workouts = slices.DeleteFunc(adj.Workouts, isTaken)
	adj.Moves = slices.DeleteFunc(adj.Moves, func(m SessionMove) bool { return taken[m.Session] })
	adj.Picks = slices.DeleteFunc(adj.Picks, func(p SessionPicks) bool { return taken[p.Session] })
}

// addName is an added session in a few words.
func addName(s SessionAdd) string {
	if s.isTest() {
		t := requestedTest(s).Title
		if strings.HasPrefix(t, "Run ") || strings.HasPrefix(t, "Mile ") || strings.HasPrefix(t, "Loaded ") || strings.HasPrefix(t, "Half ") {
			t = strings.ToLower(t[:1]) + t[1:]
		}
		return t
	}
	noun := map[string]string{"bike": "ride", "strength": "strength session"}[s.Sport]
	if noun == "" {
		noun = s.Sport
	}
	if s.Hard {
		return "hard " + noun
	}
	if s.Sport == "strength" {
		return noun
	}
	return "easy " + noun
}

func dayName(date string) string {
	t, err := time.Parse("2006-01-02", date)
	if err != nil {
		return date
	}
	return t.Format("Monday Jan 2")
}

// describeAdd says what adding a session will do.
func describeAdd(s SessionAdd, sessions []PlannedSession) string {
	out := fmt.Sprintf("Add a %s on %s", addName(s), dayName(s.Date))
	if strings.HasPrefix(addName(s), "easy") || strings.HasPrefix(addName(s), "Estimated") {
		out = "Add an" + strings.TrimPrefix(out, "Add a")
	}
	if !s.isTest() {
		out += fmt.Sprintf(", %d min", s.Minutes)
	}
	if s.Indoors && indoorVenue[s.Sport] != "" {
		out += ", indoors"
	}
	if s.Replaces >= 1 && s.Replaces <= len(sessions) {
		r := sessions[s.Replaces-1]
		out += fmt.Sprintf(", in place of “%s”", r.Title)
		if r.Date != s.Date {
			out += " on " + dayName(r.Date)
		}
	}
	return out
}

// requestedTest is a test session the athlete asked for, rather than one the
// block scheduled.
func requestedTest(s SessionAdd) PlannedSession {
	kind := TestKind(s.Test)
	p, _ := ProtocolFor(kind)
	out := benchmarkSession(kind, p)
	out.Sport = addableTests[kind]
	steps := p.Steps
	switch kind {
	case TestRunTT:
		dist, of := fmt.Sprintf("%g mi", s.Miles), fmt.Sprintf("%g mi", s.Miles)
		for mi, name := range map[float64]string{3.1: "5k", 6.2: "10k", 13.1: "Half marathon"} {
			if s.Miles == mi {
				dist, of = name, name
			}
		}
		if s.Miles == 1 {
			dist, of = "Mile", "1 mile"
		}
		out.Title = dist + " time trial"
		// Warm-up and cool-down, and the trial at an easy guess of its pace.
		out.DurationMin = round5(35 + 10*s.Miles)
		steps = []string{
			"15 min easy warm-up, then 4 × 20 s strides with a full walk back",
			of + " as fast as you can, evenly paced, on a track or flat ground",
			"10 min easy cool-down",
			"Record the exact distance and time",
		}
	case TestCooper:
		out.DurationMin = 30
	}
	var desc strings.Builder
	for _, step := range steps {
		desc.WriteString("- " + step + "\n")
	}
	desc.WriteString("*Test: record the result in Tests.*")
	out.Description = desc.String()
	out.Rationale = "You asked for this test. It measures " + strings.ToLower(p.Measures) + "."
	if s.Indoors {
		out.Venue = indoorVenue[out.Sport]
	}
	return out
}

// addedSession builds an added session and finds it a time on its day beside
// what is already there. It reports the purpose its template is written for.
func addedSession(b WeekBrief, s SessionAdd, replaced *PlannedSession, week []PlannedSession) (PlannedSession, string) {
	var out PlannedSession
	purpose := purposeTest
	if s.isTest() {
		out = requestedTest(s)
	} else {
		out = PlannedSession{Sport: s.Sport, DurationMin: s.Minutes, Intensity: "easy"}
		if s.Sport == "strength" {
			out.Intensity = "moderate"
		}
		if s.Hard {
			out.Intensity, out.Key = "hard", true
		}
		if s.Indoors {
			out.Venue = indoorVenue[s.Sport]
		}
		purpose = sessionPurpose(out, false)
	}
	out.Date, out.Status = s.Date, "planned"
	clash := func(start string) bool {
		f := clock(start)
		for _, o := range week {
			if o.Date == s.Date && f < clock(o.StartTime)+o.DurationMin && clock(o.StartTime) < f+out.DurationMin {
				return true
			}
		}
		return false
	}
	if replaced != nil && replaced.Date == s.Date {
		out.StartTime, out.PlanID = replaced.StartTime, replaced.PlanID
		if !clash(out.StartTime) {
			return out, purpose
		}
	}
	// A start with room for it; failing that one that is at least free; and on
	// a day with no window at all the athlete's word that it fits.
	out.StartTime = ""
	fallback := ""
	for _, st := range weekStarts(b) {
		if st.date != s.Date || clash(st.start) {
			continue
		}
		if st.end-clock(st.start) >= out.DurationMin {
			out.StartTime = st.start
			break
		}
		if fallback == "" {
			fallback = st.start
		}
	}
	for _, st := range []string{fallback, "07:00", "12:00", "17:30", "20:00"} {
		if out.StartTime == "" && st != "" && !clash(st) {
			out.StartTime = st
		}
	}
	if out.StartTime == "" {
		out.StartTime = "12:00"
	}
	return out, purpose
}

// claimsChange matches a reply that says a change was or will be made. Only
// the lists change a week, so without them such a reply is untrue.
var claimsChange = regexp.MustCompile(`(?i)\b((i\s+(will|have|am going to)|i['’](ll|ve|m going to))\s+(\w+\s+){0,3}?` +
	`(add|mov|swap|chang|updat|schedul|replac|remov|drop|adjust|set|put|mak|made|modif|shift|` +
	`cancel|shorten|reduc|cleared|eased|cut\b|(taken|left)\s+(\w+\s+){0,4}?(out|off)\b)|` +
	`(has|have) been (added|moved|swapped|changed|updated|scheduled|replaced|removed|dropped|adjusted|cancell?ed|cleared|shortened|reduced)|` +
	`(is|are) now (added|moved|swapped|replaced|removed|dropped|cancell?ed|gone))`)

// claimsPast matches the same said in the past tense or in a word: "I removed
// all runs", "Moved the swim to Friday", "Done!". claimsMaybe is what may also
// be how the week was built ("I added a rest day because you race"), so it
// only counts in a sentence that gives no reason.
var (
	claimsPast = regexp.MustCompile(`(?i)(^\W*(ok(ay)?|sure|got it|all)?\W*done\b|` +
		`(^\W*|\bi\s+((just|also|then)\s+)?|^\W*(ok(ay)?|sure|got it)\W+)` +
		`(removed|dropped|moved|swapped|replaced|rescheduled|changed|updated|cancell?ed|cleared|took out)\b)`)
	claimsMaybe = regexp.MustCompile(`(?i)(^\W*|\bi\s+((just|also|then)\s+)?)(added|adjusted|shortened|reduced|eased|cut|scheduled|put|made)\b`)
	givesReason = regexp.MustCompile(`(?i)\b(because|since|so|as|to (keep|give|let|allow|avoid|help|build|leave|protect))\b`)
	supposes    = regexp.MustCompile(`(?i)\b(if|when|unless|before|until|once|had|wish|whether)\s+(\w+\s+)?$`)
	sentenceEnd = regexp.MustCompile(`[.!?]+(\s+|$)|\n+`)
)

// claimsDone is whether a reply says a change was or will be made.
func claimsDone(reply string) bool {
	if claimsChange.MatchString(reply) {
		return true
	}
	for _, s := range sentenceEnd.Split(reply, -1) {
		at := claimsPast.FindStringIndex(s)
		if at == nil && !givesReason.MatchString(s) {
			at = claimsMaybe.FindStringIndex(s)
		}
		if at != nil && !supposes.MatchString(s[:at[0]]) {
			return true
		}
	}
	return false
}

// deniesMaking matches a reply that says a session cannot be created, which
// the app can always do. Asked on 2026-12-22 to recreate a swim, the model
// said it had no way to generate one, and then, as the conversation now said
// so too, that it could not even if the old one was deleted.
var deniesMaking = regexp.MustCompile(`(?i)\bi\s*(['’]m\s+|am\s+)?(can\s?not|can['’]t|unable|not able|do not have|don['’]t have|have no)\b[^.]*` +
	`\b(re-?)?(creat|generat|mak|build|writ|design|add)\w*\b[^.]*\b(workout|session|swim|run|ride|lift)`)

const canMakeText = "I can make a new one, in place of a session or as an extra. Pick one below, " +
	"or tell me the sport and the day."

const noMatchText = "I couldn't find anything in the app's exercises and workouts that does that, so nothing has changed. " +
	"You can edit the session by hand from the calendar, or ask me to replace it with a new one."

const noChangeText = "I didn't find a change I can make in that, so nothing has changed. You can ask to add a session or a test, " +
	"for a lighter or bigger week, days off, more or less of a sport, to move or drop a session, or to swap what is in one."

// honestReply is the reply for a message that led to no change: the model's
// own answer, unless it claims something was done.
func honestReply(adj *WeekAdjust) string {
	reply := strings.TrimSpace(adj.Reply)
	switch {
	case len(adj.Skipped) > 0:
		return strings.Join(adj.Skipped, " ")
	case len(adj.Workouts) > 0:
		return noMatchText
	case claimsDone(reply):
		return noChangeText
	case deniesMaking.MatchString(reply):
		return canMakeText
	}
	return reply
}

// ChatTurn is one earlier message, as the model is shown it.
type ChatTurn struct {
	Role string `json:"role"`
	Text string `json:"text"`
}

const (
	chatTurns    = 8
	chatTurnSize = 600
)

// conversation is the recent turns a message may refer back to.
func conversation(history []ChatMessage, clean func(string) string) []ChatTurn {
	for len(history) > 0 && history[0].Role != "user" {
		history = history[1:] // the app's greeting
	}
	if len(history) > chatTurns {
		history = history[len(history)-chatTurns:]
	}
	var out []ChatTurn
	for _, m := range history {
		text := strings.TrimSpace(m.Text)
		if len(m.Understood) > 0 {
			text += "\n" + strings.Join(m.Understood, "\n")
		}
		if text == "" {
			continue
		}
		role := "assistant"
		if m.Role == "user" {
			role = "user"
		}
		if r := []rune(text); len(r) > chatTurnSize {
			text = string(r[:chatTurnSize]) + "…"
		}
		out = append(out, ChatTurn{role, clean(text)})
	}
	return out
}
