package internal

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
)

// Power for a bike without a power meter.
//
// On a trainer with a fixed magnetic brake, watts follow from wheel speed and
// the lever's position, so a ride's speed is enough. The makers' charts disagree
// with each other and with real power meters by 50 W, so the chart gives only the
// shape, and one known point sets the height. What matters is that the FTP, the
// zones and the rides are read off the same scale, right or wrong.
//
// Outdoors there is only the average speed, the climbing and the weight: enough
// for a rough average over a ride, and not to judge an interval by.

// trainerCurve is a trainer's chart: a straight line for each lever position,
// from zero watts at Rolls km/h to At60 at 60 km/h.
type trainerCurve struct {
	Name  string
	Rolls float64
	At60  []float64
}

var trainerCurves = map[string]trainerCurve{
	// Read off the chart in the owner's manual (Tacx 190-02717-03).
	"tacx_boost": {Name: "Tacx Boost", Rolls: 6.5,
		At60: []float64{170, 230, 290, 350, 407, 465, 525, 583, 642, 700}},
}

const (
	// Outdoor rides are stopped by lights and slowed by traffic, and a lap is
	// pressed when it is safe to. A repeat or a ride this far off is as planned.
	roadRepSlack, roadRepSlackS = 0.25, 45.0
	roadPowerSlack              = 0.10
	roadLoadDelta               = 0.40
	roadDistanceDelta           = 0.25
	// driveLoss is what the chain takes between the pedals and the wheel.
	driveLoss = 0.03
	// maxWatts bounds what anyone types for a ride's average.
	maxWatts = 600
)

// BikeSetup is an athlete's trainer and how they use it.
type BikeSetup struct {
	Trainer string `json:"trainer"` // a key of trainerCurves, or "" for none
	Level   int    `json:"level"`   // the lever position usually ridden at
	// Known is a speed at which the watts are known, which sets the height of
	// the chart. Zero watts leaves the chart as printed.
	Known KnownPower `json:"known"`
	// Levels is which level was usual from which day, oldest first. A ride from
	// before the first has no known level, and so no power: the trainer does not
	// record it, and a guess would look like a measurement.
	Levels []LevelSince `json:"levels,omitempty"`
}

// LevelSince is the usual level from a day (YYYY-MM-DD) on.
type LevelSince struct {
	From  string `json:"from"`
	Level int    `json:"level"`
}

// levelOn is the usual level on a day, or 0 when it is not known.
func (b BikeSetup) levelOn(day string) int {
	level := 0
	for _, l := range b.Levels {
		if l.From <= day {
			level = l.Level
		}
	}
	return level
}

// levelFor is the level of one ride: what the athlete said, or the usual one.
func (b BikeSetup) levelFor(a Activity, e RideEdit) int {
	if e.Level > 0 {
		return e.Level
	}
	return b.levelOn(LocalDate(a.StartTime))
}

// since carries on the levels of the setup it replaces, with this one's level
// counting from today. Another trainer starts afresh.
func (b BikeSetup) since(old BikeSetup, today string) []LevelSince {
	if b.Trainer == "" {
		return nil
	}
	var out []LevelSince
	if b.Trainer == old.Trainer {
		for _, l := range old.Levels {
			if l.From < today || l.Level == b.Level {
				out = append(out, l)
			}
		}
	}
	if n := len(out); n > 0 && out[n-1].Level == b.Level {
		return out
	}
	return append(out, LevelSince{From: today, Level: b.Level})
}

// KnownPower is one point on the curve.
type KnownPower struct {
	Level int     `json:"level"`
	KmH   float64 `json:"kmh"`
	Watts float64 `json:"watts"`
}

// RideEdit is what the athlete said about one ride. Zero values say nothing.
type RideEdit struct {
	Level int `json:"level"`
	Watts int `json:"watts"`
}

// RidePower is a ride's average power and where it comes from.
type RidePower struct {
	Watts  int    `json:"watts"`
	Source string `json:"source"` // meter | trainer | outdoor | you
	Level  int    `json:"level,omitempty"`
	Note   string `json:"note"`
}

