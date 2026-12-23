package internal

import (
	"math"
	"sort"
	"time"
)

// Scoring turns a session into fatigue cost vectors and fitness contribution.
//
// Every constant here is an opinion with a rationale, not a fact. They live in
// one place so they stay inspectable and tunable — see the transfer
// matrix in docs/training-model.md §2.

// intensityFactor scales aerobic load. Roughly the square of relative
// intensity, which is what makes threshold work cost disproportionately more
// than Zone 2 for the same duration.
var intensityFactor = map[string]float64{
	"easy":     0.55,
	"moderate": 0.75,
	"hard":     1.15,
	"max":      1.45,
}

// sportProfile is the per-minute cost of a sport at moderate intensity,
// before the intensity factor is applied.
type sportProfile struct {
	aerobic   float64
	neuro     float64
	structLow float64
	structUp  float64
	metabolic float64
}

var sportProfiles = map[string]sportProfile{
	// Running carries the highest structural cost per minute of the endurance
	// sports — it is the impact that gets people injured.
	"run":  {aerobic: 1.00, neuro: 0.10, structLow: 0.85, structUp: 0.05, metabolic: 0.35},
	"bike": {aerobic: 0.85, neuro: 0.08, structLow: 0.20, structUp: 0.02, metabolic: 0.30},
	"swim": {aerobic: 0.80, neuro: 0.05, structLow: 0.05, structUp: 0.35, metabolic: 0.30},
	// Rucking: high structural, low metabolic. Pack weight is applied on top.
	"ruck": {aerobic: 0.75, neuro: 0.15, structLow: 0.90, structUp: 0.10, metabolic: 0.15},
	"hike": {aerobic: 0.60, neuro: 0.10, structLow: 0.65, structUp: 0.05, metabolic: 0.10},
	// A walk is on your feet but barely above rest: about a third of a hike's
	// aerobic cost, and less than that on the legs, with no pack and no climb
	// to speak of (a hilly one still earns the elevation factor).
	"walk":     {aerobic: 0.20, neuro: 0.02, structLow: 0.15, structUp: 0.01, metabolic: 0.03},
	"hunt":     {aerobic: 0.70, neuro: 0.18, structLow: 1.00, structUp: 0.15, metabolic: 0.12},
	"strength": {aerobic: 0.25, neuro: 1.00, structLow: 0.55, structUp: 0.55, metabolic: 0.35},
	"other":    {aerobic: 0.60, neuro: 0.20, structLow: 0.35, structUp: 0.20, metabolic: 0.30},
}

// sportWalk is a walk: counted lightly in the load, never as a training
// session. It is not planned, does not stand in for a planned session, and is
// left out of training hours and of how specific the training is.
const sportWalk = "walk"

// packLoadK is the multiplier a loaded carry applies to structural cost.
//
//	load ∝ duration · (1 + k·(pack_kg / bodyweight_kg))
//
// k = 1.8 comes from load-carriage energetics literature. It is a starting
// point, explicitly flagged for tuning against real rucks.
const packLoadK = 1.8

func packFactor(packKg, bodyweightKg float64) float64 {
	if packKg <= 0 || bodyweightKg <= 0 {
		return 1.0
	}
	return 1.0 + packLoadK*(packKg/bodyweightKg)
}

// ScoreVectors computes the fatigue cost of a session.
func ScoreVectors(sport, intensity string, durationMin int, packKg, bodyweightKg, elevGainM float64) Vectors {
	p, ok := sportProfiles[sport]
	if !ok {
		p = sportProfiles["other"]
	}
	inten, ok := intensityFactor[intensity]
	if !ok {
		inten = intensityFactor["moderate"]
	}
	d := float64(durationMin)

	// Elevation adds structural cost — descending especially, via eccentric
	// loading. Approximated from gain since descent usually mirrors it.
	elevFactor := 1.0 + math.Min(elevGainM/1000.0*0.25, 0.6)
	pf := packFactor(packKg, bodyweightKg)

	return Vectors{
		AerobicLoad:     d * p.aerobic * inten,
		Neuromuscular:   d * p.neuro * inten,
		StructuralLower: d * p.structLow * inten * pf * elevFactor,
		StructuralUpper: d * p.structUp * inten * pf,
		MetabolicStrain: d * p.metabolic * inten,
	}
}

