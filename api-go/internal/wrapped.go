package internal

import (
	"fmt"
	"math"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"time"
)

// Wrapped: one calendar year of training on a page.
//
// Walks are always counted apart from workouts, as everywhere else in the app
// (sportWalk). Nothing is stored: it is worked out when read, so an activity
// archived or corrected today changes the year it was in.

// WrappedTotals is the year, or the same part of the year before.
type WrappedTotals struct {
	Workouts   int     `json:"workouts"`
	Hours      float64 `json:"hours"`
	Walks      int     `json:"walks"`
	WalkHours  float64 `json:"walk_hours"`
	DistanceM  float64 `json:"distance_m"` // workouts only
	WalkM      float64 `json:"walk_distance_m"`
	ElevGainM  float64 `json:"elevation_gain_m"` // workouts only
	ActiveDays int     `json:"active_days"`      // days with a workout
}

// WrappedVersus compares the year with the one before it.
type WrappedVersus struct {
	Year        int     `json:"year"`
	WorkoutDiff int     `json:"workouts_diff"`
	HoursDiff   float64 `json:"hours_diff"`
}

type WrappedMonth struct {
	Month string `json:"month"` // YYYY-MM
	WrappedTotals
}

type WrappedSport struct {
	Sport string `json:"sport"`
	WrappedTotals
}

type WrappedWeek struct {
	WeekStart string `json:"week_start"`
	WrappedTotals
}

type WrappedWorkout struct {
	Name      string `json:"name"`
	Sport     string `json:"sport"`
	Date      string `json:"date"`
	DurationS int    `json:"duration_s"`
}

type WrappedLifting struct {
	Sets     int     `json:"sets"`
	Reps     int     `json:"reps"`
	VolumeKg float64 `json:"volume_kg"` // weight times reps, added up
}

// WrappedHealth is how one daily metric moved over the year.
type WrappedHealth struct {
	Key string `json:"key"`
	// From and To are the averages of the first and the last 30 days that
	// have readings.
	From   float64 `json:"from"`
	To     float64 `json:"to"`
	Change float64 `json:"change"`
	// Verdict is better or worse, or empty when it hardly changed or when
	// which way is better depends on the athlete, as with weight.
	Verdict string `json:"verdict"`
}

// WrappedReport is the page.
type WrappedReport struct {
	Year int `json:"year"`
	// Years are the ones with activities, newest first.
	Years []int `json:"years"`
	// Through is the last day counted: today while the year is running.
	Through    string          `json:"through"`
	InProgress bool            `json:"in_progress"`
	Totals     WrappedTotals   `json:"totals"`
	Previous   *WrappedVersus  `json:"previous"`
	Months     []WrappedMonth  `json:"months"`
	Sports     []WrappedSport  `json:"sports"`
	Longest    *WrappedWorkout `json:"longest"`
	BestWeek   *WrappedWeek    `json:"best_week"`
	WeekStreak int             `json:"week_streak"` // weeks in a row with a workout
	Lifting    WrappedLifting  `json:"lifting"`
	Health     []WrappedHealth `json:"health"`
}

func hoursOf(seconds int) float64 { return round1(float64(seconds) / 3600) }

// wrappedYears are the years with activities, newest first.
func wrappedYears(acts []Activity, today string) []int {
	out := []int{}
	for _, a := range acts {
		d := LocalDate(a.StartTime)
		if y, err := strconv.Atoi(d[:4]); err == nil && d <= today && !slices.Contains(out, y) {
			out = append(out, y)
		}
	}
	sort.Sort(sort.Reverse(sort.IntSlice(out)))
	return out
}

// defaultWrappedYear is the year to open on: the last finished one until
// December, when the year running is nearly told.
func defaultWrappedYear(years []int, now time.Time) int {
	y := now.Year()
	if now.Month() != time.December {
		y--
	}
	if slices.Contains(years, y) || len(years) == 0 {
		return y
	}
	return years[0]
}

func between(acts []Activity, from, to string) []Activity {
	var out []Activity
	for _, a := range acts {
		if d := LocalDate(a.StartTime); d >= from && d <= to {
			out = append(out, a)
		}
	}
	return out
}

