package internal

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Conversational planning.
//
// Replan is a conversation, not a button. "I'm confident in the swim but
// worried about the bike" is the natural way to ask for a change, and it should
// not require translating that into a form. The model holds a live proposal;
// each turn refines it; nothing is written until the user applies.
//
// This file holds the message shapes and the fallback. The chat a planner
// takes is plan_chat.go: the model reads the message into a WeekAdjust, Go
// makes the changes and checks the week, and the model writes up what changed.
// It is a fixed pipeline on purpose, not a tool-using loop: Go decides what
// the week is, so the reply can say truthfully what changed, and each step is
// one model call, which a local model can answer in seconds.
//
// With PLANNER_MODE=full, or a turn plan_chat.go cannot take, the planner's
// own /chat answers instead. Respond() is the fallback when there is no
// planner or that call fails: intent is matched with regexes rather than a
// model. It keeps the invariant that matters: every proposal is scored by the
// same Go validator, and the reply reports what that scoring says rather than
// asserting success.

type ChatMessage struct {
	Role      string `json:"role"` // user | assistant
	Text      string `json:"text"`
	Timestamp string `json:"timestamp,omitempty"`
	// Proposal is attached to assistant turns that changed the plan, so the UI
	// can show a diff inline and offer Apply at that point in the conversation.
	Proposal *PlanResponse `json:"proposal,omitempty"`
	Thinking []string      `json:"thinking,omitempty"`
	// Understood is the changes an assistant turn read back, so a later
	// message can refer to them.
	Understood []string `json:"understood,omitempty"`
}

type ChatRequest struct {
	UserID    int           `json:"user_id"`
	WeekStart string        `json:"week_start"`
	Message   string        `json:"message"`
	History   []ChatMessage `json:"history"`
	// Sessions is the working set the conversation is editing — the live
	// proposal if one exists, otherwise the saved plan.
	Sessions []PlannedSession `json:"sessions"`
	// Adjust is changes the athlete has agreed to, to make now. Write is the
	// ids of sessions to write up again after one. See plan_chat.go.
	Adjust *WeekAdjust `json:"adjust,omitempty"`
	Write  []int       `json:"write,omitempty"`
}

type ChatResponse struct {
	Reply       ChatMessage      `json:"reply"`
	Sessions    []PlannedSession `json:"sessions"`
	Suggestions []string         `json:"suggestions"`
	// Understood is the message read back as changes, and Adjust the changes
	// themselves, to send back once the athlete agrees.
	Understood []string    `json:"understood,omitempty"`
	Adjust     *WeekAdjust `json:"adjust,omitempty"`
	// Write is the sessions whose text is still to be written.
	Write   []int   `json:"write,omitempty"`
	CostUSD float64 `json:"cost_usd,omitempty"`
}

// intent is what the user's message asks for. A real model infers this; the
// stub pattern-matches, which is enough to exercise every UI path.
type intent struct {
	kind       string // emphasise | deemphasise | volume | rest | move | swap | explain | question
	discipline string
	direction  int     // +1 more, -1 less
	amount     float64 // multiplier where relevant
	day        string
}

var disciplineWords = map[string][]string{
	"swim":     {"swim", "swimming", "pool", "water"},
	"bike":     {"bike", "biking", "cycling", "ride", "riding", "cycle"},
	"run":      {"run", "running", "jog"},
	"ruck":     {"ruck", "rucking", "pack", "hiking", "hike"},
	"strength": {"strength", "lifting", "lift", "gym", "weights"},
}