// perKmH is the watts each km/h past Rolls takes at a level.
func (b BikeSetup) perKmH(level int) (float64, trainerCurve) {
	c, ok := trainerCurves[b.Trainer]
	line := func(l int) float64 {
		if !ok || l < 1 || l > len(c.At60) {
			return 0
		}
		return c.At60[l-1] / (60 - c.Rolls)
	}
	k := line(level)
	if at := line(b.Known.Level); at > 0 && b.Known.Watts > 0 && b.Known.KmH > c.Rolls {
		k *= b.Known.Watts / (at * (b.Known.KmH - c.Rolls))
	}
	return k, c
}

// watts is the power at a speed, or 0 without a trainer.
func (b BikeSetup) watts(kmh float64, level int) float64 {
	k, c := b.perKmH(level)
	return math.Max(0, k*(kmh-c.Rolls))
}

// speed is the km/h that takes this many watts, or 0 without a trainer.
func (b BikeSetup) speed(watts float64, level int) float64 {
	k, c := b.perKmH(level)
	if k <= 0 {
		return 0
	}
	return c.Rolls + watts/k
}

func (b BikeSetup) validate() string {
	if b.Trainer == "" {
		return ""
	}
	c, ok := trainerCurves[b.Trainer]
	switch {
	case !ok:
		return "trainer: not one the app has a chart for"
	case b.Level < 1 || b.Level > len(c.At60):
		return fmt.Sprintf("level: must be 1 to %d", len(c.At60))
	case b.Known == KnownPower{}:
		return ""
	case b.Known.Level < 1 || b.Known.Level > len(c.At60):
		return fmt.Sprintf("known level: must be 1 to %d", len(c.At60))
	case b.Known.KmH < 15 || b.Known.KmH > 80:
		return "known speed: must be 15 to 80 km/h"
	case b.Known.Watts < 40 || b.Known.Watts > maxWatts:
		return fmt.Sprintf("known watts: must be 40 to %d", maxWatts)
	}
	return ""
}

func isTrainerRide(a Activity) bool {
	return a.Sport == "bike" && (a.SubSport == "indoor_cycling" || a.SubSport == "virtual_ride")
}

// isRoadRide is a ride known to be outdoors. One entered by hand is not known.
func isRoadRide(a Activity) bool {
	return a.Sport == "bike" && a.SubSport != "" && !isTrainerRide(a)
}

// roadWatts is the average power of an outdoor ride, by the same physics as a
// race prediction (PredictBike) run backwards.
func roadWatts(a Activity, riderKg float64) float64 {
	if a.DistanceM <= 0 || a.DurationS <= 0 || riderKg <= 0 {
		return 0
	}
	lo, hi := 1.0, float64(maxWatts)
	for range 40 {
		if mid := (lo + hi) / 2; PredictBike(a.DistanceM, a.ElevGainM, mid, riderKg) > float64(a.DurationS) {
			lo = mid
		} else {
			hi = mid
		}
	}
	return lo / (1 - driveLoss)
}

// ridePower is a ride's average power from the best source there is, or nil.
func ridePower(a Activity, b BikeSetup, e RideEdit, riderKg float64) *RidePower {
	if a.Sport != "bike" {
		return nil
	}
	level := b.levelFor(a, e)
	p := &RidePower{}
	switch {
	case e.Watts > 0:
		p.Watts, p.Source, p.Note = e.Watts, "you", "Entered by you."
	case a.AvgPower > 0:
		p.Watts, p.Source, p.Note = a.AvgPower, "meter", "Recorded on the ride."
	case isTrainerRide(a):
		w := 0.0
		if a.DurationS > 0 {
			w = b.watts(a.DistanceM/float64(a.DurationS)*3.6, level)
		}
		if w <= 0 || w > maxWatts {
			return nil
		}
		p.Watts, p.Source = int(math.Round(w)), "trainer"
		p.Note = fmt.Sprintf("Worked out from your speed at level %d.", level)
	case isRoadRide(a):
		w := roadWatts(a, riderKg)
		if w < 20 || w > maxWatts*0.9 {
			return nil
		}
		p.Watts, p.Source = int(math.Round(w/5)*5), "outdoor"
		p.Note = "Rough: from your speed, climbing and weight. Wind, drafting and stops aren't counted."
	default:
		return nil
	}
	if isTrainerRide(a) {
		p.Level = level
	}
	return p
}

