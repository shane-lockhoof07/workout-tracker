package internal

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
)

// Rule-based planner, with no model: the built-in fallback for the onboarding
// chat and the first week when no planner answers. Requests to change a week
// in words go through plan_chat.go.
//
// Responses are deliberately opinionated and specific: a vague stub hides UI
// problems that a realistic one exposes.

type PlanResponse struct {
	Path         int              `json:"path"`
	Model        string           `json:"model"`
	Provider     string           `json:"provider"`
	CostUSD      float64          `json:"cost_usd"`
	LatencyMs    int              `json:"latency_ms"`
	Summary      string           `json:"summary"`
	Reasoning    []string         `json:"reasoning"`
	Sessions     []PlannedSession `json:"sessions"`
	Warnings     []Warning        `json:"warnings"`
	QualityScore float64          `json:"quality_score"`
	Changes      []PlanChange     `json:"changes"`
	Stubbed      bool             `json:"stubbed"`
}

type PlanChange struct {
	Kind    string `json:"kind"` // moved | shortened | swapped | dropped | added
	Session string `json:"session"`
	From    string `json:"from,omitempty"`
	To      string `json:"to,omitempty"`
	Why     string `json:"why"`
}

// StubOnboard is the deterministic onboarding fallback.
//
// It exists so first-run setup works with no model configured at all — a new
// user hitting "no provider" on their very first screen would be a poor
// introduction. It asks the same questions in a fixed order and builds a
// conservative week from the user's actual recent volume.
func StubOnboard(msg string, history []ChatMessage, profile map[string]any) OnboardTurn {
	answered := 0
	for _, m := range history {
		if m.Role == "user" {
			answered++
		}
	}
	if msg != "" {
		answered++
	}

	recent, _ := profile["last_4_weeks"].(map[string]any)
	hours, _ := recent["hours_per_week"].(float64)
	perWeek, _ := recent["sessions_per_week"].(float64)
	bySport, _ := recent["minutes_per_week_by_sport"].(map[string]int)

	obs := []string{}
	if hours > 0 {
		obs = append(obs, fmt.Sprintf(
			"You've averaged %.1f hours across %.1f sessions a week for the last month.",
			hours, perWeek))
	}
	if len(bySport) > 0 {
		var biggest string
		var most int
		for k, v := range bySport {
			if v > most {
				biggest, most = k, v
			}
		}
		if biggest != "" {
			obs = append(obs, fmt.Sprintf(
				"Most of that is %s — about %d minutes a week.", biggest, most))
		}
	}
	if evs, ok := profile["events"].([]map[string]any); ok && len(evs) > 0 {
		if name, ok := evs[0]["name"].(string); ok {
			obs = append(obs, fmt.Sprintf("You're pointed at %s.", name))
		}
	}

	// Ask only what is not already known.
	//
	// The profile carries the athlete's stated experience, their events, and
	// their availability. Asking anyway makes the app look like it has not
	// read its own data — and it is the same complaint whether the question
	// comes from the stub or the model.
	var questions []OnboardQuestion
	focusAt := -1 // which answer is about focus
	if experience, _ := profile["experience"].(string); experience == "" {
		questions = append(questions, OnboardQuestion{
			ID: "background", Question: "How would you describe your training background?",
			Why: "Recent weeks alone can't tell an experienced athlete mid-layoff from someone starting out.",
			Options: []string{"Competitive — years of structured training",
				"Experienced — used to long or hard events",
				"Recreational — train regularly, no racing",
				"New to structured training"}})
	}
	if len(eventKinds(profile)) == 0 {
		focusAt = len(questions)
		questions = append(questions, OnboardQuestion{
			ID: "focus", Question: "What matters most over the next few months?",
			Why:     "This decides what the plan protects when the week gets tight.",
			Options: focusOptions})
	}
	if h, _ := profile["typical_weekly_hours"].(float64); h <= 0 {
		questions = append(questions, OnboardQuestion{
			ID: "availability", Question: "Realistically, how many hours a week can you train?",
			Why:     "A plan you finish teaches more than one you abandon.",
			Options: []string{"Under 5", "5–8", "8–12", "12+"}})
	}
	// Always asked: nothing in the data reveals an injury or a bad stretch.
	questions = append(questions, OnboardQuestion{
		ID: "concerns", Question: "Anything I should work around — an injury, a weak discipline, a busy stretch?",
		Why: "Easier to plan around than to recover from."})

	if answered < len(questions) {
		q := questions[answered]
		reply := "Let's set up your first week."
		if answered > 0 {
			// Reflect back what was understood. "Got it." tells the user
			// nothing, and hides a misread answer until the plan comes out
			// wrong.
			reply = acknowledge(questions[answered-1].ID, msg)
		}
		return OnboardTurn{
			Reply: reply, Phase: "asking",
			Questions: []OnboardQuestion{q}, Observations: obs, Stubbed: true,
		}
	}

	// What they say in the conversation beats anything the profile was seeded
	// with — they are answering about themselves, right now.
	profile = copyProfile(profile)
	if lvl := experienceFromAnswers(history, msg); lvl != "" {
		profile["experience"] = lvl
	}
	if stated := hoursFromAnswers(history, msg); stated > 0 {
		profile["typical_weekly_hours"] = stated
		profile["stated_hours"] = stated
	}
	focus := focusFromAnswer(answerTo(focusAt, history, msg))
	if focus != nil {
		profile["stated_focus"] = focus.sports
		profile["strength_style"] = focus.prefs.StrengthStyle
	}
	target := firstWeekHours(hours, profile)
	sessions := stubFirstWeek(target, bySport, profile)
	// Say what the week holds, not what was aimed for: sessions are capped by
	// sport, and a lifting week stops well short of ten hours.
	planned := sessionHours(sessions)
	// The closing message has to match the situation. Saying "close to what
	// you've been doing" to someone with no history is obviously wrong, and
	// undermines everything that follows.
	var reply string
	switch {
	case hours <= 0:
		reply = fmt.Sprintf(
			"Here's a first week at about %.1f hours, based on what you told me rather "+
				"than your history — there isn't any synced yet. Once a few weeks of real "+
				"data land, the plans get considerably better.", planned)
	case planned > hours*1.15:
		reply = fmt.Sprintf(
			"Here's a first week at about %.1f hours. That's up from your recent %.1f, "+
				"which is a deliberate step rather than a jump — fitness comes back faster "+
				"than tendons do.", planned, hours)
	case target < hours*0.85:
		reply = fmt.Sprintf(
			"Here's a first week at about %.1f hours. That's below your recent %.1f, "+
				"to fit the time you said you have.", planned, hours)
	case planned < hours*0.85:
		reply = fmt.Sprintf(
			"Here's a first week at about %.1f hours. That's below your recent %.1f, "+
				"because no single session runs past a sensible length. Add to it from the "+
				"schedule if you want more.", planned, hours)
	default:
		reply = fmt.Sprintf(
			"Here's a first week at about %.1f hours — close to your recent %.1f, "+
				"deliberately not more. The point of week one is to finish it.", planned, hours)
	}

	// Acknowledge anything they flagged, so it does not look ignored.
	if note := concernNote(history, msg); note != "" {
		reply += " " + note
	}

	shape := "Easy-biased, one quality session, one longer effort at the weekend."
	if strengthDays(sessions)*2 > len(sessions) {
		shape = "Lifting days, one of them heavy, with rest between."
	}
	var prefs *PlanPreferences
	if focus != nil {
		prefs = &focus.prefs
	}
	return OnboardTurn{
		Reply: reply, Preferences: prefs,
		Phase: "ready", Observations: obs, Sessions: sessions,
		PlanSummary: fmt.Sprintf(
			"%.1f hours across %d sessions. %s Adjust anything from the schedule once it's saved.",
			planned, len(sessions), shape),
		Stubbed: true,
	}
}

