package internal

// Energy burned against energy eaten: what a day burns, the targets that follow
// from it, and the diary's weeks and months.
//
// Garmin measures what a day burned, but only once it is over. So:
//
//   - A finished day the watch was worn on burned what Garmin says.
//   - Today burns what days usually do apart from training, as Garmin measured
//     the last two weeks, plus today's training. If the watch has already
//     counted more than that leads to, it is raised, so the target goes up on an
//     active day and never down while someone is eating to it.
//   - Without enough of Garmin's days, the formula in nutrition/targets.go.

import (
	"math"
	"net/http"
	"slices"
	"sort"
	"time"

	"workout-tracker/internal/nutrition"
)

const (
	usualSpan  = 14 // to learn from
	usualLeast = 4
	// A day Garmin gave less resting energy than this part of what the body
	// uses was not synced to its end.
	wholeDayPart = 0.85
)

// How a day's burned energy is known.
const (
	burnedGarmin   = "garmin"   // measured, and the day is over
	burnedSoFar    = "so_far"   // today, more active than usual
	burnedUsual    = "usual"    // what Garmin usually measures, and the training
	burnedEstimate = "estimate" // the formula
)

type loggedWork struct {
	nutrition.Work
	planned bool // not done yet
}

// energyLog is what someone's days burned and trained, read once for however
// many days are asked for.
type energyLog struct {
	today   string
	metrics map[string]DailyMetric
	weighed []DailyMetric // days with a weight, oldest first
	work    map[string][]loggedWork
}

func (a *API) energyLog(uid int) *energyLog {
	l := &energyLog{today: a.S.Now().Format("2006-01-02"), metrics: map[string]DailyMetric{}, work: map[string][]loggedWork{}}
	for _, m := range a.S.Metrics(uid) {
		l.metrics[m.Date] = m
		if m.WeightKg > 0 {
			l.weighed = append(l.weighed, m)
		}
	}
	sort.SliceStable(l.weighed, func(i, j int) bool { return l.weighed[i].Date < l.weighed[j].Date })
	// What was done, and what is still planned. A session with its recording
	// counts once, by the recording.
	done := map[int]bool{}
	for _, x := range a.S.Activities(uid) {
		if x.Archived {
			continue
		}
		if x.PlannedSessionID != nil {
			done[*x.PlannedSessionID] = true
		}
		date := LocalDate(x.StartTime)
		l.work[date] = append(l.work[date], loggedWork{Work: nutrition.Work{Sport: x.Sport, Intensity: x.Intensity, Minutes: float64(x.DurationS) / 60}})
	}
	for _, s := range a.S.Sessions(uid) {
		if s.Archived || s.LinkedActivity != nil || done[s.ID] || s.Status == "missed" ||
			s.Date < l.today && s.Status == "planned" { // nothing says it happened
			continue
		}
		l.work[s.Date] = append(l.work[s.Date], loggedWork{
			Work: nutrition.Work{Sport: s.Sport, Intensity: s.Intensity, Minutes: float64(s.DurationMin)}, planned: s.Status == "planned"})
	}
	return l
}

func (l *energyLog) training(date string, kg float64, plannedOnly bool) float64 {
	var work []nutrition.Work
	for _, w := range l.work[date] {
		if w.planned || !plannedOnly {
			work = append(work, w.Work)
		}
	}
	return nutrition.TrainingKcal(kg, work)
}

// measured is what Garmin says a finished day burned, or 0 if it does not say:
// no watch that day, or not synced to the day's end.
func (l *energyLog) measured(date string, resting float64) float64 {
	m := l.metrics[date]
	if date >= l.today || m.ActiveKcal <= 0 || m.TotalKcal-m.ActiveKcal < wholeDayPart*resting {
		return 0
	}
	return m.TotalKcal
}

