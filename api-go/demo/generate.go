package demo

import (
	"fmt"
	"math"
	"math/rand"
	"sort"
	"strings"
	"time"

	"workout-tracker/internal"
	"workout-tracker/internal/nutrition"
)

// Demo data generator.
//
// Produces three years of plausible training history for two users so the UI,
// the load model, and the solver can be exercised without Garmin. The point is
// realism in *shape* — seasonal periodization, a hunt block, shift-work gaps —
// not realism in any particular number.

type Store struct {
	Users          []internal.User
	Activities     map[int][]internal.Activity
	Metrics        map[int][]internal.DailyMetric
	Plans          map[int][]internal.Plan
	Sessions       map[int][]internal.PlannedSession
	Shifts         map[int]map[string]internal.Shift
	Blocks         map[int][]internal.CalendarBlock
	Events         map[int][]internal.Event
	Goals          map[int][]internal.Goal
	Assessments    map[int][]internal.ReadinessAssessment
	Tests          map[int][]internal.TestResult
	Customs        map[int][]internal.CustomProtocol
	Pinned         map[int][]string
	ArchivedTests  map[int][]string
	Preferences    map[int]internal.PlanPreferences
	TrainingBlocks map[int][]internal.TrainingBlock
	Targets        map[int][]internal.Target
	Refs           map[int]internal.AthleteRefs

	nextID int
	// live names users whose data comes from Garmin rather than the generator.
	live map[int]bool
}

func (s *Store) isLive(uid int) bool { return s.live[uid] }

func (s *Store) id() int { s.nextID++; return s.nextID }

// Phase describes what a stretch of the calendar is training for. The
// generator uses it to decide session mix and volume.
type phase struct {
	name       string
	start, end time.Time
	weeklyHrs  float64
	mix        map[string]float64 // sport -> share of sessions
}

// Generate builds the demo dataset.
//
// liveUsers names accounts whose data comes from Garmin rather than from here.
// Those users get an account, athlete references, and an empty slate —
// generated history alongside real history would make it impossible to tell
// which numbers are real, which defeats the point of syncing.
func Generate(now time.Time, liveUsers map[int]bool) *Store {
	rng := rand.New(rand.NewSource(20260905))

	s := &Store{
		Activities:     map[int][]internal.Activity{},
		Metrics:        map[int][]internal.DailyMetric{},
		Plans:          map[int][]internal.Plan{},
		Sessions:       map[int][]internal.PlannedSession{},
		Shifts:         map[int]map[string]internal.Shift{},
		Blocks:         map[int][]internal.CalendarBlock{},
		Events:         map[int][]internal.Event{},
		Goals:          map[int][]internal.Goal{},
		Assessments:    map[int][]internal.ReadinessAssessment{},
		Tests:          map[int][]internal.TestResult{},
		Customs:        map[int][]internal.CustomProtocol{},
		Pinned:         map[int][]string{},
		ArchivedTests:  map[int][]string{},
		Preferences:    map[int]internal.PlanPreferences{},
		TrainingBlocks: map[int][]internal.TrainingBlock{},
		Targets:        map[int][]internal.Target{},
		Refs:           map[int]internal.AthleteRefs{},
	}

	s.Users = []internal.User{
		// A home at about 4,300 ft.
		{ID: 1, Username: "jordan", Name: "Jordan", Email: "jordan@example.com", Role: "admin",
			Timezone: "America/Denver", HomeAltitudeM: 1609, ShiftWorker: false,
			WorkStart: "09:00", WorkEnd: "17:00", Units: "imperial",
			Experience: "experienced", TypicalWeeklyHours: 10},
		{ID: 2, Username: "alex", Name: "Alex", Email: "alex@example.com", Role: "member",
			Timezone: "America/Denver", HomeAltitudeM: 1609, ShiftWorker: true,
			Units: "imperial", Experience: "experienced", TypicalWeeklyHours: 8},
	}

	s.Refs[1] = internal.AthleteRefs{
		RunRefDistanceM: 10000, RunRefTimeS: 2610, // 43:30 10k
		RunExponent: 1.062, FTPWatts: 268, SwimCSSPer100S: 105, WeightKg: 78,
	}
	s.Refs[2] = internal.AthleteRefs{
		RunRefDistanceM: 5000, RunRefTimeS: 1425, // 23:45 5k
		RunExponent: 1.07, FTPWatts: 198, SwimCSSPer100S: 118, WeightKg: 63,
	}

	s.live = liveUsers

	start := now.AddDate(-3, 0, 0)
	for _, u := range s.Users {
		if liveUsers[u.ID] {
			// Leave these empty; Garmin fills them.
			s.Activities[u.ID] = nil
			s.Metrics[u.ID] = nil
			continue
		}
		s.generateHistory(rng, u, start, now)
		s.generateMetrics(rng, u, start, now)
	}
	if !liveUsers[2] {
		s.generateShifts(rng, 2, now.AddDate(0, 0, -60), now.AddDate(0, 0, 45))
	}
	s.generateBlocks(rng, now.AddDate(0, 0, -7), now.AddDate(0, 0, 45))
	s.generateEvents(now)
	s.generatePlans(rng, now)
	s.generateTests(now)
	// Real athletes mostly do roughly what was planned. Generating activities
	// independently of the plan made linking look broken when it was the data
	// that was unrealistic.
	s.realisePastSessions(rng, now)
	s.burnCalories(now)
	s.generateTrainingBlocks(now)

	return s
}

// generateTrainingBlocks gives each athlete a plan toward their first event
// that is far enough off to need one, five weeks in.
func (s *Store) generateTrainingBlocks(now time.Time) {
	for _, u := range s.Users {
		for _, e := range s.Events[u.ID] {
			d, err := time.Parse("2006-01-02", e.Date)
			if weeks := d.Sub(now).Hours() / 24 / 7; err != nil || weeks < 6 {
				continue
			}
			b, err := internal.BuildBlock(u, &e, u.TypicalWeeklyHours*0.7, u.TypicalWeeklyHours*1.3, now.AddDate(0, 0, -35))
			if err != nil {
				continue
			}
			b.ID, b.UserID, b.Status = s.id(), u.ID, "active"
			s.TrainingBlocks[u.ID] = []internal.TrainingBlock{b}
			break
		}
	}
}