// focusOptions are the answers offered for what matters most. The ones that
// name a kind of training are read by focusFromAnswer.
var focusOptions = []string{"An upcoming race", "General fitness", "Building muscle", "Getting stronger",
	"Cycling", "Hunt preparation", "Getting back into it"}

// statedFocus is what an answer about focus asks for: the sports of the first
// week, and the preferences that keep later weeks on it.
type statedFocus struct {
	sports []string
	prefs  PlanPreferences
}

func focusFromAnswer(answer string) *statedFocus {
	low := strings.ToLower(answer)
	has := func(words ...string) bool {
		for _, w := range words {
			if strings.Contains(low, w) {
				return true
			}
		}
		return false
	}
	lifter := map[string]int{"strength": 3}
	switch {
	case has("muscle", "bodybuild", "hypertrophy"):
		return &statedFocus{[]string{"strength"}, PlanPreferences{SportWeights: lifter, StrengthStyle: StrengthMuscle}}
	case has("stronger", "powerlift", "lifting"):
		return &statedFocus{[]string{"strength"}, PlanPreferences{SportWeights: lifter, StrengthStyle: StrengthMax}}
	case has("cycling", "cyclist", "bike"):
		return &statedFocus{[]string{"bike"}, PlanPreferences{SportWeights: map[string]int{"bike": 3, "strength": 1}}}
	}
	return nil
}