// usual is the middle one of what the two weeks before a day burned apart from
// training, 0 with too few to say. The middle one, so a day of moving house
// does not count for the days after it.
func (l *energyLog) usual(date string, b nutrition.Body) float64 {
	day, err := time.Parse("2006-01-02", date)
	if err != nil {
		return 0
	}
	if now, err := time.Parse("2006-01-02", l.today); err == nil && day.After(now) {
		day = now // a day ahead is planned with what is known today
	}
	var all []float64
	for back := 1; back <= usualSpan; back++ {
		d := day.AddDate(0, 0, -back).Format("2006-01-02")
		if total := l.measured(d, b.Resting()); total > 0 {
			all = append(all, max(total-l.training(d, b.WeightKg, false), b.Resting()))
		}
	}
	if len(all) < usualLeast {
		return 0
	}
	slices.Sort(all)
	return (all[(len(all)-1)/2] + all[len(all)/2]) / 2
}

// target is a day's targets for someone, with their own figures over them.
func (l *energyLog) target(p NutritionProfile, date string) NutritionTarget {
	day, _ := time.Parse("2006-01-02", date)
	born, _ := time.Parse("2006-01-02", p.BirthDay)
	b := nutrition.Body{Sex: p.Sex, Age: ageOn(born, day), HeightCm: p.HeightCm, WeightKg: p.WeightKg, Daily: p.Daily, WeeklyKg: p.WeeklyKg}
	// The scale's last reading up to that day.
	for _, m := range l.weighed {
		if m.Date <= date {
			b.WeightKg = m.WeightKg
		}
	}
	from := burnedEstimate
	if b.BurnedKcal = l.measured(date, b.Resting()); b.BurnedKcal > 0 {
		from = burnedGarmin
	} else if b.UsualKcal = l.usual(date, b); b.UsualKcal > 0 {
		from = burnedUsual
	}
	var work []nutrition.Work
	for _, w := range l.work[date] {
		work = append(work, w.Work)
	}
	d := nutrition.Targets(b, work)
	if m := l.metrics[date]; date == l.today && m.ActiveKcal > 0 {
		// At least a whole day's rest, what was active so far, and what is
		// still planned.
		if least := b.Resting() + m.ActiveKcal + l.training(date, b.WeightKg, true); least > d.Living+d.Training+5 {
			b.BurnedKcal, from = least, burnedSoFar
			d = nutrition.Targets(b, work)
		}
	}
	t := NutritionTarget{Day: d, WeightKg: b.WeightKg, Burned: d.Living + d.Training, BurnedFrom: from, Own: []string{},
		References: nutrition.References(p.Sex, b.Age)}
	if from == burnedGarmin {
		t.Burned = math.Round(b.BurnedKcal) // as Garmin shows it
	}
	for k, v := range p.Own {
		t.Own = append(t.Own, k)
		switch k {
		case "energy":
			t.Energy = v
		case "protein":
			t.Protein = v
		case "carbs":
			t.Carbs = v
		case "fat":
			t.Fat = v
		default:
			ref := t.References[k]
			ref.Need = v
			t.References[k] = ref
		}
	}
	sort.Strings(t.Own)
	// Carbohydrate takes up what the athlete's own figures leave, so the parts
	// still add up to the energy.
	if _, set := p.Own["carbs"]; !set && slices.ContainsFunc(t.Own, func(k string) bool { return k == "energy" || k == "protein" || k == "fat" }) {
		t.Carbs = math.Round(max(0, t.Energy-4*t.Protein-9*t.Fat) / 4)
	}
	return t
}

// --- weeks and months -----------------------------------------------------------

// Against is an amount beside what it is held against. Without that, Goal and
// Diff are nil.
type Against struct {
	Eaten float64  `json:"eaten"`
	Goal  *float64 `json:"goal"`
	Diff  *float64 `json:"diff"` // above it, or below when negative
}

func against(eaten float64, goal float64) Against {
	x := Against{Eaten: math.Round(eaten)}
	if goal > 0 {
		g := math.Round(goal)
		d := x.Eaten - g
		x.Goal, x.Diff = &g, &d
	}
	return x
}

// MacroAgainst is in grams, and in kcal so that one scale fits it and the energy.
type MacroAgainst struct {
	Key  string  `json:"key"`
	G    Against `json:"g"`
	Kcal Against `json:"kcal"`
}