// phasesFor lays out a repeating annual structure: winter base, spring tri
// build, a summer race, hunt prep through early autumn, then the hunt itself.
func phasesFor(u internal.User, from, to time.Time) []phase {
	var out []phase
	scale := 1.0
	if u.ID == 2 {
		scale = 0.75 // less volume, and shift work eats into it further
	}

	for y := from.Year(); y <= to.Year(); y++ {
		yr := func(m, d int) time.Time {
			return time.Date(y, time.Month(m), d, 0, 0, 0, 0, from.Location())
		}
		out = append(out,
			phase{"Off-season / base", yr(1, 1), yr(3, 15), 6.5 * scale,
				map[string]float64{"run": 0.3, "bike": 0.2, "swim": 0.15, "strength": 0.25, "ruck": 0.10}},
			phase{"Tri build", yr(3, 16), yr(6, 20), 10.5 * scale,
				map[string]float64{"run": 0.3, "bike": 0.33, "swim": 0.22, "strength": 0.10, "ruck": 0.05}},
			phase{"Race / recovery", yr(6, 21), yr(7, 20), 7.0 * scale,
				map[string]float64{"run": 0.3, "bike": 0.3, "swim": 0.2, "strength": 0.15, "ruck": 0.05}},
			phase{"Hunt prep", yr(7, 21), yr(10, 5), 9.5 * scale,
				map[string]float64{"ruck": 0.35, "run": 0.2, "bike": 0.12, "strength": 0.28, "swim": 0.05}},
			phase{"Hunt / transition", yr(10, 6), yr(11, 15), 6.0 * scale,
				map[string]float64{"ruck": 0.3, "hike": 0.2, "strength": 0.3, "run": 0.2}},
			phase{"Rebuild", yr(11, 16), yr(12, 31), 6.0 * scale,
				map[string]float64{"run": 0.25, "bike": 0.2, "swim": 0.15, "strength": 0.3, "ruck": 0.1}},
		)
	}
	return out
}

func phaseAt(ph []phase, t time.Time) phase {
	for _, p := range ph {
		if !t.Before(p.start) && !t.After(p.end) {
			return p
		}
	}
	return ph[0]
}

var sportNames = map[string][]string{
	"run":      {"Easy run", "Tempo run", "Long run", "Intervals", "Recovery jog", "Hill repeats"},
	"bike":     {"Endurance ride", "Sweet spot", "Long ride", "Threshold intervals", "Recovery spin"},
	"swim":     {"Technique swim", "Endurance swim", "CSS intervals", "Open water"},
	"ruck":     {"Ruck", "Loaded hill ruck", "Long ruck", "Weighted vest walk"},
	"hike":     {"Hike", "Scouting hike", "Ridge hike"},
	"strength": {"Lower body", "Upper body", "Full body", "Posterior chain", "Deadlift focus"},
	"hunt":     {"Elk hunt — day"},
}

func (s *Store) generateHistory(rng *rand.Rand, u internal.User, from, to time.Time) {
	ph := phasesFor(u, from, to)
	var acts []internal.Activity
	refs := s.Refs[u.ID]

	for d := from; !d.After(to); d = d.AddDate(0, 0, 1) {
		p := phaseAt(ph, d)

		// Hunt block: 6 consecutive days in mid-October of each year.
		if d.Month() == time.October && d.Day() >= 12 && d.Day() <= 17 && u.ID == 1 {
			a := s.makeActivity(rng, u, d, "hunt", "moderate", 8*60+rng.Intn(180), refs)
			a.Name = "Elk hunt — day " + fmt.Sprint(d.Day()-11)
			a.PackWeightK = 18 + rng.Float64()*10
			a.ElevGainM = 700 + rng.Float64()*600
			s.rescore(&a, refs)
			acts = append(acts, a)
			continue
		}

		// Shift workers train less on shift days.
		sessionsToday := weeklyToDaily(rng, p.weeklyHrs, d)
		if u.ID == 2 && (d.Weekday() == time.Tuesday || d.Weekday() == time.Thursday) && rng.Float64() < 0.45 {
			sessionsToday = 0
		}

		for i := 0; i < sessionsToday; i++ {
			sport := pickSport(rng, p.mix)
			intensity := pickIntensity(rng, d)
			dur := durationFor(rng, sport, intensity, d)
			a := s.makeActivity(rng, u, d, sport, intensity, dur, refs)
			acts = append(acts, a)
		}
	}
	internal.SortActivities(acts)
	s.Activities[u.ID] = acts
}

// weeklyToDaily converts a weekly hour target into a session count for a day,
// with weekends carrying the long sessions.
func weeklyToDaily(rng *rand.Rand, weeklyHrs float64, d time.Time) int {
	// Roughly one session per 1.2h of weekly volume, spread over 6 days.
	perWeek := int(math.Round(weeklyHrs / 1.2))
	pDay := float64(perWeek) / 7.0
	n := 0
	if rng.Float64() < pDay {
		n++
	}
	if rng.Float64() < pDay-0.55 {
		n++ // occasional doubles
	}
	// Sundays are usually rest.
	if d.Weekday() == time.Sunday && rng.Float64() < 0.55 {
		n = 0
	}
	return n
}

func pickSport(rng *rand.Rand, mix map[string]float64) string {
	r := rng.Float64()
	acc := 0.0
	// In a fixed order: ranging over the map directly picked a different
	// sport for the same draw on every run, so the "same" demo data was
	// never quite the same and the planner evaluation could not repeat.
	sports := make([]string, 0, len(mix))
	for sport := range mix {
		sports = append(sports, sport)
	}
	sort.Strings(sports)
	for _, sport := range sports {
		share := mix[sport]
		acc += share
		if r <= acc {
			return sport
		}
	}
	return "run"
}

func pickIntensity(rng *rand.Rand, d time.Time) string {
	// Roughly polarized: mostly easy, some hard, little in between.
	switch r := rng.Float64(); {
	case r < 0.62:
		return "easy"
	case r < 0.80:
		return "moderate"
	case r < 0.96:
		return "hard"
	default:
		return "max"
	}
}

