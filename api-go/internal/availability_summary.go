package internal

import (
	"fmt"
	"sort"
	"time"
)

// Summarising availability for a model.
//
// A block can run six months. Handing a model every daily window for that
// span is hundreds of rows of mostly-identical data, and the thing that
// actually matters — which weeks are hard — gets lost in it.
//
// So availability is summarised per week: how many hours are realistically
// trainable, how many days have a long enough window for a key session, and
// what is unusual about the week. That is what a coach would ask about, and it
// is small enough that a 26-week block still fits comfortably in a prompt.

// WeekAvailability is one week's trainable time.
type WeekAvailability struct {
	WeekStart string `json:"week_start"`
	// TrainableHours is the sum of usable windows, capped per day. Raw window
	// time overstates badly — a desk worker has 04:30-09:00 and 17:00-21:30
	// free every weekday, which is nine hours nobody trains.
	TrainableHours float64 `json:"trainable_hours"`
	// LongSessionDays counts days with an unbroken window of 3h or more —
	// what a long ride or a brick actually needs.
	LongSessionDays int `json:"long_session_days"`
	// ConstrainedDays have under 90 minutes free.
	ConstrainedDays int      `json:"constrained_days"`
	NightShifts     int      `json:"night_shifts,omitempty"`
	DayShifts       int      `json:"day_shifts,omitempty"`
	Notes           []string `json:"notes,omitempty"`
}

// Per-day caps on what counts toward the weekly total.
//
// Raw window time overstates badly, and by different amounts on different
// days. A desk worker's free evening is not three hours of training. A night
// shift leaves 08:00-18:00 clear on paper, but that span is when they sleep —
// counting it the same as a rest day would make a week of nights look as open
// as a week off, which is the opposite of true.
//
// So the cap depends on what the day already demands.
const (
	maxDailyTrainingHours = 3.0
	// After a 12-hour night shift: something is possible, a real session is
	// not. This is the number that makes a run of nights visibly tighter.
	maxAfterNightShift = 1.0
	// A 12-hour day shift leaves narrow slivers either side; they cap
	// themselves, but be explicit rather than relying on that.
	maxAfterDayShift = 1.5
)

// dailyCap is the most one day can contribute, given what else it holds.
func dailyCap(shiftType string) float64 {
	switch shiftType {
	case "night12":
		return maxAfterNightShift
	case "day12":
		return maxAfterDayShift
	default:
		return maxDailyTrainingHours
	}
}

// SummariseAvailability turns daily windows into per-week figures.
func SummariseAvailability(from, to time.Time, u User,
	shifts map[string]Shift, blocks []CalendarBlock) []WeekAvailability {

	windows := Availability(from, to, u, shifts, blocks)

	// Group windows by day first: the per-day cap and the long-window test
	// both need the whole day.
	type dayInfo struct {
		hours   float64
		longest float64
	}
	days := map[string]*dayInfo{}
	for _, w := range windows {
		d := days[w.Date]
		if d == nil {
			d = &dayInfo{}
			days[w.Date] = d
		}
		h := float64(minutesBetween(w.Start, w.End)) / 60
		d.hours += h
		if h > d.longest {
			d.longest = h
		}
	}

	byWeek := map[string]*WeekAvailability{}
	order := []string{}

	for d := from; !d.After(to); d = d.AddDate(0, 0, 1) {
		key := d.Format("2006-01-02")
		ws, _ := WeekBounds(d)
		wk := ws.Format("2006-01-02")

		w := byWeek[wk]
		if w == nil {
			w = &WeekAvailability{WeekStart: wk}
			byWeek[wk] = w
			order = append(order, wk)
		}

		info := days[key]
		hours, longest := 0.0, 0.0
		if info != nil {
			hours = info.hours
			longest = info.longest
		}
		shiftType := shifts[key].ShiftType

		// A weekday where this athlete works. Their evenings and mornings are
		// free, but the day is spoken for.
		isWeekend := d.Weekday() == time.Saturday || d.Weekday() == time.Sunday
		isWorkingDay := !isWeekend && !u.ShiftWorker &&
			u.WorkStart != "" && u.WorkEnd != ""

		if cap := dailyCap(shiftType); hours > cap {
			hours = cap
		}
		w.TrainableHours += hours

		// A long session needs an unbroken window AND a day with the room to
		// use it.
		//
		// The ten clear hours around a night shift are sleep, not a slot for a
		// four-hour ride. And a working day's 4.5-hour morning window is not
		// where a long ride goes either — the window exists, the day does not.
		// Counting those made every week look like it had room for a long
		// session, which is the number a block leans on hardest.
		if longest >= 3 && shiftType != "night12" && shiftType != "day12" &&
			(!isWorkingDay || longest >= 6) {
			w.LongSessionDays++
		}
		if hours < 1.5 {
			w.ConstrainedDays++
		}

		switch shifts[key].ShiftType {
		case "night12":
			w.NightShifts++
		case "day12":
			w.DayShifts++
		}
	}

	out := make([]WeekAvailability, 0, len(order))
	sort.Strings(order)
	for _, wk := range order {
		w := byWeek[wk]
		w.TrainableHours = round1(w.TrainableHours)

		// Notes carry what the numbers alone do not: a week with no long
		// window cannot hold a long ride however many hours it totals.
		if w.LongSessionDays == 0 {
			w.Notes = append(w.Notes,
				"no day with a 3-hour window — no room for a long ride or brick")
		}
		if w.NightShifts >= 3 {
			w.Notes = append(w.Notes,
				fmt.Sprintf("%d night shifts", w.NightShifts))
		}
		if w.ConstrainedDays >= 4 {
			w.Notes = append(w.Notes,
				fmt.Sprintf("%d days with under 90 minutes free", w.ConstrainedDays))
		}
		out = append(out, *w)
	}
	return out
}
