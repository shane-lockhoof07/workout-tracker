package internal

import (
	"fmt"
	"math"
	"net/http"
	"regexp"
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
}

var (
	mainSetRe   = regexp.MustCompile(`(?m)^\s*- main set, (\d+) min: (.+)$`)
	swimSetRe   = regexp.MustCompile(`^(?:(\d+) × )?(\d+) × (\d+) (yd|m) at [^(]+\([^)]*\)`)
	repeatSetRe = regexp.MustCompile(`^(\d+) × (\d+) min at [^(]+\([^)]*\)`)
	ladderSetRe = regexp.MustCompile(`^(\d+(?:-\d+)+) min ladder at [^(]+\([^)]*\)`)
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
	return math.Abs(l.DurationS-rep) <= max(repSlackS, rep*repSlack)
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
	placed := func(i, j int) float64 { // repeat i on lap j, or 0
		if !usable(laps[j]) || !p.is(laps[j], p.reps[i]) {
			return 0
		}
		return score(laps[j]) + best[i+1][j+1]
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			best[i][j] = max(best[i+1][j], best[i][j+1], placed(i, j))
		}
	}
	at := make([]int, n)
	for i, j := 0, 0; i < n; i++ {
		at[i] = -1
		for j < m && best[i][j] == best[i][j+1] {
			j++
		}
		// Where some repeats are missing and any could be, it is the last.
		if j < m && placed(i, j) == best[i][j] {
			at[i] = j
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
	Rep     int    `json:"rep,omitempty"`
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

func (t setTarget) verdict(l Lap) string {
	switch {
	case t.unit == "W" && l.AvgPower > 0:
		if w := float64(l.AvgPower); w > t.hi*(1+powerSlack) {
			return "above"
		} else if w < t.lo*(1-powerSlack) {
			return "below"
		}
		return "on target"
	case t.per > 0 && l.DistanceM > 0 && l.DurationS > 0:
		if s := l.DurationS / l.DistanceM * t.per; s < t.lo*(1-paceSlack) {
			return "faster"
		} else if s > t.hi*(1+paceSlack) {
			return "slower"
		}
		return "on target"
	}
	return ""
}

// CompareLaps lays an activity's laps beside the sets in its session's
// description. The second result is nil when there are no sets to compare.
func CompareLaps(sport, units, description string, laps []Lap) ([]lapView, *setsView) {
	views := make([]lapView, len(laps))
	for i, l := range laps {
		views[i] = lapView{Lap: l, Pace: lapPace(l, sport, units)}
	}
	p := readSets(description)
	if p == nil || len(laps) == 0 {
		return views, nil
	}
	out := &setsView{Planned: p.text}
	if every := autoLaps(laps); p.timed && every != "" {
		out.Summary = fmt.Sprintf("These laps are every %s, so they don't show the repeats. "+
			"Press lap at the start and end of each one to compare them.", every)
		return views, out
	}
	found, count := 0, map[string]int{}
	for i, j := range p.match(sport, laps) {
		if j < 0 {
			continue
		}
		found++
		views[j].Rep, views[j].Verdict = i+1, p.target.verdict(laps[j])
		count[views[j].Verdict]++
	}
	if found == 0 {
		out.Summary = "No lap is the length of a planned repeat. Press lap at the start and end of each one to compare them."
		return views, out
	}
	out.Summary = fmt.Sprintf("%d of %d repeats found in the laps", found, len(p.reps))
	if len(p.reps) == 1 {
		out.Summary = "Found in the laps"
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
	views, sets := CompareLaps(act.Sport, a.userByID(uid).Units, description, laps)
	writeJSON(w, http.StatusOK, map[string]any{"laps": views, "sets": sets})
}
