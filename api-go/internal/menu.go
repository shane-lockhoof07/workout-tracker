package internal

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// What a session can be made of, and who picks.
//
// Everything here is data: interval sets, ways to run an easy hour, strength
// movements. For each session the options that fit its length, sport and phase
// are worked out, the model picks between them (write.go), and the pick is
// stored on the session as its Recipe. A pick that is not on that session's
// list is ignored, so whatever is chosen fits the time and uses the athlete's
// own numbers. With no model, the choices take turns.

// --- endurance -----------------------------------------------------------------

// interval is one way to fill a hard main set: equal repeats, or a ladder.
type interval struct {
	work, rest int // minutes
	zone       string
	ladder     []int // instead of work, when set
}

func (o interval) id() string {
	if len(o.ladder) > 0 {
		return fmt.Sprintf("ladder-%s-%s", strings.ReplaceAll(strings.Trim(fmt.Sprint(o.ladder), "[]"), " ", "-"), o.zone)
	}
	return fmt.Sprintf("%dmin-%s-rest%d", o.work, o.zone, o.rest)
}

// hardSets are each sport's hard main sets, taken in turn week by week.
// Swims are sets of distances instead (swim.go).
var hardSets = map[string][]interval{
	"run": {{5, 2, "threshold", nil}, {3, 2, "intervals", nil}, {8, 2, "threshold", nil}, {4, 2, "threshold", nil},
		{0, 2, "intervals", []int{1, 2, 3, 4, 3, 2, 1}}, {10, 3, "threshold", nil}, {2, 2, "intervals", nil},
		{6, 2, "threshold", nil}, {1, 1, "intervals", nil}, {0, 2, "threshold", []int{3, 5, 7, 5, 3}}},
	"bike": {{8, 3, "threshold", nil}, {4, 3, "vo2max", nil}, {10, 4, "threshold", nil}, {5, 2, "threshold", nil},
		{3, 3, "vo2max", nil}, {12, 4, "threshold", nil}, {0, 3, "vo2max", []int{2, 3, 4, 3, 2}}, {15, 5, "threshold", nil},
		{2, 2, "vo2max", nil}, {1, 1, "vo2max", nil}},
	"ruck": {{4, 2, "climb", nil}, {6, 3, "climb", nil}, {3, 2, "climb", nil}, {8, 4, "climb", nil}, {5, 3, "climb", nil}},
	"hike": {{4, 2, "climb", nil}, {6, 3, "climb", nil}, {8, 4, "climb", nil}, {3, 2, "climb", nil}},
}

// climbSets are the runner's hard sets when the goal is on hills under load.
var climbSets = []interval{{3, 2, "climb", nil}, {4, 2, "climb", nil}, {2, 2, "climb", nil}, {5, 3, "climb", nil},
	{1, 2, "climb", nil}}

// tempoSets break up a moderate main set too long to hold in one piece.
var tempoSets = []interval{{10, 2, "tempo", nil}, {15, 3, "tempo", nil}, {8, 2, "tempo", nil}, {20, 4, "tempo", nil},
	{12, 3, "tempo", nil}, {0, 2, "tempo", []int{6, 8, 10, 8, 6}}}

// mostRepeats keeps short repeats countable.
const mostRepeats = 12

// fit is how many repeats of a set fit in the minutes, and what they take.
func (o interval) fit(minutes int) (n, used int) {
	most := mostHard[o.zone]
	if len(o.ladder) > 0 {
		work := 0
		for _, m := range o.ladder {
			work += m
		}
		used = work + o.rest*len(o.ladder)
		if used > minutes || most > 0 && work > most {
			return 0, 0
		}
		return 1, used
	}
	n = minutes / (o.work + o.rest)
	if most > 0 {
		n = min(n, most/o.work)
	}
	if n = min(n, mostRepeats); n < 2 {
		return 0, 0
	}
	return n, n * (o.work + o.rest)
}