var (
	moreWords = regexp.MustCompile(`(?i)\b(more|increase|focus|emphasi[sz]e|worried|worry|weak|struggling|behind|concerned|need|nervous|prioriti[sz]e|heavy|heavier|extra|boost|build)\b`)
	lessWords = regexp.MustCompile(`(?i)\b(less|fewer|reduce|drop|cut|confident|strong|solid|good at|comfortable|dial back|ease|deprioriti[sz]e|maintain)\b`)
	restWords = regexp.MustCompile(`(?i)\b(rest|recover|recovery|easy week|deload|tired|exhausted|wrecked|burnt|burned out|fatigued|sore)\b`)
	volumeUp  = regexp.MustCompile(`(?i)\b(more volume|more hours|bigger week|harder week|ramp up|step up)\b`)
	volumeDn  = regexp.MustCompile(`(?i)\b(less volume|fewer hours|smaller week|lighter week|back off|scale back)\b`)
	whyWords  = regexp.MustCompile(`(?i)\b(why|explain|reason|rationale|what.s the point|how come)\b`)
	dayWords  = regexp.MustCompile(`(?i)\b(monday|tuesday|wednesday|thursday|friday|saturday|sunday)\b`)
	pctWords  = regexp.MustCompile(`(?i)(\d+)\s*%`)
)

func detectDisciplines(msg string) []string {
	var found []string
	low := strings.ToLower(msg)
	for disc, words := range disciplineWords {
		for _, w := range words {
			if regexp.MustCompile(`\b` + w + `\b`).MatchString(low) {
				found = append(found, disc)
				break
			}
		}
	}
	return found
}

// parseIntents handles the common real case of one sentence carrying two
// opposite asks — "confident in the swim but worried about the bike" — by
// splitting on contrast words and reading each half separately.
func parseIntents(msg string) []intent {
	var out []intent

	if whyWords.MatchString(msg) && len(detectDisciplines(msg)) == 0 {
		return []intent{{kind: "explain"}}
	}

	clauses := regexp.MustCompile(`(?i)\s*\b(but|however|though|although|while|whereas)\b\s*|[,;.]\s*`).
		Split(msg, -1)

	for _, c := range clauses {
		if strings.TrimSpace(c) == "" {
			continue
		}
		discs := detectDisciplines(c)
		up, down := moreWords.MatchString(c), lessWords.MatchString(c)

		if len(discs) > 0 {
			for _, d := range discs {
				switch {
				case up && !down:
					out = append(out, intent{kind: "emphasise", discipline: d, direction: 1})
				case down && !up:
					out = append(out, intent{kind: "deemphasise", discipline: d, direction: -1})
				case up && down:
					// Ambiguous within one clause; treat the first signal as
					// dominant rather than guessing.
					if moreWords.FindStringIndex(c)[0] < lessWords.FindStringIndex(c)[0] {
						out = append(out, intent{kind: "emphasise", discipline: d, direction: 1})
					} else {
						out = append(out, intent{kind: "deemphasise", discipline: d, direction: -1})
					}
				}
			}
			continue
		}

		switch {
		case restWords.MatchString(c):
			out = append(out, intent{kind: "rest", direction: -1, amount: 0.7})
		case volumeUp.MatchString(c):
			out = append(out, intent{kind: "volume", direction: 1, amount: 1.15})
		case volumeDn.MatchString(c):
			out = append(out, intent{kind: "volume", direction: -1, amount: 0.85})
		}
	}

	if m := pctWords.FindStringSubmatch(msg); m != nil {
		if n, err := strconv.Atoi(m[1]); err == nil && len(out) > 0 {
			f := 1 + float64(n)/100
			if out[0].direction < 0 {
				f = 1 - float64(n)/100
			}
			out[0].amount = f
		}
	}
	if d := dayWords.FindString(strings.ToLower(msg)); d != "" && len(out) > 0 {
		out[0].day = d
	}
	return out
}

