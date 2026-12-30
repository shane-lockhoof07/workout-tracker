package internal

import (
	"fmt"
	"log"
	"math"
	"slices"
)

// Finding the planned repeats in an activity whose laps do not show them.
//
// The recording has the pace or power from moment to moment, and work stands
// out from the easy time either side of it. Heart rate is reported and not
// searched: it trails the effort by half a minute or more.

// Recording is an activity from moment to moment: seconds on the timer, metres
// so far, heart rate and watts. The four are the same length.
type Recording struct {
	T  []float64 `json:"t"`
	D  []float64 `json:"d"`
	HR []int     `json:"hr"`
	W  []int     `json:"w"`
}

const (
	recStep = 5.0 // seconds; everything is searched on this grid
	// Work is this much harder than the easy time beside it and than the easy
	// part of the whole activity. Easy running wanders by less, and tempo is
	// about 20% faster than easy.
	workOverEasy = 1.08
	// The easy time looked at on each side, how much of the change-over is
	// left out of the test, and the least there must be. In grid steps.
	sideSteps, turnSteps, leastSide = 6, 2, 3
	// steadyLeast is how much of a steady part has to have been done.
	steadyLeast = 0.75
)

func (r Recording) valid() bool {
	if len(r.T) < 2 || len(r.D) != len(r.T) || len(r.HR) != len(r.T) || len(r.W) != len(r.T) {
		return false
	}
	for i := 1; i < len(r.T); i++ {
		if r.T[i] <= r.T[i-1] {
			return false
		}
	}
	return true
}

func (r Recording) hasPower() bool {
	return slices.ContainsFunc(r.W, func(w int) bool { return w > 0 })
}

// between is the recording from one second to another, as a lap.
func (r Recording) between(from, to float64) Lap {
	var secs, metres, hr, hrS, watts float64
	i, _ := slices.BinarySearch(r.T, from)
	for i = max(1, i); i < len(r.T) && r.T[i-1] < to; i++ {
		s := min(to, r.T[i]) - max(from, r.T[i-1])
		if s <= 0 {
			continue
		}
		secs += s
		metres += (r.D[i] - r.D[i-1]) * s / (r.T[i] - r.T[i-1])
		watts += float64(r.W[i]) * s // not pedalling is 0 W, and counts
		if r.HR[i] > 0 {
			hr, hrS = hr+float64(r.HR[i])*s, hrS+s
		}
	}
	out := Lap{DurationS: math.Round(secs), DistanceM: math.Round(metres*10) / 10}
	if hrS > 0 {
		out.AvgHR = int(math.Round(hr / hrS))
	}
	if secs > 0 {
		out.AvgPower = int(math.Round(watts / secs))
	}
	return out
}

// searchable reports whether a recording could show this set. A swim's laps
// are its lengths already, and a climb is no faster than the way down.
func (p *plannedSets) searchable(a Activity) bool {
	switch a.Sport {
	case "run", "bike", "ruck", "hike":
		return p.timed && !p.climb && a.GarminActivityID != 0
	}
	return false
}

// found is where a repeat was, in seconds.
type found struct{ from, to float64 }

// search finds the repeats in order. If some are missing they are the last:
// people stop early, and do not leave out the middle.
func (p *plannedSets) search(rec Recording, byPower bool) []found {
	n := int(rec.T[len(rec.T)-1] / recStep)
	sum, moving := make([]float64, n+1), []float64{}
	for i := range n {
		l := rec.between(float64(i)*recStep, float64(i+1)*recStep)
		e := l.DistanceM / recStep
		if byPower {
			e = float64(l.AvgPower)
		}
		if sum[i+1] = sum[i] + e; e > 0 {
			moving = append(moving, e)
		}
	}
	if len(moving) == 0 {
		return nil
	}
	work := 0.0
	for _, r := range p.reps {
		work += r
	}
	// The easy part of the activity is its slowest, so its middle is halfway
	// into the share that was not to be work.
	slices.Sort(moving)
	share := max(0.2, 1-work/recStep/float64(n))
	easy := moving[int(share/2*float64(len(moving)-1))]

	mean := func(a, b int) (float64, bool) {
		a, b = max(0, a), min(n, b)
		if b-a < leastSide {
			return 0, false
		}
		return (sum[b] - sum[a]) / float64(b-a), true
	}
	// beside is the harder of the two sides of a stretch, turn steps away.
	beside := func(a, b, turn int) (float64, bool) {
		x, okX := mean(a-turn-sideSteps, a-turn)
		y, okY := mean(b+turn, b+turn+sideSteps)
		return max(x, y), okX || okY
	}
	// score is 0 where it is not work. Otherwise each repeat is worth more
	// than any difference in contrast, which is greatest where the edges fit.
	score := func(a, b int) float64 {
		e, _ := mean(a, b)
		side, ok := beside(a, b, turnSteps)
		if !ok || e < workOverEasy*easy || e < workOverEasy*side {
			return 0
		}
		edge, ok := beside(a, b, 0)
		if !ok {
			return 0
		}
		return 100 + (e-edge)/easy
	}
	k := len(p.reps)
	best, length := make([][]float64, k+1), make([][]int, k)
	best[k] = make([]float64, n+1)
	for i := k - 1; i >= 0; i-- {
		best[i], length[i] = make([]float64, n+1), make([]int, n+1)
		var lengths []int
		for _, f := range []float64{1, 0.95, 1.05, 0.9, 1.1} {
			if c := max(leastSide, int(math.Round(p.reps[i]*f/recStep))); !slices.Contains(lengths, c) {
				lengths = append(lengths, c)
			}
		}
		for t := n - 1; t >= 0; t-- {
			best[i][t] = best[i][t+1]
			for _, c := range lengths {
				if t+c > n {
					continue
				}
				if s := score(t, t+c); s > 0 && s+best[i+1][min(n, t+c+leastSide)] > best[i][t] {
					best[i][t], length[i][t] = s+best[i+1][min(n, t+c+leastSide)], c
				}
			}
		}
	}
	var out []found
	for i, t := 0, 0; i < k && t < n; t++ {
		if c := length[i][t]; c > 0 {
			out = append(out, found{float64(t) * recStep, float64(t+c) * recStep})
			i, t = i+1, t+c+leastSide-1
		}
	}
	return out
}

