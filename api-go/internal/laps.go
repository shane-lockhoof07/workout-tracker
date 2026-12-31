package internal

import (
	"errors"
	"fmt"
	"log"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Laps: what the watch recorded in each, and how they compare with the sets
// the session asked for.
//
// The sets are read back from the session's description, which is where the
// app writes them (sets.go, swim.go). So sessions written before laps existed
// can be compared, and one the athlete has reworded is compared with what it
// says now, or not at all.

// Lap is one lap as the watch recorded it.
type Lap struct {
	DurationS float64 `json:"duration_s"`
	DistanceM float64 `json:"distance_m,omitempty"`
	AvgHR     int     `json:"avg_hr,omitempty"`
	AvgPower  int     `json:"avg_power,omitempty"`
	// Estimated is set when AvgPower comes from a trainer ride's speed. Such
	// laps are made when read, and not kept.
	Estimated bool `json:"estimated,omitempty"`
	// Kind is what a workout followed on the watch says the lap was: warmup,
	// interval, recovery, rest, cooldown. Laps pressed by hand are "active".
	Kind string `json:"kind,omitempty"`
	// counted is the metres the watch counted, where DistanceM has been put
	// right since. It is what the watch laps by.
	counted float64
}

const (
	// A lap is a planned repeat if its length is this close to it. Pressing
	// lap by hand is a few seconds out. The distance allows for 100 yd
	// repeats swum in a metre pool.
	repSlack    = 0.10
	repSlackS   = 10.0
	repDistance = 0.10
	// How far outside the target still counts as on it: GPS pace over a short
	// repeat is no better than this, and neither is a power meter.
	paceSlack  = 0.015
	powerSlack = 0.03
	// autoLapShare is how many of the laps are the same round distance when
	// the watch, not the athlete, made them.
	autoLapShare = 0.7
	// A lap this close to such a distance may have been the watch's own, and
	// one within autoLapExact was: the watch is that exact and a thumb is not.
	autoLapNear  = 0.01
	autoLapExact = 0.0025
	// How far the steady part of an easy session may be from its length. It
	// lies between a warm-up and a cool-down, so nothing else passes for it.
	steadySlack = 0.25
	// Several swum repeats in one lap have to come this close to a whole
	// number of them, in repeats: ten 100s are not nine.
	blendSlack = 0.4
	// And be no slower than this past the target, or it is easy swimming that
	// happens to be as long.
	blendPace = 0.08
)

// setTarget is the range a repeat was to be held in: seconds per distance, or
// watts. The zero value is a set done by effort.
type setTarget struct {
	lo, hi float64
	per    float64 // metres the seconds are for; 0 is watts
	unit   string  // "/mi", "/100yd", "W"
}

// plannedSets is a session's main set: each repeat's seconds, or its metres.
type plannedSets struct {
	text   string
	timed  bool
	reps   []float64
	climb  bool
	target setTarget
	road   bool // ridden outdoors, among lights and traffic
	// steady is the middle of an easy session: one long piece, no harder than
	// what is around it. before is the seconds planned ahead of it.
	steady bool
	before float64

	// For a swim: seconds of rest after each repeat, and the metres of the
	// warm-up and cool-down either side.
	rests      []float64
	warm, cool float64
}

var (
	mainSetRe    = regexp.MustCompile(`(?m)^\s*- main set, (\d+) min: (.+)$`)
	swimSetRe    = regexp.MustCompile(`^(?:(\d+) × )?(\d+) × (\d+) (yd|m) at [^(]+\([^)]*\)`)
	repeatSetRe  = regexp.MustCompile(`^(\d+) × (\d+) min at [^(]+\([^)]*\)`)
	ladderSetRe  = regexp.MustCompile(`^(\d+(?:-\d+)+) min ladder at [^(]+\([^)]*\)`)
	restRe       = regexp.MustCompile(`, (?:(\d+) min ?)?(?:(\d+) s )?(rest between reps|between sets)`)
	swimEasyRe   = regexp.MustCompile(`(?m)^\s*- (warm-up|cool-down), \d+ min: (\d+) (yd|m) easy`)
	oneSetRe     = regexp.MustCompile(`^(\d+) min at [^(]+\([^)]*\)`)
	steadySetRe  = regexp.MustCompile(`^steady at tempo, [^.]*`)
	steadyPartRe = regexp.MustCompile(`(?m)^\s*- steady part, (\d+) min: ((easy, (?:\d+:\d\d–\d+:\d\d /(?:mi|km)\b|\d+–\d+ W)).*)$`)
	settleInRe   = regexp.MustCompile(`(?m)^\s*- settle in, (\d+) min:`)
	paceRe       = regexp.MustCompile(`(\d+):(\d\d)–(\d+):(\d\d) (/mi|/km|/100yd|/100m)`)
	wattsRe      = regexp.MustCompile(`(\d+)–(\d+) W`)
)

var paceMetres = map[string]float64{"/mi": metresPerMile, "/km": 1000, "/100yd": 100 * metresPerYard, "/100m": 100}

// readSets is the main set in a description, or nil if it has none in the
// app's own words.
func readSets(description string) *plannedSets {
	line := mainSetRe.FindStringSubmatch(description)
	if line == nil {
		return readSteady(description)
	}
	num := func(s string) int { n, _ := strconv.Atoi(s); return n }
	p := &plannedSets{timed: true}
	repeat := func(n int, each float64) {
		for range min(n, 200) { // text the athlete can edit
			p.reps = append(p.reps, each)
		}
	}
	if m := swimSetRe.FindStringSubmatch(line[2]); m != nil {
		metres := 1.0
		if m[4] == "yd" {
			metres = metresPerYard
		}
		p.text, p.timed = m[0], false
		repeat(max(1, num(m[1]))*num(m[2]), float64(num(m[3]))*metres)
		rest := map[string]float64{}
		for _, r := range restRe.FindAllStringSubmatch(line[2], -1) {
			rest[r[3]] = float64(num(r[1])*60 + num(r[2]))
		}
		for i := range p.reps {
			if (i+1)%max(1, num(m[2])) == 0 {
				p.rests = append(p.rests, rest["between sets"])
			} else {
				p.rests = append(p.rests, rest["rest between reps"])
			}
		}
		for _, e := range swimEasyRe.FindAllStringSubmatch(description, -1) {
			if d := float64(num(e[2])) * metres; e[1] == "warm-up" {
				p.warm = d
			} else {
				p.cool = d
			}
		}
	} else if m := repeatSetRe.FindStringSubmatch(line[2]); m != nil {
		p.text = m[0]
		repeat(num(m[1]), float64(num(m[2])*60))
	} else if m := ladderSetRe.FindStringSubmatch(line[2]); m != nil {
		p.text = m[0]
		for _, s := range strings.Split(m[1], "-") {
			repeat(1, float64(num(s)*60))
		}
	} else if m := oneSetRe.FindStringSubmatch(line[2]); m != nil {
		p.text = m[0]
		repeat(1, float64(num(m[1])*60))
	} else if m := steadySetRe.FindString(line[2]); m != "" {
		p.text = m
		repeat(1, float64(num(line[1])*60))
	}
	if len(p.reps) == 0 || p.reps[0] <= 0 {
		return nil
	}
	p.climb = strings.Contains(p.text, zoneWords["climb"])
	p.readTarget()
	return p
}

// readSteady is the middle of an easy session, or nil if it has none with a
// pace or power to hold.
func readSteady(description string) *plannedSets {
	m := steadyPartRe.FindStringSubmatch(description)
	if m == nil {
		return nil
	}
	mins, _ := strconv.Atoi(m[1])
	if mins <= 0 {
		return nil
	}
	p := &plannedSets{timed: true, steady: true, text: m[1] + " min " + m[3], reps: []float64{float64(mins * 60)}}
	if w := settleInRe.FindStringSubmatch(description); w != nil {
		before, _ := strconv.Atoi(w[1])
		p.before = float64(before * 60)
	}
	// Over hills the session itself says to leave the pace alone.
	if !strings.Contains(m[2], "not the pace") {
		p.readTarget()
	}
	return p
}

// readTarget takes the range to hold from the set's own words.
func (p *plannedSets) readTarget() {
	num := func(s string) int { n, _ := strconv.Atoi(s); return n }
	if m := paceRe.FindStringSubmatch(p.text); m != nil {
		p.target = setTarget{float64(num(m[1])*60 + num(m[2])), float64(num(m[3])*60 + num(m[4])), paceMetres[m[5]], m[5]}
	} else if m := wattsRe.FindStringSubmatch(p.text); m != nil {
		p.target = setTarget{float64(num(m[1])), float64(num(m[2])), 0, "W"}
	}
}

// is reports whether a lap is as long as a repeat.
func (p *plannedSets) is(l Lap, rep float64) bool {
	if !p.timed {
		return math.Abs(l.DistanceM-rep) <= rep*repDistance
	}
	if p.steady {
		return math.Abs(l.DurationS-rep) <= rep*steadySlack
	}
	if p.road {
		return math.Abs(l.DurationS-rep) <= max(roadRepSlackS, rep*roadRepSlack)
	}
	return math.Abs(l.DurationS-rep) <= max(repSlackS, rep*repSlack)
}

// blended reports whether a lap is several swum repeats, k of them from the
// i-th. With 15 s at the wall it is easy to miss the button, and some watches
// miss the rest.
func (p *plannedSets) blended(laps []Lap, j, i, k int) bool {
	l, sum := laps[j], 0.0
	for _, r := range p.reps[i : i+k] {
		sum += r
	}
	if p.timed || math.Abs(l.DistanceM-sum) > min(sum*repDistance, p.reps[i]*blendSlack) {
		return false
	}
	// The planned warm-up and cool-down can be as long as two repeats.
	same := func(d float64) bool { return math.Abs(l.DistanceM-d) <= d*repDistance }
	swims := func(l Lap) bool { return l.DistanceM > 0 } // not time at the wall
	if !slices.ContainsFunc(laps[:j], swims) && same(p.warm) || !slices.ContainsFunc(laps[j+1:], swims) && same(p.cool) {
		return false
	}
	return p.target.per <= 0 || (l.DurationS-p.restIn(i, k))/l.DistanceM*p.target.per <= p.target.hi*(1+blendPace)
}

// restIn is the planned rest inside k repeats from the i-th.
func (p *plannedSets) restIn(i, k int) float64 {
	sum := 0.0
	for x := i; x < i+k-1 && x < len(p.rests); x++ {
		sum += p.rests[x]
	}
	return sum
}

// effort is how hard a lap was, to tell work from the easy time around it.
// Only laps of one activity are compared. Uphill is slower, not easier, so a
// climb goes by heart rate.
func (p *plannedSets) effort(sport string, l Lap) float64 {
	switch {
	case p.climb:
		return float64(l.AvgHR)
	case sport == "bike" && l.AvgPower > 0:
		return float64(l.AvgPower)
	case l.DurationS <= 0:
		return 0
	}
	return l.DistanceM / l.DurationS
}

func notWork(kind string) bool {
	switch kind {
	case "warmup", "cooldown", "rest", "recovery":
		return true
	}
	return false
}

// lapSpan is the laps a repeat was, first to last. first is -1 for none.
type lapSpan struct{ first, last int }

// joinLaps is laps in a row as one.
func joinLaps(laps []Lap) Lap {
	if len(laps) == 1 {
		return laps[0]
	}
	out := Lap{Kind: laps[0].Kind}
	var hr, hrS, w, wS float64
	for _, l := range laps {
		out.DurationS += l.DurationS
		out.DistanceM += l.DistanceM
		if l.AvgHR > 0 {
			hr, hrS = hr+float64(l.AvgHR)*l.DurationS, hrS+l.DurationS
		}
		if l.AvgPower > 0 {
			w, wS = w+float64(l.AvgPower)*l.DurationS, wS+l.DurationS
		}
		out.Estimated = out.Estimated || l.Estimated
	}
	if hrS > 0 {
		out.AvgHR = int(math.Round(hr / hrS))
	}
	if wS > 0 {
		out.AvgPower = int(math.Round(w / wS))
	}
	return out
}

// match finds the laps that are the planned repeats, for each repeat.
//
// The watch may lap by itself every mile inside a repeat, and pressing lap
// then ends only what was left. So a timed repeat can also be such laps in a
// row and the one after them, from where the button was last pressed.
//
// The repeats were done in order, so it is the most repeats that can be
// placed in order on laps of their length, and of those the hardest laps.
// Swum repeats may share a lap, where laps of their own do not account for as
// many.
func (p *plannedSets) match(sport string, laps []Lap) []lapSpan {
	guided := false // by a workout on the watch, which says which laps are work
	var total, secs, hardest float64
	for _, l := range laps {
		guided = guided || notWork(l.Kind)
		total += p.effort(sport, l) * l.DurationS
		secs += l.DurationS
		hardest = max(hardest, p.effort(sport, l))
	}
	usable := func(l Lap) bool {
		if notWork(l.Kind) || !p.timed && l.DistanceM <= 0 {
			return false
		}
		// A 2 min recovery is as long as a 2 min repeat, and a cool-down can
		// be too. Work is harder than the activity was on average.
		return !p.timed || p.steady || guided || p.effort(sport, l)*secs >= total*0.999
	}
	n, m := len(p.reps), len(laps)
	// best[i][j] is the score of repeats i on from laps j on. A repeat placed
	// is worth more than any difference in effort.
	best := make([][]float64, n+1)
	for i := range best {
		best[i] = make([]float64, m+1)
	}
	score := func(l Lap, rep float64) float64 {
		if p.steady {
			return 1000 - math.Abs(l.DurationS-rep)/rep
		}
		if hardest <= 0 {
			return 1000
		}
		return 1000 + p.effort(sport, l)/hardest
	}
	every := autoLaps(laps)
	// placed is the best score with repeat i from lap j, how many repeats that
	// lap then holds, and the repeat's last lap. holds is 0 if it cannot be.
	placed := func(i, j int) (top float64, holds, last int) {
		if p.timed {
			// A warm-up of a kilometre is no piece of the miles after it.
			joinable := j == 0 || autoLap(laps[j-1], autoLapExact) != autoLap(laps[j], autoLapExact) || notWork(laps[j-1].Kind)
			for e := j; e < m && !notWork(laps[e].Kind); e++ {
				l, own := joinLaps(laps[j:e+1]), autoLap(laps[e], autoLapExact)
				// Among mile laps, one on its own is a piece of something.
				piece := e == j && every != "" && autoLap(l, autoLapNear) == every
				if !piece && usable(l) && p.is(l, p.reps[i]) {
					s := score(l, p.reps[i]) + best[i+1][e+1]
					// Ending on the watch's own lap, it probably went on into the
					// next. A steady part may still have ended there, if the
					// next would take it well past its length.
					if own != "" && p.steady {
						s -= 0.12
					} else if own != "" {
						s -= 10
					}
					if s > top {
						top, holds, last = s, 1, e
					}
				}
				if own == "" || !joinable || own != autoLap(laps[j], autoLapExact) {
					break
				}
			}
			return top, holds, last
		}
		if !usable(laps[j]) {
			return 0, 0, j
		}
		if p.is(laps[j], p.reps[i]) {
			top, holds = score(laps[j], p.reps[i])+best[i+1][j+1], 1
		}
		for k := 2; i+k <= n; k++ {
			if !p.blended(laps, j, i, k) {
				continue
			}
			// Each extra repeat counts for a little less than one with a lap.
			if s := score(laps[j], p.reps[i]) + float64(k-1)*900 + best[i+k][j+1]; s > top {
				top, holds = s, k
			}
		}
		return top, holds, j
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			here, _, _ := placed(i, j)
			best[i][j] = max(best[i+1][j], best[i][j+1], here)
		}
	}
	at := make([]lapSpan, n)
	for i := range at {
		at[i] = lapSpan{-1, -1}
	}
	for i, j := 0, 0; i < n; i++ {
		for j < m && best[i][j] == best[i][j+1] {
			j++
		}
		// Where some repeats are missing and any could be, it is the last.
		if j == m {
			break
		}
		if here, holds, last := placed(i, j); holds > 0 && here == best[i][j] {
			for k := range holds {
				at[i+k] = lapSpan{j, last}
			}
			i += holds - 1
			j = last + 1
		}
	}
	return at
}

