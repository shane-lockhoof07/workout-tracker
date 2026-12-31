package internal_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"workout-tracker/demo"
	"workout-tracker/internal"
)

type calendarCall struct {
	Start, End string
	Sessions   []struct {
		ID                int
		Title, Start, End string
	}
}

// calendarApp is an app whose calendar service gives this answer.
func calendarApp(t *testing.T, now time.Time, answer map[string]any) (*internal.API, *demo.MemStore, *calendarCall) {
	t.Helper()
	got := &calendarCall{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/google/sync" || r.URL.Query().Get("user_id") != "1" {
			t.Errorf("unexpected call to %s", r.URL)
		}
		*got = calendarCall{}
		json.NewDecoder(r.Body).Decode(got)
		json.NewEncoder(w).Encode(answer)
	}))
	t.Cleanup(srv.Close)
	st := demo.NewStore(now, nil)
	st.SetNow(now)
	st.OnlySessions(1, nil)
	return &internal.API{S: st, Garmin: &internal.GarminClient{BaseURL: srv.URL, HTTP: srv.Client()}}, st, got
}

func TestBusyTimesFromTheCalendarAreKeptOutOfThePlan(t *testing.T) {
	now := time.Date(2026, 12, 21, 9, 0, 0, 0, time.Local)
	at := func(day, hour, min int) string {
		return time.Date(2026, 12, day, hour, min, 0, 0, time.Local).UTC().Format(time.RFC3339)
	}
	a, st, _ := calendarApp(t, now, map[string]any{"connected": true, "busy": []map[string]string{
		{"start": at(26, 0, 0), "end": at(28, 0, 0)},    // a trip: all of Saturday and Sunday
		{"start": at(22, 17, 30), "end": at(22, 19, 0)}, // an evening
		{"start": at(20, 22, 0), "end": at(21, 1, 0)},   // began yesterday
	}})
	old := internal.CalendarBlock{UserID: 1, ID: 9, Date: "2026-12-15", StartTime: "18:00", EndTime: "19:00", Busy: true}
	gone := internal.CalendarBlock{UserID: 1, ID: 10, Date: "2026-12-24", StartTime: "18:00", EndTime: "19:00", Busy: true}
	st.SetBlocks(1, []internal.CalendarBlock{old, gone})

	res, err := a.SyncCalendar(1)
	if err != nil || !res.Connected || res.Busy != 4 {
		t.Fatalf("%+v %v", res, err)
	}
	var got []string
	for _, b := range st.Blocks(1) {
		got = append(got, b.Date[5:]+" "+b.StartTime+"-"+b.EndTime)
	}
	want := []string{"12-15 18:00-19:00", "12-21 00:00-01:00", "12-22 17:30-19:00", "12-26 00:00-23:59", "12-27 00:00-23:59"}
	if !slices.Equal(got, want) {
		t.Fatalf("\n got %v\nwant %v", got, want)
	}
	for _, w := range internal.Availability(now, now.AddDate(0, 0, 7), internal.User{ID: 1}, nil, st.Blocks(1)) {
		if w.Date == "2026-12-26" || w.Date == "2026-12-27" {
			t.Errorf("free on the trip: %+v", w)
		}
		if w.Date == "2026-12-22" && w.Start < "19:00" && w.End > "17:30" {
			t.Errorf("free during the evening: %+v", w)
		}
	}
}

