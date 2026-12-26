package internal

import (
	"fmt"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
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

	// For a swim: seconds of rest after each repeat, and the metres of the
	// warm-up and cool-down either side.
	rests      []float64
	warm, cool float64
}

var (
	mainSetRe   = regexp.MustCompile(`(?m)^\s*- main set, (\d+) min: (.+)$`)
	swimSetRe   = regexp.MustCompile(`^(?:(\d+) × )?(\d+) × (\d+) (yd|m) at [^(]+\([^)]*\)`)
	repeatSetRe = regexp.MustCompile(`^(\d+) × (\d+) min at [^(]+\([^)]*\)`)
	ladderSetRe = regexp.MustCompile(`^(\d+(?:-\d+)+) min ladder at [^(]+\([^)]*\)`)
	restRe      = regexp.MustCompile(`, (?:(\d+) min ?)?(?:(\d+) s )?(rest between reps|between sets)`)
	swimEasyRe  = regexp.MustCompile(`(?m)^\s*- (warm-up|cool-down), \d+ min: (\d+) (yd|m) easy`)
	oneSetRe    = regexp.MustCompile(`^(\d+) min at [^(]+\([^)]*\)`)
	steadySetRe = regexp.MustCompile(`^steady at tempo, [^.]*`)
	paceRe      = regexp.MustCompile(`(\d+):(\d\d)–(\d+):(\d\d) (/mi|/km|/100yd|/100m)`)
	wattsRe     = regexp.MustCompile(`(\d+)–(\d+) W`)
)

var paceMetres = map[string]float64{"/mi": metresPerMile, "/km": 1000, "/100yd": 100 * metresPerYard, "/100m": 100}