// autoDistances are those a watch is set to lap at.
var autoDistances = []struct {
	metres float64
	name   string
}{{metresPerMile, "mile"}, {1000, "km"}, {5 * metresPerMile, "5 miles"}, {5000, "5 km"}}

// autoLap names the distance a lap is within slack of, or is "".
func autoLap(l Lap, slack float64) string {
	metres := l.DistanceM
	if l.counted > 0 {
		metres = l.counted
	}
	for _, d := range autoDistances {
		if math.Abs(metres-d.metres) <= d.metres*slack {
			return d.name
		}
	}
	return ""
}

// autoLaps names the distance the watch made laps at by itself, or is "".
// Those say nothing about when a timed repeat began.
func autoLaps(laps []Lap) string {
	if len(laps) < 2 {
		return ""
	}
	whole := laps[:len(laps)-1] // the last is whatever was left
	for _, d := range autoDistances {
		n := 0
		for _, l := range whole {
			if autoLap(l, autoLapNear) == d.name {
				n++
			}
		}
		if float64(n) >= autoLapShare*float64(len(whole)) {
			return d.name
		}
	}
	return ""
}

// lapView is a lap as the page shows it.
type lapView struct {
	Lap
	Pace string `json:"pace,omitempty"`
	// Rep is which planned repeat this was, from 1, and Verdict how it
	// compares with the target: "on target", "faster", "slower", "above" or
	// "below" for power. Empty where the set had no number.
	Rep int `json:"rep,omitempty"`
	// Reps is how many repeats ran together in the lap, when more than one.
	Reps    int    `json:"reps,omitempty"`
	Verdict string `json:"verdict,omitempty"`
}