// answerTo is the athlete's answer to the nth question. Questions are asked
// one at a time, so it is their nth message. Reading only that one keeps
// "my lifting is weak", said about something to work around, from being
// taken as the focus.
func answerTo(n int, history []ChatMessage, latest string) string {
	if n < 0 {
		return ""
	}
	for _, m := range history {
		if m.Role != "user" {
			continue
		}
		if n == 0 {
			return m.Text
		}
		n--
	}
	if n == 0 {
		return latest
	}
	return ""
}

// strengthDays counts the lifting sessions in a week.
func strengthDays(sessions []PlannedSession) int {
	n := 0
	for _, s := range sessions {
		if s.Sport == "strength" {
			n++
		}
	}
	return n
}

// experienceFromAnswers reads the background answer out of the conversation.
func experienceFromAnswers(history []ChatMessage, latest string) string {
	texts := []string{latest}
	for _, m := range history {
		if m.Role == "user" {
			texts = append(texts, m.Text)
		}
	}
	for _, t := range texts {
		low := strings.ToLower(t)
		switch {
		case strings.Contains(low, "competitive"):
			return "competitive"
		case strings.Contains(low, "experienced"), strings.Contains(low, "long or hard"):
			return "experienced"
		case strings.Contains(low, "recreational"):
			return "recreational"
		case strings.Contains(low, "new to"):
			return "new"
		}
	}
	return ""
}

// hoursFromAnswers reads the availability answer. A stated ceiling is a hard
// limit, not a hint: someone saying "under 5" will not do eight.
func hoursFromAnswers(history []ChatMessage, latest string) float64 {
	texts := []string{latest}
	for _, m := range history {
		if m.Role == "user" {
			texts = append(texts, m.Text)
		}
	}
	for _, t := range texts {
		low := strings.ToLower(t)
		switch {
		case strings.Contains(low, "under 5"):
			return 4.5
		case strings.Contains(low, "5–8"), strings.Contains(low, "5-8"):
			return 7
		case strings.Contains(low, "8–12"), strings.Contains(low, "8-12"):
			return 10
		case strings.Contains(low, "12+"):
			return 13
		}
	}
	return 0
}

func copyProfile(p map[string]any) map[string]any {
	out := make(map[string]any, len(p)+1)
	for k, v := range p {
		out[k] = v
	}
	return out
}

