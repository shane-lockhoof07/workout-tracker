package internal

import (
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
)

// What the athlete does in each part of a session: sets, recoveries, paces
// and loads, worked out here so that they always fit the time and come from
// the athlete's own numbers.
//
// Models got this wrong in the evaluation: 6 × 8 minutes in a 45-minute
// slot, easy runs at tempo pace, and a lifting goal read as today's max. The
// writer now adds how each part should feel and be done (write.go), and
// cannot change a number.

// WritePart is one part of a session.
type WritePart struct {
	Part    string `json:"part"`
	Minutes int    `json:"minutes"`
	// Set is the work, decided: "5 × 5 min at threshold (7:04–7:17 /mi), 2
	// min easy after each".
	Set string `json:"set"`
}

// mostHard is the most minutes of hard work in one main set, by zone.
var mostHard = map[string]int{"intervals": 21, "vo2max": 24, "fast": 20, "threshold": 40, "climb": 32}

// zoneEffort describes a zone where the athlete has no number for it.
var zoneEffort = map[string]string{
	"easy": "conversational, effort 3 to 4 out of 10", "tempo": "effort 6 out of 10",
	"threshold": "effort 7 to 8 out of 10", "intervals": "effort 9 out of 10", "vo2max": "effort 9 out of 10",
	"fast": "effort 8 to 9 out of 10", "climb": "effort 8 out of 10",
}

var zoneWords = map[string]string{"tempo": "tempo", "threshold": "threshold", "intervals": "interval pace",
	"vo2max": "VO2 max power", "fast": "fast pace", "climb": "a hard uphill effort"}

// zoneText is a zone in the athlete's own numbers, or as an effort.
func zoneText(b WeekBrief, sport, zone string) string {
	name := zone
	switch {
	case zone == "easy" && sport == "bike":
		name = "endurance"
	case zone == "tempo" && sport == "swim":
		name = "aerobic"
	}
	if m, ok := b.Performance[sport].(map[string]any); ok {
		switch z := m["zones"].(type) {
		case map[string]string:
			if z[name] != "" {
				return z[name]
			}
		case map[string]any:
			if v, _ := z[name].(string); v != "" {
				return v
			}
		}
	}
	return zoneEffort[zone]
}

// weekTurn counts weeks, so that what repeats changes from one to the next.
func weekTurn(b WeekBrief) int { return daysBetween("2024-01-07", b.WeekStart) / 7 }

// dayTurn also tells the week's sessions apart.
func dayTurn(b WeekBrief, date string) int {
	if date == "" {
		return weekTurn(b)
	}
	return weekTurn(b) + daysBetween(b.WeekStart, date)/2
}