// setsView is the planned main set and how it went.
type setsView struct {
	Planned string `json:"planned"`
	Summary string `json:"summary"`
	// Repeats are listed when they are not simply a lap each.
	Repeats []repeatView `json:"repeats,omitempty"`
	found   int
	note    string // the summary for the session's card
}

// repeatView is one repeat, put together from laps or found in the recording.
type repeatView struct {
	Lap
	Rep     int     `json:"rep"`
	Laps    string  `json:"laps,omitempty"`    // "2–5"
	StartS  float64 `json:"start_s,omitempty"` // into the activity
	Pace    string  `json:"pace,omitempty"`
	Verdict string  `json:"verdict,omitempty"`
}

func lapPace(l Lap, sport, units string) string {
	if l.DistanceM <= 0 || l.DurationS <= 0 || sport == "bike" || sport == "strength" {
		return ""
	}
	unit := "/mi"
	switch {
	case sport == "swim" && units == "metric":
		unit = "/100m"
	case sport == "swim":
		unit = "/100yd"
	case units == "metric":
		unit = "/km"
	}
	return fmtPace(l.DurationS/l.DistanceM*paceMetres[unit]) + " " + unit
}

// verdict compares a lap with the target. rest is planned rest that may be
// inside the lap: nobody knows if it was taken, so the lap is on target if it
// is with or without it.
func (t setTarget) verdict(l Lap, rest, slack float64) string {
	switch {
	case t.unit == "W" && l.AvgPower > 0:
		if w := float64(l.AvgPower); w > t.hi*(1+slack) {
			return "above"
		} else if w < t.lo*(1-slack) {
			return "below"
		}
		return "on target"
	case t.per > 0 && l.DistanceM > 0 && l.DurationS > 0:
		if l.DurationS/l.DistanceM*t.per < t.lo*(1-paceSlack) {
			return "faster"
		} else if (l.DurationS-rest)/l.DistanceM*t.per > t.hi*(1+paceSlack) {
			return "slower"
		}
		return "on target"
	}
	return ""
}

