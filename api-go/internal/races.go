package internal

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Race results: the times an athlete has raced, with the best at each standard
// event picked out as a personal record.
//
// A race is what the training was for: a 5K PR set three years ago says where
// an athlete stands against a new goal in a way a threshold number does not.
// The PR is worked out from the results, so nobody has to mark one.

// RaceEvent is one event a result can be logged against.
type RaceEvent struct {
	Kind       string `json:"key"`
	Label      string `json:"label"`
	Discipline string `json:"discipline"` // run | triathlon | other
	// DistanceM is set for single-sport events, so a pace can be shown.
	DistanceM float64 `json:"distance_m,omitempty"`
}

// RaceOther is a race at no standard distance. It is kept and listed but has
// no PR, since two "other" races need not be comparable.
const RaceOther = "other"

// RaceEvents is the catalog, in the order the page lists PRs. Triathlon kinds
// match the event kinds in the calendar (frontend EVENT_KINDS).
var RaceEvents = []RaceEvent{
	{Kind: "run_mile", Label: "Mile", Discipline: "run", DistanceM: metresPerMile},
	{Kind: "run_5k", Label: "5K", Discipline: "run", DistanceM: 5000},
	{Kind: "run_10k", Label: "10K", Discipline: "run", DistanceM: 10000},
	{Kind: "run_15k", Label: "15K", Discipline: "run", DistanceM: 15000},
	{Kind: "run_10mi", Label: "10 mile", Discipline: "run", DistanceM: 10 * metresPerMile},
	{Kind: "run_half", Label: "Half marathon", Discipline: "run", DistanceM: 21097.5},
	{Kind: "run_marathon", Label: "Marathon", Discipline: "run", DistanceM: 42195},
	{Kind: "run_50k", Label: "50K", Discipline: "run", DistanceM: 50000},
	{Kind: "triathlon_sprint", Label: "Sprint triathlon", Discipline: "triathlon"},
	{Kind: "triathlon_olympic", Label: "Olympic triathlon", Discipline: "triathlon"},
	{Kind: "triathlon_70.3", Label: "70.3", Discipline: "triathlon"},
	{Kind: "triathlon_140.6", Label: "140.6", Discipline: "triathlon"},
	{Kind: RaceOther, Label: "Other", Discipline: "other"},
}

// RaceEventFor looks an event up by key.
func RaceEventFor(key string) (RaceEvent, bool) {
	for _, e := range RaceEvents {
		if e.Kind == key {
			return e, true
		}
	}
	return RaceEvent{}, false
}

// RaceResult is one race, as the athlete entered it.
type RaceResult struct {
	ID     int    `json:"id"`
	UserID int    `json:"user_id"`
	Event  string `json:"event"`
	Date   string `json:"date"`
	TimeS  int    `json:"time_s"`
	// Name is the race's own name; required for an "other" race, since the
	// event says nothing about what it was.
	Name  string `json:"name,omitempty"`
	Notes string `json:"notes,omitempty"`
}

// Limits on what is stored. The longest race in the catalog has a 17-hour
// cutoff, and multi-day events go in as "other", so 100 hours refuses only a
// typing slip.
const (
	maxRaceTimeS    = 100 * 3600
	maxRaceNameLen  = 120
	maxRaceNotesLen = 1000
)

// Validate tidies a result and says which field is wrong, if one is.
func (r *RaceResult) Validate() error {
	r.Event = strings.TrimSpace(r.Event)
	r.Name = strings.TrimSpace(r.Name)
	r.Notes = strings.TrimSpace(r.Notes)
	if _, ok := RaceEventFor(r.Event); !ok {
		return fmt.Errorf("event: %q is not one of the listed events", r.Event)
	}
	if _, err := time.Parse("2006-01-02", r.Date); err != nil {
		return fmt.Errorf("date: must be a date (YYYY-MM-DD)")
	}
	if r.TimeS <= 0 || r.TimeS > maxRaceTimeS {
		return fmt.Errorf("time_s: enter a finish time under %d hours", maxRaceTimeS/3600)
	}
	if r.Event == RaceOther && r.Name == "" {
		return fmt.Errorf("name: say what the race was")
	}
	if utf8.RuneCountInString(r.Name) > maxRaceNameLen {
		return fmt.Errorf("name: at most %d characters", maxRaceNameLen)
	}
	if utf8.RuneCountInString(r.Notes) > maxRaceNotesLen {
		return fmt.Errorf("notes: at most %d characters", maxRaceNotesLen)
	}
	return nil
}

// RacePR is the fastest result at one event.
type RacePR struct {
	RaceEvent        // its JSON key is "key"; the frontend reads "event"
	Event     string `json:"event"`
	ResultID  int    `json:"result_id"`
	Date      string `json:"date"`
	TimeS     int    `json:"time_s"`
	Name      string `json:"name,omitempty"`
	// AgeDays is how long ago it was set: an old PR is a weaker guide to what
	// the athlete can do now.
	AgeDays int `json:"age_days"`
	// Races is how many results there are at this event.
	Races int `json:"races"`
}

