package internal

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
)

// When an athlete usually trains, how much, and when they work.
//
// The planner starts sessions at the same few times for everyone: early,
// at noon and after work. Someone who never trains before eleven got a plan
// full of 6 AM starts, and only editing each session changed that.

// TrainingTimes is when an athlete usually starts a workout, as "HH:MM".
// An empty side keeps the planner's own times for those days.
type TrainingTimes struct {
	Weekday []string `json:"weekday,omitempty"`
	Weekend []string `json:"weekend,omitempty"`
}

// The planner's own start times, in minutes after midnight.
var (
	weekdayStarts = []int{6 * 60, 12 * 60, 17*60 + 30}
	weekendStarts = []int{7 * 60, 16 * 60}
)

const (
	// maxUsualTimes a day: a week never holds more than three a day.
	maxUsualTimes = 3
	// firstUsual and lastUsual are the training day of Availability (solver.go),
	// less the half hour a session needs at the least.
	firstUsual, lastUsual = "04:30", "21:00"
	// shortestWindow is the least time a start needs before its window ends.
	shortestWindow = 30
	// otherTimeCost is what starting at another time than usual costs a
	// layout: more than squeezing hard days together, less than breaking a
	// strong sequence rule. The other times stay available, so a full week
	// or a busy day still has somewhere to put a session.
	otherTimeCost = 3.0
	// farOff is how many minutes from a usual time cost that in full. Half an
	// hour late because of a meeting is close to usual; dawn is not.
	farOff = 180
	// maxWeeklyHours is far more than anyone here trains; it catches minutes
	// typed as hours.
	maxWeeklyHours = 40.0
)

func (t *TrainingTimes) on(weekend bool) []int {
	if t == nil {
		return nil
	}
	list := t.Weekday
	if weekend {
		list = t.Weekend
	}
	out := make([]int, 0, len(list))
	for _, s := range list {
		out = append(out, clock(s))
	}
	return out
}

// offTimeCost is what a start at another time than the usual ones costs.
func offTimeCost(m int, usual []int) float64 {
	if len(usual) == 0 {
		return 0
	}
	away := farOff
	for _, u := range usual {
		away = min(away, max(m-u, u-m))
	}
	return otherTimeCost * float64(away) / farOff
}

// usualTimes is the athlete's own start times, or nil.
func usualTimes(b WeekBrief) *TrainingTimes {
	if b.Preferences == nil {
		return nil
	}
	return b.Preferences.TrainingTimes
}

// usualKey identifies the usual times a week was laid out by, "" for none.
func usualKey(b WeekBrief) string {
	t := usualTimes(b)
	if t == nil {
		return ""
	}
	return "|" + strings.Join(t.Weekday, ",") + "|" + strings.Join(t.Weekend, ",")
}

// usualStart is the day's first usual time with room for a session, or the
// start given when there is none.
func usualStart(b WeekBrief, date string, minutes int, otherwise string) string {
	for _, st := range weekStarts(b) {
		if st.usual && st.date == date && st.end-clock(st.start) >= minutes {
			return st.start
		}
	}
	return otherwise
}

// usualFirst puts a start at each usual time ahead of its day's windows, for
// the solver, which otherwise starts a session when a window opens.
func usualFirst(windows []AvailabilityWindow, t *TrainingTimes) []AvailabilityWindow {
	var out []AvailabilityWindow
	for i, w := range windows {
		if i == 0 || windows[i-1].Date != w.Date {
			day := mustDate(w.Date).Weekday()
			for _, m := range t.on(day == time.Saturday || day == time.Sunday) {
				for _, x := range windows {
					if x.Date == w.Date && m >= clock(x.Start) && m+shortestWindow <= clock(x.End) {
						out = append(out, AvailabilityWindow{w.Date, hhmm(m), x.End})
					}
				}
			}
		}
		out = append(out, w)
	}
	return out
}

// trainingTimesForm is the settings on the Shifts page. PUT replaces all of
// them; an empty value clears one.
type trainingTimesForm struct {
	Weekday            []string `json:"weekday"`
	Weekend            []string `json:"weekend"`
	WorkStart          string   `json:"work_start"`
	WorkEnd            string   `json:"work_end"`
	TypicalWeeklyHours float64  `json:"typical_weekly_hours"`
}