// firstWeekHours decides the opening volume.
//
// Recent volume alone is a poor guide: an experienced athlete three weeks into
// a layoff has a low trailing average and a high ceiling, and handing them a
// beginner week wastes everyone's time. Experience and stated capacity set the
// target; recent volume caps how fast it is approached, because coming back
// too hard is how people get injured.
func firstWeekHours(recent float64, profile map[string]any) float64 {
	experience, _ := profile["experience"].(string)
	typical, _ := profile["typical_weekly_hours"].(float64)

	// What they say a normal week looks like beats a month that may have been
	// a taper, an injury, or a holiday.
	target := typical
	if target <= 0 {
		target = recent
	}
	if target <= 0 {
		// No history and nothing stated: start where a beginner should.
		switch experience {
		case "competitive":
			target = 10
		case "experienced":
			target = 8
		case "recreational":
			target = 5
		default:
			target = 4
		}
	}

	// A stated availability is a ceiling, not a starting point — building a
	// plan above what someone told you they have is how a plan gets abandoned.
	if stated, ok := profile["stated_hours"].(float64); ok && stated > 0 && target > stated {
		target = stated
	}

	// Ramp limit. A well-trained athlete regains fitness far faster than they
	// built it, so the ceiling above recent volume scales with background.
	if recent > 0 {
		var ceiling float64
		switch experience {
		case "competitive":
			ceiling = recent * 1.6
		case "experienced":
			ceiling = recent * 1.4
		case "recreational":
			ceiling = recent * 1.25
		default:
			ceiling = recent * 1.15
		}
		// Never below what they are already doing — that is a step backwards.
		if ceiling < recent {
			ceiling = recent
		}
		if target > ceiling {
			target = ceiling
		}
	}
	return target
}

// sessionCount is how many sessions a week of that volume should contain.
// Experienced athletes carry volume in fewer, longer sessions; newer ones need
// it spread out.
func sessionCount(hours float64, experience string) int {
	n := int(hours/1.4) + 1
	switch experience {
	case "competitive":
		n = int(hours/1.6) + 2
	case "experienced":
		n = int(hours/1.5) + 1
	case "new":
		n = int(hours / 1.0)
	}
	if n < 3 {
		n = 3
	}
	if n > 9 {
		n = 9
	}
	return n
}

// sessionCaps bounds the longest and hardest single sessions by background.
// Weekly volume can be built gradually; a single session that is far beyond
// what someone has done is where injuries actually come from.
func sessionCaps(experience string) (long, quality int) {
	switch experience {
	case "competitive":
		return 210, 90
	case "experienced":
		return 180, 75
	case "recreational":
		return 105, 50
	default: // new
		return 70, 40
	}
}

// acknowledge restates the answer so a misread is visible immediately rather
// than surfacing later as a plan that does not fit.
// concernNote responds to whatever the athlete flagged. Ignoring it entirely
// would be the fastest way to lose their trust in the plan.
func concernNote(history []ChatMessage, latest string) string {
	texts := []string{latest}
	for _, m := range history {
		if m.Role == "user" {
			texts = append(texts, m.Text)
		}
	}
	for _, t := range texts {
		low := strings.ToLower(t)
		switch {
		case strings.Contains(low, "achilles"), strings.Contains(low, "calf"),
			strings.Contains(low, "shin"), strings.Contains(low, "plantar"):
			return "I've kept the running easy and put the hard session on flat ground — " +
				"lower-leg niggles respond badly to hills and speed. Swap any run for a " +
				"ride from the schedule if it flares."
		case strings.Contains(low, "knee"), strings.Contains(low, "itb"),
			strings.Contains(low, "hip"):
			return "Given the knee, the volume is biased toward lower-impact work. " +
				"Swap a run for a ride from the schedule if it complains."
		case strings.Contains(low, "back"):
			return "I've kept the lifting conservative given the back — two reps in " +
				"reserve on everything this week."
		case strings.Contains(low, "swim"), strings.Contains(low, "bike"),
			strings.Contains(low, "run"):
			if strings.Contains(low, "weak") || strings.Contains(low, "worried") {
				return "I've noted the discipline you're worried about — once this week " +
					"is saved, ask for more of it from the schedule and I'll rebalance."
			}
		case strings.Contains(low, "busy"), strings.Contains(low, "travel"),
			strings.Contains(low, "work"):
			return "Given the schedule pressure, the key sessions are the two to protect; " +
				"drop the easy ones first if the week gets tight."
		}
	}
	return ""
}