// withPower gives rides their power. It copies: the estimate is worked out each
// time, so a corrected setup corrects every ride, and is never stored as if
// it had been measured.
func (a *API) withPower(uid int, acts []Activity) []Activity {
	setup, edits, kg := a.S.BikeSetup(uid), a.S.RideEdits(uid), a.S.Refs(uid).WeightKg
	out := make([]Activity, len(acts))
	for i, x := range acts {
		x.Power = ridePower(x, setup, edits[x.ID], kg)
		out[i] = x
	}
	return out
}

// lapsWithPower fills in the watts of a trainer ride's laps from their speed.
func lapsWithPower(laps []Lap, a Activity, b BikeSetup, e RideEdit) []Lap {
	if !isTrainerRide(a) {
		return laps
	}
	level := b.levelFor(a, e)
	out := make([]Lap, len(laps))
	for i, l := range laps {
		if l.AvgPower == 0 && l.DurationS > 0 {
			l.AvgPower = int(math.Round(b.watts(l.DistanceM/l.DurationS*3.6, level)))
			l.Estimated = l.AvgPower > 0
		}
		out[i] = l
	}
	return out
}

// testedPoint finds a point on the curve in the last 20-minute FTP test: its
// watts, and the speed of the fastest 20 minutes of laps in a trainer ride that
// day.
func testedPoint(tests []TestResult, acts []Activity, level func(Activity) int, laps func(id int) []Lap) *KnownPower {
	t, ok := latestTest(tests, TestFTP20)
	if !ok || t.Inputs["avg_power_w"] <= 0 {
		return nil
	}
	best, at := 0.0, 0
	for _, a := range acts {
		if !isTrainerRide(a) || LocalDate(a.StartTime) != t.Date {
			continue
		}
		ls := laps(a.ID)
		for i := range ls {
			s, m := 0.0, 0.0
			for _, l := range ls[i:] {
				s, m = s+l.DurationS, m+l.DistanceM
				if math.Abs(s-1200) <= 30 {
					if v := m / s * 3.6; v > best {
						best, at = v, level(a)
					}
				}
			}
		}
	}
	if best <= 0 {
		return nil
	}
	return &KnownPower{Level: at, KmH: math.Round(best*10) / 10, Watts: t.Inputs["avg_power_w"]}
}

// bikeSetup serves the athlete's trainer, with the point their last FTP test
// gives, and saves it.
func (a *API) bikeSetup(w http.ResponseWriter, r *http.Request) {
	uid := userID(r)
	if r.Method == http.MethodPut {
		var b BikeSetup
		if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "could not read the setup: " + err.Error()})
			return
		}
		if msg := b.validate(); msg != "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": msg})
			return
		}
		was, err := a.S.ReadBikeSetup(uid)
		if err != nil {
			readFailed(w, uid, err)
			return
		}
		b.Levels = b.since(was, a.S.Now().Format("2006-01-02"))
		if err := a.S.SaveBikeSetup(uid, b); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "The setup could not be saved"})
			return
		}
	}
	b, err := a.S.ReadBikeSetup(uid) // the form saves the whole of it
	if err != nil {
		readFailed(w, uid, err)
		return
	}
	edits := a.S.RideEdits(uid)
	level := func(x Activity) int {
		if l := b.levelFor(x, edits[x.ID]); l > 0 {
			return l
		}
		return 2 // where Tacx says to leave the lever; the form lets it be changed
	}
	trainers := []map[string]any{}
	for _, k := range sortedTrainers() {
		trainers = append(trainers, map[string]any{"key": k, "name": trainerCurves[k].Name, "levels": len(trainerCurves[k].At60)})
	}
	out := map[string]any{"setup": b, "trainers": trainers,
		"tested": testedPoint(a.testsLive(uid), a.activitiesLive(uid), level, func(id int) []Lap {
			ls, _ := a.S.Laps(uid, id)
			return ls
		})}
	if b.Trainer != "" {
		var table []string
		for _, kmh := range []float64{20, 25, 30, 35, 40} {
			table = append(table, fmt.Sprintf("%s: %.0f W", speedText(kmh, a.userByID(uid).Units), b.watts(kmh, b.Level)))
		}
		out["table"] = table
	}
	writeJSON(w, http.StatusOK, out)
}

func sortedTrainers() []string {
	m := map[string]float64{}
	for k := range trainerCurves {
		m[k] = 1
	}
	return sortedKeys(m)
}

func speedText(kmh float64, units string) string {
	if units == "metric" {
		return fmt.Sprintf("%.1f km/h", kmh)
	}
	return fmt.Sprintf("%.1f mph", kmh*1000/metresPerMile)
}