// transferMatrix maps a session's character onto discipline fitness.
//
// The principle: central adaptations (cardiac output, plasma volume,
// mitochondrial density) transfer broadly between modalities; peripheral ones
// (gait economy, technique, position-specific tendon stiffness) barely
// transfer at all. See docs/training-model.md §2.
//
// In production this is a database table. Here it is a map so the demo runs
// with no database.
var transferMatrix = map[string]map[string]float64{
	"run":      {"run": 1.00, "bike": 0.55, "swim": 0.15, "ruck": 0.65, "strength": 0.05},
	"bike":     {"run": 0.45, "bike": 1.00, "swim": 0.20, "ruck": 0.35, "strength": 0.05},
	"swim":     {"run": 0.10, "bike": 0.15, "swim": 1.00, "ruck": 0.05, "strength": 0.05},
	"ruck":     {"run": 0.60, "bike": 0.40, "swim": 0.10, "ruck": 1.00, "strength": 0.20},
	"hike":     {"run": 0.40, "bike": 0.30, "swim": 0.05, "ruck": 0.75, "strength": 0.10},
	"walk":     {"run": 0.20, "bike": 0.15, "swim": 0.05, "ruck": 0.40, "strength": 0.05},
	"hunt":     {"run": 0.45, "bike": 0.35, "swim": 0.05, "ruck": 0.95, "strength": 0.15},
	"strength": {"run": 0.20, "bike": 0.25, "swim": 0.05, "ruck": 0.45, "strength": 1.00},
	"other":    {"run": 0.30, "bike": 0.30, "swim": 0.10, "ruck": 0.30, "strength": 0.15},
}

// ScoreContrib computes what a session builds, as opposed to what it costs.
func ScoreContrib(sport string, v Vectors) map[string]float64 {
	row, ok := transferMatrix[sport]
	if !ok {
		row = transferMatrix["other"]
	}
	// Fitness contribution is driven by aerobic load for endurance work and
	// by neuromuscular load for strength, so a heavy lifting session still
	// registers as building something.
	base := v.AerobicLoad + 0.6*v.Neuromuscular
	out := make(map[string]float64, len(Disciplines))
	for _, d := range Disciplines {
		out[d] = base * row[d]
	}
	return out
}

// decayDays is how fast each discipline's fitness fades without stimulus.
// Swim technique goes first, aerobic base is slower, max strength slowest.
var decayDays = map[string]float64{
	"swim": 14, "run": 42, "bike": 42, "ruck": 35, "strength": 56,
}

const (
	ctlDays = 42.0
	atlDays = 7.0
)

// ewmaAlpha converts a time constant in days to an EWMA smoothing factor.
func ewmaAlpha(days float64) float64 { return 1 - math.Exp(-1/days) }