// compareRecording finds the planned repeats in a recording and compares them
// with the target. nil means it does not show them. power fills in the watts
// of a trainer ride.
func compareRecording(a Activity, units string, p *plannedSets, rec Recording, power func(Lap) Lap) *setsView {
	if f := calibration(a, rec.D[len(rec.D)-1]); f != 1 {
		rec.D = slices.Clone(rec.D)
		for i := range rec.D {
			rec.D[i] *= f
		}
	}
	p.road = isRoadRide(a)
	by, slack := "pace", powerSlack
	if a.Sport == "bike" {
		by = "speed"
		if rec.hasPower() {
			by = "power"
		}
	}
	if p.road {
		slack = roadPowerSlack
	}
	var at []found
	if p.steady {
		// Nothing marks where an easy run begins in earnest, so it is by the
		// clock.
		end := min(p.before+p.reps[0], rec.T[len(rec.T)-1])
		if end-p.before < steadyLeast*p.reps[0] {
			return nil
		}
		at = []found{{p.before, end}}
	} else if by == "speed" && p.road {
		return nil // hills and wind, not effort
	} else {
		at = p.search(rec, by == "power")
	}
	if len(at) == 0 {
		return nil
	}
	out, count := &setsView{Planned: p.text, found: len(at)}, map[string]int{}
	for i, f := range at {
		l := power(rec.between(f.from, f.to))
		r := repeatView{Lap: l, Rep: i + 1, StartS: f.from, Pace: lapPace(l, a.Sport, units), Verdict: p.target.verdict(l, 0, slack)}
		out.Repeats = append(out.Repeats, r)
		count[r.Verdict]++
	}
	switch {
	case p.steady:
		out.Summary = fmt.Sprintf("No lap marked the steady part, so this is minutes %.0f to %.0f, as planned", at[0].from/60, at[0].to/60)
	case len(p.reps) == 1:
		out.Summary = "No lap marked it, but the " + by + " shows it"
	default:
		out.Summary = fmt.Sprintf("No laps marked the repeats, but the %s shows %d of %d", by, len(at), len(p.reps))
	}
	out.Summary += p.tally(count, len(at))
	if out.note = p.note(out.Repeats, count, len(at)); p.steady {
		out.note += " No lap marked it, so this is by the clock."
	} else {
		out.note += " Found without laps."
	}
	return out
}

// Recording asks Garmin for one activity from moment to moment.
func (g *GarminClient) Recording(userID int, garminID int64) (Recording, error) {
	var out Recording
	err := g.get(fmt.Sprintf("/recording?user_id=%d&activity_id=%d", userID, garminID), &out)
	return out, err
}

// recording is an activity's, read from Garmin the first time it is needed, if
// ask allows it.
// nil if there is none: the laps are still worth showing without it.
func (a *API) recording(uid int, act Activity, ask bool) *Recording {
	rec, err := a.S.Recording(uid, act.ID)
	if err == nil && rec == nil && a.Garmin != nil && ask {
		var got Recording
		if got, err = a.Garmin.Recording(uid, act.GarminActivityID); err == nil && got.valid() {
			a.S.SaveRecording(uid, act.ID, got)
			rec = &got
		}
	}
	if err != nil {
		log.Printf("laps: the recording of activity %d: %v", act.ID, err)
		return nil
	}
	if rec == nil || !rec.valid() {
		return nil
	}
	return rec
}