// CompareLaps lays an activity's laps beside the sets in its session's
// description. The second result is nil when there are no sets to compare.
func CompareLaps(sport, units, description string, laps []Lap) ([]lapView, *setsView) {
	return compareLaps(sport, units, description, laps, false)
}

// compareLaps is CompareLaps, with more room for a ride on the road.
func compareLaps(sport, units, description string, laps []Lap, road bool) ([]lapView, *setsView) {
	views := make([]lapView, len(laps))
	for i, l := range laps {
		views[i] = lapView{Lap: l, Pace: lapPace(l, sport, units)}
	}
	p := readSets(description)
	if p == nil || len(laps) == 0 {
		return views, nil
	}
	p.road = road
	slack := powerSlack
	if road {
		slack = roadPowerSlack
	}
	out := &setsView{Planned: p.text}
	every := autoLaps(laps)
	// The last lap is what was left at the end, pressed or not.
	pressed := slices.ContainsFunc(laps[:len(laps)-1], func(l Lap) bool { return every == "" || autoLap(l, autoLapNear) != every })
	if p.steady && !pressed {
		return views, nil // an easy run needs no telling to press lap
	}
	unmarked := func() ([]lapView, *setsView) {
		out.Summary = fmt.Sprintf("These laps are every %s, so they don't show the repeats. "+
			"Press lap at the start and end of each one to compare them.", every)
		return views, out
	}
	if p.timed && every != "" && !pressed {
		return unmarked()
	}
	found, together, joined, count := 0, 0, false, map[string]int{}
	at := p.match(sport, laps)
	for i := 0; i < len(at); i++ {
		j, last, first := at[i].first, at[i].last, i
		if j < 0 {
			continue
		}
		for i+1 < len(at) && at[i+1].first == j {
			i++
		}
		if last > j {
			l := joinLaps(laps[j : last+1])
			r := repeatView{Lap: l, Rep: first + 1, Laps: fmt.Sprintf("%d–%d", j+1, last+1),
				Pace: lapPace(l, sport, units), Verdict: p.target.verdict(l, 0, slack)}
			for k := j; k <= last; k++ {
				views[k].Rep = r.Rep // judged as a whole, not by piece
			}
			out.Repeats, joined = append(out.Repeats, r), true
			count[r.Verdict]++
			found++
			continue
		}
		holds := i - first + 1
		found += holds
		views[j].Rep, views[j].Verdict = first+1, p.target.verdict(laps[j], p.restIn(first, holds), slack)
		if holds > 1 {
			views[j].Reps = holds
			together += holds
		}
		count[views[j].Verdict] += holds
		out.Repeats = append(out.Repeats, repeatView{Lap: laps[j], Rep: first + 1, Laps: strconv.Itoa(j + 1),
			Pace: views[j].Pace, Verdict: views[j].Verdict})
	}
	out.note = p.note(out.Repeats, count, found)
	if out.found = found; !joined {
		out.Repeats = nil // the laps already say it
	}
	switch {
	case found == 0 && p.steady:
		return views, nil
	case found == 0 && p.timed && every != "":
		return unmarked()
	case found == 0:
		out.Summary = "No lap is the length of a planned repeat. Press lap at the start and end of each one to compare them."
		return views, out
	}
	out.Summary = fmt.Sprintf("%d of %d repeats found in the laps", found, len(p.reps))
	if len(p.reps) == 1 {
		out.Summary = "Found in the laps"
	}
	if together > 0 {
		out.Summary += fmt.Sprintf(" (%d ran together)", together)
	}
	out.Summary += p.tally(count, found)
	return views, out
}