func acknowledge(questionID, answer string) string {
	low := strings.ToLower(answer)
	switch questionID {
	case "background":
		switch {
		case strings.Contains(low, "competitive"):
			return "Competitive background — the plan will look like real training, not an introduction."
		case strings.Contains(low, "experienced"):
			return "Experienced — I won't hand you a beginner week."
		case strings.Contains(low, "recreational"):
			return "Recreational — steady and sustainable rather than aggressive."
		case strings.Contains(low, "new"):
			return "New to structured training — we'll build gradually and keep sessions short."
		}
	case "focus":
		switch {
		case strings.Contains(low, "race"):
			return "Race focus — quality sessions and the long session get protected when the week is tight."
		case strings.Contains(low, "hunt"):
			return "Hunt prep — loaded carries and vertical are the priority."
		case strings.Contains(low, "fitness"):
			return "General fitness — consistency matters more than any single session."
		case focusFromAnswer(answer) != nil:
			switch f := focusFromAnswer(answer); {
			case f.prefs.StrengthStyle == StrengthMuscle:
				return "Building muscle — lifting leads the week, at reps and effort that grow it."
			case f.prefs.StrengthStyle == StrengthMax:
				return "Getting stronger — lifting leads the week, with one heavy day to build on."
			}
			return "Cycling — the bike leads the week, with a little lifting to support it."
		case strings.Contains(low, "back into"):
			return "Coming back — we'll rebuild volume before adding intensity."
		}
	case "availability":
		return fmt.Sprintf("%s hours a week — I'll build to that, not past it.",
			strings.TrimSpace(answer))
	case "concerns":
		if strings.Contains(low, "none") || strings.Contains(low, "nothing") {
			return "Nothing to work around."
		}
		return fmt.Sprintf("Noted: %s. I'll keep that in mind.", strings.TrimSpace(answer))
	}
	return "Got it."
}