// Respond produces the assistant's turn. It mutates a copy of the working set,
// scores it, and reports honestly — including when it could not do what was
// asked.
func Respond(req ChatRequest, ctx RuleContext, ev *EventReadiness, refs AthleteRefs) ChatResponse {
	sessions := append([]PlannedSession(nil), req.Sessions...)
	intents := parseIntents(req.Message)

	if len(intents) == 0 {
		return ChatResponse{
			Reply: ChatMessage{
				Role: "assistant",
				Text: "I can restructure the week around a discipline you want to focus on, " +
					"take volume up or down, or build in recovery. Tell me what's on your " +
					"mind — \"worried about the bike\", \"knackered, need an easy week\", " +
					"\"more swim frequency\" all work.",
			},
			Sessions:    sessions,
			Suggestions: defaultSuggestions(ev),
		}
	}

	if intents[0].kind == "explain" {
		return ChatResponse{
			Reply:       ChatMessage{Role: "assistant", Text: explainWeek(sessions, ev)},
			Sessions:    sessions,
			Suggestions: defaultSuggestions(ev),
		}
	}

	var changes []PlanChange
	var thinking []string
	var notes []string

	for _, in := range intents {
		switch in.kind {
		case "emphasise":
			c, t, n := emphasise(&sessions, in.discipline, refs)
			changes = append(changes, c...)
			thinking = append(thinking, t...)
			notes = append(notes, n...)
		case "deemphasise":
			c, t := deemphasise(&sessions, in.discipline)
			changes = append(changes, c...)
			thinking = append(thinking, t...)
		case "rest", "volume":
			f := in.amount
			if f == 0 {
				f = 0.8
			}
			c, t := scaleVolume(&sessions, f, in.kind == "rest")
			changes = append(changes, c...)
			thinking = append(thinking, t...)
		}
	}

	score, warnings := EvaluateWeek(sessions, ctx)

	proposal := &PlanResponse{
		Path: 3, Provider: "anthropic", Model: "claude-opus-5",
		CostUSD: 0.09 + float64(len(changes))*0.012, LatencyMs: 14200,
		Stubbed: true, Sessions: sessions, Warnings: warnings,
		QualityScore: score, Changes: changes,
		Summary: summarise(intents, changes),
	}

	return ChatResponse{
		Reply: ChatMessage{
			Role:     "assistant",
			Text:     replyText(intents, changes, notes, score, warnings, ev),
			Proposal: proposal,
			Thinking: thinking,
		},
		Sessions:    sessions,
		Suggestions: followUps(intents, ev),
	}
}