func durationFor(rng *rand.Rand, sport, intensity string, d time.Time) int {
	base := map[string]int{
		"run": 50, "bike": 75, "swim": 45, "ruck": 70, "hike": 120, "strength": 55,
	}[sport]
	if base == 0 {
		base = 50
	}
	// Weekend long sessions.
	if (d.Weekday() == time.Saturday || d.Weekday() == time.Sunday) && rng.Float64() < 0.5 {
		base = int(float64(base) * 1.9)
	}
	if intensity == "hard" || intensity == "max" {
		base = int(float64(base) * 0.85)
	}
	return base + rng.Intn(20) - 10
}

func (s *Store) makeActivity(rng *rand.Rand, u internal.User, d time.Time, sport, intensity string, durMin int, refs internal.AthleteRefs) internal.Activity {
	hour := 6
	if u.ID == 2 {
		hour = 5
	}
	if d.Weekday() == time.Saturday || d.Weekday() == time.Sunday {
		hour = 8
	}
	start := time.Date(d.Year(), d.Month(), d.Day(), hour, rng.Intn(50), 0, 0, d.Location())

	names := sportNames[sport]
	name := names[rng.Intn(len(names))]

	a := internal.Activity{
		ID: s.id(), UserID: u.ID, Sport: sport, StartTime: start,
		DurationS: durMin * 60, Name: name, Intensity: intensity,
		LinkSource: "none",
	}

	switch sport {
	case "run":
		pace := 5.6 + rng.Float64()*0.9 // min/km, easy
		if intensity == "hard" {
			pace -= 0.9
		}
		a.DistanceM = float64(durMin) / pace * 1000
		a.AvgHR = 138 + rng.Intn(12)
	case "bike":
		a.DistanceM = float64(durMin) / 60 * (28 + rng.Float64()*6) * 1000
		a.AvgPower = int(refs.FTPWatts * (0.62 + rng.Float64()*0.2))
		a.AvgHR = 128 + rng.Intn(14)
	case "swim":
		a.DistanceM = float64(durMin) * 38
		a.AvgHR = 125 + rng.Intn(10)
	case "ruck":
		a.PackWeightK = 14 + rng.Float64()*14
		a.DistanceM = float64(durMin) / 11 * 1000
		a.ElevGainM = rng.Float64() * 350
		a.AvgHR = 124 + rng.Intn(14)
	case "hike":
		a.DistanceM = float64(durMin) / 13 * 1000
		a.ElevGainM = 200 + rng.Float64()*500
		a.AvgHR = 118 + rng.Intn(12)
	case "strength":
		a.AvgHR = 108 + rng.Intn(14)
		a.StrengthSets = makeSets(rng, s, name)
	}

	if intensity == "hard" || intensity == "max" {
		a.AvgHR += 18
	}
	s.rescore(&a, refs)
	return a
}

func (s *Store) rescore(a *internal.Activity, refs internal.AthleteRefs) {
	a.Vectors = internal.ScoreVectors(a.Sport, a.Intensity, a.DurationS/60,
		a.PackWeightK, refs.WeightKg, a.ElevGainM)
	a.Contrib = internal.ScoreContrib(a.Sport, a.Vectors)
}

var liftsByDay = map[string][]string{
	"Lower body":      {"Back squat", "Romanian deadlift", "Bulgarian split squat", "Calf raise"},
	"Upper body":      {"Bench press", "Barbell row", "Overhead press", "Pull-up"},
	"Full body":       {"Front squat", "Push press", "Chin-up", "Kettlebell swing"},
	"Posterior chain": {"Deadlift", "Hip thrust", "Good morning", "Nordic curl"},
	"Deadlift focus":  {"Deadlift", "Deficit deadlift", "Barbell row", "Back extension"},
}

func makeSets(rng *rand.Rand, s *Store, dayName string) []internal.StrengthSet {
	lifts, ok := liftsByDay[dayName]
	if !ok {
		lifts = liftsByDay["Full body"]
	}
	var out []internal.StrengthSet
	for _, lift := range lifts {
		sets := 3 + rng.Intn(2)
		base := 40.0 + rng.Float64()*70
		for i := 1; i <= sets; i++ {
			out = append(out, internal.StrengthSet{
				ID: s.id(), Exercise: lift, SetNum: i,
				Reps:     5 + rng.Intn(6),
				WeightKg: math.Round(base/2.5) * 2.5,
				RPE:      6.5 + rng.Float64()*2,
				Source:   "garmin",
			})
		}
	}
	return out
}

func (s *Store) generateMetrics(rng *rand.Rand, u internal.User, from, to time.Time) {
	var out []internal.DailyMetric
	baseHRV := 68
	if u.ID == 2 {
		baseHRV = 74
	}
	for d := from; !d.After(to); d = d.AddDate(0, 0, 1) {
		hrv := baseHRV + rng.Intn(14) - 7
		sleep := 7.1 + rng.Float64()*1.4 - 0.7
		// Night shifts wreck sleep, and that should show in the data.
		if u.ID == 2 {
			if sh, ok := s.Shifts[2][d.Format("2006-01-02")]; ok && sh.ShiftType == "night12" {
				sleep = 4.6 + rng.Float64()*1.2
				hrv -= 9
			}
		}
		out = append(out, internal.DailyMetric{
			UserID: u.ID, Date: d.Format("2006-01-02"),
			HRVMs: hrv, RestingHR: 48 + rng.Intn(7),
			SleepH: math.Round(sleep*10) / 10, SleepScore: 62 + rng.Intn(30),
			BodyBattery: 55 + rng.Intn(40), StressAvg: 22 + rng.Intn(25),
		})
	}
	s.Metrics[u.ID] = out
}