// text words a set that fits. The zone's numbers follow in brackets.
func (o interval) text(b WeekBrief, sport string, n int) string {
	rest := fmt.Sprintf(", %d min easy after each", o.rest)
	if o.zone == "climb" {
		rest = fmt.Sprintf(", %d min easy back down after each", o.rest)
	}
	set := fmt.Sprintf("%d × %d min at %s", n, o.work, zoneWords[o.zone])
	if len(o.ladder) > 0 {
		set = fmt.Sprintf("%s min ladder at %s", strings.ReplaceAll(strings.Trim(fmt.Sprint(o.ladder), "[]"), " ", "-"),
			zoneWords[o.zone])
	} else if n == 1 {
		set, rest = fmt.Sprintf("%d min at %s", o.work, zoneWords[o.zone]), ""
	}
	return set + " (" + zoneText(b, sport, o.zone) + ")" + rest
}

// style is a way to do an easy or long session. Its words follow the pace.
type style struct {
	id, sports, text string
	long             bool   // for the long session, else for an easy one
	phases           string // "" is any
	needs            int    // least minutes of steady work
	legs             bool   // asks a little of the legs: not for a beginner, or a rest week
	outdoors         bool   // needs real ground: not for a trainer or a treadmill
}

var styles = []style{
	{id: "steady", sports: "run bike swim ruck hike"},
	{id: "strides", sports: "run", needs: 20, legs: true,
		text: ", with 6 relaxed strides of 20 s spread over the last 10 min, walking back after each"},
	{id: "rolling", sports: "run ruck hike bike", outdoors: true, text: ", over rolling ground: hold the effort, not the pace"},
	{id: "soft-ground", sports: "run ruck hike", text: ", on grass, gravel or trail if you can, with quick short steps"},
	{id: "cadence", sports: "bike", needs: 20, text: ", with five 1 min spells of quick, light pedalling"},
	{id: "single-leg", sports: "bike", needs: 20, text: ", with four 30 s turns of pedalling mostly with one leg, each side"},
	{id: "drills", sports: "swim", text: ", swapping a length of drill for every third length"},
	{id: "pull", sports: "swim", text: ", about half of it with a pull buoy and long strokes"},
	{id: "mixed", sports: "swim", text: ", with a length of backstroke after every fourth"},
	{id: "steady", sports: "run bike swim ruck hike", long: true},
	{id: "rolling", sports: "run bike ruck hike", long: true, outdoors: true, text: ", over rolling ground: hold the effort, not the pace"},
	{id: "steady-finish", sports: "run bike ruck hike", long: true, phases: "build peak", needs: 45, legs: true,
		text: ", the last 15 min a little stronger, effort 5 out of 10"},
	{id: "fuelling", sports: "run bike ruck hike", long: true, phases: "build peak", needs: 60,
		text: ", eating and drinking exactly as you will on the day"},
	{id: "two-halves", sports: "run bike hike", long: true, needs: 40,
		text: ", the second half a touch quicker than the first and still conversational"},
	{id: "long-strokes", sports: "swim", long: true, text: ", counting strokes for one length in four"},
}

func (st style) suits(b WeekBrief, sport, purpose string, steady int, indoor bool) bool {
	return !(st.outdoors && indoor) && st.long == (purpose == purposeLong) && hasWord(st.sports, sport) && steady >= st.needs &&
		(st.phases == "" || hasWord(st.phases, b.Phase)) && !(st.legs && (beginner(b) || b.Recovery || tapering(b)))
}

func hasWord(list, w string) bool { return slices.Contains(strings.Fields(list), w) }

func stylesFor(b WeekBrief, sport, purpose string, steady int, indoor bool) []style {
	var out []style
	for _, st := range styles {
		if st.suits(b, sport, purpose, steady, indoor) {
			out = append(out, st)
		}
	}
	return out
}

// setsFor are the interval sets a quality session could use, most usual first.
func setsFor(b WeekBrief, s PlannedSession) []interval {
	switch {
	case s.Intensity == "moderate":
		return tempoSets
	case hilly(b) && s.Sport == "run":
		return climbSets
	}
	return hardSets[s.Sport]
}

// --- strength --------------------------------------------------------------------

// move is a strength movement. reps is "12", "10 ea" or "30s ea", and empty
// where the session's own scheme decides.
type move struct{ name, reps string }

func (m move) id() string { return strings.ReplaceAll(exerciseKey(m.name), " ", "-") }