// emphasise converts the lowest-value session into the target discipline, and
// nudges an existing one longer. Frequency first: for a weak discipline it
// buys more than duration.
func emphasise(sessions *[]PlannedSession, disc string, refs AthleteRefs) ([]PlanChange, []string, []string) {
	var changes []PlanChange
	var thinking []string
	var notes []string

	s := *sessions
	existing := 0
	for _, x := range s {
		if x.Sport == disc {
			existing++
		}
	}
	thinking = append(thinking, fmt.Sprintf(
		"Current week has %d %s session(s).", existing, disc))

	// Convert a non-key session from an over-represented discipline.
	counts := map[string]int{}
	for _, x := range s {
		counts[x.Sport]++
	}
	best, bestCount := -1, 0
	for i, x := range s {
		if x.Key || x.Sport == disc || x.Status != "planned" {
			continue
		}
		if counts[x.Sport] > bestCount {
			best, bestCount = i, counts[x.Sport]
		}
	}

	if best >= 0 {
		from := s[best].Sport
		changes = append(changes, PlanChange{
			Kind: "swapped", Session: s[best].Title, From: from, To: disc,
			Why: fmt.Sprintf(
				"You have %d %s sessions and %d %s. Converting the easiest %s session "+
					"raises %s frequency without adding load.",
				counts[from], from, existing, disc, from, disc),
		})
		s[best].Sport = disc
		s[best].DistanceM = 0 // it was the old sport's
		s[best].Title = fmt.Sprintf("Zone 2 %s", disc)
		s[best].Description = fmt.Sprintf(
			"Added %s frequency. Keep it aerobic — this is about accumulating "+
				"time in the discipline, not making it hard.", disc)
		s[best].Vectors = ScoreVectors(disc, s[best].Intensity, s[best].DurationMin, 0, refs.WeightKg, 0)
		thinking = append(thinking, fmt.Sprintf(
			"Converted a %s session to %s — frequency matters more than duration "+
				"for a discipline you're behind on.", from, disc))
	} else {
		notes = append(notes, fmt.Sprintf(
			"I couldn't convert a session — everything else is either a key session "+
				"or already %s.", disc))
	}

	// Extend the longest existing session in that discipline — but never a
	// recovery session. Lengthening a recovery ride defeats its purpose and
	// quietly turns an easy week into a hard one.
	longest, longestDur := -1, 0
	for i, x := range s {
		if x.Sport != disc || x.Status != "planned" || isRecovery(x) {
			continue
		}
		if x.DurationMin > longestDur {
			longest, longestDur = i, x.DurationMin
		}
	}
	if longest < 0 && best < 0 {
		notes = append(notes, fmt.Sprintf(
			"The only %s work this week is recovery, which I've left alone — "+
				"lengthening it would stop it being recovery. Ask me for more volume "+
				"and I'll add a proper session.", disc))
	}
	if longest >= 0 && longest != best {
		old := s[longest].DurationMin
		setDuration(&s[longest], int(float64(old)*1.25))
		changes = append(changes, PlanChange{
			Kind: "lengthened", Session: s[longest].Title,
			From: fmt.Sprintf("%dmin", old), To: fmt.Sprintf("%dmin", s[longest].DurationMin),
			Why: "Extends the main aerobic session in the discipline you're prioritising.",
		})
		s[longest].Vectors = ScoreVectors(disc, s[longest].Intensity, s[longest].DurationMin, 0, refs.WeightKg, 0)
		thinking = append(thinking, "Extended the longest session in that discipline by 25%.")
	}

	*sessions = s
	return changes, thinking, notes
}

// deemphasise trims a discipline the user says they're confident in — that
// freed time is what funds the emphasis elsewhere.
// isRecovery spots sessions whose whole job is to be easy. Their duration and
// intensity are the point, so the planner leaves them alone.
func isRecovery(s PlannedSession) bool {
	t := strings.ToLower(s.Title)
	return strings.Contains(t, "recovery") || strings.Contains(t, "easy") ||
		strings.Contains(t, "shakeout")
}

func deemphasise(sessions *[]PlannedSession, disc string) ([]PlanChange, []string) {
	var changes []PlanChange
	var thinking []string
	s := *sessions

	count := 0
	for _, x := range s {
		if x.Sport == disc {
			count++
		}
	}
	if count == 0 {
		return nil, []string{fmt.Sprintf("No %s sessions this week to trim.", disc)}
	}
	// Keep at least one: dropping a discipline entirely loses feel, and feel
	// is what a confident athlete is relying on.
	if count == 1 {
		for i, x := range s {
			if x.Sport == disc && x.Status == "planned" && x.DurationMin > 30 {
				old := x.DurationMin
				setDuration(&s[i], int(float64(old)*0.75))
				changes = append(changes, PlanChange{
					Kind: "shortened", Session: x.Title,
					From: fmt.Sprintf("%dmin", old), To: fmt.Sprintf("%dmin", s[i].DurationMin),
					Why: fmt.Sprintf(
						"Trimmed rather than dropped — one %s session a week keeps the feel "+
							"without spending much time.", disc),
				})
				thinking = append(thinking, fmt.Sprintf(
					"Only one %s session, so trimmed instead of removing: technique decays "+
						"fast when frequency goes to zero.", disc))
				break
			}
		}
		*sessions = s
		return changes, thinking
	}

	for i, x := range s {
		if x.Sport == disc && !x.Key && x.Status == "planned" {
			changes = append(changes, PlanChange{
				Kind: "dropped", Session: x.Title,
				Why: fmt.Sprintf(
					"You said %s is in good shape. This frees time for the discipline "+
						"that needs it, and keeps %d %s session(s) to hold the feel.",
					disc, count-1, disc),
			})
			s = append(s[:i], s[i+1:]...)
			thinking = append(thinking, fmt.Sprintf(
				"Dropped one of %d %s sessions, keeping the rest.", count, disc))
			break
		}
	}
	*sessions = s
	return changes, thinking
}