// burnCalories gives the last weeks what a watch would have counted: resting,
// moving about, and the training that was done. From the day itself rather than
// the generator's random numbers, so the rest of the demo stays as it was.
func (s *Store) burnCalories(now time.Time) {
	today := now.Format("2006-01-02")
	for _, u := range s.Users {
		if s.live[u.ID] {
			continue
		}
		kg := s.Refs[u.ID].WeightKg
		trained := map[string]float64{}
		for _, x := range s.Activities[u.ID] {
			trained[internal.LocalDate(x.StartTime)] += nutrition.TrainingKcal(kg,
				[]nutrition.Work{{Sport: x.Sport, Intensity: x.Intensity, Minutes: float64(x.DurationS) / 60}})
		}
		for i := range s.Metrics[u.ID] {
			m := &s.Metrics[u.ID][i]
			d, err := time.Parse("2006-01-02", m.Date)
			if err != nil || now.Sub(d) > 60*24*time.Hour {
				continue
			}
			resting, moving := 22.5*kg, kg*(6+float64(d.YearDay()*37%50)/10)
			if m.Date == today {
				part := float64(now.Hour()*60+now.Minute()) / (24 * 60)
				resting, moving = resting*part, moving*part
			}
			m.ActiveKcal = math.Round(moving + trained[m.Date])
			m.TotalKcal = math.Round(resting) + m.ActiveKcal
		}
	}
}

// generateShifts builds a realistic 12-hour rotation: blocks of 3 shifts,
// mixed days and nights, with recovery days between blocks.
func (s *Store) generateShifts(rng *rand.Rand, userID int, from, to time.Time) {
	if s.Shifts[userID] == nil {
		s.Shifts[userID] = map[string]internal.Shift{}
	}
	d := from
	for !d.After(to) {
		blockLen := 2 + rng.Intn(2) // 2-3 in a row
		night := rng.Float64() < 0.42
		for i := 0; i < blockLen && !d.After(to); i++ {
			// Day shift 07:00-19:00, night shift 19:00-07:00. The wider
			// unavailable window (06:00-20:00 / 18:00-08:00) is applied by
			// the solver, not stored here.
			st := "day12"
			start, end := "07:00", "19:00"
			if night {
				st, start, end = "night12", "19:00", "07:00"
			}
			key := d.Format("2006-01-02")
			s.Shifts[userID][key] = internal.Shift{
				ID: s.id(), UserID: userID, Date: key, ShiftType: st,
				StartTime: start, EndTime: end, Source: "gcal",
			}
			d = d.AddDate(0, 0, 1)
		}
		// 2-4 days off between blocks.
		off := 2 + rng.Intn(3)
		for i := 0; i < off && !d.After(to); i++ {
			d = d.AddDate(0, 0, 1)
		}
	}
}

func (s *Store) generateBlocks(rng *rand.Rand, from, to time.Time) {
	labels := []string{"Team standup", "Dentist", "Dinner with family", "Kids' practice", "Work travel"}
	for _, u := range s.Users {
		if s.isLive(u.ID) {
			continue
		}
		var out []internal.CalendarBlock
		for d := from; !d.After(to); d = d.AddDate(0, 0, 1) {
			if d.Weekday() == time.Saturday || d.Weekday() == time.Sunday {
				continue
			}
			if rng.Float64() < 0.28 {
				h := 17 + rng.Intn(2)
				out = append(out, internal.CalendarBlock{
					ID: s.id(), UserID: u.ID, Date: d.Format("2006-01-02"),
					StartTime: fmt.Sprintf("%02d:00", h),
					EndTime:   fmt.Sprintf("%02d:30", h+1),
					Busy:      true, Label: labels[rng.Intn(len(labels))],
				})
			}
		}
		s.Blocks[u.ID] = out
	}
}