// text is the movement as a sentence says it.
func (m move) text() string {
	name := strings.ReplaceAll(strings.ToLower(m.name), "romanian", "Romanian")
	reps, side := strings.CutSuffix(m.reps, " ea")
	if reps == "" {
		return name
	}
	if n, held := strings.CutSuffix(reps, "s"); held {
		reps = n + " s"
	}
	if side {
		reps += " each side"
	}
	return fmt.Sprintf("%s (%s)", name, reps)
}

var (
	lowerMoves = []move{{"Goblet squat", ""}, {"Romanian deadlift", ""}, {"Split squat", "8 ea"}, {"Hip thrust", ""},
		{"Reverse lunge", "8 ea"}, {"Leg press", ""}, {"Single-leg Romanian deadlift", "8 ea"},
		{"Kettlebell swing", "12"}, {"Front squat", ""}}
	pushMoves = []move{{"Push-up", ""}, {"Dumbbell bench press", ""}, {"Overhead press", ""},
		{"Incline dumbbell press", ""}, {"Half-kneeling press", "8 ea"}, {"Dumbbell shoulder press", ""}, {"Dip", ""}}
	pullMoves = []move{{"Dumbbell row", "8 ea"}, {"Lat pulldown", ""}, {"Pull-up", ""}, {"Seated cable row", ""},
		{"Inverted row", ""}, {"Chest-supported row", ""}, {"Face pull", "12"}}
	legExtras = []move{{"Calf raise", "12"}, {"Step-up", "10 ea"}, {"Glute bridge", "12"}, {"Lateral lunge", "8 ea"},
		{"Hamstring curl", "10"}, {"Tibialis raise", "15"}, {"Single-leg calf raise", "10 ea"}, {"Step-down", "8 ea"}}
	coreMoves = []move{{"Side plank", "30s ea"}, {"Dead bug", "10 ea"}, {"Plank", "40s"}, {"Pallof press", "10 ea"},
		{"Farmer carry", "40s"}, {"Bird dog", "10 ea"}, {"Hanging knee raise", "10"}, {"Suitcase carry", "30s ea"}}
)

// mainMoves can stand in for the heavy day's lift where there is no barbell.
var mainMoves = []move{{"Goblet squat", ""}, {"Dumbbell bench press", ""}, {"Romanian deadlift", ""}}

// kit is what a movement needs beyond the floor and a pair of dumbbells, for
// the model to set against what the athlete has.
var kit = map[string]string{"back squat": "barbell", "front squat": "barbell", "deadlift": "barbell", "bench press": "barbell",
	"overhead press": "barbell", "barbell row": "barbell", "leg press": "machine", "hamstring curl": "machine",
	"lat pulldown": "cable machine", "seated cable row": "cable machine", "face pull": "cable or band",
	"pallof press": "cable or band", "pull up": "pull-up bar", "hanging knee raise": "pull-up bar",
	"inverted row": "low bar", "dip": "dip bars", "chest supported row": "bench and dumbbells", "kettlebell swing": "kettlebell"}

func withKit(text, name string) string {
	if k := kit[exerciseKey(name)]; k != "" {
		return text + ", needs: " + k
	}
	return text
}

// slotMoves are the movements for each place in a strength session.
var slotMoves = map[string][]move{"lower": lowerMoves, "push": pushMoves, "pull": pullMoves, "leg": legExtras,
	"core": coreMoves, "second": slices.Concat(lowerMoves[:5], pullMoves[:4], pushMoves[1:4])}

// slotOptions is what a slot may hold: the athlete's tested lifts that suit
// it, then the movements, less anything they have shown they swap away.
// Tested ones come as a move too; strengthWork looks up the max.
func slotOptions(b WeekBrief, slot string, not string) []move {
	var out []move
	seen := map[string]bool{exerciseKey(not): not != ""}
	add := func(m move) {
		if b.Training != nil {
			if sw, ok := b.Training.Swaps[exerciseKey(m.name)]; ok {
				m = move{sw.To, m.reps}
			}
		}
		if k := exerciseKey(m.name); !seen[k] {
			seen[k] = true
			out = append(out, m)
		}
	}
	for _, l := range lifts(b) {
		if slot == "second" || supports(l, slot) {
			add(move{l.name, ""})
		}
	}
	for _, m := range slotMoves[slot] {
		add(m)
	}
	return out
}

// supports is whether a tested lift suits a support day's slot.
func supports(l lift, slot string) bool {
	for _, w := range supportLifts[slot] {
		if strings.Contains(strings.ToLower(l.name), w) {
			return true
		}
	}
	return false
}

