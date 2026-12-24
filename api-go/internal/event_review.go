package internal

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// How an event went, in the athlete's own words.
//
// Compliance says whether a plan was followed; only the athlete can say
// whether it worked on the day. The app asks once an event is over, and what
// they write goes to the planner with the weeks after it. A race's time is not
// part of the review: it is logged as a PR result, which already ranks it and
// can feed the predictions, and is only looked up here.

const (
	// eventReviewDays is how long after an event the app still asks. Later
	// than this it can be added, but not without going to look for it.
	eventReviewDays = 28
	maxEventReview  = 4000
	// What the planner reads: the latest few, cut short, since a small model
	// loses the week's own facts behind a long history.
	briefEventReviews   = 3
	briefEventReviewLen = 600
)

// reviewDue says whether to ask the athlete how an event went.
func reviewDue(e Event, today string) bool {
	return e.Review == nil && eventIsPast(e, today) &&
		max(e.Date, e.EndDate) >= addDays(today, -eventReviewDays)
}

// raceRecords is what it takes to find an event's PR, read once for many
// events. Empty when PRs are not available.
type raceRecords struct {
	trackers []PRTracker
	results  []PRResult
	tests    []TestResult
	customs  []CustomProtocol
}

func (a *API) raceRecords(uid int) raceRecords {
	if a.PRs == nil {
		return raceRecords{}
	}
	trackers, err := a.prTrackers(uid)
	if err != nil {
		log.Printf("events: reading PRs: %v", err)
		return raceRecords{}
	}
	results, err := a.PRs.ListPRResults(uid)
	if err != nil {
		log.Printf("events: reading PR results: %v", err)
		return raceRecords{}
	}
	return raceRecords{trackers, results, a.allTests(uid), a.customs(uid)}
}

// forEvent is the PR a race counts toward and the result logged for it on its
// own days. Both are empty for an event that is not a race at a tracked
// distance.
func (r raceRecords) forEvent(e Event) (key, result string) {
	i := slices.IndexFunc(r.trackers, func(t PRTracker) bool {
		// The default triathlon PRs are named after the event kinds.
		return t.Key == e.Kind || (e.Kind == "run" && len(e.SubEvents) == 1 && t.Link != nil &&
			t.Link.Kind == TestRunTT && t.Link.sameDistance(e.SubEvents[0].DistanceM))
	})
	if i < 0 {
		return "", ""
	}
	t, best := r.trackers[i], 0.0
	for _, x := range prEntries(t, r.results, r.tests, r.customs) {
		if x.Date >= e.Date && x.Date <= max(e.Date, e.EndDate) && (best == 0 || t.better(x.Value, best)) {
			best = x.Value
		}
	}
	if best > 0 {
		result = t.display(best)
	}
	return t.Key, result
}

// pastEventReviews is how the athlete's latest events went, newest first, for
// the planner. Nil when they have not said.
func (a *API) pastEventReviews(uid int) []map[string]any {
	today := a.S.Now().Format("2006-01-02")
	var reviewed []Event
	for _, e := range a.S.Events(uid) {
		// A review can outlive its date: a race postponed after it was written.
		if e.Review != nil && *e.Review != "" && e.Date <= today {
			reviewed = append(reviewed, e)
		}
	}
	if len(reviewed) == 0 {
		return nil
	}
	sort.SliceStable(reviewed, func(i, j int) bool { return reviewed[i].Date > reviewed[j].Date })
	records := a.raceRecords(uid)
	var out []map[string]any
	for _, e := range reviewed[:min(len(reviewed), briefEventReviews)] {
		m := map[string]any{"name": e.Name, "kind": e.Kind, "date": e.Date,
			"review": clip(*e.Review, briefEventReviewLen)}
		for _, t := range a.S.Targets(uid) {
			if t.EventID == e.ID && t.Active && t.Discipline == "" {
				m["target_time"] = FormatDuration(t.TargetTimeS)
			}
		}
		if _, result := records.forEvent(e); result != "" {
			m["result"] = result
		}
		out = append(out, m)
	}
	return out
}

// eventReview serves PUT /api/events/{id}/review. An empty review means there
// is nothing to say, and stops the app asking.
func (a *API) eventReview(w http.ResponseWriter, r *http.Request) {
	uid := userID(r)
	id, _ := strconv.Atoi(r.PathValue("id"))
	var body struct {
		Review *string `json:"review"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Could not read the review: " + err.Error()})
		return
	}
	if body.Review == nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "review: say how it went, or send it empty"})
		return
	}
	review := strings.TrimSpace(*body.Review)
	if utf8.RuneCountInString(review) > maxEventReview {
		writeJSON(w, http.StatusBadRequest, map[string]string{
			"error": fmt.Sprintf("review: at most %d characters", maxEventReview)})
		return
	}
	found, err := a.S.SaveEventReview(uid, id, review)
	if err != nil {
		log.Printf("events: saving review: %v", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Something went wrong"})
		return
	}
	e := a.eventByID(uid, &id)
	if !found || e == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "id: no such event"})
		return
	}
	writeJSON(w, http.StatusOK, a.eventWithTargets(uid, *e))
}