func (s *Store) generateEvents(now time.Time) {
	// Jordan: a 70.3 next June, an elk hunt this October, a local 10k sooner.
	huntDate := time.Date(now.Year(), 10, 12, 0, 0, 0, 0, now.Location())
	if huntDate.Before(now) {
		huntDate = huntDate.AddDate(1, 0, 0)
	}
	tri := time.Date(now.Year()+1, 6, 13, 0, 0, 0, 0, now.Location())

	e1 := internal.Event{
		ID: s.id(), UserID: 1, Name: "Boulder 70.3", Kind: "triathlon_70.3",
		Date: tri.Format("2006-01-02"), Priority: "A", Location: "Boulder, CO",
		AltitudeM: 1655, ArriveDaysBefore: 2,
		Notes: "Rolling bike course, hot run.",
		SubEvents: []internal.SubEvent{
			{Discipline: "swim", DistanceM: 1900},
			{Discipline: "bike", DistanceM: 90000, ElevGainM: 850},
			{Discipline: "run", DistanceM: 21100, ElevGainM: 120},
		},
	}
	e2 := internal.Event{
		ID: s.id(), UserID: 1, Name: "Elk — High Country", Kind: "hunt",
		Date:     huntDate.Format("2006-01-02"),
		EndDate:  huntDate.AddDate(0, 0, 5).Format("2006-01-02"),
		Priority: "A", Location: "Gunnison NF, CO",
		AltitudeM: 3050, ArriveDaysBefore: 1,
		Notes: "6 days, camp at 2900m, packing out is the hard part.",
	}
	e3 := internal.Event{
		ID: s.id(), UserID: 1, Name: "Turkey Trot 10k", Kind: "run",
		Date:     time.Date(now.Year(), 11, 26, 0, 0, 0, 0, now.Location()).Format("2006-01-02"),
		Priority: "C", Location: "Denver, CO", AltitudeM: 1609,
		SubEvents: []internal.SubEvent{{Discipline: "run", DistanceM: 10000}},
	}
	if !s.isLive(1) {
		s.Events[1] = []internal.Event{e1, e2, e3}
	}

	e4 := internal.Event{
		ID: s.id(), UserID: 2, Name: "Boulder Sprint Tri", Kind: "triathlon_sprint",
		Date:     time.Date(now.Year()+1, 5, 30, 0, 0, 0, 0, now.Location()).Format("2006-01-02"),
		Priority: "A", Location: "Boulder, CO", AltitudeM: 1655, ArriveDaysBefore: 1,
		SubEvents: []internal.SubEvent{
			{Discipline: "swim", DistanceM: 750},
			{Discipline: "bike", DistanceM: 20000, ElevGainM: 180},
			{Discipline: "run", DistanceM: 5000},
		},
	}
	if !s.isLive(2) {
		s.Events[2] = []internal.Event{e4}
	}

	if !s.isLive(1) {
		s.Targets[1] = []internal.Target{
			{ID: s.id(), EventID: e1.ID, Discipline: "", TargetTimeS: 20700, Version: 1, Active: true},     // 5:45
			{ID: s.id(), EventID: e1.ID, Discipline: "swim", TargetTimeS: 2040, Version: 1, Active: true},  // 34:00
			{ID: s.id(), EventID: e1.ID, Discipline: "bike", TargetTimeS: 11100, Version: 1, Active: true}, // 3:05
			{ID: s.id(), EventID: e1.ID, Discipline: "run", TargetTimeS: 7080, Version: 1, Active: true},   // 1:58
			{ID: s.id(), EventID: e3.ID, Discipline: "", TargetTimeS: 2580, Version: 1, Active: true},      // 43:00
			{ID: s.id(), EventID: e3.ID, Discipline: "run", TargetTimeS: 2580, Version: 1, Active: true},
		}
	}
	if !s.isLive(2) {
		s.Targets[2] = []internal.Target{
			{ID: s.id(), EventID: e4.ID, Discipline: "", TargetTimeS: 5400, Version: 1, Active: true}, // 1:30
			{ID: s.id(), EventID: e4.ID, Discipline: "swim", TargetTimeS: 900, Version: 1, Active: true},
			{ID: s.id(), EventID: e4.ID, Discipline: "bike", TargetTimeS: 2640, Version: 1, Active: true},
			{ID: s.id(), EventID: e4.ID, Discipline: "run", TargetTimeS: 1560, Version: 1, Active: true},
		}
	}

	created := now.Format(time.RFC3339)
	eid1, eid2 := e1.ID, e2.ID
	if !s.isLive(1) {
		s.Goals[1] = []internal.Goal{
			{ID: s.id(), UserID: 1, Name: "Swim CSS under 1:45/100m", Kind: "performance",
				Discipline: "swim", EventID: &eid1, TargetDate: e1.Date,
				Metric: "css_per_100m", TargetValue: 105, CurrentValue: 112, Unit: "s",
				Description: "Swim is the weakest leg by some margin. Frequency over volume.",
				Priority:    "A", Active: true, CreatedAt: created},
			{ID: s.id(), UserID: 1, Name: "Carry 25kg for 8h at altitude", Kind: "performance",
				Discipline: "ruck", EventID: &eid2, TargetDate: e2.Date,
				Metric: "pack_weight_kg", TargetValue: 25, CurrentValue: 20, Unit: "kg",
				Description: "Pack-out is the part that breaks people. Build the weight gradually.",
				Priority:    "A", Active: true, CreatedAt: created},
			{ID: s.id(), UserID: 1, Name: "Deadlift 180kg", Kind: "performance",
				Discipline: "strength", Metric: "1rm_kg", TargetValue: 180, CurrentValue: 162,
				Unit: "kg", TargetDate: time.Date(now.Year()+1, 3, 1, 0, 0, 0, 0, now.Location()).Format("2006-01-02"),
				Priority: "B", Active: true, CreatedAt: created},
			{ID: s.id(), UserID: 1, Name: "Stay injury-free through hunt season", Kind: "health",
				Description: "Two seasons lost to achilles trouble. Structural load caps matter more than any single session.",
				Priority:    "A", Active: true, CreatedAt: created},
		}
	}
	eid4 := e4.ID
	if !s.isLive(2) {
		s.Goals[2] = []internal.Goal{
			{ID: s.id(), UserID: 2, Name: "Finish first triathlon", Kind: "performance",
				EventID: &eid4, TargetDate: e4.Date, Priority: "A", Active: true, CreatedAt: created,
				Description: "Completion first. Time targets are a stretch, not the point."},
			{ID: s.id(), UserID: 2, Name: "Train 4x/week despite shift rotation", Kind: "consistency",
				Metric: "sessions_per_week", TargetValue: 4, CurrentValue: 3.1, Unit: "sessions",
				Description: "Consistency is the whole battle on a rotating schedule.",
				Priority:    "A", Active: true, CreatedAt: created},
			{ID: s.id(), UserID: 2, Name: "Comfortable 750m open water", Kind: "skill",
				Discipline: "swim", EventID: &eid4, TargetDate: e4.Date,
				Description: "Pool is fine; open water is not. Needs exposure, not fitness.",
				Priority:    "B", Active: true, CreatedAt: created},
		}
	}
}

// generatePlans builds the current and next two weeks of planned sessions —
// the data the calendar and list views render.
func (s *Store) generatePlans(rng *rand.Rand, now time.Time) {
	for _, u := range s.Users {
		if s.isLive(u.ID) {
			continue
		}
		weekStart, _ := internal.WeekBounds(now)
		var plans []internal.Plan
		var sessions []internal.PlannedSession

		for w := 0; w < 3; w++ {
			ws := weekStart.AddDate(0, 0, w*7)
			plan := internal.Plan{
				ID: s.id(), UserID: u.ID, WeekStart: ws.Format("2006-01-02"),
				GeneratedAt: ws.AddDate(0, 0, -1).Format(time.RFC3339),
				Tier:        3, Model: "claude-opus-5", CostUSD: 0.11 + rng.Float64()*0.05,
				Status:  "active",
				Summary: planSummary(u, w),
			}
			plans = append(plans, plan)
			sessions = append(sessions, s.weekSessions(rng, u, plan, ws, now)...)
		}
		s.Plans[u.ID] = plans
		s.Sessions[u.ID] = sessions
	}
}

func planSummary(u internal.User, week int) string {
	if u.ID == 1 {
		return []string{
			"Hunt prep week 6 of 12. Structural load ramping toward the October block — the long ruck is the week's anchor. Aerobic work stays easy to protect it.",
			"Hunt prep week 7. Ruck volume steps up again; strength moves to maintenance so the legs stay fresh for loaded work.",
			"Hunt prep week 8. Recovery week — volume drops ~25% to absorb the last three weeks before the final build.",
		}[week]
	}
	return []string{
		"Base week built around your shift block. Two quality sessions placed on your days off; everything on shift days is short and easy.",
		"Volume up slightly. Night block Tue-Thu means Wednesday is deliberately empty — training after a night shift isn't worth the injury risk.",
		"Recovery week, and it lines up with a light shift rotation. Good week to get the swim frequency back up.",
	}[week]
}