// tally says how many repeats were on target, and ends the sentence.
func (p *plannedSets) tally(count map[string]int, found int) string {
	var parts []string
	for _, v := range []string{"on target", "faster", "slower", "above", "below"} {
		if count[v] > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", count[v], v))
		}
	}
	out := "."
	if len(parts) > 0 && len(p.reps) == 1 {
		out = ": " + strings.TrimPrefix(parts[0], "1 ") + "."
	} else if len(parts) > 0 {
		out = ": " + strings.Join(parts, ", ") + "."
	}
	if p.road && p.target.unit == "W" && count[""] == found {
		out += " Not judged on watts, as nothing measured them."
	}
	return out
}

// targetRe is the range to hold, as the session writes it.
var targetRe = regexp.MustCompile(paceRe.String() + `|` + wattsRe.String())

// note is how the set went, in a line for the session's card. It is a remark:
// nothing decides anything by it. "" if no repeat was found.
func (p *plannedSets) note(reps []repeatView, count map[string]int, found int) string {
	if found == 0 || len(reps) == 0 {
		return ""
	}
	if len(p.reps) == 1 {
		name, r := "Main set", reps[0]
		if p.steady {
			name = "Steady part"
		}
		got := r.Pace
		if p.target.unit == "W" {
			got = fmt.Sprintf("%d W", r.AvgPower)
			if r.Estimated {
				got = "about " + got
			}
		}
		switch r.Verdict {
		case "":
			return name + " done."
		case "on target":
			return fmt.Sprintf("%s on target: %s.", name, got)
		case "above", "below":
			return fmt.Sprintf("%s %s the planned power: %s, planned %s.", name, r.Verdict, got, targetRe.FindString(p.text))
		}
		return fmt.Sprintf("%s %s than planned: %s, planned %s.", name, r.Verdict, got, targetRe.FindString(p.text))
	}
	out := fmt.Sprintf("%d of %d repeats on target", count["on target"], len(p.reps))
	if count[""] == found {
		out = fmt.Sprintf("%d of %d repeats done", found, len(p.reps))
	}
	for _, v := range []string{"faster", "slower", "above", "below"} {
		if count[v] > 0 {
			out += fmt.Sprintf(", %d %s", count[v], v)
		}
	}
	if n := len(p.reps) - found; n > 0 && count[""] != found {
		out += fmt.Sprintf(", %d not found", n)
	}
	return out + "."
}