func abs0(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// hilly is a week led by an objective on foot under load, whose hard work
// belongs on climbs.
func hilly(b WeekBrief) bool {
	l := leadObjective(b)
	return l != nil && (l.main == "ruck" || l.main == "hike")
}

// brickMinutes is how much of a brick is the run, from the whole session's
// length, so a brick that is made longer or shorter keeps its proportions.
func brickMinutes(total int) int { return min(25, max(10, round5(float64(total)*0.2))) }

func warmMinutes(total int) int { return min(15, max(5, round5(float64(total)/5))) }

// splitTime divides a session into warm-up, main part and cool-down.
func splitTime(d int) (warm, room, cool int) {
	warm, cool = warmMinutes(d), min(10, max(5, round5(float64(d)/10)))
	return warm, d - warm - cool, cool
}

// steadyTempo is the longest tempo held in one piece, and shortEasy the
// longest easy session with nothing to vary.
const (
	steadyTempo = 20
	shortEasy   = 25
)

// sessionParts divides a session's time and fills each part. The parts
// always add up to the session.
func sessionParts(b WeekBrief, s PlannedSession) []WritePart {
	if isBrick(s) {
		run := brickMinutes(s.DurationMin)
		ride := s
		ride.DurationMin -= run
		ride.Venue = or(s.Venue, sessionVenue(b, s)) // on its own it could pass for a trainer ride
		ride.Title, ride.Description = "", ""
		parts := sessionParts(b, ride)
		return append(parts, WritePart{"run off the bike", run,
			"straight into an easy run, " + zoneText(b, "run", "easy")})
	}
	d := s.DurationMin
	warm, room, cool := splitTime(d)
	purpose := sessionPurpose(s, false)
	easy := zoneText(b, s.Sport, "easy")
	switch {
	case s.Sport == "strength":
		parts, _ := strengthWork(b, s)
		return parts
	case libraryPick(b, s) != nil:
		return libraryParts(*libraryPick(b, s), d, easy)
	case s.Sport == "swim" && s.TestKind == "":
		return swimParts(b, s)
	case purpose == purposeQuality:
		return qualityParts(b, s, warm, room, cool, easy)
	case d <= shortEasy:
		return []WritePart{{"whole session", d, "easy throughout, " + easy}}
	default:
		finish := "ease off to the end"
		if purpose == purposeLong {
			finish = "easy to the end"
		}
		return []WritePart{{"settle in", warm, "very easy"}, {"steady part", room, "easy, " + easy + styleText(b, s)},
			{"finish", cool, finish}}
	}
}

func qualityParts(b WeekBrief, s PlannedSession, warm, room, cool int, easy string) []WritePart {
	options := setsFor(b, s)
	if len(options) == 0 { // a sport with no interval sets of its own
		options = tempoSets
	}
	if s.Intensity == "moderate" && room <= steadyTempo {
		return []WritePart{{"warm-up", warm, "easy, building a little"},
			{"main set", room, "steady at tempo, " + zoneText(b, s.Sport, "tempo")},
			{"cool-down", cool, "easy"}}
	}
	var o interval
	n, used := 0, 0
	id := choice(b, s, "session")
	for _, x := range options {
		if x.id() == id {
			o = x
			n, used = x.fit(room)
		}
	}
	if n == 0 { // a short session: one or two bites of something hard
		o, n = interval{max(2, room/3), max(1, room/6), options[0].zone, nil}, 2
		used = n * (o.work + o.rest)
		if used > room {
			o, n, used = interval{room, 0, options[0].zone, nil}, 1, room
		}
	}
	// What the set does not need is easy time around it.
	spare := room - used
	warm += spare / 2
	cool += spare - spare/2
	return []WritePart{{"warm-up", warm, "easy, " + easy + ", building at the end"}, {"main set", used, o.text(b, s.Sport, n)},
		{"cool-down", cool, "easy"}}
}

// --- strength ----------------------------------------------------------------

// maxWords and workingWords say which max a share is of: the tested one, or
// the one the logged sets have moved it to (progress.go).
const (
	maxWords     = "your max"
	workingWords = "your working max"
)

// lift is a lift and the max its weights come from, in pounds. A max of 0 is
// a lift done by feel.
type lift struct {
	name  string
	max   float64
	state LiftState
}

// lifts reads the athlete's maxes: the tested ones, moved by what the logs say.
func lifts(b WeekBrief) []lift {
	var out []lift
	add := func(m map[string]any) {
		n, _ := m["lift"].(string)
		v, _ := m["one_rm_lb"].(float64)
		if n == "" || n == "unspecified lift" || v <= 0 {
			return
		}
		l := lift{name: n, max: v}
		if b.Training != nil {
			if st, ok := b.Training.Lifts[exerciseKey(n)]; ok {
				l.max, l.state = st.Working, st
			}
		}
		out = append(out, l)
	}
	switch l := b.Performance["strength_1rm"].(type) {
	case []map[string]any:
		for _, m := range l {
			add(m)
		}
	case []any:
		for _, v := range l {
			if m, ok := v.(map[string]any); ok {
				add(m)
			}
		}
	}
	return out
}

// pounds is a share of a max as a weight that can be put on the bar: a
// multiple of 5 lb, or of 2.5 kg.
func (l lift) pounds(units string, share float64) float64 {
	if units == "metric" {
		return KgToPounds(math.Round(PoundsToKg(l.max*share)/2.5) * 2.5)
	}
	return float64(round5(l.max * share))
}

// loadText is a weight in the athlete's units.
func loadText(units string, lb float64) string {
	if units == "metric" {
		return fmt.Sprintf("%g kg", math.Round(PoundsToKg(lb)*10)/10)
	}
	return fmt.Sprintf("%g lb", round1(lb))
}

func (l lift) ofWords() string {
	if l.state.Working != l.state.Tested {
		return workingWords
	}
	return maxWords
}

// at is a share of the max as the description says it: "225 lb (75% of your
// max)".
func (l lift) at(units string, share float64) string {
	return fmt.Sprintf("%s (%.0f%% of %s)", loadText(units, l.pounds(units, share)), share*100, l.ofWords())
}

// note is the same for the workout screen, with why the weight moved.
func (l lift) note(share float64) string {
	n := fmt.Sprintf("%.0f%% of %s", share*100, l.ofWords())
	if l.state.Note != "" && share >= heavyShare {
		n += "; " + l.state.Note
	}
	return n
}

// exercise is the lift at a share of its max, as data.
func (l lift) exercise(units, reps string, share float64) BlockExercise {
	return BlockExercise{Name: l.name, Reps: reps, WeightLb: round1(l.pounds(units, share)), Share: share, Note: l.note(share)}
}

// goalWordsForLifts are what a goal may call a lift by.
var goalWordsForLifts = []string{"squat", "deadlift", "bench", "overhead"}

// mainLifts orders the lifts for a heavy day: one a goal names first, then
// the others in turn. One the athlete keeps swapping gives way to what they
// swap it for.
func mainLifts(b WeekBrief, turn int) []lift {
	all := lifts(b)
	if len(all) == 0 {
		if b.Training != nil {
			if sw, ok := b.Training.Swaps[exerciseKey(anyLift)]; ok {
				return []lift{{name: sw.To}}
			}
		}
		return nil
	}
	named := ""
	for _, g := range b.Goals {
		n, _ := g["name"].(string)
		d, _ := g["description"].(string)
		named += " " + strings.ToLower(n+" "+d)
	}
	if l := leadObjective(b); l != nil {
		named += " " + strings.ToLower(l.Name+" "+strings.Join(l.Supporting, " "))
	}
	whole := slices.ContainsFunc(all, func(l lift) bool { return strings.Contains(named, strings.ToLower(l.name)) })
	known := map[string]lift{}
	for _, l := range all {
		known[exerciseKey(l.name)] = l
	}
	var first, rest []lift
	seen := map[string]bool{}
	for i := range all {
		l := all[(abs0(turn)+i)%len(all)]
		goal := strings.Contains(named, strings.ToLower(l.name))
		for _, w := range goalWordsForLifts { // "Squat 405" is the back squat
			goal = goal || !whole && strings.Contains(named, w) && strings.Contains(strings.ToLower(l.name), w)
		}
		if b.Training != nil {
			if sw, ok := b.Training.Swaps[exerciseKey(l.name)]; ok {
				if l, ok = known[exerciseKey(sw.To)]; !ok {
					l = lift{name: sw.To}
				}
			}
		}
		if k := exerciseKey(l.name); seen[k] {
			continue
		} else {
			seen[k] = true
		}
		if goal {
			first = append(first, l)
		} else {
			rest = append(rest, l)
		}
	}
	return append(first, rest...)
}

// mainLiftName is the heavy day's lift, or "" on any other day.
func mainLiftName(b WeekBrief, s PlannedSession) string {
	if s.Sport != "strength" || sessionPurpose(s, false) != purposeMain {
		return ""
	}
	if l := mainLift(b, s); l.name != anyLift {
		return l.name
	}
	return ""
}

// mainOptions are what a heavy day can be built on: the turn's lift first,
// then movements that need no barbell, then the other lifts.
func mainOptions(b WeekBrief, s PlannedSession) []lift {
	ls := mainLifts(b, dayTurn(b, s.Date))
	if len(ls) == 0 {
		ls = []lift{{name: anyLift}}
	}
	out := []lift{ls[0]}
	for _, m := range mainMoves {
		if _, swapped := swapFor(b, m.name); !swapped {
			out = append(out, lift{name: m.name})
		}
	}
	for _, l := range ls[1:] {
		if !slices.ContainsFunc(out, func(x lift) bool { return exerciseKey(x.name) == exerciseKey(l.name) }) {
			out = append(out, l)
		}
	}
	return out
}

// mainLift is the one picked, or the turn's.
func mainLift(b WeekBrief, s PlannedSession) lift {
	options := mainOptions(b, s)
	id := picked(s.Recipe, "main")
	for _, l := range options {
		if (move{name: l.name}).id() == id {
			return l
		}
	}
	return options[0]
}

func swapFor(b WeekBrief, name string) (LearnedSwap, bool) {
	if b.Training == nil {
		return LearnedSwap{}, false
	}
	sw, ok := b.Training.Swaps[exerciseKey(name)]
	return sw, ok
}

// anyLift stands for the main lift of an athlete with none tested.
const anyLift = "Main lift"

// supportLifts are the words that put a tested lift in a support day's slot.
var supportLifts = map[string][]string{
	"lower": {"squat", "deadlift", "leg press", "lunge", "hip thrust"},
	"push":  {"bench", "overhead", "shoulder press", "military", "push press"},
	"pull":  {"row", "pulldown"},
}

// bodyLifts are tested as weight added to the body's own, and a light share
// of that means nothing.
var bodyLifts = []string{"pull-up", "pull up", "pullup", "chin", "dip"}

// liftScheme is the reps and loads of the work around the main lift.
type liftScheme struct {
	reps          int
	upper, legs   float64 // shares of the max on a full-body day; the legs have other work
	second        float64 // and for the heavy day's second lift
	reserve, rest int     // reps short of failure; seconds between rounds
}

// schemeFor follows what the athlete lifts for. Muscle grows on more reps
// taken closer to failure; a one-rep max on fewer with longer rests, round
// heavy days (mainScheme). Neither chosen, it is the middle way that leaves the legs fresh for
// other sports. A lighter week keeps the reps and drops the load.
//
// The loads stay below heavyShare: made reps at that and over raise the
// working max (progress.go), and these days are not the test of it.
func schemeFor(b WeekBrief) liftScheme {
	k := liftScheme{reps: 8, upper: 0.6, legs: 0.55, second: 0.6, reserve: 3, rest: 90}
	switch strengthStyle(b) {
	case StrengthMuscle:
		k = liftScheme{reps: 10, upper: 0.65, legs: 0.65, second: 0.65, reserve: 2, rest: 90}
	case StrengthMax: // the heavy days are heavy; at this load fewer than 8 would ask nothing
		k = liftScheme{reps: 8, upper: 0.65, legs: 0.65, second: 0.65, reserve: 3, rest: 120}
	}
	k.reserve -= effortOf(b)
	if b.Recovery || tapering(b) {
		k.upper, k.legs, k.reserve = k.upper-0.1, min(0.5, k.legs-0.05), 3
	}
	return k
}

func strengthStyle(b WeekBrief) string {
	if b.Preferences == nil {
		return ""
	}
	return b.Preferences.StrengthStyle
}

// slotMove is what fills a slot: a lift with a max at a share of it, or a
// movement done by feel, with no weight.
func slotMove(b WeekBrief, s PlannedSession, slot string, share float64) (string, BlockExercise) {
	id, reps := choice(b, s, slot), fmt.Sprint(schemeFor(b).reps)
	for _, m := range slotOptions(b, s, slot) {
		if m.id() != id {
			continue
		}
		if l, ok := testedLift(b, m.name); ok {
			return move{name: l.name}.text() + " at " + l.at(b.Units, share), l.exercise(b.Units, reps, share)
		}
		return m.text(), BlockExercise{Name: m.name, Reps: or(m.reps, reps)}
	}
	return "", BlockExercise{}
}

// testedLift finds a lift that can be loaded by a share of its max.
func testedLift(b WeekBrief, name string) (lift, bool) {
	for _, w := range bodyLifts {
		if strings.Contains(strings.ToLower(name), w) {
			return lift{}, false
		}
	}
	for _, l := range lifts(b) {
		if exerciseKey(l.name) == exerciseKey(name) {
			return l, true
		}
	}
	return lift{}, false
}

// strengthBlocks is a strength session's work as data, the same sets its
// description words. Nil for any other sport, and for a test, which follows
// its protocol.
func strengthBlocks(b WeekBrief, s PlannedSession) []StrengthBlock {
	if s.Sport != "strength" || s.TestKind != "" {
		return nil
	}
	_, blocks := strengthWork(b, s)
	return blocks
}

// labelBlocks numbers blocks and tags their exercises: "A", "B1/B2".
func labelBlocks(blocks []StrengthBlock) {
	for i := range blocks {
		blocks[i].ID = i + 1
		letter := string(rune('A' + i))
		blocks[i].Label = letter
		if n := len(blocks[i].Exercises); n > 1 {
			var tags []string
			for j := range blocks[i].Exercises {
				tags = append(tags, fmt.Sprintf("%s%d", letter, j+1))
			}
			blocks[i].Label = strings.Join(tags, "/")
		}
	}
}

// blockText says one block in words. weight gives what follows an exercise,
// and is nil where nobody's max is at hand.
func blockText(b StrengthBlock, weight func(BlockExercise) string) string {
	var items []string
	for _, e := range b.Exercises {
		t := move{e.Name, e.Reps}.text()
		if weight != nil {
			t += weight(e)
		} else if e.Share > 0 {
			t += fmt.Sprintf(" at %.0f%% of max", e.Share*100)
		}
		items = append(items, t)
	}
	list := items[len(items)-1]
	if n := len(items); n > 1 {
		list = strings.Join(items[:n-1], ", ") + " and " + list
	}
	out := fmt.Sprintf("%d sets of %s", b.Rounds, list)
	if len(items) > 1 {
		out = fmt.Sprintf("%d rounds of %s", b.Rounds, list)
	}
	if b.RestS > 0 {
		out += fmt.Sprintf(", %d s rest", b.RestS)
	}
	if b.Note != "" {
		out += ". " + b.Note
	}
	return out
}

// libraryStrength is the coach's strength workout for this athlete: the
// weights are shares of their own maxes, and an exercise they always swap is
// swapped. The time is shared out by how long each block takes.
func libraryStrength(b WeekBrief, s PlannedSession, w LibraryWorkout) ([]WritePart, []StrengthBlock) {
	blocks := make([]StrengthBlock, len(w.Blocks))
	takes, total := make([]int, len(w.Blocks)), 0
	weight := func(e BlockExercise) string {
		if e.WeightLb > 0 {
			l, _ := testedLift(b, e.Name)
			return " at " + l.at(b.Units, e.Share)
		}
		return ""
	}
	for i, lb := range w.Blocks {
		blocks[i] = lb
		blocks[i].Exercises = nil
		for _, e := range lb.Exercises {
			if sw, ok := swapFor(b, e.Name); ok {
				e.Name = sw.To
			}
			if l, ok := testedLift(b, e.Name); ok && e.Share > 0 {
				x := l.exercise(b.Units, e.Reps, e.Share)
				if e.Note != "" {
					x.Note += "; " + e.Note
				}
				e = x
			} else if e.Share > 0 { // no max to take it of
				e.Note = strings.TrimPrefix(e.Note+fmt.Sprintf("; about %.0f%% of your max", e.Share*100), "; ")
				e.Share = 0
			}
			blocks[i].Exercises = append(blocks[i].Exercises, e)
		}
		takes[i] = max(3, EstimateBlockMinutes(w.Blocks[i:i+1])-10)
		total += takes[i]
	}
	labelBlocks(blocks)
	warm := min(15, max(5, s.DurationMin-total))
	warmText := "easy movement, then lighter sets of the first exercise"
	if note := libraryLines(w); note != "" {
		warmText += ". " + note
	}
	out := []WritePart{{"warm-up", warm, warmText}}
	room, used, sum := s.DurationMin-warm, 0, 0
	for i := range blocks {
		sum += takes[i]
		end := room * sum / total
		out = append(out, WritePart{"block " + string(rune('A'+i)), end - used, blockText(blocks[i], weight)})
		used = end
	}
	return out, blocks
}

// roomFor is a strength session's warm-up in minutes, and the seconds its sets
// may take. After workouts that were too hard it stops short of its time, so
// that a set dropped is not made up for with others.
func roomFor(b WeekBrief, d int) (warm, room int) {
	warm = warmMinutes(d)
	room = (d - warm) * 60
	if effortOf(b) < 0 {
		room = room * 85 / 100
	}
	return warm, room
}

const (
	// aPair is about a round of two accessories with a minute's rest.
	aPair = 165
	// fewestRounds and mostRounds bound an accessory pair and a circuit.
	fewestRounds, mostRounds = 2, 4
	longSession              = 50 // minutes, from which a block may have one round more
	extraSetMinutes          = 55 // and the main lift one set more
)

// strengthLayout is what a strength session is made of, before anyone picks
// the movements.
type strengthLayout struct {
	second int // sets of a second lift on a heavy day
	pairs  [][2]string
}

// layoutOf decides what fits. Accessories pair movements that do not tire each
// other, so that one rests while the other works. Go through the whole body
// before the arms.
func layoutOf(b WeekBrief, s PlannedSession) strengthLayout {
	var l strengthLayout
	_, room := roomFor(b, s.DurationMin)
	k := schemeFor(b)
	pairs := [][2]string{{"leg", "core"}, {"arm", "hinge"}}
	if sessionPurpose(s, false) == purposeMain {
		sets, reps, _ := mainScheme(b, s)
		room -= sets * (reps*3 + 180)
		if second := 3 * (k.reps*3 + 120); room >= second+2*aPair {
			l.second, room = 3, room-second
		}
		pairs = [][2]string{{"push", "pull"}, {"leg", "core"}, {"arm", "hinge"}}
	} else {
		room -= circuitRounds(room, k) * circuitRound(k)
	}
	// Enough pairs that two or three rounds of each fill what is left.
	n := (room + aPair/2) / (aPair * 5 / 2)
	if n == 0 && room >= 2*aPair-30 {
		n = 1
	}
	l.pairs = pairs[:min(len(pairs), max(0, n))]
	return l
}

// circuitRound is about how long a round of the three main movements takes.
func circuitRound(k liftScheme) int { return k.reps*12 + 30 + k.rest }

func circuitRounds(room int, k liftScheme) int {
	return max(fewestRounds, min(3, room/circuitRound(k)))
}

// fillRounds gives every block the rounds the time has room for, one at a
// time and in order, so that a session takes as long as it says. straight
// sets stay as they are: more of those is a harder day, not a longer one. After
// workouts that were too easy it goes a little over.
func fillRounds(blocks []StrengthBlock, room, most, effort int) {
	room = room * (104 + 6*max(0, effort)) / 100
	total := 0
	for _, bl := range blocks {
		total += blockSeconds(bl)
	}
	for added := true; added; {
		added = false
		for i := range blocks {
			bl := &blocks[i]
			round := blockSeconds(*bl) / bl.Rounds
			if bl.Kind == "straight" || bl.Rounds >= most || total+round > room {
				continue
			}
			bl.Rounds++
			total += round
			added = true
		}
	}
}

// effortOf is 1 when the last workouts were too easy and -1 when they were
// too hard (progress.go). A light week is meant to be easy.
func effortOf(b WeekBrief) int {
	if b.Training == nil || b.Recovery || tapering(b) {
		return 0
	}
	return b.Training.Effort
}

// strengthWork decides a strength session once, and gives it both ways: as
// text for each part, and as blocks.
func strengthWork(b WeekBrief, s PlannedSession) ([]WritePart, []StrengthBlock) {
	if w := libraryPick(b, s); w != nil {
		return libraryStrength(b, s, *w)
	}
	warm, room := roomFor(b, s.DurationMin)
	layout, k := layoutOf(b, s), schemeFor(b)
	heavy := sessionPurpose(s, false) == purposeMain
	var blocks []StrengthBlock
	var main string
	var moves [3]string
	if heavy {
		main, blocks = mainLiftSet(b, s, layout.second)
	} else {
		var e [3]BlockExercise
		moves[0], e[0] = slotMove(b, s, "lower", k.legs)
		moves[1], e[1] = slotMove(b, s, "push", k.upper)
		moves[2], e[2] = slotMove(b, s, "pull", k.upper)
		blocks = []StrengthBlock{{Kind: "circuit", Rounds: circuitRounds(room, k), RestS: k.rest, Exercises: e[:],
			Note: fmt.Sprintf("Stop %d reps short of failure.", k.reserve)}}
	}
	first := len(blocks)
	for _, p := range layout.pairs {
		_, e1 := slotMove(b, s, p[0], 0.5)
		_, e2 := slotMove(b, s, p[1], 0.5)
		blocks = append(blocks, StrengthBlock{Kind: "superset", Rounds: fewestRounds, RestS: 60, Exercises: []BlockExercise{e1, e2}})
	}
	most := mostRounds
	if s.DurationMin >= longSession {
		most++
	}
	fillRounds(blocks, room, most, effortOf(b))

	warmText := "easy movement, then lighter sets of the first lift"
	if !heavy {
		warmText = "easy movement for hips, shoulders and back"
		main = fmt.Sprintf("%d rounds of %d reps each: %s, %s and %s; stop %d reps short of failure, %s between rounds",
			blocks[0].Rounds, k.reps, moves[0], moves[1], moves[2], k.reserve, map[int]string{90: "60 to 90 s", 120: "2 min"}[k.rest])
	}
	// The minutes are shared out by how long the sets take.
	took, total := 0, 0
	var extra []string
	for i, bl := range blocks {
		total += blockSeconds(bl)
		if i < first {
			took = total
			continue
		}
		extra = append(extra, fmt.Sprintf("%d rounds of %s and %s", bl.Rounds,
			move{bl.Exercises[0].Name, bl.Exercises[0].Reps}.text(), move{bl.Exercises[1].Name, bl.Exercises[1].Reps}.text()))
	}
	work := s.DurationMin - warm
	if len(extra) > 0 {
		work = work * took / total
	}
	out := []WritePart{{"warm-up", warm, warmText}, {"main movements", work, main}}
	if len(extra) > 0 {
		out = append(out, WritePart{"accessories and core", s.DurationMin - warm - work,
			strings.Join(extra, "; then ") + "; 60 s between rounds"})
	}
	labelBlocks(blocks)
	return out, blocks
}

// phaseStep is what each loading week of a phase adds to the main lift's
// share, for up to two weeks, until the logs have their own say.
const phaseStep = 0.02

// mainScheme is the heavy day's sets, reps and share of the max, with as many
// of the sets as there is time for at three minutes' rest.
func mainScheme(b WeekBrief, s PlannedSession) (sets, reps int, share float64) {
	sets, reps, share = 5, 3, 0.8
	switch {
	case b.Recovery || tapering(b) || s.Intensity == "easy":
		sets, reps, share = 3, 3, 0.65
	case s.Intensity != "hard":
		sets, reps, share = 4, 5, 0.7
	case strengthStyle(b) == StrengthMuscle: // the heavy day is where the load is, still at reps that build
		sets, reps, share = 4, 8, 0.7
	case b.Phase == string(PhasePeak):
		sets, reps, share = 4, 2, 0.87
	case b.Phase == string(PhaseBase):
		sets, reps, share = 4, 5, 0.75
	}
	// A set more only where it does not crowd out the accessories: in a short
	// session "too easy" is answered by those (strengthWork).
	if e := effortOf(b); e < 0 || s.DurationMin >= extraSetMinutes {
		sets += e
	}
	_, room := roomFor(b, s.DurationMin)
	return max(2, min(sets, room/(reps*3+180))), reps, share
}

// mainLiftSet is the heavy work, and the sets of a second lift.
func mainLiftSet(b WeekBrief, s PlannedSession, second int) (string, []StrengthBlock) {
	sets, reps, share := mainScheme(b, s)
	block := func(rounds, rest int, e BlockExercise, note string) StrengthBlock {
		return StrengthBlock{Kind: "straight", Rounds: rounds, RestS: rest, Exercises: []BlockExercise{e}, Note: note}
	}
	k := schemeFor(b)
	inReserve := fmt.Sprintf("Stop %d reps short of failure.", k.reserve)
	l := mainLift(b, s)
	var out string
	var blocks []StrengthBlock
	switch {
	case l.name == anyLift:
		out = fmt.Sprintf("%d sets of %d of your main lift at about %.0f%% of your max, 3 min rest", sets, reps, share*100)
		blocks = append(blocks, block(sets, 180, BlockExercise{Name: anyLift, Reps: fmt.Sprint(reps),
			Note: fmt.Sprintf("%.0f%% of your max", share*100)}, ""))
	case l.max == 0:
		reps = max(reps, 6) // nothing to say how heavy, so not too heavy
		out = fmt.Sprintf("%s, %d sets of %d, as heavy as leaves 2 reps in reserve, 3 min rest", l.name, sets, reps)
		blocks = append(blocks, block(sets, 180, BlockExercise{Name: l.name, Reps: fmt.Sprint(reps)},
			"Keep 2 reps in reserve."))
	default:
		if b.Training != nil && s.Intensity == "hard" && share >= 0.75 && share <= 0.8 && l.state.Note == "" {
			share += phaseStep * float64(min(2, max(0, b.Training.PhaseWeek-1)))
		}
		out = fmt.Sprintf("%s, %d sets of %d at %s, 3 min rest", l.name, sets, reps, l.at(b.Units, share))
		blocks = append(blocks, block(sets, 180, l.exercise(b.Units, fmt.Sprint(reps), share), ""))
	}
	if second > 0 {
		text, e := slotMove(b, s, "second", k.second)
		if e.Share > 0 {
			out += fmt.Sprintf("; then %s, %d sets of %d, 2 min rest", text, second, k.reps)
			blocks = append(blocks, block(second, 120, e, ""))
		} else {
			of := fmt.Sprintf(" of %d", k.reps)
			if strings.Contains(text, "(") {
				of = ""
			}
			out += fmt.Sprintf("; then %s, %d sets%s, stopping %d reps short of failure", text, second, of, k.reserve)
			blocks = append(blocks, block(second, 120, e, inReserve))
		}
	}
	return out, blocks
}

// --- words around the numbers ------------------------------------------------

var (
	numberRe  = regexp.MustCompile(`\d+(?::\d\d)?`)
	cadenceRe = regexp.MustCompile(`(?i)\d+(?:\s*(?:-|–|to)\s*\d+)?\s*(?:rpm|spm)\b`)
)

// onlyKnownNumbers is whether every number in a model's text is one the
// session already has. Anything else is a set, a pace or a load it made up.
// A cadence is advice, not a prescription, and is let through.
func onlyKnownNumbers(text string, s PlannedSession, parts []WritePart) bool {
	known := map[string]bool{fmt.Sprint(s.DurationMin): true}
	for _, p := range parts {
		known[fmt.Sprint(p.Minutes)] = true
		for _, n := range numberRe.FindAllString(p.Set, -1) {
			known[n] = true
		}
	}
	for _, n := range numberRe.FindAllString(cadenceRe.ReplaceAllString(text, ""), -1) {
		if !known[n] {
			return false
		}
	}
	return true
}

// partsText is a session's description: each part's work, then the writer's
// cue for it, if there is one.
func partsText(parts []WritePart, cues []string) string {
	var lines []string
	for i, p := range parts {
		line := fmt.Sprintf("- %s, %d min: %s", p.Part, p.Minutes, p.Set)
		if i < len(cues) && cues[i] != "" {
			line += ". " + strings.ToUpper(cues[i][:1]) + cues[i][1:]
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}