// --- picks -----------------------------------------------------------------------

// MenuSlot is one choice a session leaves open.
type MenuSlot struct {
	Slot string `json:"slot"`
	// Now is the option in place, where a change to it is being asked for.
	Now     string       `json:"now,omitempty"`
	Options []MenuOption `json:"options"`
}

// MenuOption is one way to fill it. The first is what the session gets if
// nobody picks.
type MenuOption struct {
	ID   string `json:"id"`
	What string `json:"what"`
}

// mostOptions keeps the menu short enough for a small model to weigh.
const mostOptions = 5

// picked reads one slot's pick from a recipe: "lower=goblet-squat;core=plank".
func picked(recipe, slot string) string {
	for _, p := range strings.Split(recipe, ";") {
		if v, ok := strings.CutPrefix(p, slot+"="); ok {
			return v
		}
	}
	return ""
}

// slotsOf are the places a session has to fill, in order.
func slotsOf(b WeekBrief, s PlannedSession) []string {
	if s.Sport != "strength" {
		return []string{"session"}
	}
	var out []string
	if slices.ContainsFunc(b.Library, func(w LibraryWorkout) bool { return suitsSession(w, s) }) {
		out = append(out, "session") // the coach's, or built from the rest
		if libraryPick(b, s) != nil {
			return out
		}
	}
	if sessionPurpose(s, false) == purposeMain {
		out = append(out, "main")
		if _, _, _, second := mainScheme(b, s); second > 0 {
			out = append(out, "second")
		}
	} else {
		out = append(out, "lower", "push", "pull")
	}
	if s.DurationMin >= accessoryMinutes {
		out = append(out, "leg", "core")
	}
	return out
}

// menuFor lists what could go in each of a session's slots, the current
// choice first. What the last two weeks used is left off while there is
// something else.
func menuFor(b WeekBrief, s PlannedSession) []MenuSlot { return menu(b, s, mostOptions) }

// fullMenu is everything that could, for when the athlete asks for something
// by name.
func fullMenu(b WeekBrief, s PlannedSession) []MenuSlot {
	out := menu(b, s, 1000)
	for i := range out {
		out[i].Now = out[i].Options[0].ID
	}
	return out
}

func menu(b WeekBrief, s PlannedSession, most int) []MenuSlot {
	if s.TestKind != "" {
		return nil
	}
	var out []MenuSlot
	for _, slot := range slotsOf(b, s) {
		now := choice(b, s, slot)
		// The lifts take turns, so the model is only offered a way round the
		// barbell, and only if the athlete has said something that may call
		// for one. Asked for by name (fullMenu), anything goes.
		fixed := slot == "main" && most == mostOptions && fixedLifts(b)
		if fixed && b.AthleteRequest == "" && (b.Preferences == nil || b.Preferences.Notes == "") {
			continue
		}
		var first, coach, fresh, stale []MenuOption
		for _, o := range optionsFor(b, s, slot) {
			if fixed && o.ID != now && slices.ContainsFunc(lifts(b), func(l lift) bool { return move{name: l.name}.id() == o.ID }) {
				continue
			}
			recent := usedLately(b, slot, o.ID)
			fromCoach := strings.HasPrefix(o.ID, libraryPrefix)
			o.ID = slot + "=" + o.ID
			switch {
			case o.ID == slot+"="+now:
				first = append(first, o)
			case recent:
				stale = append(stale, o)
			case fromCoach && len(coach) < 2: // always in view, not lost in a long list
				coach = append(coach, o)
			default:
				fresh = append(fresh, o)
			}
		}
		// Start from a different place each week, so a long list is seen whole.
		if n := len(fresh); n > most && slot != "main" {
			at := abs0(dayTurn(b, s.Date)) * (most - 1) % n
			fresh = append(slices.Clone(fresh[at:]), fresh[:at]...)
		}
		all := slices.Concat(first, coach, fresh, stale)
		if len(all) > 1 {
			out = append(out, MenuSlot{Slot: slot, Options: all[:min(len(all), most)]})
		}
	}
	return out
}