// Laps asks Garmin for one activity's laps.
func (g *GarminClient) Laps(userID int, garminID int64) ([]Lap, error) {
	var out struct {
		Laps []Lap `json:"laps"`
	}
	err := g.get(fmt.Sprintf("/laps?user_id=%d&activity_id=%d", userID, garminID), &out)
	return out.Laps, err
}

// activityLaps serves an activity's laps, reading them from Garmin the first
// time. Asked for on opening an activity rather than fetched with every sync:
// it is a request each, Garmin limits those, and most are never looked at.
func (a *API) activityLaps(w http.ResponseWriter, r *http.Request) {
	uid := userID(r)
	id, err := strconv.Atoi(r.URL.Query().Get("id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "id: must be an activity's number"})
		return
	}
	act, err := a.activityByID(uid, id)
	if err != nil {
		activitiesFailed(w, uid, err)
		return
	}
	if act == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
		return
	}
	description := ""
	for _, s := range a.S.Sessions(uid) {
		linked := act.PlannedSessionID != nil && *act.PlannedSessionID == s.ID ||
			s.LinkedActivity != nil && *s.LinkedActivity == id
		if linked && s.Sport == act.Sport { // a ride instead of the run has none of its sets
			description = s.Description
		}
	}
	views, sets, err := a.compareActivity(uid, *act, description, true)
	if errors.Is(err, errLapsUnread) {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	} else if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"laps": views, "sets": sets})
}

