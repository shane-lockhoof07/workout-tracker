package internal

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Google Calendar: busy times come in as calendar blocks, which every plan
// already works around, and planned workouts go out to a calendar of their own.
//
// service-garmin holds the sign-in and talks to Google
// (service-garmin/app/google_calendar.py). It is told what the calendar should
// hold and works out what to change.

const (
	// calendarDays is how far ahead both directions look. Google answers
	// about busy times for a few months at most.
	calendarDays = 56
	// calendarKeep is how long past busy times stay on the calendar.
	calendarKeep = 30
)

type calendarSession struct {
	ID    int    `json:"id"`
	Title string `json:"title"`
	Start string `json:"start"`
	End   string `json:"end"`
}

type busyTime struct {
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`
}

// calendarSessions is what belongs on the calendar between two dates: work
// still to do or done, not what was missed or archived.
func calendarSessions(sessions []PlannedSession, from, to string) []calendarSession {
	out := []calendarSession{}
	for _, s := range sessions {
		if s.Archived || s.Status == "missed" || s.DurationMin <= 0 || s.Date < from || s.Date >= to {
			continue
		}
		start, err := time.ParseInLocation("2006-01-02 15:04", s.Date+" "+s.StartTime, time.Local)
		if err != nil {
			continue
		}
		out = append(out, calendarSession{s.ID, s.Title, start.Format(time.RFC3339),
			start.Add(time.Duration(s.DurationMin) * time.Minute).Format(time.RFC3339)})
	}
	return out
}

// busyBlocks turns busy times into blocks, one for each day they touch: a
// trip is one stretch to Google and several days to a plan.
func busyBlocks(uid int, busy []busyTime) []CalendarBlock {
	var out []CalendarBlock
	for _, b := range busy {
		start, end := b.Start.In(time.Local), b.End.In(time.Local)
		for start.Before(end) {
			y, m, d := start.Date()
			midnight := time.Date(y, m, d+1, 0, 0, 0, 0, time.Local)
			until := end.Format("15:04")
			if !end.Before(midnight) {
				until = "23:59"
			}
			out = append(out, CalendarBlock{UserID: uid, Date: start.Format("2006-01-02"),
				StartTime: start.Format("15:04"), EndTime: until, Busy: true, Label: "Busy"})
			start = midnight
		}
	}
	return out
}

// CalendarSync is what one pass did.
type CalendarSync struct {
	Connected bool `json:"connected"`
	// Busy counts the days ahead with something on them, Changed the workouts
	// added, moved or removed.
	Busy    int `json:"busy_days"`
	Changed int `json:"changed"`
}

// syncCalendar brings both sides up to date. Someone who has not connected a
// calendar has nothing to do, which is not an error.
func (a *API) syncCalendar(uid int) (CalendarSync, error) {
	var res CalendarSync
	if a.Garmin == nil {
		return res, nil
	}
	y, m, d := a.S.Now().In(time.Local).Date()
	from := time.Date(y, m, d, 0, 0, 0, 0, time.Local)
	to := from.AddDate(0, 0, calendarDays)
	today := from.Format("2006-01-02")
	// A session missing here is taken off the athlete's calendar.
	sessions, err := a.S.ReadSessions(uid)
	if err != nil {
		return res, notRead(uid, err)
	}
	var out struct {
		Connected bool       `json:"connected"`
		Busy      []busyTime `json:"busy"`
		Changed   int        `json:"changed"`
	}
	err = a.Garmin.service("POST", "google/sync", uid, nil, map[string]any{
		"start": from.Format(time.RFC3339), "end": to.Format(time.RFC3339),
		"sessions": calendarSessions(sessions, today, to.Format("2006-01-02")),
	}, &out)
	if err != nil || !out.Connected {
		return res, err
	}

	oldest := from.AddDate(0, 0, -calendarKeep).Format("2006-01-02")
	stored, err := a.S.ReadBlocks(uid)
	if err != nil {
		return res, notRead(uid, err)
	}
	var blocks []CalendarBlock
	for _, b := range stored {
		if b.Date >= oldest && b.Date < today {
			blocks = append(blocks, b)
		}
	}
	days := map[string]bool{}
	for _, b := range busyBlocks(uid, out.Busy) {
		if b.Date >= today { // one that began yesterday is kept from then
			blocks = append(blocks, b)
			days[b.Date] = true
		}
	}
	slices.SortStableFunc(blocks, func(x, y CalendarBlock) int {
		return strings.Compare(x.Date+x.StartTime+x.EndTime, y.Date+y.StartTime+y.EndTime)
	})
	for i := range blocks {
		blocks[i].ID = i + 1
	}
	if !slices.Equal(blocks, stored) {
		if err := a.S.SetBlocks(uid, blocks); err != nil {
			return res, fmt.Errorf("busy times were not saved")
		}
	}
	return CalendarSync{Connected: true, Busy: len(days), Changed: out.Changed}, nil
}

// RunCalendar is the scheduled pass, on every tick so a workout moved in the
// app is moved on the phone's calendar soon after.
func (s *Scheduler) RunCalendar(uid int) {
	run := JobRun{Job: "calendar_sync", UserID: uid, StartedAt: time.Now()}
	defer func() {
		if rec := recover(); rec != nil {
			run.FinishedAt, run.Err = time.Now(), fmt.Sprintf("panic: %v", rec)
			s.record(run)
		}
	}()
	res, err := s.api.syncCalendar(uid)
	run.FinishedAt = time.Now()
	switch {
	case err != nil:
		run.Err = err.Error()
	case res.Changed > 0:
		run.OK, run.Detail = true, fmt.Sprintf("%d workouts changed on the calendar", res.Changed)
	default:
		return // the ordinary case, not worth a line every quarter of an hour
	}
	s.record(run)
}

func (a *API) calendarReady(w http.ResponseWriter) bool {
	if a.Garmin == nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Google Calendar is not set up on the server"})
		return false
	}
	return true
}

func (a *API) calendarStatus(w http.ResponseWriter, r *http.Request) {
	out := map[string]any{"configured": false}
	if a.Garmin != nil {
		if err := a.Garmin.service("GET", "google/status", userID(r), nil, nil, &out); err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// calendarStart gives the address of Google's consent page.
func (a *API) calendarStart(w http.ResponseWriter, r *http.Request) {
	if !a.calendarReady(w) {
		return
	}
	var out struct {
		URL string `json:"url"`
	}
	if err := a.Garmin.service("POST", "google/start", userID(r), nil, nil, &out); err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// calendarCallback is the address registered with Google. Like
// withingsCallback it only hands the browser its own code back inside the app.
func (a *API) calendarCallback(w http.ResponseWriter, r *http.Request) {
	q, back := r.URL.Query(), url.Values{}
	if q.Get("code") != "" && q.Get("state") != "" {
		back.Set("calendar_code", q.Get("code"))
		back.Set("calendar_state", q.Get("state"))
	} else {
		back.Set("calendar_error", "1")
	}
	http.Redirect(w, r, a.Auth.CookiePath+"account?"+back.Encode(), http.StatusSeeOther)
}

func (a *API) calendarFinish(w http.ResponseWriter, r *http.Request) {
	if !a.calendarReady(w) {
		return
	}
	var in struct {
		Code  string `json:"code"`
		State string `json:"state"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.Code == "" || in.State == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid request"})
		return
	}
	uid := userID(r)
	var out map[string]any
	err := a.Garmin.service("POST", "google/finish", uid, nil, in, &out)
	a.audit(r, "calendar.connect", "user", strconv.Itoa(uid), map[string]any{"ok": err == nil})
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	a.calendarSyncNow(w, r)
}