func scaleVolume(sessions *[]PlannedSession, factor float64, rest bool) ([]PlanChange, []string) {
	var changes []PlanChange
	s := *sessions
	touched := 0
	for i, x := range s {
		if x.Status != "planned" {
			continue
		}
		if rest && x.Key {
			// A recovery week keeps its key sessions but takes the edge off —
			// that is what makes it recovery rather than a lost week. Intensity
			// comes down where there is intensity to drop, and duration comes
			// down either way: a 2.5h "easy" session is not a recovery week.
			if x.Intensity == "hard" || x.Intensity == "max" {
				changes = append(changes, PlanChange{
					Kind: "eased", Session: x.Title,
					From: x.Intensity, To: "moderate",
					Why: "Recovery week: keeps the key session, drops the intensity.",
				})
				s[i].Intensity = "moderate"
			}
			old := x.DurationMin
			// Key sessions shorten less than everything else, so the week still
			// has a shape.
			setDuration(&s[i], int(float64(old)*(factor+(1-factor)*0.5)))
			if s[i].DurationMin != old {
				changes = append(changes, PlanChange{
					Kind: "shortened", Session: x.Title,
					From: fmt.Sprintf("%dmin", old), To: fmt.Sprintf("%dmin", s[i].DurationMin),
					Why: "Trimmed the key session too — a recovery week that keeps a 2.5h session isn't one.",
				})
				touched++
			}
			continue
		}
		old := x.DurationMin
		setDuration(&s[i], int(float64(old)*factor))
		if s[i].DurationMin != old {
			touched++
		}
	}
	verb := "Reduced"
	if factor > 1 {
		verb = "Increased"
	}
	changes = append(changes, PlanChange{
		Kind: "scaled", Session: fmt.Sprintf("%d sessions", touched),
		From: "100%", To: fmt.Sprintf("%.0f%%", factor*100),
		Why: verb + " session durations across the week.",
	})
	*sessions = s
	return changes, []string{fmt.Sprintf("Scaled %d session(s) to %.0f%% of planned duration.", touched, factor*100)}
}

func summarise(intents []intent, changes []PlanChange) string {
	if len(changes) == 0 {
		return "No changes made."
	}
	var parts []string
	for _, in := range intents {
		switch in.kind {
		case "emphasise":
			parts = append(parts, "more "+in.discipline)
		case "deemphasise":
			parts = append(parts, "less "+in.discipline)
		case "rest":
			parts = append(parts, "recovery")
		case "volume":
			if in.direction > 0 {
				parts = append(parts, "more volume")
			} else {
				parts = append(parts, "less volume")
			}
		}
	}
	return fmt.Sprintf("Reweighted the week toward %s. %d change(s).",
		strings.Join(parts, " and "), len(changes))
}