// IntakeDay is a day of the chart, or the average of its days.
type IntakeDay struct {
	Date string `json:"date,omitempty"`
	// Logged: some food is. Without any, nothing here says what was eaten.
	Logged bool `json:"logged"`
	// Open is today: more may be eaten yet, so it stays out of the average.
	Open bool `json:"open,omitempty"`
	// AtLeast: some food has no figure for its energy.
	AtLeast    bool           `json:"at_least,omitempty"`
	Energy     Against        `json:"energy"` // beside the day's target
	Burned     Against        `json:"burned"` // the same energy beside what was burned
	BurnedFrom string         `json:"burned_from,omitempty"`
	Macros     []MacroAgainst `json:"macros"`
}

var macroKcal = []struct {
	key  string
	kcal float64
}{{"protein", 4}, {"carbs", 4}, {"fat", 9}}

func intakeDay(facts nutrition.Facts, t *NutritionTarget) IntakeDay {
	var goal NutritionTarget
	if t != nil {
		goal = *t
	}
	d := IntakeDay{Energy: against(facts["energy"], goal.Energy), Burned: against(facts["energy"], goal.Burned), BurnedFrom: goal.BurnedFrom}
	for i, g := range []float64{goal.Protein, goal.Carbs, goal.Fat} {
		m := macroKcal[i]
		d.Macros = append(d.Macros, MacroAgainst{m.key, against(facts[m.key], g), against(facts[m.key]*m.kcal, g*m.kcal)})
	}
	return d
}

// diaryTrend is the last 7 or 30 days up to a date, and their average.
func (a *API) diaryTrend(w http.ResponseWriter, r *http.Request) {
	if !a.nutritionReady(w) {
		return
	}
	uid := userID(r)
	last, err := time.Parse("2006-01-02", r.URL.Query().Get("date"))
	if err != nil {
		nutritionRefused(w, "date: must be YYYY-MM-DD")
		return
	}
	days := map[string]int{"7": 7, "30": 30}[r.URL.Query().Get("days")]
	if days == 0 {
		nutritionRefused(w, "days: must be 7 or 30")
		return
	}
	first := last.AddDate(0, 0, 1-days)
	entries, err := a.Nutrition.DiaryEntries(uid, first.Format("2006-01-02"), last.Format("2006-01-02"))
	if err != nil {
		nutritionFailed(w, err)
		return
	}
	p, err := a.Nutrition.NutritionProfile(uid)
	if err != nil {
		nutritionFailed(w, err)
		return
	}
	byDay := map[string][]nutrition.Part{}
	for _, e := range entries {
		if !e.Skipped {
			byDay[e.Date] = append(byDay[e.Date], e.part())
		}
	}
	l := a.energyLog(uid)
	out, counted := []IntakeDay{}, 0
	sum, goals := nutrition.Facts{}, NutritionTarget{}
	for i := range days {
		date := first.AddDate(0, 0, i).Format("2006-01-02")
		var t *NutritionTarget
		if p != nil {
			x := l.target(*p, date)
			t = &x
		}
		total := nutrition.Sum(byDay[date])
		d := intakeDay(total.Facts, t)
		d.Date, d.Logged, d.Open, d.AtLeast = date, len(byDay[date]) > 0, date >= l.today, total.Unknown["energy"] > 0
		out = append(out, d)
		if !d.Logged || d.Open {
			continue
		}
		counted++
		sum["energy"] += total.Facts["energy"]
		for _, m := range macroKcal {
			sum[m.key] += total.Facts[m.key]
		}
		if t != nil {
			goals.Energy += t.Energy
			goals.Burned += t.Burned
			goals.Protein += t.Protein
			goals.Carbs += t.Carbs
			goals.Fat += t.Fat
		}
	}
	answer := map[string]any{"from": out[0].Date, "to": out[len(out)-1].Date, "days": out, "counted": counted, "set_up": p != nil}
	if counted > 0 {
		n := float64(counted)
		for k := range sum {
			sum[k] /= n
		}
		for _, v := range []*float64{&goals.Energy, &goals.Burned, &goals.Protein, &goals.Carbs, &goals.Fat} {
			*v /= n
		}
		average := intakeDay(sum, &goals)
		average.Logged = true
		answer["average"] = average
	}
	writeJSON(w, http.StatusOK, answer)
}