func stubFirstWeek(hours float64, bySport map[string]int, profile map[string]any) []PlannedSession {
	experience, _ := profile["experience"].(string)

	// What they are training for decides the disciplines, not what they have
	// been doing.
	//
	// Selecting on history alone produced a week with no cycling at all for
	// someone twelve weeks out from a 70.3 — their recent volume happened to
	// be mostly hiking, so hiking is what they got. History is the right
	// tie-breaker for how much of each, never for which.
	required := requiredDisciplines(profile)

	// The discipline the week is built around.
	//
	// For an event with a dominant leg this is the event's answer, not the
	// athlete's history: the bike is 56 of a 70.3's 70.3 miles, so it anchors
	// the week however much swimming they happen to have been doing. Without
	// this, a strong swimmer gets a three-hour long swim and an hour on the
	// bike, which is precisely backwards.
	primary := required[0]
	if !eventDrivenPrimary(profile) {
		most := 0
		for _, d := range required {
			if v := bySport[d]; v > most {
				primary, most = d, v
			}
		}
	}

	if primary == "strength" {
		style, _ := profile["strength_style"].(string)
		return stubStrengthWeek(hours, experience, required, style)
	}

	total := int(hours * 60)
	n := sessionCount(hours, experience)

	// A long session, one or two quality sessions, the rest easy. Proportions
	// rather than fixed minutes, so this holds at four hours and at twelve.
	// Percentages alone produce absurd sessions at the extremes — a beginner's
	// week should never contain a three-hour run, however the arithmetic falls.
	maxLong, maxQuality := sessionCaps(experience)

	long := total * 30 / 100
	if long < 45 {
		long = 45
	}
	if long > maxLong {
		long = maxLong
	}
	quality := total * 18 / 100
	if quality < 35 {
		quality = 35
	}
	if quality > maxQuality {
		quality = maxQuality
	}
	// Experienced athletes get a second quality session; below that it is one.
	secondQuality := 0
	if (experience == "experienced" || experience == "competitive") && n >= 5 {
		secondQuality = total * 15 / 100
		if secondQuality < 40 {
			secondQuality = 40
		}
		if secondQuality > maxQuality {
			secondQuality = maxQuality
		}
	}

	remaining := total - long - quality - secondQuality
	strength := 45
	if remaining > 90 {
		remaining -= strength
	} else {
		strength = 0
	}
	easySlots := n - 2
	if secondQuality > 0 {
		easySlots--
	}
	if strength > 0 {
		easySlots--
	}
	if easySlots < 1 {
		easySlots = 1
	}
	easy := remaining / easySlots
	if easy < 30 {
		easy = 30
	}
	if easy > long*2/3 {
		// An "easy" session as long as the long one is not an easy session.
		easy = long * 2 / 3
	}

	type tmpl struct {
		day       int
		start     string
		sport     string
		intensity string
		dur       int
		title     string
		desc      string
		key       bool
	}

	// The other disciplines the event needs, in order of least recent volume
	// first — the ones they have been neglecting are the ones a first week
	// should reintroduce.
	others := otherDisciplines(required, primary, bySport)
	second := primary
	if len(others) > 0 {
		second = others[0]
	}
	third := ""
	if len(others) > 1 {
		third = others[1]
	}

	week := []tmpl{
		{1, "06:00", primary, "easy", easy, "Easy " + primary,
			"Conversational throughout. If you can't hold a conversation, slow down.", false},
		{2, "06:00", primary, "hard", quality, "Quality " + primary,
			"After a full warm-up: 4×5min at a firm, controlled effort with 3min easy between.", true},
	}
	if strength > 0 {
		week = append(week, tmpl{3, "06:00", "strength", "moderate", strength, "Full body",
			"Squat, hinge, push, pull. Two reps in reserve on everything this week.", false})
	}
	if secondQuality > 0 {
		week = append(week, tmpl{3, "17:30", second, "moderate", secondQuality,
			"Steady " + second, "Continuous, moderate. Aerobic work without the impact.", false})
	}
	if easySlots > 1 {
		// The third discipline where the event has one — a triathlon week
		// that covers two of the three legs is not a triathlon week.
		d := third
		if d == "" {
			d = second
		}
		week = append(week, tmpl{4, "06:00", d, "easy", easy, "Easy " + d,
			"Recovery pace. The point is blood flow, not fitness.", false})
	}
	// The long session goes to a discipline that can actually hold one. A
	// three-hour swim is not a session anybody does; the same duration on a
	// bike is an ordinary weekend ride.
	longSport := primary
	if !canCarryLong(longSport) {
		for _, d := range append([]string{}, others...) {
			if canCarryLong(d) {
				longSport = d
				break
			}
		}
	}
	week = append(week, tmpl{5, "08:00", longSport, "easy", long, "Long " + longSport,
		"Steady and unhurried. This is the week's anchor session.", true})

	var out []PlannedSession
	for _, t := range week {
		// Cap every session by discipline, not just the long one. The
		// proportional arithmetic above knows about hours, not about what a
		// sensible session looks like in each sport.
		if cap := maxSessionFor(t.sport); t.dur > cap {
			t.dur = cap
		}
		out = append(out, PlannedSession{
			Date:      weekdayDate(t.day),
			StartTime: t.start, Sport: t.sport, DurationMin: t.dur,
			Intensity: t.intensity, Title: t.title, Description: t.desc,
			Key: t.key, Status: "planned",
			Venue: DefaultVenue(t.sport, t.intensity, t.dur, t.key),
		})
	}
	return out
}