// setRidePower serves PUT /api/activities/{id}/power {"level", "watts"}. Zero
// for either goes back to what the app works out.
func (a *API) setRidePower(w http.ResponseWriter, r *http.Request) {
	uid := userID(r)
	id, _ := strconv.Atoi(r.PathValue("id"))
	var e RideEdit
	if err := json.NewDecoder(r.Body).Decode(&e); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "could not read the change: " + err.Error()})
		return
	}
	ride, err := a.activityByID(uid, id)
	if err != nil {
		activitiesFailed(w, uid, err)
		return
	}
	if ride != nil && ride.Sport != "bike" {
		ride = nil
	}
	levels := 10
	if c, ok := trainerCurves[a.S.BikeSetup(uid).Trainer]; ok {
		levels = len(c.At60)
	}
	switch {
	case ride == nil:
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "id: no such ride"})
	case e.Level < 0 || e.Level > levels:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": fmt.Sprintf("level: must be 1 to %d", levels)})
	case e.Watts < 0 || e.Watts > maxWatts:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": fmt.Sprintf("watts: must be up to %d", maxWatts)})
	default:
		if err := a.S.SaveRideEdit(uid, id, e); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "The change could not be saved"})
			return
		}
		writeJSON(w, http.StatusOK, a.withPower(uid, []Activity{*ride})[0])
	}
}

// guideLine is one of a session's watt targets, in something the athlete can
// see while riding.
type guideLine struct {
	Watts   string `json:"watts"`
	Trainer string `json:"trainer,omitempty"`
	Road    string `json:"road,omitempty"`
}

// rideGuide turns the watts in a session's text into a speed on the trainer,
// and outdoors into a heart rate, or an effort where the heart is too slow.
func rideGuide(description string, b BikeSetup, ftp, thresholdHR float64, units string) []guideLine {
	out := []guideLine{}
	seen := map[string]bool{}
	for _, m := range wattsRe.FindAllStringSubmatch(description, -1) {
		if seen[m[0]] {
			continue
		}
		seen[m[0]] = true
		lo, _ := strconv.ParseFloat(m[1], 64)
		hi, _ := strconv.ParseFloat(m[2], 64)
		g := guideLine{Watts: m[0]}
		if from, to := b.speed(lo, b.Level), b.speed(hi, b.Level); from > 0 {
			text := strings.Fields(speedText(from, units))[0] + "–" + speedText(to, units)
			g.Trainer = fmt.Sprintf("%s at level %d", text, b.Level)
		}
		if ftp > 0 {
			hr := func(from, to float64, effort string) string {
				if thresholdHR <= 0 {
					return "effort " + effort
				}
				return fmt.Sprintf("%.0f–%.0f bpm, effort %s", thresholdHR*from, thresholdHR*to, effort)
			}
			switch top := hi / ftp; {
			case top <= 0.80:
				g.Road = hr(0.69, 0.83, "3 to 4 of 10")
			case top <= 0.93:
				g.Road = hr(0.84, 0.94, "5 to 6 of 10")
			case top <= 1.08:
				g.Road = hr(0.95, 1.05, "7 to 8 of 10")
			default:
				g.Road = "effort 9 of 10; your heart rate lags behind efforts this short"
			}
		}
		out = append(out, g)
	}
	return out
}

// sessionRideGuide serves GET /api/sessions/{id}/ride-guide.
func (a *API) sessionRideGuide(w http.ResponseWriter, r *http.Request) {
	uid := userID(r)
	id, _ := strconv.Atoi(r.PathValue("id"))
	for _, s := range a.S.Sessions(uid) {
		if s.ID != id || s.Sport != "bike" {
			continue
		}
		hr := 0.0
		if t, ok := latestTest(a.testsLive(uid), TestFTP20); ok {
			hr = t.Derived["threshold_hr"]
		}
		lines := rideGuide(s.Description, a.S.BikeSetup(uid), a.S.Refs(uid).FTPWatts, hr, a.userByID(uid).Units)
		for i := range lines {
			if v, ok := VenueByID(s.Venue); ok && v.Indoor {
				lines[i].Road = ""
			} else if ok {
				lines[i].Trainer = ""
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"lines": lines})
		return
	}
	writeJSON(w, http.StatusNotFound, map[string]string{"error": "id: no such ride"})
}
