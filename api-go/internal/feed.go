package internal

// Connected apps and the feed they read.
//
// Another app of the athlete's (the morning newspaper) reads today's plan
// from GET /api/feed/today. Like the coaster's endpoint it is served only on
// the intake port, which the ingress never routes, and it authenticates with
// a token of its own rather than a session. The token decides whose plan it
// is and can do nothing else: not write, not read any other route.

import (
	"errors"
	"fmt"
	"log"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"workout-tracker/internal/auth"
)

// AppTokenPrefix marks a connected app's token, so one pasted in the wrong
// place is recognisable.
const AppTokenPrefix = "wta_"

func (a *API) listAppTokens(w http.ResponseWriter, r *http.Request) {
	list, err := a.Auth.Store.AppTokens(r.Context(), userID(r))
	if err != nil {
		log.Printf("app tokens: list: %v", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Something went wrong"})
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (a *API) createAppToken(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name string `json:"name"`
	}
	if !readBody(r, &in) || strings.TrimSpace(in.Name) == "" || len(in.Name) > 64 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Name the app (1-64 characters)"})
		return
	}
	name := strings.TrimSpace(in.Name)
	raw, err := auth.NewToken()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Something went wrong"})
		return
	}
	token, uid := AppTokenPrefix+raw, userID(r)
	id, err := a.Auth.Store.CreateAppToken(r.Context(), uid, name, auth.HashToken(token))
	if err != nil {
		log.Printf("app tokens: create: %v", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Something went wrong"})
		return
	}
	a.audit(r, "app_token.created", "app_token", strconv.Itoa(id), map[string]any{"user_id": uid, "name": name})
	// The only time the token is shown.
	writeJSON(w, http.StatusCreated, map[string]any{"id": id, "name": name, "token": token})
}

func (a *API) deleteAppToken(w http.ResponseWriter, r *http.Request) {
	uid := userID(r)
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "No such app"})
		return
	}
	err = a.Auth.Store.DeleteAppToken(r.Context(), uid, id)
	if errors.Is(err, ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "No such app"})
		return
	}
	if err != nil {
		log.Printf("app tokens: delete: %v", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Something went wrong"})
		return
	}
	a.audit(r, "app_token.deleted", "app_token", strconv.Itoa(id), map[string]any{"user_id": uid})
	w.WriteHeader(http.StatusNoContent)
}

// appUser authenticates a feed request: "Authorization: Bearer wta_...".
func (a *API) appUser(r *http.Request) (uid int, ok bool) {
	tok, found := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	tok = strings.TrimSpace(tok)
	if !found || !strings.HasPrefix(tok, AppTokenPrefix) || len(tok) > 100 || a.Auth == nil {
		return 0, false
	}
	uid, id, err := a.Auth.Store.AppByToken(r.Context(), auth.HashToken(tok))
	if err != nil {
		if !errors.Is(err, ErrNotFound) {
			log.Printf("feed: token lookup: %v", err)
		}
		return 0, false
	}
	a.Auth.Store.TouchAppToken(r.Context(), id, time.Now()) //nolint:errcheck
	return uid, true
}

// FeedSession is a planned session as another app prints it. It is its own
// type so that a field added to PlannedSession is not shared by accident:
// the athlete's notes, the load numbers and the results stay here.
type FeedSession struct {
	ID          int      `json:"id"`
	Title       string   `json:"title"`
	Sport       string   `json:"sport"`
	StartTime   string   `json:"start_time,omitempty"` // HH:MM
	DurationMin int      `json:"duration_min,omitempty"`
	Distance    string   `json:"distance,omitempty"` // as this app shows it: "5.0 mi"
	Description string   `json:"description,omitempty"`
	Exercises   []string `json:"exercises,omitempty"` // "Goblet squat, 3 x 8, 50 lb"
	Key         bool     `json:"key,omitempty"`
}

// feedToday is the token owner's plan for today and nothing else.
func (a *API) feedToday(w http.ResponseWriter, r *http.Request) {
	uid, ok := a.appUser(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "Unknown app token"})
		return
	}
	today := a.S.Now().Format("2006-01-02")
	out := []FeedSession{}
	for _, s := range a.sessionsLive(uid) {
		if s.Date != today {
			continue
		}
		out = append(out, FeedSession{ID: s.ID, Title: s.Title, Sport: s.Sport, StartTime: s.StartTime,
			DurationMin: s.DurationMin, Distance: feedDistance(s.DistanceM, s.Sport),
			Description: s.Description, Exercises: feedExercises(s.Blocks), Key: s.Key})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].StartTime < out[j].StartTime })
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"date": today, "sessions": out})
}

// feedDistance matches distance() in frontend/src/lib/format.js: yards for a
// swim or anything very short, miles otherwise.
func feedDistance(m float64, sport string) string {
	mi := m / 1609.344
	switch {
	case m <= 0:
		return ""
	case sport == "swim" || mi < 0.2:
		return fmt.Sprintf("%d yd", int(math.Round(m/0.9144)))
	case mi < 10:
		return fmt.Sprintf("%.1f mi", mi)
	}
	return fmt.Sprintf("%d mi", int(math.Round(mi)))
}

func feedExercises(blocks []StrengthBlock) []string {
	var out []string
	for _, b := range blocks {
		for _, e := range b.Exercises {
			line := e.Name
			switch {
			case b.Rounds > 0 && e.Reps != "":
				line += fmt.Sprintf(", %d x %s", b.Rounds, e.Reps)
			case e.Reps != "":
				line += ", " + e.Reps
			}
			if e.WeightLb > 0 {
				line += ", " + strconv.FormatFloat(e.WeightLb, 'f', -1, 64) + " lb"
			}
			out = append(out, line)
		}
	}
	return out
}