// calibration is what to multiply a treadmill run's distances by. "Calibrate
// and save" on the watch corrects the activity's distance and leaves its laps
// and recording at what the watch counted from the arm. 1 if nothing was
// corrected, or by so much that the two are not the same run.
func calibration(a Activity, counted float64) float64 {
	if a.Sport != "run" || !strings.Contains(a.SubSport, "treadmill") || a.DistanceM <= 0 || counted <= 0 {
		return 1
	}
	if f := a.DistanceM / counted; f > 0.5 && f < 2 {
		return f
	}
	return 1
}

// calibrated is the laps with their distances put right.
func calibrated(laps []Lap, a Activity) []Lap {
	sum := 0.0
	for _, l := range laps {
		sum += l.DistanceM
	}
	f := calibration(a, sum)
	if f == 1 {
		return laps
	}
	out := slices.Clone(laps)
	for i := range out {
		out[i].counted = out[i].DistanceM
		out[i].DistanceM *= f
	}
	return out
}

var errLapsUnread = errors.New("The laps could not be read")

// compareActivity lays an activity beside its session's description. ask reads
// from Garmin what is not stored yet.
func (a *API) compareActivity(uid int, act Activity, description string, ask bool) ([]lapView, *setsView, error) {
	laps, err := a.S.Laps(uid, act.ID)
	if err != nil {
		return nil, nil, errLapsUnread
	}
	if len(laps) == 0 && act.GarminActivityID != 0 && a.Garmin != nil && ask {
		if laps, err = a.Garmin.Laps(uid, act.GarminActivityID); err != nil {
			return nil, nil, err
		}
		// Finding none is not kept, in case Garmin has them later.
		if len(laps) > 0 {
			a.S.SaveLaps(uid, act.ID, laps)
		}
	}
	setup, edit, units := a.S.BikeSetup(uid), a.S.RideEdits(uid)[act.ID], a.userByID(uid).Units
	laps = lapsWithPower(calibrated(laps, act), act, setup, edit)
	views, sets := compareLaps(act.Sport, units, description, laps, isRoadRide(act))
	if p := readSets(description); p != nil && p.searchable(act) && len(laps) > 0 && (sets == nil || sets.found == 0) {
		if rec := a.recording(uid, act, ask); rec != nil {
			power := func(l Lap) Lap { return lapsWithPower([]Lap{l}, act, setup, edit)[0] }
			if seen := compareRecording(act, units, p, *rec, power); seen != nil {
				sets = seen
			}
		}
	}
	return views, sets, nil
}