func (a *API) calendarSyncNow(w http.ResponseWriter, r *http.Request) {
	if !a.calendarReady(w) {
		return
	}
	res, err := a.syncCalendar(userID(r))
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// calendarList names the calendars they could count as busy, asked of Google
// each time.
func (a *API) calendarList(w http.ResponseWriter, r *http.Request) {
	if !a.calendarReady(w) {
		return
	}
	var out map[string]any
	if err := a.Garmin.service("GET", "google/calendars", userID(r), nil, nil, &out); err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// calendarChoose saves which calendars count, then syncs, so that the busy
// times of one turned off are gone when it answers.
func (a *API) calendarChoose(w http.ResponseWriter, r *http.Request) {
	if !a.calendarReady(w) {
		return
	}
	var in struct {
		Counted map[string]bool `json:"counted"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || len(in.Counted) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "counted: say which calendars to change"})
		return
	}
	var out map[string]any
	if err := a.Garmin.service("POST", "google/calendars", userID(r), nil, in, &out); err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	a.calendarSyncNow(w, r)
}

// calendarDisconnect forgets the sign-in and the busy times that came with
// it, so plans stop working around a calendar no longer read.
func (a *API) calendarDisconnect(w http.ResponseWriter, r *http.Request) {
	if !a.calendarReady(w) {
		return
	}
	uid := userID(r)
	var out map[string]any
	err := a.Garmin.service("POST", "google/disconnect", uid, nil, nil, &out)
	if err == nil {
		err = a.S.SetBlocks(uid, nil)
	}
	a.audit(r, "calendar.disconnect", "user", strconv.Itoa(uid), map[string]any{"ok": err == nil})
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, out)
}
