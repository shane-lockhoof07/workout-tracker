package internal

import (
	"fmt"
	"math"
	"regexp"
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

// interval is one way to fill a main set.
type interval struct {
	work, rest int // minutes
	zone       string
}

// hardSets are each sport's hard main sets, taken in turn week by week.
var hardSets = map[string][]interval{
	"run":  {{5, 2, "threshold"}, {3, 2, "intervals"}, {8, 2, "threshold"}, {4, 2, "threshold"}},
	"bike": {{8, 3, "threshold"}, {4, 3, "vo2max"}, {10, 4, "threshold"}, {5, 2, "threshold"}},
	"swim": {{3, 1, "threshold"}, {2, 1, "fast"}, {4, 1, "threshold"}},
	"ruck": {{4, 2, "climb"}, {6, 3, "climb"}, {3, 2, "climb"}},
	"hike": {{4, 2, "climb"}, {6, 3, "climb"}},
}

// tempoSets break up a moderate main set too long to hold in one piece.
var tempoSets = []interval{{10, 2, "tempo"}, {15, 3, "tempo"}, {8, 2, "tempo"}}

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

// fitIntervals picks an interval set that fits in the minutes, and says how
// many repeats and how many minutes it takes.
func fitIntervals(options []interval, turn, minutes int) (interval, int, int) {
	for i := range options {
		o := options[(abs0(turn)+i)%len(options)]
		n := minutes / (o.work + o.rest)
		if most := mostHard[o.zone]; most > 0 {
			n = min(n, most/o.work)
		}
		if n >= 2 {
			return o, n, n * (o.work + o.rest)
		}
	}
	return interval{}, 0, 0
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

// sessionParts divides a session's time and fills each part. The parts
// always add up to the session.
func sessionParts(b WeekBrief, s PlannedSession) []WritePart {
	if isBrick(s) {
		run := brickMinutes(s.DurationMin)
		ride := s
		ride.DurationMin -= run
		ride.Title, ride.Description = "", ""
		parts := sessionParts(b, ride)
		return append(parts, WritePart{"run off the bike", run,
			"straight into an easy run, " + zoneText(b, "run", "easy")})
	}
	d := s.DurationMin
	warm := warmMinutes(d)
	cool := min(10, max(5, round5(float64(d)/10)))
	purpose := sessionPurpose(s, false)
	easy := zoneText(b, s.Sport, "easy")
	switch {
	case s.Sport == "strength":
		return strengthParts(b, s, purpose, warm)
	case purpose == purposeQuality:
		return qualityParts(b, s, warm, cool, easy)
	case d <= 25:
		return []WritePart{{"whole session", d, "easy throughout, " + easy}}
	default:
		finish := "ease off to the end"
		if purpose == purposeLong {
			finish = "easy to the end"
		}
		return []WritePart{{"settle in", warm, "very easy"}, {"steady part", d - warm - cool, "easy, " + easy},
			{"finish", cool, finish}}
	}
}

func qualityParts(b WeekBrief, s PlannedSession, warm, cool int, easy string) []WritePart {
	d := s.DurationMin
	room := d - warm - cool
	turn := weekTurn(b)
	options := hardSets[s.Sport]
	climb := hilly(b) && s.Sport == "run"
	if s.Intensity == "moderate" {
		options = tempoSets
	} else if climb {
		options = []interval{{3, 2, "climb"}, {4, 2, "climb"}, {2, 2, "climb"}}
	}
	if s.Intensity == "moderate" && room <= 20 {
		return []WritePart{{"warm-up", warm, "easy, building a little"},
			{"main set", room, "steady at tempo, " + zoneText(b, s.Sport, "tempo")},
			{"cool-down", cool, "easy"}}
	}
	o, n, used := fitIntervals(options, turn, room)
	if n == 0 { // a short session: one or two bites of something hard
		o, n = interval{max(2, room/3), max(1, room/6), options[0].zone}, 2
		used = n * (o.work + o.rest)
		if used > room {
			o, n, used = interval{room, 0, options[0].zone}, 1, room
		}
	}
	// What the set does not need is easy time around it.
	spare := room - used
	warm += spare / 2
	cool += spare - spare/2
	rest := fmt.Sprintf(", %d min easy after each", o.rest)
	if o.zone == "climb" {
		rest = fmt.Sprintf(", %d min easy back down after each", o.rest)
	}
	set := fmt.Sprintf("%d × %d min at %s", n, o.work, zoneWords[o.zone])
	if n == 1 {
		set, rest = fmt.Sprintf("%d min at %s", o.work, zoneWords[o.zone]), ""
	}
	set += " (" + zoneText(b, s.Sport, o.zone) + ")" + rest
	return []WritePart{{"warm-up", warm, "easy, " + easy + ", building at the end"}, {"main set", used, set},
		{"cool-down", cool, "easy"}}
}

// --- strength ----------------------------------------------------------------

// lift is a lift with a tested max.
type lift struct {
	name string
	max  float64 // pounds
}

// lifts reads the athlete's tested maxes.
func lifts(b WeekBrief) []lift {
	var out []lift
	add := func(m map[string]any) {
		n, _ := m["lift"].(string)
		v, _ := m["one_rm_lb"].(float64)
		if n != "" && n != "unspecified lift" && v > 0 {
			out = append(out, lift{n, v})
		}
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
func (l lift) pounds(b WeekBrief, share float64) float64 {
	if b.Units == "metric" {
		return KgToPounds(math.Round(PoundsToKg(l.max*share)/2.5) * 2.5)
	}
	return float64(round5(l.max * share))
}

// load is that weight in the athlete's units.
func (l lift) load(b WeekBrief, share float64) string {
	if b.Units == "metric" {
		return fmt.Sprintf("%g kg", math.Round(PoundsToKg(l.pounds(b, share))*10)/10)
	}
	return fmt.Sprintf("%.0f lb", l.pounds(b, share))
}

// mainLifts orders the lifts for a heavy day: one a goal names first, then
// the others in turn.
func mainLifts(b WeekBrief, turn int) []lift {
	all := lifts(b)
	if len(all) == 0 {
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
	var first, rest []lift
	for i := range all {
		l := all[(abs0(turn)+i)%len(all)]
		if strings.Contains(named, strings.ToLower(l.name)) {
			first = append(first, l)
		} else {
			rest = append(rest, l)
		}
	}
	return append(first, rest...)
}

// move is a strength movement: how a sentence says it, and the same thing as
// data for the workout screen to count off.
type move struct {
	text string
	name string
	reps string // "12", "10 ea", "30s ea"; empty where the set decides
}

var (
	lowerMoves = []move{{"goblet squat", "Goblet squat", ""}, {"Romanian deadlift", "Romanian deadlift", ""},
		{"split squat (each leg)", "Split squat", "8 ea"}}
	pushMoves = []move{{"push-up", "Push-up", ""}, {"dumbbell bench press", "Dumbbell bench press", ""},
		{"overhead press", "Overhead press", ""}}
	pullMoves = []move{{"dumbbell row", "Dumbbell row", ""}, {"lat pulldown", "Lat pulldown", ""},
		{"pull-up or band pull", "Pull-up", ""}}
	legExtras = []move{{"12 calf raises", "Calf raise", "12"}, {"10 step-ups a leg", "Step-up", "10 ea"},
		{"12 glute bridges", "Glute bridge", "12"}}
	coreMoves = []move{{"a 30-second side plank each side", "Side plank", "30s ea"},
		{"10 dead bugs a side", "Dead bug", "10 ea"}, {"a 40-second plank", "Plank", "40s"}}
)

// supportLifts are the words that put a tested lift in a support day's slot.
// Pull-ups and dips are left out: their max is often the weight added to the
// body's own, and a share of that means nothing.
var supportLifts = map[string][]string{
	"lower": {"squat", "deadlift", "leg press", "lunge", "hip thrust"},
	"push":  {"bench", "overhead", "shoulder press", "military", "push press"},
	"pull":  {"row", "pulldown"},
}

// supportMove fills one slot of a support day: a lift the athlete has tested,
// at a share of its max, else an untested movement done by feel.
func supportMove(b WeekBrief, slot string, options []move, turn int) (string, BlockExercise) {
	share := 0.6
	switch {
	case b.Recovery || tapering(b):
		share = 0.5
	case slot == "lower": // the legs have other work to do this week
		share = 0.55
	}
	var tested []lift
	for _, l := range lifts(b) {
		for _, w := range supportLifts[slot] {
			if strings.Contains(strings.ToLower(l.name), w) {
				tested = append(tested, l)
				break
			}
		}
	}
	if len(tested) > 0 {
		l := tested[turn%len(tested)]
		return fmt.Sprintf("%s at %s (%.0f%% of your max)", strings.ToLower(l.name), l.load(b, share), share*100),
			BlockExercise{Name: l.name, Reps: "8", WeightLb: round1(l.pounds(b, share)), Note: shareNote(share)}
	}
	m := options[turn%len(options)]
	return m.text, BlockExercise{Name: m.name, Reps: or(m.reps, "8")}
}

func shareNote(share float64) string { return fmt.Sprintf("%.0f%% of your max", share*100) }

func strengthParts(b WeekBrief, s PlannedSession, purpose string, warm int) []WritePart {
	parts, _ := strengthWork(b, s, purpose, warm)
	return parts
}

// strengthBlocks is a strength session's work as data, the same sets its
// description words. Nil for any other sport, and for a test, which follows
// its protocol.
func strengthBlocks(b WeekBrief, s PlannedSession) []StrengthBlock {
	if s.Sport != "strength" || s.TestKind != "" {
		return nil
	}
	_, blocks := strengthWork(b, s, sessionPurpose(s, false), warmMinutes(s.DurationMin))
	return blocks
}

// strengthWork decides a strength session once, and gives it both ways: as
// text for each part, and as blocks.
func strengthWork(b WeekBrief, s PlannedSession, purpose string, warm int) ([]WritePart, []StrengthBlock) {
	d := s.DurationMin
	turn := abs0(dayTurn(b, s.Date))
	rest := d - warm
	access := 0
	if d >= 35 {
		access = round5(float64(rest) * 0.4)
	}
	work := rest - access
	var main string
	var blocks []StrengthBlock
	if purpose == purposeMain || purpose == purposeLong {
		main, blocks = mainLiftSet(b, s, work, turn)
	} else {
		sets := min(5, max(2, work/8))
		lower, e1 := supportMove(b, "lower", lowerMoves, turn)
		push, e2 := supportMove(b, "push", pushMoves, turn+1)
		pull, e3 := supportMove(b, "pull", pullMoves, turn)
		main = fmt.Sprintf("%d rounds of 8 reps each: %s, %s and %s; stop 3 reps short of failure, 60 to 90 s between rounds",
			sets, lower, push, pull)
		blocks = []StrengthBlock{{Kind: "circuit", Rounds: sets, RestS: 90, Exercises: []BlockExercise{e1, e2, e3},
			Note: "Stop 3 reps short of failure."}}
	}
	warmText := "easy movement, then lighter sets of the first lift"
	if purpose == purposeSupport {
		warmText = "easy movement for hips, shoulders and back"
	}
	out := []WritePart{{"warm-up", warm, warmText}, {"main movements", work, main}}
	if access > 0 {
		rounds, leg, core := min(4, max(1, access/6)), legExtras[turn%3], coreMoves[(turn+1)%3]
		out = append(out, WritePart{"accessories and core", access,
			fmt.Sprintf("%d rounds of %s and %s", rounds, leg.text, core.text)})
		blocks = append(blocks, StrengthBlock{Kind: "superset", Rounds: rounds, RestS: 60,
			Exercises: []BlockExercise{{Name: leg.name, Reps: leg.reps}, {Name: core.name, Reps: core.reps}}})
	}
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
	return out, blocks
}

// mainLiftSet is the heavy work: about four minutes a set with its rest,
// and a second lift when there is time left.
func mainLiftSet(b WeekBrief, s PlannedSession, minutes, turn int) (string, []StrengthBlock) {
	sets, reps, share := 5, 3, 0.8
	switch {
	case b.Recovery || tapering(b) || s.Intensity == "easy":
		sets, reps, share = 3, 3, 0.65
	case s.Intensity != "hard":
		sets, reps, share = 4, 5, 0.7
	case b.Phase == string(PhasePeak):
		sets, reps, share = 4, 2, 0.87
	case b.Phase == string(PhaseBase):
		sets, reps, share = 4, 5, 0.75
	}
	sets = max(2, min(sets, minutes/4))
	left := minutes - sets*4
	block := func(rounds, reps, rest int, e BlockExercise, note string) StrengthBlock {
		e.Reps = or(e.Reps, fmt.Sprint(reps))
		return StrengthBlock{Kind: "straight", Rounds: rounds, RestS: rest, Exercises: []BlockExercise{e}, Note: note}
	}
	const inReserve = "Stop 3 reps short of failure."
	ls := mainLifts(b, turn)
	if len(ls) == 0 {
		out := fmt.Sprintf("%d sets of %d of your main lift at about %.0f%% of your max, 3 min rest", sets, reps, share*100)
		blocks := []StrengthBlock{block(sets, reps, 180, BlockExercise{Name: "Main lift", Note: shareNote(share)}, "")}
		if left >= 9 {
			out += fmt.Sprintf("; then %d sets of 8 of a second lift, stopping 3 reps short of failure", min(3, left/3))
			blocks = append(blocks, block(min(3, left/3), 8, 120, BlockExercise{Name: "Second lift"}, inReserve))
		}
		return out, blocks
	}
	out := fmt.Sprintf("%s, %d sets of %d at %s (%.0f%% of your max), 3 min rest", ls[0].name, sets, reps,
		ls[0].load(b, share), share*100)
	blocks := []StrengthBlock{block(sets, reps, 180, BlockExercise{Name: ls[0].name,
		WeightLb: round1(ls[0].pounds(b, share)), Note: shareNote(share)}, "")}
	if left >= 9 {
		n := min(3, left/3)
		if len(ls) > 1 {
			out += fmt.Sprintf("; then %s, %d sets of 8 at %s (60%%), 2 min rest", strings.ToLower(ls[1].name),
				n, ls[1].load(b, 0.6))
			blocks = append(blocks, block(n, 8, 120, BlockExercise{Name: ls[1].name,
				WeightLb: round1(ls[1].pounds(b, 0.6)), Note: shareNote(0.6)}, ""))
		} else {
			m := lowerMoves[turn%3]
			out += fmt.Sprintf("; then %s, %d sets of 8, stopping 3 reps short of failure", m.text, n)
			blocks = append(blocks, block(n, 8, 120, BlockExercise{Name: m.name, Reps: m.reps}, inReserve))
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