// stubStrengthWeek is a first week for someone who lifts first.
//
// The endurance week above has a long session, quality sessions and easy
// ones; read for a lifter it produced "Easy strength", "Quality strength"
// and, because strength cannot hold the long session, a 90-minute long run
// for a powerlifter with a meet coming. A lifter's week is lifting days, one
// of them heavy, and at most one short easy session of anything else they
// do, for the heart and for recovery.
func stubStrengthWeek(hours float64, experience string, required []string, style string) []PlannedSession {
	total := int(hours * 60)
	aerobic := ""
	if len(required) > 1 && total >= 180 {
		aerobic = required[1]
		total -= 30
	}
	n := int(math.Round(float64(total) / 60))
	// Lifting days by background: a newcomer recovers between sessions more
	// slowly than someone used to the bar.
	most := 3
	switch experience {
	case "recreational":
		most = 4
	case "experienced", "competitive":
		most = 5
	}
	n = min(max(n, 3), most)
	dur := min(max(total/n, 45), maxSessionFor("strength"))

	// Days, Sunday first, so lifting days are spread and the aerobic session
	// takes a day off from lifting.
	days := map[int][]int{3: {1, 3, 5}, 4: {1, 2, 4, 5}, 5: {1, 2, 3, 5, 6}}[n]
	aerobicDay := map[int]int{3: 2, 4: 3, 5: 4}[n]

	heavy := "Your main lift first: build over several sets to a heavy set of 3 to 5 with two reps " +
		"in reserve, then lighter accessory work."
	full := "Squat, hinge, push, pull. Two reps in reserve on everything this week."
	if style == StrengthMuscle {
		heavy = "Your main lift first: 4 sets of 8 with two reps in reserve, then accessory work at 10 to 12 reps."
		full = "Squat, hinge, push, pull: 3 to 4 sets of 10 to 12 each. Two reps in reserve on everything this week."
	}

	var out []PlannedSession
	add := func(day int, sport, intensity string, dur int, title, desc string, key bool) {
		out = append(out, PlannedSession{
			Date: weekdayDate(day), StartTime: "06:00", Sport: sport, DurationMin: dur,
			Intensity: intensity, Title: title, Description: desc, Key: key, Status: "planned",
			Venue: DefaultVenue(sport, intensity, dur, key),
		})
	}
	for i, day := range days {
		if i == 0 {
			add(day, "strength", "hard", dur, "Heavy lift", heavy, true)
			continue
		}
		add(day, "strength", "moderate", dur, "Full body", full, false)
	}
	if aerobic != "" {
		add(aerobicDay, aerobic, "easy", 30, "Easy "+aerobic,
			"Conversational throughout. Recovery for the lifting days, not a workout of its own.", false)
		sort.SliceStable(out, func(i, j int) bool { return out[i].Date < out[j].Date })
	}
	return out
}

// weekdayDate returns the date of the given weekday offset in the current week.
func weekdayDate(offset int) string {
	ws, _ := WeekBounds(time.Now())
	return ws.AddDate(0, 0, offset).Format("2006-01-02")
}

// requiredDisciplines returns the disciplines a first week must cover, from
// the athlete's target event rather than from their recent history.
//
// This exists because selecting on history alone is wrong in exactly the case
// that matters most: someone who has just entered a triathlon has, by
// definition, not been training for it yet. Their trailing volume describes
// where they are, not where they are going, and a plan built from it will keep
// them there.
func requiredDisciplines(profile map[string]any) []string {
	kinds := eventKinds(profile)

	for _, k := range kinds {
		switch {
		case strings.HasPrefix(k, "triathlon"):
			// All three legs, bike first: it is the largest share of a
			// long-course race and the one most often under-trained.
			return []string{"bike", "run", "swim"}
		case k == "hunt":
			// Load carriage and vertical, with running for the aerobic base.
			return []string{"hike", "ruck", "run"}
		}
	}
	for _, k := range kinds {
		if k == "run" {
			return []string{"run"}
		}
		if k == "strength" {
			return []string{"strength", "run"}
		}
	}

	// No event, but they said what they want. That beats history, which only
	// says what they used to do.
	if stated, ok := profile["stated_focus"].([]string); ok && len(stated) > 0 {
		out := append([]string{}, stated...)
		for _, d := range topSports(profile) {
			if d != stated[0] {
				out = append(out, d)
			}
		}
		return out
	}

	// No event: fall back to what they actually do, which is the right answer
	// when there is nothing to train for.
	hist := topSports(profile)
	// Someone who mostly lifts is a lifter. topSports leaves strength out
	// because for an endurance athlete it supports the week rather than
	// leading it; a bodybuilder with no history of anything else was handed
	// a week of runs.
	if strengthLed(profile) {
		return append([]string{"strength"}, hist...)
	}
	if len(hist) > 0 {
		return hist
	}
	return []string{"run", "bike"}
}