func replyText(intents []intent, changes []PlanChange, notes []string,
	score float64, warnings []Warning, ev *EventReadiness) string {

	var b strings.Builder

	// Lead by reflecting the ask back, so it is obvious what was understood.
	var ups, downs []string
	for _, in := range intents {
		switch in.kind {
		case "emphasise":
			ups = append(ups, in.discipline)
		case "deemphasise":
			downs = append(downs, in.discipline)
		}
	}
	switch {
	case len(ups) > 0 && len(downs) > 0:
		fmt.Fprintf(&b, "Got it — more %s, less %s. ", strings.Join(ups, " and "), strings.Join(downs, " and "))
	case len(ups) > 0:
		fmt.Fprintf(&b, "Shifting the week toward %s. ", strings.Join(ups, " and "))
	case len(downs) > 0:
		fmt.Fprintf(&b, "Easing off %s. ", strings.Join(downs, " and "))
	default:
		b.WriteString("Adjusted the week. ")
	}

	if len(changes) == 0 {
		b.WriteString("Though I couldn't find anything to change without touching your key sessions.")
		return b.String()
	}
	fmt.Fprintf(&b, "I made %d change(s):\n", len(changes))
	for _, c := range changes {
		fmt.Fprintf(&b, "\n• %s", c.Why)
	}

	for _, n := range notes {
		fmt.Fprintf(&b, "\n\n%s", n)
	}

	// Report the validator honestly rather than claiming success.
	if score < 0.75 {
		fmt.Fprintf(&b, "\n\nWorth flagging: this scores %.0f%% on sequencing — ", score*100)
		if len(warnings) > 0 {
			fmt.Fprintf(&b, "%s. Nothing is blocked, but you may want me to space things out.", warnings[0].Message)
		} else {
			b.WriteString("the ordering isn't ideal.")
		}
	} else if len(warnings) > 0 {
		fmt.Fprintf(&b, "\n\nOne note: %s", warnings[0].Message)
	}

	// Connect the change back to the event, which is why any of it matters.
	if ev != nil && len(ups) > 0 {
		for _, u := range ups {
			for _, d := range ev.Disciplines {
				if d.Discipline == u {
					fmt.Fprintf(&b,
						"\n\nFor context: %s is at %d%% readiness for %s (%d days out)%s.",
						u, d.Score, ev.Event.Name, ev.DaysOut,
						leverNote(ev, u))
					break
				}
			}
		}
	}
	return b.String()
}

func leverNote(ev *EventReadiness, disc string) string {
	if ev.BiggestLever == disc {
		return ", and it's your biggest lever — this is the right call"
	}
	if ev.BiggestLever != "" {
		return fmt.Sprintf(", though %s is technically your biggest lever", ev.BiggestLever)
	}
	return ""
}

func explainWeek(sessions []PlannedSession, ev *EventReadiness) string {
	var b strings.Builder
	byDisc := map[string]int{}
	total := 0
	keys := 0
	for _, s := range sessions {
		byDisc[s.Sport] += s.DurationMin
		total += s.DurationMin
		if s.Key {
			keys++
		}
	}
	fmt.Fprintf(&b, "This week is %.1f hours across %d sessions, with %d key session(s).\n",
		float64(total)/60, len(sessions), keys)
	for _, d := range Disciplines {
		if byDisc[d] > 0 {
			fmt.Fprintf(&b, "\n• %s: %dmin (%.0f%%)", d, byDisc[d], float64(byDisc[d])/float64(total)*100)
		}
	}
	if ev != nil {
		fmt.Fprintf(&b, "\n\nIt's built around %s, %d days out. Overall readiness is %d%%",
			ev.Event.Name, ev.DaysOut, ev.Overall.Score)
		if ev.BiggestLever != "" {
			fmt.Fprintf(&b, ", and %s is where an extra hour buys the most finish time", ev.BiggestLever)
		}
		b.WriteString(".")
	}
	return b.String()
}

func defaultSuggestions(ev *EventReadiness) []string {
	out := []string{"Why is the week built this way?"}
	if ev != nil && ev.BiggestLever != "" {
		out = append(out, fmt.Sprintf("I'm worried about the %s", ev.BiggestLever))
	}
	return append(out, "I need an easier week", "More volume — I can handle it")
}

func followUps(intents []intent, ev *EventReadiness) []string {
	out := []string{"Space the hard sessions out more", "Actually, make it a bit easier"}
	// Offer to push further on what was emphasised — suggesting "even more X"
	// for a discipline the user just said they were confident in reads as not
	// having listened.
	for _, in := range intents {
		if in.kind == "emphasise" && in.discipline != "" {
			out = append([]string{fmt.Sprintf("Even more %s", in.discipline)}, out...)
			break
		}
	}
	return append(out, "Why did you make those changes?")
}