// normalize tidies the form. Its errors start with the field at fault.
func (f *trainingTimesForm) normalize() error {
	for _, l := range []struct {
		field string
		list  *[]string
	}{{"weekday", &f.Weekday}, {"weekend", &f.Weekend}} {
		out := []string{}
		for _, s := range *l.list {
			if strings.TrimSpace(s) == "" {
				continue
			}
			t, err := clockTime(s)
			if err != nil {
				return fmt.Errorf("%s: %w", l.field, err)
			}
			if t < firstUsual || t > lastUsual {
				return fmt.Errorf("%s: %s is outside %s to %s, when the plan can hold a workout", l.field, t, firstUsual, lastUsual)
			}
			out = append(out, t)
		}
		slices.Sort(out)
		out = slices.Compact(out)
		if len(out) > maxUsualTimes {
			return fmt.Errorf("%s: at most %d times", l.field, maxUsualTimes)
		}
		*l.list = out
	}
	for _, w := range []struct {
		field string
		at    *string
	}{{"work_start", &f.WorkStart}, {"work_end", &f.WorkEnd}} {
		if *w.at = strings.TrimSpace(*w.at); *w.at == "" {
			continue
		}
		t, err := clockTime(*w.at)
		if err != nil {
			return fmt.Errorf("%s: %w", w.field, err)
		}
		*w.at = t
	}
	switch {
	case f.WorkStart == "" && f.WorkEnd != "":
		return fmt.Errorf("work_start: needed with work_end; clear both for no set hours")
	case f.WorkEnd == "" && f.WorkStart != "":
		return fmt.Errorf("work_end: needed with work_start; clear both for no set hours")
	case f.WorkStart != "" && f.WorkEnd <= f.WorkStart:
		return fmt.Errorf("work_end: must be later than work_start; for nights, use the shift calendar")
	}
	// Written so that NaN fails too.
	if !(f.TypicalWeeklyHours >= 0 && f.TypicalWeeklyHours <= maxWeeklyHours) {
		return fmt.Errorf("typical_weekly_hours: must be between 0 and %.0f", maxWeeklyHours)
	}
	f.TypicalWeeklyHours = round1(f.TypicalWeeklyHours)
	return nil
}

func clockTime(s string) (string, error) {
	t, err := time.Parse("15:04", strings.TrimSpace(s))
	if err != nil {
		return "", fmt.Errorf("%q is not a time like 17:30", s)
	}
	return t.Format("15:04"), nil
}

func (a *API) trainingTimesFor(uid int) trainingTimesForm {
	u := a.userByID(uid)
	f := trainingTimesForm{Weekday: []string{}, Weekend: []string{},
		WorkStart: u.WorkStart, WorkEnd: u.WorkEnd, TypicalWeeklyHours: u.TypicalWeeklyHours}
	if t := a.S.Preferences(uid).TrainingTimes; t != nil {
		f.Weekday = append(f.Weekday, t.Weekday...)
		f.Weekend = append(f.Weekend, t.Weekend...)
	}
	return f
}

func (a *API) trainingTimes(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, a.trainingTimesFor(userID(r)))
}

func (a *API) saveTrainingTimes(w http.ResponseWriter, r *http.Request) {
	uid := userID(r)
	var f trainingTimesForm
	if !readBody(r, &f) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid request"})
		return
	}
	if err := f.normalize(); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	p, err := a.S.ReadPreferences(uid)
	if err != nil {
		readFailed(w, uid, err)
		return
	}
	if err := a.S.SetWorkHours(uid, f.WorkStart, f.WorkEnd, f.TypicalWeeklyHours); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Could not save"})
		return
	}
	p.TrainingTimes = nil
	if len(f.Weekday)+len(f.Weekend) > 0 {
		p.TrainingTimes = &TrainingTimes{Weekday: f.Weekday, Weekend: f.Weekend}
	}
	a.S.SavePreferences(uid, p)
	writeJSON(w, http.StatusOK, a.trainingTimesFor(uid))
}