func (s *Store) weekSessions(rng *rand.Rand, u internal.User, plan internal.Plan, ws time.Time, now time.Time) []internal.PlannedSession {
	refs := s.Refs[u.ID]
	type tmpl struct {
		dayOffset int
		start     string
		sport     string
		intensity string
		dur       int
		title     string
		desc      string
		key       bool
	}

	var week []tmpl
	if u.ID == 1 {
		week = []tmpl{
			{0, "05:45", "strength", "hard", 60, "Lower body — posterior chain", "Deadlift 4×5 @ RPE 8, RDL 3×8, split squat 3×10/side, calf raise 3×15", false},
			{1, "05:30", "run", "easy", 50, "Zone 2 run", "50min conversational. HR cap 145.", false},
			{2, "05:30", "ruck", "moderate", 75, "Loaded hill ruck", "20kg pack, 400m vert, Z2 HR cap 148. Poles if you have them.", true},
			{3, "05:45", "swim", "moderate", 45, "CSS intervals", "8×100 @ CSS+2s, 20s rest. 400 easy either side.", false},
			{4, "05:45", "strength", "moderate", 50, "Upper + core", "Bench 3×8, row 3×10, OHP 3×8, pallof press 3×12/side", false},
			{5, "07:30", "ruck", "easy", 150, "Long ruck", "22kg, 800m vert, steady Z2. This is the week's anchor session.", true},
			{6, "08:00", "bike", "easy", 75, "Recovery spin", "Flat, easy, keep power under 60% FTP.", false},
		}
	} else {
		week = []tmpl{
			{0, "16:30", "run", "easy", 40, "Zone 2 run", "Easy 40min after your shift block ends.", false},
			{1, "05:15", "swim", "moderate", 40, "Technique + endurance", "400 warmup, 6×100 drill, 800 steady.", false},
			{3, "16:00", "bike", "hard", 60, "Threshold intervals", "3×8min @ threshold, 4min recovery. Day off — good day for quality.", true},
			{4, "05:15", "strength", "moderate", 45, "Full body", "Front squat 3×8, chin-up 3×6, KB swing 3×15", false},
			{5, "08:00", "run", "moderate", 75, "Long run", "75min steady, last 15min at half-marathon effort.", true},
			{6, "09:00", "swim", "easy", 35, "Easy swim", "Recovery. Technique focus, no intervals.", false},
		}
	}

	// Target distances for the sessions prescribed by distance, in metres.
	// Strength, and easy runs and rides, are prescribed by time and have none.
	// Swims are yards pools: 1,600 yd is 1,463 m.
	distances := map[string]float64{
		"Loaded hill ruck":      6400,
		"CSS intervals":         1463,
		"Long ruck":             11000,
		"Technique + endurance": 1646,
		"Threshold intervals":   30000,
		"Long run":              14500,
		"Easy swim":             1097,
	}

	var out []internal.PlannedSession
	for _, t := range week {
		d := ws.AddDate(0, 0, t.dayOffset)
		ps := internal.PlannedSession{
			ID: s.id(), UserID: u.ID, PlanID: plan.ID,
			Date: d.Format("2006-01-02"), StartTime: t.start,
			Sport: t.sport, DurationMin: t.dur, DistanceM: distances[t.title],
			Intensity: t.intensity, Title: t.title, Description: t.desc, Key: t.key,
			Status:  "planned",
			Vectors: internal.ScoreVectors(t.sport, t.intensity, t.dur, 0, refs.WeightKg, 0),
		}
		ps.Venue = internal.DefaultVenue(t.sport, t.intensity, t.dur, t.key)
		if t.sport == "strength" {
			ps.Blocks = plannedBlocksFor(s, t.title)
			// Superset structure determines how long the session takes.
			if est := internal.EstimateBlockMinutes(ps.Blocks); est > 0 {
				ps.DurationMin = est
			}
		}
		// Status is NOT set here. It is derived by reconciling planned
		// sessions against what was actually recorded — inventing it would
		// mean the compliance numbers describe nothing.
		out = append(out, ps)
	}
	return out
}

