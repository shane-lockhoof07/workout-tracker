package internal

import (
	"log"
	"net/http"
	"slices"
	"strconv"
	"time"
)

func maintenanceFailed(w http.ResponseWriter, err error) {
	log.Printf("maintenance: %v", err)
	writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Something went wrong"})
}

func (a *API) maintenanceReady(w http.ResponseWriter) bool {
	if a.Maintenance == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "Maintenance is not available"})
		return false
	}
	return true
}

// maintenanceList serves GET /api/maintenance: every job and where it stands,
// and the Garmin gear one can count.
func (a *API) maintenanceList(w http.ResponseWriter, r *http.Request) {
	if !a.maintenanceReady(w) {
		return
	}
	uid := userID(r)
	items, gear, err := a.maintenanceFor(uid)
	if err != nil {
		maintenanceFailed(w, err)
		return
	}
	type choice struct {
		ID      string `json:"id"`
		Name    string `json:"name"`
		Kind    string `json:"kind"`
		Retired bool   `json:"retired"`
	}
	choices := []choice{}
	for _, g := range gear {
		choices = append(choices, choice{g.ID, g.Name, g.Kind, g.Retired})
	}
	unit := "mi"
	if a.userByID(uid).Units == "metric" {
		unit = "km"
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "gear": choices, "distance_unit": unit})
}

// doneAt is when a job was done: now for today, or else the end of the day
// given, as what was ridden that day most likely came before.
func (a *API) doneAt(date string) (time.Time, string) {
	now := a.S.Now()
	if date == "" || date == LocalDate(now) {
		return now, ""
	}
	d, err := time.ParseInLocation("2006-01-02", date, time.Local)
	if err != nil {
		return now, "date: must be a day, such as 2026-05-31"
	}
	if d.After(now) {
		return now, "date: is in the future"
	}
	return d.AddDate(0, 0, 1).Add(-time.Second), ""
}

// maintenanceSave serves POST /api/maintenance and PUT /api/maintenance/{id}.
// A new job also takes "last_done", the day counting starts from.
func (a *API) maintenanceSave(w http.ResponseWriter, r *http.Request) {
	if !a.maintenanceReady(w) {
		return
	}
	uid := userID(r)
	var in struct {
		MaintenanceItem
		LastDone string `json:"last_done"`
	}
	in.Indoor = true
	if !readBody(r, &in) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Could not read the request"})
		return
	}
	m := in.MaintenanceItem
	problem := m.check()
	var old *MaintenanceItem
	if r.PathValue("id") != "" {
		var ok bool
		if old, _, ok = a.maintenanceItem(w, r); !ok {
			return
		}
		m.ID, m.Since, m.NotifiedAt = old.ID, old.Since, old.NotifiedAt
	} else {
		var wrong string
		if m.Since, wrong = a.doneAt(in.LastDone); problem == "" && wrong != "" {
			problem = "last_done" + wrong[len("date"):]
		}
		m.ID = a.S.NextID()
	}
	// Gear that has left Garmin may stay on a job that already counted it.
	if m.GearID != "" && problem == "" && (old == nil || old.GearID != m.GearID) {
		gear, err := a.Maintenance.Gear(uid)
		if err != nil {
			maintenanceFailed(w, err)
			return
		}
		if !slices.ContainsFunc(gear, func(g Gear) bool { return g.ID == m.GearID }) {
			problem = "gear_id: not among your Garmin gear"
		}
	}
	if problem != "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": problem})
		return
	}
	if err := a.Maintenance.SaveMaintenanceItem(uid, m); err != nil {
		maintenanceFailed(w, err)
		return
	}
	a.maintenanceList(w, r)
}