func wrappedTotals(acts []Activity) WrappedTotals {
	var t WrappedTotals
	seconds, walkSeconds := 0, 0
	days := map[string]bool{}
	for _, a := range acts {
		if a.Sport == sportWalk {
			t.Walks++
			walkSeconds += a.DurationS
			t.WalkM += a.DistanceM
			continue
		}
		t.Workouts++
		seconds += a.DurationS
		t.DistanceM += a.DistanceM
		t.ElevGainM += a.ElevGainM
		days[LocalDate(a.StartTime)] = true
	}
	t.Hours, t.WalkHours, t.ActiveDays = hoursOf(seconds), hoursOf(walkSeconds), len(days)
	return t
}

// BuildWrapped works out the training half of the report from live activities.
func BuildWrapped(acts []Activity, year int, now time.Time) WrappedReport {
	today := LocalDate(now)
	from, through := fmt.Sprintf("%04d-01-01", year), fmt.Sprintf("%04d-12-31", year)
	r := WrappedReport{Year: year, Years: wrappedYears(acts, today), Months: []WrappedMonth{},
		Sports: []WrappedSport{}, Health: []WrappedHealth{}}
	if today < through {
		through, r.InProgress = today, true
	}
	r.Through = through
	inYear := between(acts, from, through)
	r.Totals = wrappedTotals(inYear)

	// A year still running is compared with the same part of the one before.
	// Records that begin partway through that year would make any year after
	// it look like a leap, so then there is no comparison.
	prev := fmt.Sprintf("%04d", year-1)
	if len(between(acts, "", prev+"-01-31")) > 0 {
		p := wrappedTotals(between(acts, prev+"-01-01", prev+through[4:]))
		r.Previous = &WrappedVersus{Year: year - 1,
			WorkoutDiff: r.Totals.Workouts - p.Workouts, HoursDiff: round1(r.Totals.Hours - p.Hours)}
	}

	bySport, byWeek := map[string][]Activity{}, map[string][]Activity{}
	for _, a := range inYear {
		if a.Sport == sportWalk {
			continue
		}
		bySport[a.Sport] = append(bySport[a.Sport], a)
		ws, _ := WeekBounds(a.StartTime.In(time.Local))
		week := ws.Format("2006-01-02")
		byWeek[week] = append(byWeek[week], a)
		if r.Longest == nil || a.DurationS > r.Longest.DurationS {
			r.Longest = &WrappedWorkout{Name: a.Name, Sport: a.Sport, Date: LocalDate(a.StartTime), DurationS: a.DurationS}
		}
		for _, s := range a.StrengthSets {
			if s.Deleted {
				continue
			}
			r.Lifting.Sets++
			r.Lifting.Reps += s.Reps
			r.Lifting.VolumeKg += float64(s.Reps) * s.WeightKg
		}
	}
	for m := 1; m <= 12; m++ {
		month := fmt.Sprintf("%04d-%02d", year, m)
		r.Months = append(r.Months, WrappedMonth{month, wrappedTotals(between(inYear, month+"-01", month+"-31"))})
	}
	for s, list := range bySport {
		r.Sports = append(r.Sports, WrappedSport{s, wrappedTotals(list)})
	}
	sort.Slice(r.Sports, func(i, j int) bool {
		a, b := r.Sports[i], r.Sports[j]
		if a.Hours != b.Hours {
			return a.Hours > b.Hours
		}
		return a.Sport < b.Sport
	})
	r.BestWeek, r.WeekStreak = wrappedWeeks(byWeek)
	return r
}

// wrappedWeeks is the week with the most hours, and the most weeks in a row
// with a workout in them.
func wrappedWeeks(byWeek map[string][]Activity) (best *WrappedWeek, streak int) {
	weeks := make([]string, 0, len(byWeek))
	for w := range byWeek {
		weeks = append(weeks, w)
	}
	sort.Strings(weeks)
	run, next := 0, ""
	for _, w := range weeks {
		if w != next {
			run = 0
		}
		run++
		streak = max(streak, run)
		if d, err := time.Parse("2006-01-02", w); err == nil {
			next = d.AddDate(0, 0, 7).Format("2006-01-02")
		}
		if t := wrappedTotals(byWeek[w]); best == nil || t.Hours > best.Hours {
			best = &WrappedWeek{w, t}
		}
	}
	return best, streak
}

