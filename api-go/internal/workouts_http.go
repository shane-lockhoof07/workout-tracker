package internal

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// The workout screen's routes, and how a planned session is laid out on it.
// What a log means and where it goes is in workouts.go.

// exerciseKey matches an exercise's name however it was written: "Back Squats"
// and "back_squat" are one.
func exerciseKey(name string) string {
	k := strings.Join(strings.FieldsFunc(strings.ToLower(name), func(r rune) bool {
		return r == ' ' || r == '-' || r == '_'
	}), " ")
	if strings.HasSuffix(k, "s") && !strings.HasSuffix(k, "ss") {
		k = strings.TrimSuffix(k, "s")
	}
	return k
}

// lastTimes finds each exercise's most recent sets.
func lastTimes(acts []Activity) map[string]*LastTime {
	acts = slices.Clone(acts)
	SortActivities(acts) // newest first
	out := map[string]*LastTime{}
	for _, x := range acts {
		found := map[string]*LastTime{}
		for _, s := range x.StrengthSets {
			k := exerciseKey(s.Exercise)
			if s.Deleted || k == "" || out[k] != nil {
				continue
			}
			if found[k] == nil {
				found[k] = &LastTime{Date: LocalDate(x.StartTime)}
			}
			s.GarminOriginal = nil
			found[k].Sets = append(found[k].Sets, s)
		}
		for k, v := range found {
			out[k] = v
		}
	}
	return out
}

// repsRe reads a planned rep scheme: "8", "8-10", "10 ea", "30s ea".
var repsRe = regexp.MustCompile(`^\s*(\d+)(?:\s*-\s*\d+)?\s*(s\b|sec)?`)

func plannedSet(reps string) LogSet {
	m := repsRe.FindStringSubmatch(reps)
	if m == nil {
		return LogSet{}
	}
	n, _ := strconv.Atoi(m[1])
	if m[2] != "" {
		return LogSet{Seconds: n}
	}
	return LogSet{Reps: n}
}

// planExercises lays a session's blocks out as sets to count off. A planned
// weight is used as it is; where the plan has none, the next one up is offered
// when it has been earned, else last time's.
func planExercises(blocks []StrengthBlock, last map[string]*LastTime, moves map[string]MoveState) []LogExercise {
	out := []LogExercise{}
	for bi, b := range blocks {
		tags := strings.Split(b.Label, "/")
		for i, e := range b.Exercises {
			le := LogExercise{Name: e.Name, RestS: b.RestS, Note: e.Note, Last: last[exerciseKey(e.Name)],
				Each: strings.Contains(e.Reps, "ea")}
			if le.Name == "" {
				le.Name = "Exercise"
			}
			if le.RestS == 0 {
				le.RestS = 90
			}
			if len(b.Exercises) > 1 {
				le.Group = fmt.Sprint(bi + 1)
			}
			if i < len(tags) {
				le.Tag = clip(tags[i], maxLabel)
			}
			set := plannedSet(e.Reps)
			set.Planned, set.WeightKg = true, PoundsToKg(e.WeightLb)
			set.TargetReps, set.TargetSeconds = set.Reps, set.Seconds
			mv := moves[exerciseKey(e.Name)]
			if e.WeightLb == 0 && mv.Note != "" {
				set.WeightKg = mv.WeightKg
				le.Note = strings.TrimPrefix(le.Note+"; weight "+mv.Note, "; ")
			}
			for n := 0; n < max(1, b.Rounds); n++ {
				s := set
				if set.WeightKg == 0 && le.Last != nil {
					s.WeightKg = le.Last.Sets[min(n, len(le.Last.Sets)-1)].WeightKg
				}
				s.TargetKg = s.WeightKg
				le.Sets = append(le.Sets, s)
			}
			out = append(out, le)
		}
	}
	return out
}

func (a *API) workoutsReady(w http.ResponseWriter) bool {
	if a.Workouts == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Workout logging is not available"})
		return false
	}
	return true
}

func workoutsFailed(w http.ResponseWriter, err error) {
	log.Printf("workouts: %v", err)
	writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Something went wrong"})
}

// workouts is the workout screen's first page: one left running, the coming
// week's lifting, and any log the watch's recording was not matched to.
func (a *API) workouts(w http.ResponseWriter, r *http.Request) {
	if !a.workoutsReady(w) {
		return
	}
	uid := userID(r)
	logs, err := a.Workouts.ListWorkoutLogs(uid)
	if err != nil {
		workoutsFailed(w, err)
		return
	}
	var active *WorkoutLog
	recent := []WorkoutLog{}
	for i, l := range logs {
		if l.FinishedAt == nil && active == nil {
			active = &logs[i]
		} else if l.FinishedAt != nil && len(recent) < 5 {
			recent = append(recent, l)
		}
	}
	now := a.S.Now()
	from, to := now.AddDate(0, 0, -1).Format("2006-01-02"), now.AddDate(0, 0, 7).Format("2006-01-02")
	planned := []PlannedSession{}
	for _, s := range a.sessionsLive(uid) {
		if s.Sport == "strength" && !isDoneStatus(s.Status) && s.Date >= from && s.Date <= to {
			planned = append(planned, s)
		}
	}
	SortSessions(planned)
	writeJSON(w, http.StatusOK, map[string]any{"today": now.Format("2006-01-02"), "active": active,
		"planned": planned, "recent": recent, "unmatched": a.unmatched(uid, logs),
		"maxes": a.maxSuggestionsFor(uid, logs), "swaps": swapList(learnSwaps(finishedLogs(logs)))})
}