// optionsFor is everything that may fill a slot, unsorted and unfiltered.
func optionsFor(b WeekBrief, s PlannedSession, slot string) []MenuOption {
	var out []MenuOption
	if slot == "main" {
		for _, l := range mainOptions(b, s) {
			m := move{name: l.name}
			out = append(out, MenuOption{m.id(), withKit(m.text(), l.name)})
		}
		return out
	}
	if slot != "session" {
		for _, m := range slotOptions(b, slot, mainLiftName(b, s)) {
			out = append(out, MenuOption{m.id(), withKit(m.text(), m.name)})
		}
		return out
	}
	if s.Sport == "strength" {
		out = append(out, MenuOption{ownWorkout, "built from the other choices"})
	}
	brick, indoor := isBrick(s), isIndoor(b, s)
	if brick { // the options are for its ride
		s.DurationMin -= brickMinutes(s.DurationMin)
		s.Title, s.Description = "", ""
	}
	_, room, _ := splitTime(s.DurationMin)
	switch p := sessionPurpose(s, false); {
	case s.Sport == "strength":
	case s.Sport == "swim" && p == purposeQuality:
		for _, o := range swimSetsFor(s) {
			if sets, reps, _ := o.fit(swimCSS(b), room*60); sets > 0 {
				t := o.text(b, sets, reps)
				out = append(out, MenuOption{o.id(), t[:strings.Index(t, " (")]})
			}
		}
	case p == purposeQuality:
		for _, o := range setsFor(b, s) {
			if s.Intensity == "moderate" && room <= steadyTempo {
				break
			}
			if n, _ := o.fit(room); n > 0 {
				t := o.text(b, s.Sport, n)
				out = append(out, MenuOption{o.id(), t[:strings.Index(t, " (")]})
			}
		}
	case s.DurationMin > shortEasy:
		for _, st := range stylesFor(b, s.Sport, p, room, indoor) {
			out = append(out, MenuOption{st.id, "easy" + or(st.text, ", steady throughout")})
		}
	}
	for _, w := range b.Library {
		if !brick && suitsSession(w, s) {
			out = append(out, MenuOption{libraryID(w), "from the coach's library: " + w.Title + prefixed(". ", oneLine(w.Notes))})
		}
	}
	return out
}

func prefixed(p, s string) string {
	if s == "" {
		return ""
	}
	return p + s
}

func usedLately(b WeekBrief, slot, id string) bool {
	return b.Training != nil && b.Training.Recent[slot+"="+id]
}

// choice is what fills a slot: the session's pick, if it still fits the
// session, else the turn's. Out of turn, lifts with a max come first, so that
// there is something to progress, and nothing from the last two weeks is
// repeated while there is something else. The coach's workouts are only used
// when picked.
func choice(b WeekBrief, s PlannedSession, slot string) string {
	if slot == "main" {
		return move{name: mainLift(b, s).name}.id()
	}
	now := picked(s.Recipe, slot)
	var tested, rest []string
	names := map[string]string{}
	if slot != "session" {
		for _, m := range slotOptions(b, slot, mainLiftName(b, s)) {
			names[m.id()] = m.name
		}
	}
	for _, o := range optionsFor(b, s, slot) {
		if o.ID == now {
			return now
		}
		if strings.HasPrefix(o.ID, libraryPrefix) {
			continue
		}
		if _, ok := testedLift(b, names[o.ID]); ok {
			tested = append(tested, o.ID)
		} else {
			rest = append(rest, o.ID)
		}
	}
	turn := abs0(dayTurn(b, s.Date))
	switch slot {
	case "session":
		if sessionPurpose(s, false) != purposeQuality && s.Date != "" { // two easy days running still differ
			turn = abs0(weekTurn(b) + daysBetween(b.WeekStart, s.Date))
		}
	case "push":
		turn++
	case "core": // out of step with the leg exercise
		turn += turn/len(coreMoves) + 1
	}
	for _, list := range [][]string{tested, rest} {
		for i := range list {
			if id := list[(turn+i)%len(list)]; !usedLately(b, slot, id) {
				return id
			}
		}
	}
	for _, list := range [][]string{tested, rest} {
		if len(list) > 0 {
			return list[turn%len(list)]
		}
	}
	return ""
}

