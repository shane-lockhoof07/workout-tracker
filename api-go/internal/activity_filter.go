package internal

import (
	"log"
	"net/http"
	"time"
)

// ActivityFilter picks some of an athlete's activities. The zero value is all
// of them.
type ActivityFilter struct {
	ID       int       // only this one
	Sport    string    // only this sport
	Since    time.Time // only those that started then or later
	Archived *bool     // only the archived ones, or only the rest
	Limit    int       // the newest so many
	// Brief leaves Vectors, Contrib and StrengthSets empty: most of what an
	// activity takes to read, and no use for what was done and how long.
	// Never save an activity read this way.
	Brief bool
}

// Match says whether an activity is one the filter asks for, for stores that
// keep them in memory. Limit and Brief are theirs to apply.
func (f ActivityFilter) Match(x Activity) bool {
	return (f.ID == 0 || x.ID == f.ID) && (f.Sport == "" || x.Sport == f.Sport) &&
		!x.StartTime.Before(f.Since) && (f.Archived == nil || x.Archived == *f.Archived)
}

// activityByID is one activity, archived or not, or nil if there is no such.
func (a *API) activityByID(uid, id int) (*Activity, error) {
	if id == 0 {
		return nil, nil
	}
	found, err := a.S.FindActivities(uid, ActivityFilter{ID: id, Limit: 1})
	if err != nil || len(found) == 0 {
		return nil, err
	}
	return &found[0], nil
}

// activitiesBrief is activitiesLive without the scores and sets. As there, a
// failed read is logged and leaves nothing.
func (a *API) activitiesBrief(uid int) []Activity {
	acts, err := a.S.FindActivities(uid, ActivityFilter{Archived: new(false), Brief: true})
	if err != nil {
		log.Printf("activities: user %d: %v", uid, err)
		return []Activity{}
	}
	return acts
}

func activitiesFailed(w http.ResponseWriter, uid int, err error) {
	log.Printf("activities: user %d: %v", uid, err)
	writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Your activities could not be read. Try again."})
}