// workoutPlan is a session laid out to log, or an empty workout, with the
// exercises the athlete can add to it.
func (a *API) workoutPlan(w http.ResponseWriter, r *http.Request) {
	uid := userID(r)
	last := lastTimes(a.activitiesLive(uid))
	out := map[string]any{"title": "Strength", "exercises": []LogExercise{}, "description": ""}
	if v := r.URL.Query().Get("session_id"); v != "" {
		id, _ := strconv.Atoi(v)
		s := a.sessionByID(uid, id)
		if s == nil || s.Sport != "strength" {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "That workout is no longer in your plan"})
			return
		}
		out["title"], out["description"], out["session_id"] = s.Title, s.Description, s.ID
		user, logs := a.userByID(uid), finishedLogs(a.workoutLogs(uid))
		moves := nextMoves(logs, testedLifts(a.performanceFor(uid, user), logs), user.Units)
		out["exercises"] = planExercises(s.Blocks, last, moves)
	}
	known, seen := []LogExercise{}, map[string]bool{}
	for k, v := range last {
		seen[k] = true
		known = append(known, LogExercise{Name: v.Sets[0].Exercise, Last: v})
	}
	for _, list := range [][]move{lowerMoves, pushMoves, pullMoves, legExtras, coreMoves, armMoves, hingeMoves,
		{{name: "Back squat"}, {name: "Deadlift"}, {name: "Bench press"}, {name: "Barbell row"}}} {
		for _, m := range list {
			if k := exerciseKey(m.name); !seen[k] {
				seen[k] = true
				known = append(known, LogExercise{Name: m.name, Each: strings.Contains(m.reps, "ea"),
					Sets: []LogSet{plannedSet(m.reps)}})
			}
		}
	}
	sort.Slice(known, func(i, j int) bool { return strings.ToLower(known[i].Name) < strings.ToLower(known[j].Name) })
	out["known"] = known
	writeJSON(w, http.StatusOK, out)
}

var workoutIDRe = regexp.MustCompile(`^[A-Za-z0-9-]{8,64}$`)

// maxLabel caps an exercise's tag and group. A plan's block labels have no
// limit, so its tags are clipped to fit rather than refused.
const maxLabel = 100

// clip shortens s to at most n bytes without splitting a character.
func clip(s string, n int) string {
	for len(s) > n {
		_, size := utf8.DecodeLastRuneInString(s)
		s = s[:len(s)-size]
	}
	return s
}

// checkLog refuses what no phone would send, and tidies the rest.
func checkLog(l *WorkoutLog, now time.Time) error {
	l.Title = strings.TrimSpace(l.Title)
	if l.Title == "" {
		l.Title = "Strength"
	}
	soon := now.Add(15 * time.Minute) // a phone's clock may run ahead
	switch {
	case !workoutIDRe.MatchString(l.ID):
		return errors.New("bad workout id")
	case len(l.Title) > 300 || len(l.Description) > 20000 || len(l.Exercises) > 60:
		return errors.New("that workout is too long")
	case l.StartedAt.IsZero() || l.StartedAt.After(soon) || l.StartedAt.Before(now.AddDate(0, -1, 0)):
		return errors.New("the start time is not right")
	case l.FinishedAt != nil && (l.FinishedAt.Before(l.StartedAt) || l.FinishedAt.After(soon)):
		return errors.New("the finish time is not right")
	}
	if err := checkFeedback(&l.Feel, &l.Feedback); err != nil {
		return err
	}
	for i := range l.Exercises {
		e := &l.Exercises[i]
		e.Name, e.Last = strings.TrimSpace(e.Name), nil
		if e.Name == "" || len(e.Name) > 100 || len(e.SwappedFrom) > 100 || len(e.Note) > 500 || len(e.Sets) > 50 {
			return errors.New("each exercise needs a name, and at most 50 sets")
		}
		if len(e.Tag) > maxLabel || len(e.Group) > maxLabel {
			return fmt.Errorf("%s: the superset label is too long", e.Name)
		}
		for _, s := range e.Sets {
			if s.Reps < 0 || s.Reps > 1000 || s.WeightKg < 0 || s.WeightKg > 1000 || s.Seconds < 0 || s.Seconds > 4*3600 {
				return fmt.Errorf("%s: check the reps and weight", e.Name)
			}
		}
	}
	return nil
}

// checkFeedback refuses a feel the finish sheet does not offer, and a note
// longer than it lets through, and tidies the note.
func checkFeedback(feel, feedback *string) error {
	if *feel != "" && !slices.Contains(workoutFeels, *feel) {
		return errors.New("feel: choose too easy, about right or too hard")
	}
	*feedback = strings.TrimSpace(*feedback)
	if utf8.RuneCountInString(*feedback) > maxFeedback {
		return fmt.Errorf("feedback: at most %d characters", maxFeedback)
	}
	return nil
}