// ComputeLoadSeries walks activities day by day and produces CTL/ATL/TSB/ACWR
// per vector. Recomputed from scratch rather than incrementally: it is cheap,
// and it means a corrected activity always yields correct history.
func ComputeLoadSeries(acts []Activity, from, to time.Time) []LoadPoint {
	daily := map[string]Vectors{}
	for _, a := range acts {
		k := LocalDate(a.StartTime)
		daily[k] = daily[k].Add(a.Vectors)
	}

	vectorNames := []string{"aerobic_load", "neuromuscular", "structural_lower", "structural_upper", "metabolic_strain"}
	get := func(v Vectors, name string) float64 {
		switch name {
		case "aerobic_load":
			return v.AerobicLoad
		case "neuromuscular":
			return v.Neuromuscular
		case "structural_lower":
			return v.StructuralLower
		case "structural_upper":
			return v.StructuralUpper
		default:
			return v.MetabolicStrain
		}
	}

	ctl := map[string]float64{}
	atl := map[string]float64{}
	// Rolling 28-day window per vector, for the chronic half of ACWR.
	hist := map[string][]float64{}

	aCTL, aATL := ewmaAlpha(ctlDays), ewmaAlpha(atlDays)
	var out []LoadPoint

	for d := from; !d.After(to); d = d.AddDate(0, 0, 1) {
		key := d.Format("2006-01-02")
		today := daily[key]
		for _, vn := range vectorNames {
			x := get(today, vn)
			ctl[vn] = ctl[vn] + aCTL*(x-ctl[vn])
			atl[vn] = atl[vn] + aATL*(x-atl[vn])

			hist[vn] = append(hist[vn], x)
			if len(hist[vn]) > 28 {
				hist[vn] = hist[vn][1:]
			}

			acwr := 0.0
			if len(hist[vn]) >= 14 {
				var acute, chronic float64
				n := len(hist[vn])
				for i, v := range hist[vn] {
					chronic += v
					if i >= n-7 {
						acute += v
					}
				}
				chronicAvg := chronic / float64(n)
				acuteAvg := acute / 7.0
				if chronicAvg > 0.1 {
					acwr = acuteAvg / chronicAvg
				}
			}
			out = append(out, LoadPoint{
				Date: key, Vector: vn,
				CTL: round1(ctl[vn]), ATL: round1(atl[vn]),
				TSB: round1(ctl[vn] - atl[vn]), ACWR: round2(acwr),
			})
		}
	}
	return out
}

// ComputeDisciplineFitness accumulates transfer-weighted contributions and
// decays them at per-discipline rates.
func ComputeDisciplineFitness(acts []Activity, from, to time.Time) []DisciplineFitness {
	daily := map[string]map[string]float64{}
	for _, a := range acts {
		k := LocalDate(a.StartTime)
		if daily[k] == nil {
			daily[k] = map[string]float64{}
		}
		for d, v := range a.Contrib {
			daily[k][d] += v
		}
	}

	fit := map[string]float64{}
	var out []DisciplineFitness
	for d := from; !d.After(to); d = d.AddDate(0, 0, 1) {
		key := d.Format("2006-01-02")
		for _, disc := range Disciplines {
			a := ewmaAlpha(decayDays[disc])
			x := 0.0
			if daily[key] != nil {
				x = daily[key][disc]
			}
			fit[disc] = fit[disc] + a*(x-fit[disc])
			out = append(out, DisciplineFitness{
				Date: key, Discipline: disc, Fitness: round1(fit[disc]),
			})
		}
	}
	return out
}

// LatestLoad returns the most recent load point per vector, keyed by vector.
func LatestLoad(points []LoadPoint) map[string]LoadPoint {
	out := map[string]LoadPoint{}
	for _, p := range points {
		if cur, ok := out[p.Vector]; !ok || p.Date > cur.Date {
			out[p.Vector] = p
		}
	}
	return out
}

// LatestFitness returns the most recent fitness value per discipline.
func LatestFitness(points []DisciplineFitness) map[string]float64 {
	type dated struct {
		date string
		val  float64
	}
	tmp := map[string]dated{}
	for _, p := range points {
		if cur, ok := tmp[p.Discipline]; !ok || p.Date > cur.date {
			tmp[p.Discipline] = dated{p.Date, p.Fitness}
		}
	}
	out := map[string]float64{}
	for k, v := range tmp {
		out[k] = v.val
	}
	return out
}

// LinkScore scores how well an activity matches a planned session.
// See docs/training-model.md §4 — weights are 0.40 sport, 0.25 time,
// 0.20 volume, 0.15 load. Volume is distance for a session prescribed by
// distance (see DistanceTargeted) and duration otherwise.
func LinkScore(a Activity, p PlannedSession) float64 {
	sportScore := 0.0
	if a.Sport == p.Sport {
		sportScore = 1.0
	} else if t, ok := transferMatrix[a.Sport]; ok {
		// A ruck substituted for a run still partially matches.
		sportScore = t[p.Sport] * 0.8
	}

	timeScore := linkTimeScore(a, p)

	volScore := 0.0
	if distanceComparable(a, p) {
		volScore = math.Min(a.DistanceM, p.DistanceM) / math.Max(a.DistanceM, p.DistanceM)
	} else {
		actMin := float64(a.DurationS) / 60.0
		planMin := float64(p.DurationMin)
		if actMin > 0 && planMin > 0 {
			volScore = math.Min(actMin, planMin) / math.Max(actMin, planMin)
		}
	}

	loadScore := 0.0
	if p.Vectors.AerobicLoad > 0 && a.Vectors.AerobicLoad > 0 {
		loadScore = math.Min(a.Vectors.AerobicLoad, p.Vectors.AerobicLoad) /
			math.Max(a.Vectors.AerobicLoad, p.Vectors.AerobicLoad)
	}

	return 0.40*sportScore + 0.25*timeScore + 0.20*volScore + 0.15*loadScore
}