// lapsForNotes is how far back a sync reads laps nobody has asked for. Older
// activities get theirs when someone opens them.
const lapsForNotes = 48 * time.Hour

// readNewLaps reads what the notes on just-synced sessions need. One Garmin
// does not give is tried again by the next sync.
func (a *API) readNewLaps(uid int) {
	sessions, since := map[int]PlannedSession{}, a.S.Now().Add(-lapsForNotes)
	for _, s := range a.sessionsLive(uid) {
		sessions[s.ID] = s
	}
	acts, err := a.S.FindActivities(uid, ActivityFilter{Since: since, Archived: new(false)})
	if err != nil {
		log.Printf("laps: reading user %d's activities after a sync: %v", uid, err)
	}
	for _, act := range acts {
		if act.PlannedSessionID == nil || act.GarminActivityID == 0 {
			continue
		}
		s, ok := sessions[*act.PlannedSessionID]
		if !ok || s.Sport != act.Sport || readSets(s.Description) == nil {
			continue
		}
		if _, _, err := a.compareActivity(uid, act, s.Description, true); err != nil {
			log.Printf("laps: activity %d after a sync: %v", act.ID, err)
		}
	}
}

// withSetNotes gives the sessions from a date on their remark on how the sets
// went. Worked out when shown and never stored, so it cannot outlive an edited
// session, another link or a changed trainer level.
func (a *API) withSetNotes(uid int, sessions []PlannedSession, from string) []PlannedSession {
	out, acts := slices.Clone(sessions), map[int]Activity{}
	for _, act := range a.S.Activities(uid) {
		acts[act.ID] = act
	}
	for i, s := range out {
		if s.LinkedActivity == nil || s.Date < from || readSets(s.Description) == nil {
			continue
		}
		act, ok := acts[*s.LinkedActivity]
		if !ok || act.Sport != s.Sport {
			continue
		}
		if _, sets, err := a.compareActivity(uid, act, s.Description, false); err == nil && sets != nil {
			out[i].SetsNote = sets.note
		}
	}
	return out
}