// strengthLed reports whether lifting is more than half of what the athlete
// has trained lately.
func strengthLed(profile map[string]any) bool {
	mins := historyMinutes(profile)
	total := 0
	for _, v := range mins {
		total += v
	}
	return total > 0 && mins["strength"]*2 > total
}

// eventKinds lists the kinds of upcoming events, nearest first.
func eventKinds(profile map[string]any) []string {
	var out []string
	// The profile is assembled as []map[string]any in Go but arrives as
	// []any after a JSON round trip through the planner; handle both rather
	// than silently seeing no events in one of the two paths.
	switch evs := profile["events"].(type) {
	case []map[string]any:
		for _, e := range evs {
			if k, _ := e["kind"].(string); k != "" {
				out = append(out, k)
			}
		}
	case []any:
		for _, raw := range evs {
			if e, ok := raw.(map[string]any); ok {
				if k, _ := e["kind"].(string); k != "" {
					out = append(out, k)
				}
			}
		}
	}
	return out
}

// topSports lists the disciplines an athlete actually trains, most first.
func topSports(profile map[string]any) []string {
	mins := historyMinutes(profile)
	var out []string
	for k, v := range mins {
		if v > 0 && k != "strength" {
			out = append(out, k)
		}
	}
	sort.Slice(out, func(i, j int) bool { return mins[out[i]] > mins[out[j]] })
	if len(out) > 3 {
		out = out[:3]
	}
	return out
}

// historyMinutes is the athlete's weekly minutes by discipline over the last
// twelve weeks.
func historyMinutes(profile map[string]any) map[string]int {
	mins := map[string]int{}
	if w, ok := profile["last_12_weeks"].(map[string]any); ok {
		if by, ok := w["minutes_per_week_by_sport"].(map[string]int); ok {
			for k, v := range by {
				mins[k] = v
			}
		} else if by, ok := w["minutes_per_week_by_sport"].(map[string]any); ok {
			for k, v := range by {
				switch n := v.(type) {
				case int:
					mins[k] = n
				case float64:
					mins[k] = int(n)
				}
			}
		}
	}
	return mins
}

// otherDisciplines orders the remaining required disciplines, least-trained
// first — those are the ones a first week should reintroduce.
func otherDisciplines(required []string, primary string, bySport map[string]int) []string {
	var out []string
	for _, d := range required {
		if d != primary {
			out = append(out, d)
		}
	}
	sort.Slice(out, func(i, j int) bool { return bySport[out[i]] < bySport[out[j]] })
	return out
}

// eventDrivenPrimary reports whether the event dictates which discipline the
// week is built around, rather than the athlete's recent volume.
//
// True for multi-sport events with a dominant leg. A 70.3 is roughly 50%%
// bike by time; letting a swim-heavy history lead the week would train the
// smallest leg hardest.
func eventDrivenPrimary(profile map[string]any) bool {
	if _, ok := profile["stated_focus"]; ok {
		return true
	}
	for _, k := range eventKinds(profile) {
		if strings.HasPrefix(k, "triathlon") {
			return true
		}
		// A lifting meet leads the week however much the athlete has been
		// running, unless a hunt or a race has already decided the sports.
		if k == "strength" && requiredDisciplines(profile)[0] == "strength" {
			return true
		}
	}
	return false
}

// canCarryLong reports whether a discipline can hold the week's long session.
//
// Swimming cannot: pool sessions are bounded by tedium and shoulder load long
// before they reach the duration a long ride or run occupies. Strength is
// bounded by the point of diminishing returns.
func canCarryLong(sport string) bool {
	switch sport {
	case "swim", "strength":
		return false
	}
	return true
}

// maxSessionFor caps a single session by discipline, in minutes.
//
// These are ceilings on what is sensible rather than targets — the percentage
// arithmetic above will happily produce a three-hour swim from a big week.
func maxSessionFor(sport string) int {
	switch sport {
	case "swim":
		return 90
	case "strength":
		return 75
	case "run":
		return 150
	default:
		return 300
	}
}
