package internal

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strconv"
)

func (a *API) prsReady(w http.ResponseWriter) bool {
	if a.PRs == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Personal records are not available"})
		return false
	}
	return true
}

func prsFailed(w http.ResponseWriter, err error) {
	log.Printf("prs: %v", err)
	writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Something went wrong"})
}

func prsRefused(w http.ResponseWriter, msg string) {
	writeJSON(w, http.StatusBadRequest, map[string]string{"error": msg})
}

// prList is the page: every tracker, hidden ones marked, with its results.
func (a *API) prList(w http.ResponseWriter, r *http.Request) {
	if !a.prsReady(w) {
		return
	}
	uid := userID(r)
	trackers, err := a.prTrackers(uid)
	if err != nil {
		prsFailed(w, err)
		return
	}
	hidden, err := a.PRs.HiddenPRs(uid)
	if err != nil {
		prsFailed(w, err)
		return
	}
	results, err := a.PRs.ListPRResults(uid)
	if err != nil {
		prsFailed(w, err)
		return
	}
	tests, customs, now := a.allTests(uid), a.customs(uid), a.S.Now()
	out := []PRView{}
	for _, t := range trackers {
		v := buildPRView(t, prEntries(t, results, tests, customs), now)
		v.Hidden, v.LinkLabel = slices.Contains(hidden, t.Key), t.linkLabel(customs)
		out = append(out, v)
	}
	writeJSON(w, http.StatusOK, map[string]any{"trackers": out})
}

