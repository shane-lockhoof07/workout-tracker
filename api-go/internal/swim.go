package internal

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Swims are written the way a pool is swum: sets of repeats, each a distance
// at a target pace, with rest at the wall between repeats and between sets.
// Swimmers count lengths and read pace per 100 off the pace clock; "40 min
// easy" is not something anyone can follow in a pool.
//
// The session keeps its minutes, since the load model and the calendar run on
// time. The distances are worked out from the athlete's CSS so that the swim
// fills those minutes, and the whole of it is the session's distance.

// swimSet is one way to fill a swim's main set.
type swimSet struct {
	reps, dist       int // repeats in a set, and each one's length in the pool's unit
	zone             string
	restRep, restSet int // seconds at the wall after each repeat, and between sets
}

func (o swimSet) id() string { return fmt.Sprintf("swim-%dx%d-%s", o.reps, o.dist, o.zone) }

// swimSets are the main sets by what the swim is for, taken in turn.
var swimSets = map[string][]swimSet{
	"hard": {{4, 100, "threshold", 15, 60}, {4, 50, "fast", 20, 60}, {3, 200, "threshold", 20, 60},
		{6, 50, "fast", 15, 90}, {5, 100, "threshold", 10, 60}, {2, 300, "threshold", 20, 60}},
	"moderate": {{3, 200, "tempo", 15, 60}, {4, 100, "tempo", 10, 45}, {2, 400, "tempo", 20, 60},
		{4, 150, "tempo", 15, 60}},
	"easy": {{4, 100, "easy", 10, 30}, {3, 200, "easy", 15, 45}, {2, 300, "easy", 15, 60}},
	"long": {{2, 500, "easy", 20, 60}, {3, 300, "easy", 15, 60}, {2, 400, "easy", 20, 60}},
}

// swimPace is how much slower than CSS each zone is swum, in seconds per 100:
// the middle of the bands in BuildPerformanceProfile.
var swimPace = map[string]float64{"easy": 12.5, "tempo": 6.5, "threshold": 0, "fast": -4}

var swimZoneWords = map[string]string{"easy": "easy pace", "tempo": "aerobic pace", "threshold": "threshold pace",
	"fast": "fast pace"}

// mostSwimSets keeps a short set from being repeated past counting; what is
// left over is easy swimming either side.
const mostSwimSets = 8

// swimSpare is the most time left over from the main set that is only a
// longer warm-up and cool-down.
const swimSpare = 10

// usualCSS sizes the sets of an athlete with no CSS test, in seconds per 100
// yd: an ordinary adult lap swimmer. Their paces are given as efforts.
const usualCSS = 120.0

// poolUnit is the unit a pool is measured in: yards, as American pools are,
// or metres for an athlete who works in metric.
func poolUnit(b WeekBrief) (name string, metres float64) {
	if b.Units == "metric" {
		return "m", 1
	}
	return "yd", metresPerYard
}

// swimCSS is the athlete's CSS in seconds per 100 of the pool's unit.
func swimCSS(b WeekBrief) float64 {
	unit, metres := poolUnit(b)
	m, _ := b.Performance["swim"].(map[string]any)
	css, _ := m["css"].(string)
	clock, per, _ := strings.Cut(strings.TrimSpace(css), " ")
	mins, secs, ok := strings.Cut(clock, ":")
	mi, err1 := strconv.Atoi(mins)
	se, err2 := strconv.Atoi(secs)
	if !ok || err1 != nil || err2 != nil || mi*60+se <= 0 {
		return usualCSS * metres / metresPerYard
	}
	v := float64(mi*60 + se)
	if got := strings.TrimPrefix(strings.TrimSpace(per), "/100"); got != unit && (got == "m" || got == "yd") {
		if got == "m" { // per 100 m, wanted per 100 yd
			v *= metresPerYard
		} else {
			v /= metresPerYard
		}
	}
	return v
}

// repSeconds is how long one repeat takes at the set's pace.
func (o swimSet) repSeconds(css float64) float64 {
	return float64(o.dist) / 100 * (css + swimPace[o.zone])
}

func (o swimSet) setSeconds(css float64, reps int) float64 {
	return float64(reps)*o.repSeconds(css) + float64((reps-1)*o.restRep)
}

// fit is how many sets, of how many repeats, fit in the seconds, and how long
// they take with their rests. A short swim does fewer repeats rather than
// none.
func (o swimSet) fit(css float64, seconds int) (sets, reps int, used float64) {
	for reps = o.reps; reps >= 2 && o.setSeconds(css, reps) > float64(seconds); reps-- {
	}
	if reps < 2 {
		return 0, 0, 0
	}
	one := o.setSeconds(css, reps)
	sets = min(mostSwimSets, int((float64(seconds)+float64(o.restSet))/(one+float64(o.restSet))))
	if most := mostHard[o.zone]; most > 0 {
		sets = max(1, min(sets, int(float64(most*60)/(float64(reps)*o.repSeconds(css)))))
	}
	return sets, reps, float64(sets)*one + float64((sets-1)*o.restSet)
}