// RacePRs picks the fastest result at each standard event, in catalog order.
// A tie goes to the earlier race, which set the time first.
func RacePRs(results []RaceResult, now time.Time) []RacePR {
	best := map[string]RaceResult{}
	count := map[string]int{}
	for _, r := range results {
		if r.Event == RaceOther || r.TimeS <= 0 {
			continue
		}
		count[r.Event]++
		b, ok := best[r.Event]
		if !ok || r.TimeS < b.TimeS || (r.TimeS == b.TimeS && r.Date < b.Date) {
			best[r.Event] = r
		}
	}
	out := []RacePR{}
	for _, e := range RaceEvents {
		r, ok := best[e.Kind]
		if !ok {
			continue
		}
		age := 0
		if d, err := time.Parse("2006-01-02", r.Date); err == nil {
			age = max(0, int(now.Sub(d).Hours()/24))
		}
		out = append(out, RacePR{
			RaceEvent: e, Event: e.Kind, ResultID: r.ID, Date: r.Date, TimeS: r.TimeS, Name: r.Name,
			AgeDays: age, Races: count[e.Kind],
		})
	}
	return out
}

// racePRNote says what a new result did to the PR at its event, or nothing
// when it did not change it. others are the athlete's results before it.
func racePRNote(r RaceResult, others []RaceResult) string {
	if r.Event == RaceOther {
		return ""
	}
	e, _ := RaceEventFor(r.Event)
	var prev *RaceResult
	for i, o := range others {
		if o.Event != r.Event {
			continue
		}
		if prev == nil || o.TimeS < prev.TimeS || (o.TimeS == prev.TimeS && o.Date < prev.Date) {
			prev = &others[i]
		}
	}
	switch {
	case prev == nil:
		return fmt.Sprintf("First %s logged: %s is your PR", e.Label, FormatDuration(r.TimeS))
	case r.TimeS < prev.TimeS:
		return fmt.Sprintf("New %s PR: %s faster than %s (%s)", e.Label,
			FormatDuration(prev.TimeS-r.TimeS), FormatDuration(prev.TimeS), prev.Date)
	}
	return ""
}

// RaceStore keeps race results.
type RaceStore interface {
	ListRaceResults(uid int) ([]RaceResult, error) // newest first
	SaveRaceResult(uid int, r RaceResult) error
	DeleteRaceResult(uid, id int) (bool, error)
}

// MemRaces is the demo's, lost on exit.
type MemRaces struct {
	mu   sync.Mutex
	byID map[int]map[int]RaceResult
}

func NewMemRaces() *MemRaces { return &MemRaces{byID: map[int]map[int]RaceResult{}} }

func (m *MemRaces) ListRaceResults(uid int) ([]RaceResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []RaceResult{}
	for _, r := range m.byID[uid] {
		out = append(out, r)
	}
	// Newest first, as the database lists them.
	sort.Slice(out, func(i, j int) bool {
		return out[i].Date > out[j].Date || (out[i].Date == out[j].Date && out[i].ID > out[j].ID)
	})
	return out, nil
}

func (m *MemRaces) SaveRaceResult(uid int, r RaceResult) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.byID[uid] == nil {
		m.byID[uid] = map[int]RaceResult{}
	}
	r.UserID = uid
	m.byID[uid][r.ID] = r
	return nil
}

func (m *MemRaces) DeleteRaceResult(uid, id int) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.byID[uid][id]
	delete(m.byID[uid], id)
	return ok, nil
}

// --- routes -----------------------------------------------------------------

func (a *API) racesReady(w http.ResponseWriter) bool {
	if a.Races == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Race results are not available"})
		return false
	}
	return true
}

func racesFailed(w http.ResponseWriter, err error) {
	log.Printf("races: %v", err)
	writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Something went wrong"})
}

// raceList is the page: the catalog, every result newest first, and the PRs.
func (a *API) raceList(w http.ResponseWriter, r *http.Request) {
	if !a.racesReady(w) {
		return
	}
	rs, err := a.Races.ListRaceResults(userID(r))
	if err != nil {
		racesFailed(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"events": RaceEvents, "results": rs, "prs": RacePRs(rs, a.S.Now()),
	})
}

// raceCreate logs a result. A mistyped one is deleted and logged again.
func (a *API) raceCreate(w http.ResponseWriter, r *http.Request) {
	if !a.racesReady(w) {
		return
	}
	uid := userID(r)
	var body RaceResult
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Could not read the result: " + err.Error()})
		return
	}
	if err := body.Validate(); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	existing, err := a.Races.ListRaceResults(uid)
	if err != nil {
		racesFailed(w, err)
		return
	}
	body.ID, body.UserID = a.S.NextID(), uid
	if err := a.Races.SaveRaceResult(uid, body); err != nil {
		racesFailed(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"result": body, "pr_note": racePRNote(body, existing)})
}

func (a *API) raceDelete(w http.ResponseWriter, r *http.Request) {
	if !a.racesReady(w) {
		return
	}
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "id: not a race result"})
		return
	}
	ok, err := a.Races.DeleteRaceResult(userID(r), id)
	if err != nil {
		racesFailed(w, err)
		return
	}
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "id: no such race result"})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