func TestOnlyWorkStillInThePlanGoesOnTheCalendar(t *testing.T) {
	now := time.Date(2026, 12, 21, 9, 0, 0, 0, time.Local)
	a, st, got := calendarApp(t, now, map[string]any{"connected": true})
	s := func(id int, date, status string, archived bool) internal.PlannedSession {
		return internal.PlannedSession{ID: id, UserID: 1, Date: date, StartTime: "06:15", DurationMin: 75, Sport: "run",
			Title: "Tempo", Description: "private", Status: status, Archived: archived}
	}
	noTime := s(7, "2026-12-23", "planned", false)
	noTime.StartTime = ""
	st.OnlySessions(1, []internal.PlannedSession{s(1, "2026-12-22", "planned", false), s(2, "2026-12-21", "completed", false),
		s(3, "2026-12-21", "missed", false), s(4, "2026-12-22", "planned", true), s(5, "2026-12-20", "completed", false),
		s(6, "2027-06-01", "planned", false), noTime})
	if _, err := a.SyncCalendar(1); err != nil {
		t.Fatal(err)
	}
	var ids []int
	for _, x := range got.Sessions {
		ids = append(ids, x.ID)
		if x.ID != 1 {
			continue
		}
		start, _ := time.Parse(time.RFC3339, x.Start)
		end, _ := time.Parse(time.RFC3339, x.End)
		if !start.Equal(time.Date(2026, 12, 22, 6, 15, 0, 0, time.Local)) || end.Sub(start) != 75*time.Minute || x.Title != "Tempo" {
			t.Errorf("%+v", x)
		}
	}
	slices.Sort(ids)
	if !slices.Equal(ids, []int{1, 2}) {
		t.Errorf("sent %v", ids)
	}
}

func TestSomeoneWithNoCalendarKeepsTheirBlocks(t *testing.T) {
	now := time.Date(2026, 12, 21, 9, 0, 0, 0, time.Local)
	a, st, _ := calendarApp(t, now, map[string]any{"connected": false, "busy": []any{}})
	before := st.Blocks(1)
	if res, err := a.SyncCalendar(1); err != nil || res.Connected || !slices.Equal(before, st.Blocks(1)) {
		t.Errorf("%+v %v", res, err)
	}
}

func TestTurningACalendarOffClearsItsBusyTimesAtOnce(t *testing.T) {
	now := time.Date(2026, 12, 21, 9, 0, 0, 0, time.Local)
	var calls []string
	var sent struct{ Counted map[string]bool }
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.URL.Path)
		if r.URL.Path == "/google/calendars" {
			json.NewDecoder(r.Body).Decode(&sent)
		}
		json.NewEncoder(w).Encode(map[string]any{"connected": true, "busy": []any{}})
	}))
	defer srv.Close()
	st := demo.NewStore(now, nil)
	st.SetNow(now)
	st.SetBlocks(1, []internal.CalendarBlock{{UserID: 1, ID: 1, Date: "2026-12-24", StartTime: "18:00", EndTime: "19:00", Busy: true}})
	a := &internal.API{S: st, Garmin: &internal.GarminClient{BaseURL: srv.URL, HTTP: srv.Client()}}
	choose := func(body string) int {
		w := httptest.NewRecorder()
		a.CalendarChoose(w, internal.WithUser(httptest.NewRequest("POST", "/api/calendar/calendars", strings.NewReader(body)), 1))
		return w.Code
	}
	if code := choose(`{}`); code != http.StatusBadRequest || len(calls) != 0 {
		t.Errorf("nothing to change: %d %v", code, calls)
	}
	if code := choose(`{"counted":{"hers@group.calendar.google.com":false}}`); code != http.StatusOK {
		t.Fatalf("answered %d", code)
	}
	if on, named := sent.Counted["hers@group.calendar.google.com"]; on || !named || !slices.Equal(calls, []string{"/google/calendars", "/google/sync"}) {
		t.Errorf("sent %v to %v", sent, calls)
	}
	if left := st.Blocks(1); len(left) != 0 {
		t.Errorf("still busy: %+v", left)
	}
}

func TestTheCalendarCallbackOnlySendsTheBrowserHome(t *testing.T) {
	a := &internal.API{Auth: internal.DefaultAuthConfig(nil)}
	for query, want := range map[string]string{
		"?code=4%2Fabc&state=x%26y": "/workouts/account?calendar_code=4%2Fabc&calendar_state=x%26y",
		"?error=access_denied":      "/workouts/account?calendar_error=1",
	} {
		w := httptest.NewRecorder()
		a.CalendarCallback(w, httptest.NewRequest("GET", "/api/calendar/callback"+query, nil))
		if got := w.Header().Get("Location"); got != want {
			t.Errorf("%q: %q", query, got)
		}
	}
}