// linkTimeScore is how well an activity's timing fits a planned session.
//
// The day matters far more than the hour. A run planned for 08:00 and done
// at 15:00 the same day is that run — athletes move sessions around their
// day constantly — but a pure σ=3h gaussian scored it as near zero on time,
// which left a same-day, same-sport, same-length match just under the
// auto-link threshold. Every such session then aged into "missed", and a
// month of 0% compliance drove the weekly revision to cut the block to
// almost nothing for an athlete who was training throughout.
//
// So the day sets the floor and the hour refines within it. The planned time
// is wall-clock in the athlete's zone and must be read that way: parsed as
// UTC it sat six hours away from every Denver activity before anything else
// was compared.
func linkTimeScore(a Activity, p PlannedSession) float64 {
	pd, err := time.ParseInLocation("2006-01-02", p.Date, time.Local)
	if err != nil {
		return 0.5
	}
	ad, err := time.ParseInLocation("2006-01-02", LocalDate(a.StartTime), time.Local)
	if err != nil {
		return 0.5
	}
	days := math.Abs(math.Round(ad.Sub(pd).Hours() / 24))

	hourFit := 0.5
	if plannedStart, err := time.ParseInLocation("2006-01-02 15:04",
		p.Date+" "+p.StartTime, time.Local); err == nil {
		diffH := math.Abs(a.StartTime.Sub(plannedStart).Hours())
		hourFit = math.Exp(-(diffH * diffH) / (2 * 3 * 3)) // gaussian, σ=3h
	}

	switch {
	case days == 0:
		return 0.6 + 0.4*hourFit
	case days == 1:
		// A session shifted a day is routine; still clearly behind same-day.
		return 0.35
	case days == 2:
		return 0.1
	}
	return 0
}

// WeekBounds returns the Monday-start week containing t.
func WeekBounds(t time.Time) (time.Time, time.Time) {
	// Sunday opens the week, Saturday closes it.
	//
	// time.Weekday already numbers Sunday as 0, so the offset is the weekday
	// itself. Every week boundary in the app comes through here — training
	// weeks, block weeks, compliance, availability summaries — so this is the
	// only place the convention is decided.
	start := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location()).
		AddDate(0, 0, -int(t.Weekday()))
	return start, start.AddDate(0, 0, 6)
}

func round1(f float64) float64 { return math.Round(f*10) / 10 }
func round2(f float64) float64 { return math.Round(f*100) / 100 }

// round4 is for money. Per-call costs are fractions of a cent, and rounding
// them to two places before summing loses the total.
func round4(f float64) float64 { return math.Round(f*10000) / 10000 }

// SortActivities orders newest first, which is how every list view wants them.
func SortActivities(a []Activity) {
	sort.Slice(a, func(i, j int) bool { return a[i].StartTime.After(a[j].StartTime) })
}

// LocalDate is the calendar day an activity happened on, for the athlete.
//
// time.Format uses whatever zone the value carries, and rows read back from
// Postgres arrive in UTC. A 19:41 session in Denver is stored as 01:41 UTC the
// next day, so formatting it directly reported the wrong date — an evening
// workout appeared on tomorrow's calendar, and landed in the wrong training
// week whenever it fell on a Saturday.
//
// Every place that turns an activity's timestamp into a day must go through
// here. The zone is the process's local zone, which the deployment sets to the
// athlete's (TZ=America/Denver).
func LocalDate(t time.Time) string {
	return t.In(time.Local).Format("2006-01-02")
}