// readSets is the main set in a description, or nil if it has none in the
// app's own words.
func readSets(description string) *plannedSets {
	line := mainSetRe.FindStringSubmatch(description)
	if line == nil {
		return nil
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
	if m := paceRe.FindStringSubmatch(p.text); m != nil {
		p.target = setTarget{float64(num(m[1])*60 + num(m[2])), float64(num(m[3])*60 + num(m[4])), paceMetres[m[5]], m[5]}
	} else if m := wattsRe.FindStringSubmatch(p.text); m != nil {
		p.target = setTarget{float64(num(m[1])), float64(num(m[2])), 0, "W"}
	}
	return p
}

// is reports whether a lap is as long as a repeat.
func (p *plannedSets) is(l Lap, rep float64) bool {
	if !p.timed {
		return math.Abs(l.DistanceM-rep) <= rep*repDistance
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

// match finds the laps that are the planned repeats: for each repeat, the
// lap's index, or -1.
//
// The repeats were done in order, so it is the most repeats that can be
// placed in order on laps of their length, and of those the hardest laps.
// Swum repeats may share a lap, where laps of their own do not account for as
// many.
func (p *plannedSets) match(sport string, laps []Lap) []int {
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
		return !p.timed || guided || p.effort(sport, l)*secs >= total*0.999
	}
	n, m := len(p.reps), len(laps)
	// best[i][j] is the score of repeats i on from laps j on. A repeat placed
	// is worth more than any difference in effort.
	best := make([][]float64, n+1)
	for i := range best {
		best[i] = make([]float64, m+1)
	}
	score := func(l Lap) float64 {
		if hardest <= 0 {
			return 1000
		}
		return 1000 + p.effort(sport, l)/hardest
	}
	// placed is the best score with repeat i on lap j, and how many repeats
	// the lap then holds. 0 if it cannot be.
	placed := func(i, j int) (top float64, holds int) {
		if !usable(laps[j]) {
			return 0, 0
		}
		if p.is(laps[j], p.reps[i]) {
			top, holds = score(laps[j])+best[i+1][j+1], 1
		}
		for k := 2; !p.timed && i+k <= n; k++ {
			if !p.blended(laps, j, i, k) {
				continue
			}
			// Each extra repeat counts for a little less than one with a lap.
			if s := score(laps[j]) + float64(k-1)*900 + best[i+k][j+1]; s > top {
				top, holds = s, k
			}
		}
		return top, holds
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			here, _ := placed(i, j)
			best[i][j] = max(best[i+1][j], best[i][j+1], here)
		}
	}
	at := make([]int, n)
	for i := range at {
		at[i] = -1
	}
	for i, j := 0, 0; i < n; i++ {
		for j < m && best[i][j] == best[i][j+1] {
			j++
		}
		// Where some repeats are missing and any could be, it is the last.
		if j == m {
			break
		}
		if here, holds := placed(i, j); holds > 0 && here == best[i][j] {
			for k := range holds {
				at[i+k] = j
			}
			i += holds - 1
			j++
		}
	}
	return at
}

// autoLaps names the distance the watch made laps at by itself, or is "".
// Those say nothing about when a timed repeat began.
func autoLaps(laps []Lap) string {
	if len(laps) < 2 {
		return ""
	}
	whole := laps[:len(laps)-1] // the last is whatever was left
	for _, d := range []struct {
		metres float64
		name   string
	}{{metresPerMile, "mile"}, {1000, "km"}, {5 * metresPerMile, "5 miles"}, {5000, "5 km"}} {
		n := 0
		for _, l := range whole {
			if math.Abs(l.DistanceM-d.metres) <= d.metres*0.01 {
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
	if every := autoLaps(laps); p.timed && every != "" {
		out.Summary = fmt.Sprintf("These laps are every %s, so they don't show the repeats. "+
			"Press lap at the start and end of each one to compare them.", every)
		return views, out
	}
	found, together, count := 0, 0, map[string]int{}
	at := p.match(sport, laps)
	for i := 0; i < len(at); i++ {
		j, first := at[i], i
		if j < 0 {
			continue
		}
		for i+1 < len(at) && at[i+1] == j {
			i++
		}
		holds := i - first + 1
		found += holds
		views[j].Rep, views[j].Verdict = first+1, p.target.verdict(laps[j], p.restIn(first, holds), slack)
		if holds > 1 {
			views[j].Reps = holds
			together += holds
		}
		count[views[j].Verdict] += holds
	}
	if found == 0 {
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
	var parts []string
	for _, v := range []string{"on target", "faster", "slower", "above", "below"} {
		if count[v] > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", count[v], v))
		}
	}
	if len(parts) > 0 && len(p.reps) == 1 {
		out.Summary += ": " + strings.TrimPrefix(parts[0], "1 ")
	} else if len(parts) > 0 {
		out.Summary += ": " + strings.Join(parts, ", ")
	}
	out.Summary += "."
	if road && p.target.unit == "W" && count[""] == found {
		out.Summary += " Not judged on watts, as nothing measured them."
	}
	return views, out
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
	var act *Activity
	for _, x := range a.S.Activities(uid) {
		if x.ID == id {
			act = &x
			break
		}
	}
	if act == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
		return
	}
	laps, err := a.S.Laps(uid, id)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "The laps could not be read"})
		return
	}
	if len(laps) == 0 && act.GarminActivityID != 0 && a.Garmin != nil {
		if laps, err = a.Garmin.Laps(uid, act.GarminActivityID); err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
		// Finding none is not kept, in case Garmin has them later.
		if len(laps) > 0 {
			a.S.SaveLaps(uid, id, laps)
		}
	}
	description := ""
	for _, s := range a.S.Sessions(uid) {
		linked := act.PlannedSessionID != nil && *act.PlannedSessionID == s.ID ||
			s.LinkedActivity != nil && *s.LinkedActivity == id
		if linked && s.Sport == act.Sport { // a ride instead of the run has none of its sets
			description = s.Description
		}
	}
	laps = lapsWithPower(laps, *act, a.S.BikeSetup(uid), a.S.RideEdits(uid)[id])
	views, sets := compareLaps(act.Sport, a.userByID(uid).Units, description, laps, isRoadRide(*act))
	writeJSON(w, http.StatusOK, map[string]any{"laps": views, "sets": sets})
}