// wrappedHealthDays is how many days each end of the year is averaged over: a
// single night's heart rate says little, a month's says where they were.
const wrappedHealthDays = 30

// wrappedHealthNoise is the share a metric must move by before it is called
// better or worse: monthly averages drift by a percent or so on their own.
const wrappedHealthNoise = 0.02

var wrappedMetrics = []struct {
	key   string
	value func(DailyMetric) float64 // 0 when there was no reading
	// better is 1 when higher is better, -1 when lower is, and 0 when it
	// depends on the athlete.
	better float64
}{
	{"resting_hr", func(m DailyMetric) float64 { return float64(m.RestingHR) }, -1},
	{"hrv_ms", func(m DailyMetric) float64 { return float64(m.HRVMs) }, 1},
	{"sleep_h", func(m DailyMetric) float64 { return m.SleepH }, 1},
	{"sleep_score", func(m DailyMetric) float64 { return float64(m.SleepScore) }, 1},
	{"stress_avg", func(m DailyMetric) float64 { return float64(m.StressAvg) }, -1},
	{"body_battery_high", func(m DailyMetric) float64 { return float64(m.BodyBattery) }, 1},
	{"weight_kg", func(m DailyMetric) float64 { return m.WeightKg }, 0},
	{"body_fat_pct", func(m DailyMetric) float64 { return m.BodyFatPct }, 0},
}

// wrappedHealth is how each metric moved between two days. One with too few
// days of readings for its start and end to be apart is left out.
func wrappedHealth(metrics []DailyMetric, from, through string) []WrappedHealth {
	out := []WrappedHealth{}
	for _, k := range wrappedMetrics {
		first, last := "", ""
		values := map[string]float64{}
		for _, m := range metrics {
			v := k.value(m)
			if v <= 0 || m.Date < from || m.Date > through {
				continue
			}
			values[m.Date] = v
			if first == "" || m.Date < first {
				first = m.Date
			}
			last = max(last, m.Date)
		}
		start, err1 := time.Parse("2006-01-02", first)
		end, err2 := time.Parse("2006-01-02", last)
		if err1 != nil || err2 != nil {
			continue
		}
		startTo := start.AddDate(0, 0, wrappedHealthDays-1).Format("2006-01-02")
		endFrom := end.AddDate(0, 0, 1-wrappedHealthDays).Format("2006-01-02")
		if endFrom <= startTo {
			continue
		}
		mean := func(a, b string) float64 {
			sum, n := 0.0, 0
			for d, v := range values {
				if d >= a && d <= b {
					sum += v
					n++
				}
			}
			// Both ends hold a reading, so n > 0. A weight is rounded to what the
			// page shows, so the change is the difference of the two beside it.
			if k.key == "weight_kg" {
				return PoundsToKg(round1(KgToPounds(sum / float64(n))))
			}
			return round1(sum / float64(n))
		}
		h := WrappedHealth{Key: k.key, From: mean(first, startTo), To: mean(endFrom, last)}
		h.Change = round4(h.To - h.From)
		switch {
		case math.Abs(h.Change) < h.From*wrappedHealthNoise:
		case h.Change*k.better > 0:
			h.Verdict = "better"
		case h.Change*k.better < 0:
			h.Verdict = "worse"
		}
		out = append(out, h)
	}
	return out
}

// wrapped is the page for ?year=, or for the year worth looking back on now.
func (a *API) wrapped(w http.ResponseWriter, r *http.Request) {
	uid, now := userID(r), a.S.Now().In(time.Local)
	acts := a.activitiesLive(uid)
	year := defaultWrappedYear(wrappedYears(acts, LocalDate(now)), now)
	if v := r.URL.Query().Get("year"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1970 || n > now.Year() {
			writeJSON(w, http.StatusBadRequest, map[string]string{
				"error": fmt.Sprintf("year: must be a year up to %d", now.Year())})
			return
		}
		year = n
	}
	report := BuildWrapped(acts, year, now)
	report.Health = wrappedHealth(a.S.Metrics(uid), fmt.Sprintf("%04d-01-01", year), report.Through)
	writeJSON(w, http.StatusOK, report)
}