// restText is a rest as it is said at the wall: "15 s", "1 min", "1 min 30 s".
func restText(s int) string {
	switch {
	case s < 60:
		return fmt.Sprintf("%d s", s)
	case s%60 == 0:
		return fmt.Sprintf("%d min", s/60)
	}
	return fmt.Sprintf("%d min %d s", s/60, s%60)
}

// text words a set that fits: "3 × 4 × 100 yd at threshold pace (…), 15 s
// rest between reps, 1 min between sets".
func (o swimSet) text(b WeekBrief, sets, reps int) string {
	unit, _ := poolUnit(b)
	t := fmt.Sprintf("%d × %d %s", reps, o.dist, unit)
	if sets > 1 {
		t = fmt.Sprintf("%d × %s", sets, t)
	}
	t += " at " + swimZoneWords[o.zone] + " (" + zoneText(b, "swim", o.zone) + "), " + restText(o.restRep) +
		" rest between reps"
	if sets > 1 {
		t += ", " + restText(o.restSet) + " between sets"
	}
	return t
}

// swimSetsFor are the main sets a swim could use, most usual first.
func swimSetsFor(s PlannedSession) []swimSet {
	switch p := sessionPurpose(s, false); {
	case p == purposeQuality && s.Intensity == "moderate":
		return swimSets["moderate"]
	case p == purposeQuality:
		return swimSets["hard"]
	case p == purposeLong:
		return swimSets["long"]
	}
	return swimSets["easy"]
}

// swimMain is the swim's main set: for a hard or steady swim the one picked
// from the menu, for an easy one the day's turn, as its menu is of styles.
func swimMain(b WeekBrief, s PlannedSession, room int) (o swimSet, sets, reps int, used float64) {
	css := swimCSS(b)
	var fits []swimSet
	for _, x := range swimSetsFor(s) {
		if n, _, _ := x.fit(css, room*60); n > 0 {
			fits = append(fits, x)
		}
	}
	if len(fits) == 0 {
		return swimSet{}, 0, 0, 0
	}
	o = fits[abs0(dayTurn(b, s.Date))%len(fits)]
	if sessionPurpose(s, false) == purposeQuality {
		id := choice(b, s, "session")
		for _, x := range fits {
			if x.id() == id {
				o = x
			}
		}
	}
	sets, reps, used = o.fit(css, room*60)
	return o, sets, reps, used
}

// swimDistance is how far the minutes go at easy pace, in whole 50s.
func swimDistance(b WeekBrief, minutes int) int {
	return max(50, int(float64(minutes)*60/(swimCSS(b)+swimPace["easy"])*100)/50*50)
}

// swimParts divides a swim into a warm-up, a main set of repeats and a
// cool-down, each a distance. The parts add up to the session's minutes.
func swimParts(b WeekBrief, s PlannedSession) []WritePart {
	parts, _ := swimPlan(b, s)
	return parts
}

// swimMetres is the whole swim's distance in metres: what its parts add up
// to. A coach's workout has the distance the coach gave it, and the easy time
// after it; with none given the swim has none, and is matched on time.
func swimMetres(b WeekBrief, s PlannedSession) float64 {
	_, metres := poolUnit(b)
	if w := libraryPick(b, s); w != nil {
		spare := s.DurationMin - w.DurationMin
		if w.DistanceM <= 0 || spare <= 0 {
			return w.DistanceM
		}
		return math.Round(w.DistanceM + float64(swimDistance(b, spare))*metres)
	}
	_, dist := swimPlan(b, s)
	return math.Round(float64(dist) * metres)
}

// swimPlan is a swim's parts and how far they go in the pool's unit.
func swimPlan(b WeekBrief, s PlannedSession) ([]WritePart, int) {
	d := s.DurationMin
	unit, _ := poolUnit(b)
	easy := zoneText(b, "swim", "easy")
	warm, room, cool := splitTime(d)
	o, sets, reps, used := swimMain(b, s, room)
	if sets == 0 { // too short for a set: one easy swim
		all := swimDistance(b, d)
		return []WritePart{{"whole session", d, fmt.Sprintf("%d %s easy, %s", all, unit, easy)}}, all
	}
	main := int(math.Ceil(used / 60))
	spare := room - main
	// Hard work is capped (mostHard), so a long hard swim would otherwise
	// warm up for half an hour. What is over goes to steady 200s after it.
	var extra []WritePart
	dist := sets * reps * o.dist
	if spare > swimSpare {
		x := swimSet{4, 200, "easy", 15, 45}
		if n, r, u := x.fit(swimCSS(b), (spare-swimSpare/2)*60); n > 0 {
			m := int(math.Ceil(u / 60))
			extra, spare, dist = []WritePart{{"steady set", m, x.text(b, n, r)}}, spare-m, dist+n*r*x.dist
		}
	}
	warm += spare / 2
	cool += spare - spare/2
	set := o.text(b, sets, reps)
	if sessionPurpose(s, false) != purposeQuality {
		set += styleText(b, s)
	}
	in, out := swimDistance(b, warm), swimDistance(b, cool)
	parts := []WritePart{
		{"warm-up", warm, fmt.Sprintf("%d %s easy, %s, building at the end", in, unit, easy)},
		{"main set", main, set},
	}
	parts = append(append(parts, extra...), WritePart{"cool-down", cool, fmt.Sprintf("%d %s easy", out, unit)})
	return parts, in + dist + out
}