// prResultCreate logs a result. A mistyped one is deleted and logged again.
func (a *API) prResultCreate(w http.ResponseWriter, r *http.Request) {
	if !a.prsReady(w) {
		return
	}
	uid := userID(r)
	var body struct {
		Tracker string             `json:"tracker"`
		Date    string             `json:"date"`
		Value   float64            `json:"value"` // in the tracker's unit; 0 = add up the parts
		Parts   map[string]float64 `json:"parts"`
		Name    string             `json:"name"`
		Notes   string             `json:"notes"`
		Apply   bool               `json:"apply"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		prsRefused(w, "Could not read the result: "+err.Error())
		return
	}
	trackers, err := a.prTrackers(uid)
	if err != nil {
		prsFailed(w, err)
		return
	}
	i := slices.IndexFunc(trackers, func(t PRTracker) bool { return t.Key == body.Tracker })
	if i < 0 {
		prsRefused(w, fmt.Sprintf("tracker: %q is not one of your PRs", body.Tracker))
		return
	}
	t := trackers[i]
	res := PRResult{Tracker: t.Key, Date: body.Date, Value: body.Value, Parts: body.Parts,
		Name: body.Name, Notes: body.Notes, Applied: body.Apply && t.feedsPredictions()}
	if err := res.normalize(t); err != nil {
		prsRefused(w, err.Error())
		return
	}
	existing, err := a.PRs.ListPRResults(uid)
	if err != nil {
		prsFailed(w, err)
		return
	}
	others := prEntries(t, existing, a.allTests(uid), a.customs(uid))
	res.ID = a.S.NextID()
	if err := a.PRs.SavePRResult(uid, res); err != nil {
		prsFailed(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"id": res.ID, "note": prNote(t, res.Value, others),
		"changes": a.afterLinkedPR(uid, t, res.Applied),
	})
}

// afterLinkedPR does what logging the linked test would have done: update the
// reference race predictions use, and give a block its baseline. It returns
// what changed.
func (a *API) afterLinkedPR(uid int, t PRTracker, applied bool) []string {
	changes := []string{}
	if t.Link == nil {
		return changes
	}
	if applied {
		before := a.S.Refs(uid)
		// Recomputed rather than set: an old race logged today must not
		// replace a newer result.
		a.recomputeRefs(uid, TestRunTT)
		after := a.S.Refs(uid)
		if after.RunRefTimeS != before.RunRefTimeS || after.RunRefDistanceM != before.RunRefDistanceM {
			if after.RunRefTimeS > 0 {
				changes = append(changes, fmt.Sprintf("Run reference → %.2f mi in %s",
					MetresToMiles(after.RunRefDistanceM), FormatDuration(int(after.RunRefTimeS))))
			}
		}
		changes = append(changes, a.refitRunExponent(uid)...)
	}
	a.refreshBlockBenchmarks(uid)
	return changes
}

func (a *API) prResultDelete(w http.ResponseWriter, r *http.Request) {
	if !a.prsReady(w) {
		return
	}
	uid := userID(r)
	id, _ := strconv.Atoi(r.PathValue("id"))
	results, err := a.PRs.ListPRResults(uid)
	if err != nil {
		prsFailed(w, err)
		return
	}
	i := slices.IndexFunc(results, func(x PRResult) bool { return x.ID == id })
	if i < 0 {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "id: no such PR result"})
		return
	}
	trackers, err := a.prTrackers(uid)
	if err != nil {
		prsFailed(w, err)
		return
	}
	if err := a.PRs.DeletePRResult(uid, id); err != nil {
		prsFailed(w, err)
		return
	}
	for _, t := range trackers {
		if t.Key == results[i].Tracker {
			a.afterLinkedPR(uid, t, results[i].Applied)
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

// prTrackerSave creates a custom tracker, or changes the one in the path.
func (a *API) prTrackerSave(w http.ResponseWriter, r *http.Request) {
	if !a.prsReady(w) {
		return
	}
	uid := userID(r)
	var t PRTracker
	if err := json.NewDecoder(r.Body).Decode(&t); err != nil {
		prsRefused(w, "Could not read the PR: "+err.Error())
		return
	}
	own, err := a.PRs.ListPRTrackers(uid)
	if err != nil {
		prsFailed(w, err)
		return
	}
	var old *PRTracker
	status := http.StatusCreated
	if p := r.PathValue("id"); p != "" {
		id, _ := strconv.Atoi(p)
		i := slices.IndexFunc(own, func(x PRTracker) bool { return x.ID == id })
		if i < 0 {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "id: no such custom PR"})
			return
		}
		old, status = &own[i], http.StatusOK
	} else if len(own) >= maxPRTrackers {
		prsRefused(w, fmt.Sprintf("at most %d custom PRs", maxPRTrackers))
		return
	}
	if err := t.Validate(old, a.customs(uid), a.S.NextID); err != nil {
		prsRefused(w, err.Error())
		return
	}
	if old != nil {
		t.ID = old.ID
		if t.ValueType != old.ValueType {
			results, err := a.PRs.ListPRResults(uid)
			if err != nil {
				prsFailed(w, err)
				return
			}
			if slices.ContainsFunc(results, func(x PRResult) bool { return x.Tracker == old.Key }) {
				prsRefused(w, "value_type: this PR already has results, so what it measures cannot change")
				return
			}
		}
	} else {
		t.ID = a.S.NextID()
	}
	t.Key, t.Custom = PRTrackerKey(t.ID), true
	if err := a.PRs.SavePRTracker(uid, t); err != nil {
		prsFailed(w, err)
		return
	}
	a.recomputePRRefs(uid, old, &t)
	writeJSON(w, status, t)
}

// recomputePRRefs puts the run reference right when a tracker that could have
// set it is relinked or deleted.
func (a *API) recomputePRRefs(uid int, old, now *PRTracker) {
	if old == nil || !old.feedsPredictions() {
		return
	}
	if now != nil && now.Link != nil && *now.Link == *old.Link {
		return
	}
	results, err := a.PRs.ListPRResults(uid)
	if err != nil {
		log.Printf("prs: recomputing references: %v", err)
		return
	}
	// now is nil after a delete, when the results are gone too.
	if now == nil || slices.ContainsFunc(results, func(x PRResult) bool { return x.Tracker == old.Key && x.Applied }) {
		a.recomputeRefs(uid, TestRunTT)
	}
}

func (a *API) prTrackerDelete(w http.ResponseWriter, r *http.Request) {
	if !a.prsReady(w) {
		return
	}
	uid := userID(r)
	id, _ := strconv.Atoi(r.PathValue("id"))
	own, err := a.PRs.ListPRTrackers(uid)
	if err != nil {
		prsFailed(w, err)
		return
	}
	i := slices.IndexFunc(own, func(x PRTracker) bool { return x.ID == id })
	if i < 0 {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "id: no such custom PR"})
		return
	}
	results, err := a.PRs.ListPRResults(uid)
	if err != nil {
		prsFailed(w, err)
		return
	}
	if err := a.PRs.DeletePRTracker(uid, id); err != nil {
		prsFailed(w, err)
		return
	}
	// Only when one of its results may have been the reference: recomputing
	// clears a reference that no test set.
	if slices.ContainsFunc(results, func(x PRResult) bool { return x.Tracker == own[i].Key && x.Applied }) {
		a.recomputePRRefs(uid, &own[i], nil)
	}
	w.WriteHeader(http.StatusNoContent)
}

// prHide takes a PR off the page, or puts it back. Its results are kept.
func (a *API) prHide(w http.ResponseWriter, r *http.Request) {
	if !a.prsReady(w) {
		return
	}
	uid := userID(r)
	var body struct {
		Key    string `json:"key"`
		Hidden bool   `json:"hidden"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		prsRefused(w, "Could not read the request: "+err.Error())
		return
	}
	trackers, err := a.prTrackers(uid)
	if err != nil {
		prsFailed(w, err)
		return
	}
	if !slices.ContainsFunc(trackers, func(t PRTracker) bool { return t.Key == body.Key }) {
		prsRefused(w, fmt.Sprintf("key: %q is not one of your PRs", body.Key))
		return
	}
	if err := a.PRs.SetPRHidden(uid, body.Key, body.Hidden); err != nil {
		prsFailed(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"key": body.Key, "hidden": body.Hidden})
}