// generateTests seeds a testing history so the trends have something to show.
// Values improve over time, which is what a year of training should look like.
func (s *Store) generateTests(now time.Time) {
	add := func(uid int, kind internal.TestKind, daysAgo int, in map[string]float64, notes string) {
		d := now.AddDate(0, 0, -daysAgo).Format("2006-01-02")
		derived, display := internal.ComputeTest(kind, in)
		p, _ := internal.ProtocolFor(kind)
		s.Tests[uid] = append(s.Tests[uid], internal.TestResult{
			ID: s.id(), UserID: uid, Kind: kind, Date: d, Inputs: in,
			Derived: derived, Display: display, Notes: notes,
			Applied: true, Caveat: p.Caveat,
		})
	}

	// Jordan: FTP climbing, swim barely moving, a few run time trials so the
	// Riegel exponent has something to fit against.
	if !s.isLive(1) {
		add(1, internal.TestFTP20, 300, map[string]float64{"avg_power_w": 258, "avg_hr": 168}, "")
		add(1, internal.TestFTP20, 190, map[string]float64{"avg_power_w": 272, "avg_hr": 170}, "")
		add(1, internal.TestFTP20, 95, map[string]float64{"avg_power_w": 282, "avg_hr": 169}, "")
		add(1, internal.TestCSS, 240, map[string]float64{"t400_s": 402, "t200_s": 190}, "")
		add(1, internal.TestCSS, 110, map[string]float64{"t400_s": 396, "t200_s": 187}, "")
		add(1, internal.TestRunTT, 280, map[string]float64{"distance_mi": 3.1, "time_s": 1290}, "5k park loop")
		add(1, internal.TestRunTT, 170, map[string]float64{"distance_mi": 6.2, "time_s": 2680}, "10k flat")
		add(1, internal.TestRunTT, 60, map[string]float64{"distance_mi": 13.1, "time_s": 6180}, "Half marathon")
		add(1, internal.TestOneRM, 200, map[string]float64{"weight_lb": 275, "reps": 5, "rpe": 9}, "Back squat")
		add(1, internal.TestOneRM, 70, map[string]float64{"weight_lb": 295, "reps": 5, "rpe": 9}, "Back squat")
		add(1, internal.TestOneRM, 70, map[string]float64{"weight_lb": 345, "reps": 3, "rpe": 9}, "Deadlift")
		add(1, internal.TestCooper, 150, map[string]float64{"distance_mi": 1.72}, "")
		add(1, internal.TestRuckTT, 45, map[string]float64{
			"distance_mi": 5.0, "time_s": 4500, "pack_lb": 45, "elev_gain_ft": 1400}, "Millcreek loop")
		add(1, internal.TestBodyComp, 30, map[string]float64{"weight_lb": 172, "body_fat_pct": 14.5}, "")

		// A custom test, to show the shape of one.
		if !s.isLive(1) {
			s.Customs[1] = []internal.CustomProtocol{{
				ID: 90001, UserID: 1, Name: "Hill repeat benchmark",
				Discipline: "run", Measures: "Time for 5× Dry Creek hill",
				ValueType: internal.ValueTime, HigherIsBetter: false, RetestAfterDays: 42,
				Description: "Same hill, same effort, every six weeks. Terrain-specific " +
					"in a way a track test is not.",
				Steps: []string{"15 min warm-up", "5× hill hard, jog down between",
					"Record total elapsed for the five reps"},
				Kind: internal.CustomKind(90001), CreatedAt: now.Format(time.RFC3339),
			}}
		}
		for i, secs := range []float64{1042, 1008, 981} {
			if s.isLive(1) {
				break
			}
			d := now.AddDate(0, 0, -(150 - i*55)).Format("2006-01-02")
			in := map[string]float64{"value": secs}
			derived, display := internal.ComputeTest(internal.CustomKind(90001), in)
			s.Tests[1] = append(s.Tests[1], internal.TestResult{
				ID: s.id(), UserID: 1, Kind: internal.CustomKind(90001), Date: d,
				Inputs: in, Derived: derived, Display: display,
			})
		}
		if !s.isLive(1) {
			s.Pinned[1] = []string{"ftp_20", "css", string(internal.CustomKind(90001))}
		}
		if !s.isLive(2) {
			s.Pinned[2] = []string{"css"}
		}

	}

	// Alex: fewer tests, which is realistic for someone starting out.
	if s.isLive(2) {
		return
	}
	add(2, internal.TestCSS, 120, map[string]float64{"t400_s": 448, "t200_s": 212}, "")
	add(2, internal.TestRunTT, 100, map[string]float64{"distance_mi": 3.1, "time_s": 1425}, "5k")
	add(2, internal.TestFTP20, 80, map[string]float64{"avg_power_w": 208, "avg_hr": 172}, "")
	add(2, internal.TestBodyComp, 20, map[string]float64{"weight_lb": 139}, "")
}

// realisePastSessions turns planned sessions in the past into the activities
// that would have resulted, with realistic drift: most get done close to plan,
// some are moved or shortened, a few are swapped for another sport, and some
// are simply missed. Statuses are NOT set here — reconciliation derives them,
// which is the whole point.
func (s *Store) realisePastSessions(rng *rand.Rand, now time.Time) {
	for _, u := range s.Users {
		if s.isLive(u.ID) {
			continue
		}
		refs := s.Refs[u.ID]
		var added []internal.Activity

		for _, ps := range s.Sessions[u.ID] {
			// ParseInLocation, not Parse: Parse returns UTC, and the start
			// time built from it below would then be stamped UTC too. A
			// 05:30 session became 05:30Z — 23:30 the previous evening in
			// Denver — so generated activities landed on the wrong calendar
			// day and looked like a timezone bug in the app rather than in
			// the generator. Real Garmin data is parsed as local; demo data
			// has to match or it is not a rehearsal of anything.
			d, err := time.ParseInLocation("2006-01-02", ps.Date, time.Local)
			if err != nil || !d.Before(now) {
				continue
			}

			roll := rng.Float64()
			switch {
			case roll < 0.10:
				continue // missed entirely
			default:
			}

			sport := ps.Sport
			dur := ps.DurationMin
			// Start within about an hour of plan, occasionally further.
			hh, mm := 0, 0
			fmt.Sscanf(ps.StartTime, "%d:%d", &hh, &mm)
			drift := rng.Intn(70) - 25
			if roll > 0.85 {
				drift = rng.Intn(360) - 120 // moved to a different part of the day
			}
			start := time.Date(d.Year(), d.Month(), d.Day(), hh, mm, 0, 0, d.Location()).
				Add(time.Duration(drift) * time.Minute)

			switch {
			case roll < 0.22:
				dur = int(float64(dur) * (0.6 + rng.Float64()*0.25)) // cut short
			case roll < 0.30:
				dur = int(float64(dur) * (1.15 + rng.Float64()*0.3)) // went long
			case roll < 0.36:
				// Substituted for something else — the case a session count
				// cannot distinguish from a miss.
				alts := map[string][]string{
					"run": {"bike", "ruck"}, "bike": {"run"},
					"ruck": {"hike", "run"}, "swim": {"bike"},
					"strength": {"strength"},
				}[ps.Sport]
				if len(alts) > 0 {
					sport = alts[rng.Intn(len(alts))]
				}
			}
			if dur < 15 {
				dur = 15
			}

			a := internal.Activity{
				ID: s.id(), UserID: u.ID, Sport: sport, StartTime: start,
				DurationS: dur * 60, Intensity: ps.Intensity,
				Name: activityNameFor(sport, ps.Title), LinkSource: "none",
			}
			fillMetrics(rng, &a, refs)
			s.rescore(&a, refs)
			added = append(added, a)
		}

		if len(added) > 0 {
			// Drop any independently-generated activity that now collides with
			// a realised one, so the day does not show two of the same session.
			var kept []internal.Activity
			for _, old := range s.Activities[u.ID] {
				clash := false
				for _, n := range added {
					if old.Sport == n.Sport &&
						old.StartTime.Format("2006-01-02") == n.StartTime.Format("2006-01-02") {
						clash = true
						break
					}
				}
				if !clash {
					kept = append(kept, old)
				}
			}
			s.Activities[u.ID] = append(kept, added...)
			internal.SortActivities(s.Activities[u.ID])
		}
	}
}