// workoutFeedback changes what the athlete said about a finished workout, and
// nothing else. A finished log is otherwise never saved again (saveWorkout),
// so feeling, or a note remembered later, needs its own way in.
func (a *API) workoutFeedback(w http.ResponseWriter, r *http.Request) {
	if !a.workoutsReady(w) {
		return
	}
	uid := userID(r)
	var in struct {
		Feel     string `json:"feel"`
		Feedback string `json:"feedback"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid request"})
		return
	}
	if err := checkFeedback(&in.Feel, &in.Feedback); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	defer a.trainingLock(uid)()
	logs, err := a.Workouts.ListWorkoutLogs(uid)
	if err != nil {
		workoutsFailed(w, err)
		return
	}
	at := slices.IndexFunc(logs, func(l WorkoutLog) bool { return l.ID == r.PathValue("id") && l.FinishedAt != nil })
	if at < 0 {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "No finished workout with that id"})
		return
	}
	l := logs[at]
	l.Feel, l.Feedback = in.Feel, in.Feedback
	if err := a.Workouts.SaveWorkoutLog(uid, l); err != nil {
		workoutsFailed(w, err)
		return
	}
	writeJSON(w, http.StatusOK, l)
}

// saveWorkout takes the phone's whole log each time. Finished, it becomes an
// activity, once.
func (a *API) saveWorkout(w http.ResponseWriter, r *http.Request) {
	if !a.workoutsReady(w) {
		return
	}
	uid := userID(r)
	var in WorkoutLog
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid request"})
		return
	}
	in.ID = r.PathValue("id")
	// The wall clock, not the store's: the demo's stands still.
	if err := checkLog(&in, time.Now()); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	defer a.trainingLock(uid)()
	logs, err := a.Workouts.ListWorkoutLogs(uid)
	if err != nil {
		workoutsFailed(w, err)
		return
	}
	in.ActivityID, in.Separate, in.MaxDismissed = 0, false, nil
	for _, old := range logs {
		if old.ID != in.ID {
			continue
		}
		if old.FinishedAt != nil { // a repeat of the save that finished it
			writeJSON(w, http.StatusOK, old)
			return
		}
		if in.Rev < old.Rev { // an old save, or another device is ahead
			writeJSON(w, http.StatusConflict, map[string]any{"error": "A newer copy is saved", "log": old})
			return
		}
	}
	if in.FinishedAt != nil {
		if len(logSets(in)) == 0 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "No sets are ticked off yet"})
			return
		}
		if in, err = a.finishWorkout(uid, in); err != nil {
			readFailed(w, uid, err)
			return
		}
	}
	if err := a.Workouts.SaveWorkoutLog(uid, in); err != nil {
		workoutsFailed(w, err)
		return
	}
	if in.FinishedAt != nil {
		a.refreshWeights(uid)
	}
	writeJSON(w, http.StatusOK, in)
}

// discardWorkout drops a workout that was never finished. A finished one is an
// activity, and is archived like any other.
func (a *API) discardWorkout(w http.ResponseWriter, r *http.Request) {
	if !a.workoutsReady(w) {
		return
	}
	uid := userID(r)
	defer a.trainingLock(uid)()
	logs, err := a.Workouts.ListWorkoutLogs(uid)
	if err != nil { // it might be a finished one
		workoutsFailed(w, err)
		return
	}
	for _, l := range logs {
		if l.ID == r.PathValue("id") && l.FinishedAt != nil {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "That workout is finished"})
			return
		}
	}
	if err := a.Workouts.DeleteWorkoutLog(uid, r.PathValue("id")); err != nil {
		workoutsFailed(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// matchWorkout is the athlete saying which watch recording a log belongs to,
// or, with activity_id 0, that none does.
func (a *API) matchWorkout(w http.ResponseWriter, r *http.Request) {
	if !a.workoutsReady(w) {
		return
	}
	uid := userID(r)
	var in struct {
		ActivityID int `json:"activity_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid request"})
		return
	}
	defer a.trainingLock(uid)()
	for _, u := range a.unmatched(uid, a.workoutLogs(uid)) {
		if u.Log.ID != r.PathValue("id") {
			continue
		}
		if in.ActivityID == 0 {
			u.Log.Separate = true
			if err := a.Workouts.SaveWorkoutLog(uid, u.Log); err != nil {
				workoutsFailed(w, err)
				return
			}
		} else if slices.ContainsFunc(u.Candidates, func(c Activity) bool { return c.ID == in.ActivityID }) {
			if err := a.matchWatch(uid, u.Log.ActivityID, in.ActivityID); err != nil {
				readFailed(w, uid, err)
				return
			}
		} else {
			break
		}
		writeJSON(w, http.StatusOK, u.Log)
		return
	}
	writeJSON(w, http.StatusConflict, map[string]string{"error": "That recording cannot be matched to this workout"})
}