// fillRecipe writes down what fills each slot, so the session keeps it.
func fillRecipe(b WeekBrief, s *PlannedSession) {
	var parts []string
	if s.TestKind == "" {
		for _, slot := range slotsOf(b, *s) {
			if id := choice(b, *s, slot); id != "" {
				parts = append(parts, slot+"="+id)
			}
		}
	}
	s.Recipe = strings.Join(parts, ";")
}

// styleText is how an easy or long session is done, to follow its pace.
func styleText(b WeekBrief, s PlannedSession) string {
	id := choice(b, s, "session")
	_, room, _ := splitTime(s.DurationMin)
	for _, st := range stylesFor(b, s.Sport, sessionPurpose(s, false), room, isIndoor(b, s)) {
		if st.id == id {
			return st.text
		}
	}
	return ""
}

// applyPicks puts picks on a session, keeping only ones that fit it. A model
// sometimes lists several for one slot, best first, so the first counts. It
// reports whether anything changed.
func applyPicks(b WeekBrief, s *PlannedSession, picks []string) bool {
	if s.TestKind != "" {
		return false
	}
	chosen := map[string]string{}
	for _, m := range fullMenu(b, *s) {
		for _, p := range picks {
			if chosen[m.Slot] == "" && slices.ContainsFunc(m.Options, func(o MenuOption) bool { return o.ID == strings.TrimSpace(p) }) {
				chosen[m.Slot] = strings.TrimSpace(p)
			}
		}
	}
	was := s.Recipe
	for _, slot := range slotsOf(b, *s) {
		if chosen[slot] == "" {
			if id := choice(b, *s, slot); id != "" {
				chosen[slot] = slot + "=" + id
			}
		}
	}
	var parts []string
	for _, slot := range slotsOf(b, *s) {
		if chosen[slot] != "" {
			parts = append(parts, chosen[slot])
		}
	}
	s.Recipe = strings.Join(parts, ";")
	fillRecipe(b, s) // a whole workout from the library leaves nothing else to fill
	return s.Recipe != was
}

// --- the coach's library -----------------------------------------------------------

const libraryPrefix = "library-"

// ownWorkout is a strength session that is not from the library.
const ownWorkout = "own"

func libraryID(w LibraryWorkout) string { return libraryPrefix + strconv.Itoa(w.ID) }

// suitsSession is whether a library workout can stand in for a session as it
// is: the same sport and effort, and as long or a few minutes shorter. The
// coach wrote its numbers, so they are used as they stand.
func suitsSession(w LibraryWorkout, s PlannedSession) bool {
	// The plan's own bricks are laid out apart, and s is never one here.
	if w.Sport != s.Sport || s.Sport == "strength" && len(w.Blocks) == 0 || w.DurationMin == 0 || slices.Contains(w.Tags, "brick") ||
		isBrick(PlannedSession{Sport: w.Sport, Title: w.Title, Description: w.Description}) {
		return false
	}
	same := w.Intensity == s.Intensity || w.Intensity == "max" && s.Intensity == "hard"
	spare := s.DurationMin - w.DurationMin
	return same && spare >= 0 && spare <= max(5, s.DurationMin*15/100)
}

// libraryPick is the library workout a session was given, if it still fits.
func libraryPick(b WeekBrief, s PlannedSession) *LibraryWorkout {
	id := picked(s.Recipe, "session")
	for _, w := range b.Library {
		if libraryID(w) == id && suitsSession(w, s) {
			return &w
		}
	}
	return nil
}

// libraryParts is the coach's workout, and easy time for what it leaves.
func libraryParts(w LibraryWorkout, minutes int, easy string) []WritePart {
	out := []WritePart{{"workout", w.DurationMin, libraryLines(w)}}
	if spare := minutes - w.DurationMin; spare > 0 {
		out = append(out, WritePart{"extra", spare, "easy, " + easy})
	}
	return out
}

// libraryLines is the coach's description on one line.
func libraryLines(w LibraryWorkout) string {
	var lines []string
	for _, l := range strings.Split(w.Description, "\n") {
		if l = strings.TrimRight(oneLine(strings.TrimLeft(l, " \t-*•")), ".;"); l != "" {
			lines = append(lines, l)
		}
	}
	return strings.Join(lines, "; ")
}

var spaceRe = regexp.MustCompile(`\s+`)

func oneLine(s string) string { return strings.TrimSpace(spaceRe.ReplaceAllString(s, " ")) }