func activityNameFor(sport, plannedTitle string) string {
	names := sportNames[sport]
	if names == nil {
		return plannedTitle
	}
	// Keep the planned title when the sport matches, so the log reads like a
	// log rather than a list of generic labels.
	return plannedTitle
}

// fillMetrics adds the sport-specific fields Garmin would have recorded.
func fillMetrics(rng *rand.Rand, a *internal.Activity, refs internal.AthleteRefs) {
	durMin := float64(a.DurationS) / 60
	switch a.Sport {
	case "run":
		pace := 5.6 + rng.Float64()*0.9
		if a.Intensity == "hard" || a.Intensity == "max" {
			pace -= 0.9
		}
		a.DistanceM = durMin / pace * 1000
		a.AvgHR = 138 + rng.Intn(12)
	case "bike":
		a.DistanceM = durMin / 60 * (28 + rng.Float64()*6) * 1000
		a.AvgPower = int(refs.FTPWatts * (0.62 + rng.Float64()*0.2))
		a.AvgHR = 128 + rng.Intn(14)
	case "swim":
		a.DistanceM = durMin * 38
		a.AvgHR = 125 + rng.Intn(10)
	case "ruck":
		a.PackWeightK = 14 + rng.Float64()*14
		a.DistanceM = durMin / 11 * 1000
		a.ElevGainM = rng.Float64() * 350
		a.AvgHR = 124 + rng.Intn(14)
	case "hike":
		a.DistanceM = durMin / 13 * 1000
		a.ElevGainM = 200 + rng.Float64()*500
		a.AvgHR = 118 + rng.Intn(12)
	case "strength":
		a.AvgHR = 108 + rng.Intn(14)
	}
	if a.Intensity == "hard" || a.Intensity == "max" {
		a.AvgHR += 18
	}
}

// plannedBlocksFor builds strength work the way it is actually performed here:
// a heavy straight-set main lift, then accessory work paired into supersets.
func plannedBlocksFor(s *Store, title string) []internal.StrengthBlock {
	type ex = internal.BlockExercise

	switch {
	case strings.HasPrefix(title, "Lower"):
		return []internal.StrengthBlock{
			{ID: s.id(), Label: "A", Kind: "straight", Rounds: 4, RestS: 180,
				Exercises: []ex{{Name: "Back squat", Reps: "5", WeightLb: 245, RPE: 8}},
				Note:      "Main lift — full rest, no rush."},
			{ID: s.id(), Label: "B1/B2", Kind: "superset", Rounds: 3, RestS: 90,
				Exercises: []ex{
					{Name: "Romanian deadlift", Reps: "8", WeightLb: 185, RPE: 7},
					{Name: "Bulgarian split squat", Reps: "10 ea", WeightLb: 40, RPE: 8},
				},
				Note: "Alternate with no rest between the two."},
			{ID: s.id(), Label: "C1/C2", Kind: "superset", Rounds: 3, RestS: 60,
				Exercises: []ex{
					{Name: "Standing calf raise", Reps: "15", WeightLb: 135},
					{Name: "Hanging knee raise", Reps: "12"},
				}},
		}
	case strings.HasPrefix(title, "Upper"):
		return []internal.StrengthBlock{
			{ID: s.id(), Label: "A1/A2", Kind: "superset", Rounds: 4, RestS: 120,
				Exercises: []ex{
					{Name: "Bench press", Reps: "6", WeightLb: 185, RPE: 8},
					{Name: "Barbell row", Reps: "8", WeightLb: 155, RPE: 7},
				},
				Note: "Push/pull pairing — the classic time saver."},
			{ID: s.id(), Label: "B1/B2", Kind: "superset", Rounds: 3, RestS: 90,
				Exercises: []ex{
					{Name: "Overhead press", Reps: "8", WeightLb: 105, RPE: 8},
					{Name: "Pull-up", Reps: "AMRAP"},
				}},
			{ID: s.id(), Label: "C1/C2/C3", Kind: "circuit", Rounds: 3, RestS: 60,
				Exercises: []ex{
					{Name: "Face pull", Reps: "15", WeightLb: 40},
					{Name: "Pallof press", Reps: "12 ea", WeightLb: 30},
					{Name: "Farmer carry", Reps: "40 yd", WeightLb: 150},
				}},
		}
	case strings.HasPrefix(title, "Posterior"), strings.HasPrefix(title, "Deadlift"):
		return []internal.StrengthBlock{
			{ID: s.id(), Label: "A", Kind: "straight", Rounds: 4, RestS: 210,
				Exercises: []ex{{Name: "Deadlift", Reps: "5", WeightLb: 315, RPE: 8}}},
			{ID: s.id(), Label: "B1/B2", Kind: "superset", Rounds: 3, RestS: 90,
				Exercises: []ex{
					{Name: "Hip thrust", Reps: "10", WeightLb: 225},
					{Name: "Nordic curl", Reps: "6", RPE: 9},
				}},
			{ID: s.id(), Label: "C1/C2", Kind: "superset", Rounds: 3, RestS: 60,
				Exercises: []ex{
					{Name: "Back extension", Reps: "12", WeightLb: 25},
					{Name: "Side plank", Reps: "45s ea"},
				}},
		}
	default: // Full body
		return []internal.StrengthBlock{
			{ID: s.id(), Label: "A1/A2", Kind: "superset", Rounds: 4, RestS: 120,
				Exercises: []ex{
					{Name: "Front squat", Reps: "6", WeightLb: 155, RPE: 8},
					{Name: "Chin-up", Reps: "6"},
				}},
			{ID: s.id(), Label: "B1/B2", Kind: "superset", Rounds: 3, RestS: 90,
				Exercises: []ex{
					{Name: "Dumbbell bench", Reps: "10", WeightLb: 60},
					{Name: "Single-leg RDL", Reps: "8 ea", WeightLb: 45},
				}},
			{ID: s.id(), Label: "C", Kind: "circuit", Rounds: 3, RestS: 60,
				Exercises: []ex{
					{Name: "Kettlebell swing", Reps: "15", WeightLb: 55},
					{Name: "Dead bug", Reps: "10 ea"},
				}},
		}
	}
}