// maintenanceItem finds the job a request is about, and its place in the list.
// It has answered when it returns false.
func (a *API) maintenanceItem(w http.ResponseWriter, r *http.Request) (*MaintenanceItem, *MaintenanceView, bool) {
	id, _ := strconv.Atoi(r.PathValue("id"))
	views, _, err := a.maintenanceFor(userID(r))
	if err != nil {
		maintenanceFailed(w, err)
		return nil, nil, false
	}
	for _, v := range views {
		if v.ID == id {
			return &v.MaintenanceItem, &v, true
		}
	}
	writeJSON(w, http.StatusNotFound, map[string]string{"error": "id: no such job"})
	return nil, nil, false
}

func (a *API) maintenanceDelete(w http.ResponseWriter, r *http.Request) {
	if !a.maintenanceReady(w) {
		return
	}
	id, _ := strconv.Atoi(r.PathValue("id"))
	if err := a.Maintenance.DeleteMaintenanceItem(userID(r), id); err != nil {
		maintenanceFailed(w, err)
		return
	}
	a.maintenanceList(w, r)
}

// maintenanceDone serves POST /api/maintenance/{id}/done {"date"}: the job is
// done, today when no date is given, and counting starts again.
func (a *API) maintenanceDone(w http.ResponseWriter, r *http.Request) {
	if !a.maintenanceReady(w) {
		return
	}
	var in struct {
		Date string `json:"date"`
	}
	if !readBody(r, &in) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Could not read the request"})
		return
	}
	uid := userID(r)
	m, v, ok := a.maintenanceItem(w, r)
	if !ok {
		return
	}
	at, problem := a.doneAt(in.Date)
	if problem == "" && LocalDate(at) < v.Since {
		problem = "date: is before the last time"
	}
	if problem != "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": problem})
		return
	}
	// What had counted by then, which for an earlier day is less than now.
	used, err := a.maintenanceUsedBy(uid, *m, at)
	if err == nil {
		err = a.Maintenance.AddMaintenanceDone(uid, MaintenanceDone{ID: a.S.NextID(), ItemID: m.ID, At: at, Used: used})
	}
	if err == nil {
		err = a.Maintenance.MarkMaintenanceNotified(uid, m.ID, nil)
	}
	if err != nil {
		maintenanceFailed(w, err)
		return
	}
	a.maintenanceList(w, r)
}

// maintenanceUsedBy is what a job had counted by a moment.
func (a *API) maintenanceUsedBy(uid int, m MaintenanceItem, at time.Time) (float64, error) {
	history, err := a.Maintenance.MaintenanceHistory(uid)
	if err != nil {
		return 0, err
	}
	gear, err := a.Maintenance.Gear(uid)
	if err != nil {
		return 0, err
	}
	acts := slices.DeleteFunc(slices.Clone(a.activitiesLive(uid)), func(x Activity) bool { return x.StartTime.After(at) })
	v := maintenanceViews([]MaintenanceItem{m}, history, gear, acts, "", at)
	return v[0].Used, nil
}

// maintenanceUndo serves DELETE /api/maintenance/{id}/done: the last time was a
// slip, and counting goes on from the time before.
func (a *API) maintenanceUndo(w http.ResponseWriter, r *http.Request) {
	if !a.maintenanceReady(w) {
		return
	}
	uid := userID(r)
	m, _, ok := a.maintenanceItem(w, r)
	if !ok {
		return
	}
	history, err := a.Maintenance.MaintenanceHistory(uid)
	if err != nil {
		maintenanceFailed(w, err)
		return
	}
	i := slices.IndexFunc(history, func(d MaintenanceDone) bool { return d.ItemID == m.ID })
	if i < 0 {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "It has not been marked as done"})
		return
	}
	err = a.Maintenance.DeleteMaintenanceDone(uid, history[i].ID)
	if err == nil {
		// Whoever undoes it is looking at it, and needs no reminder.
		now := a.S.Now()
		err = a.Maintenance.MarkMaintenanceNotified(uid, m.ID, &now)
	}
	if err != nil {
		maintenanceFailed(w, err)
		return
	}
	a.maintenanceList(w, r)
}
