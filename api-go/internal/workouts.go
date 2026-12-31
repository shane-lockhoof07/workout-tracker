package internal

import (
	"fmt"
	"log"
	"slices"
	"sort"
	"sync"
	"time"
)

// Workouts logged on the phone.
//
// The phone has the exercises, sets, reps and weights; the watch has the time,
// the heart rate and so the load. One workout recorded on both is one activity:
// whichever arrives second joins the first, matched by when they happened. The
// phone's sets always win over what the watch guessed.
//
// A log is saved as the workout goes, so a phone that dies loses nothing. The
// phone picks its id and counts its changes (Rev), which makes every save safe
// to repeat over a bad connection, and an old one harmless.
//
// The HTTP side is in workouts_http.go.

// WorkoutLog is one workout as the phone logs it.
type WorkoutLog struct {
	ID        string `json:"id"`
	SessionID int    `json:"session_id,omitempty"`
	Title     string `json:"title"`
	// Description is the plan's text, kept so it can be read without signal.
	Description string        `json:"description,omitempty"`
	StartedAt   time.Time     `json:"started_at"`
	FinishedAt  *time.Time    `json:"finished_at,omitempty"`
	Rev         int64         `json:"rev"`
	Exercises   []LogExercise `json:"exercises"`
	// ActivityID is the activity it became. The server sets it.
	ActivityID int `json:"activity_id,omitempty"`
	// MaxDismissed are the lifts, by exerciseKey, whose suggested max from
	// these sets was turned down. The server sets it.
	MaxDismissed []string `json:"max_dismissed,omitempty"`
	// Separate is the athlete saying no watch recording belongs to it.
	Separate bool `json:"separate,omitempty"`
	// Feel and Feedback are what the athlete said about the workout as they
	// finished it, for the planner writing their next week. Feel is one of
	// workoutFeels, or empty; Feedback is their own words.
	Feel     string `json:"feel,omitempty"`
	Feedback string `json:"feedback,omitempty"`
}

// workoutFeels are the answers to "how did it feel?" on the finish sheet.
var workoutFeels = []string{"too_easy", "about_right", "too_hard"}

// maxFeedback caps the athlete's note on a workout. The phone stops typing
// at the same length.
const maxFeedback = 2000

// workoutFeedback is what the athlete said about one finished workout.
type workoutFeedback struct{ Feel, Text string }

// addTo puts the feedback on a session as the planner's brief describes it.
func (f workoutFeedback) addTo(m map[string]any) {
	if f.Feel != "" {
		m["feel"] = f.Feel
	}
	if f.Text != "" {
		m["feedback"] = f.Text
	}
}

// feedbackByActivity is the athlete's feedback on their finished workouts, by
// the activity each became. The activity keeps its id when the watch's
// recording joins it, so the link holds.
func feedbackByActivity(logs []WorkoutLog) map[int]workoutFeedback {
	out := map[int]workoutFeedback{}
	for _, l := range logs {
		if l.ActivityID != 0 && (l.Feel != "" || l.Feedback != "") {
			out[l.ActivityID] = workoutFeedback{Feel: l.Feel, Text: l.Feedback}
		}
	}
	return out
}

// LogExercise is one exercise and its sets.
type LogExercise struct {
	Name  string `json:"name"`
	Group string `json:"group,omitempty"` // exercises done in rotation share one
	Tag   string `json:"tag,omitempty"`   // "A", "B1"
	RestS int    `json:"rest_s,omitempty"`
	Note  string `json:"note,omitempty"`
	// Each marks reps counted per side.
	Each bool `json:"each,omitempty"`
	// SwappedFrom is the planned exercise this one replaced. SwapUndone is
	// the athlete asking for it back (progress.go).
	SwappedFrom string   `json:"swapped_from,omitempty"`
	SwapUndone  bool     `json:"swap_undone,omitempty"`
	Sets        []LogSet `json:"sets"`
	// Last is what they did last time, for the screen only.
	Last *LastTime `json:"last,omitempty"`
}

// LogSet is one set: filled in from the plan, then as it was done.
type LogSet struct {
	Reps     int     `json:"reps"`
	WeightKg float64 `json:"weight_kg"`
	Seconds  int     `json:"seconds,omitempty"` // a held set
	Planned  bool    `json:"planned,omitempty"`
	// What was asked for, kept apart from what was done.
	TargetReps    int        `json:"target_reps,omitempty"`
	TargetSeconds int        `json:"target_seconds,omitempty"`
	TargetKg      float64    `json:"target_kg,omitempty"`
	Done          bool       `json:"done"`
	DoneAt        *time.Time `json:"done_at,omitempty"`
}

// LastTime is the sets of an exercise on the last day it was done.
type LastTime struct {
	Date string        `json:"date"`
	Sets []StrengthSet `json:"sets"`
}

// WorkoutStore keeps the logs.
type WorkoutStore interface {
	ListWorkoutLogs(uid int) ([]WorkoutLog, error) // newest first
	SaveWorkoutLog(uid int, l WorkoutLog) error
	DeleteWorkoutLog(uid int, id string) error
}

// MemWorkouts is the demo's, lost on exit.
type MemWorkouts struct {
	mu   sync.Mutex
	logs map[int]map[string]WorkoutLog
}

func NewMemWorkouts() *MemWorkouts { return &MemWorkouts{logs: map[int]map[string]WorkoutLog{}} }

func (m *MemWorkouts) ListWorkoutLogs(uid int) ([]WorkoutLog, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []WorkoutLog{}
	for _, l := range m.logs[uid] {
		out = append(out, l)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].StartedAt.After(out[j].StartedAt) })
	return out, nil
}

func (m *MemWorkouts) SaveWorkoutLog(uid int, l WorkoutLog) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.logs[uid] == nil {
		m.logs[uid] = map[string]WorkoutLog{}
	}
	m.logs[uid][l.ID] = l
	return nil
}

func (m *MemWorkouts) DeleteWorkoutLog(uid int, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.logs[uid], id)
	return nil
}

// trainingLock serialises the writers that replace an athlete's whole list of
// activities: without it a workout finished during a sync would be dropped by
// the sync's older copy of the list. The unlock may be called twice.
func (a *API) trainingLock(uid int) func() {
	m, _ := a.root().training.LoadOrStore(uid, &sync.Mutex{})
	mu := m.(*sync.Mutex)
	mu.Lock()
	return sync.OnceFunc(mu.Unlock)
}

func (a *API) workoutLogs(uid int) []WorkoutLog {
	if a.Workouts == nil {
		return nil
	}
	logs, err := a.Workouts.ListWorkoutLogs(uid)
	if err != nil {
		log.Printf("workouts: user %d: %v", uid, err)
	}
	return logs
}

// --- matching the phone to the watch -------------------------------------------

// sameWorkoutGap is how far apart the two may start and still be one workout
// even if they barely overlap: the watch started late, or stopped early.
const sameWorkoutGap = 20 * time.Minute

func activityEnd(a Activity) time.Time {
	return a.StartTime.Add(time.Duration(a.DurationS) * time.Second)
}

// sameWorkout is whether two recordings are of one workout: they overlap for
// at least half of the shorter, or start close together.
func sameWorkout(a, b Activity) bool {
	if a.Sport != "strength" || b.Sport != "strength" {
		return false
	}
	start, end := a.StartTime, activityEnd(a)
	if b.StartTime.After(start) {
		start = b.StartTime
	}
	if e := activityEnd(b); e.Before(end) {
		end = e
	}
	overlap := end.Sub(start)
	shorter := time.Duration(min(a.DurationS, b.DurationS)) * time.Second
	return overlap > 0 && overlap*2 >= shorter || a.StartTime.Sub(b.StartTime).Abs() <= sameWorkoutGap
}

// phoneActivities are the ids of activities that came from the phone.
func (a *API) phoneActivities(uid int) (map[int]bool, error) {
	out := map[int]bool{}
	if a.Workouts == nil {
		return out, nil
	}
	logs, err := a.Workouts.ListWorkoutLogs(uid)
	if err != nil {
		return nil, err
	}
	for _, l := range logs {
		if l.ActivityID != 0 {
			out[l.ActivityID] = true
		}
	}
	return out, nil
}

// joinWatch puts a new watch recording onto the phone's activity for the same
// workout, if there is exactly one waiting for it.
func joinWatch(existing []Activity, in Activity, phone map[int]bool) bool {
	at := -1
	for i, x := range existing {
		if !phone[x.ID] || x.GarminActivityID != 0 || x.Archived || !sameWorkout(x, in) {
			continue
		}
		if at >= 0 {
			return false // two it could be: the athlete is asked
		}
		at = i
	}
	if at < 0 {
		return false
	}
	existing[at] = joined(existing[at], in)
	return true
}

// joined is one activity from both sides. The watch supplies the time, heart
// rate and load; the sets, the name and the link to the plan are the phone's.
func joined(phone, watch Activity) Activity {
	out := watch
	out.ID, out.Name, out.StrengthSets = phone.ID, phone.Name, phone.StrengthSets
	if phone.PlannedSessionID != nil {
		out.PlannedSessionID, out.LinkSource, out.LinkConfidence = phone.PlannedSessionID, phone.LinkSource, phone.LinkConfidence
	}
	return out
}

// UnmatchedWorkout is a logged workout and the watch recordings from the same
// day that might be it.
type UnmatchedWorkout struct {
	Log        WorkoutLog `json:"log"`
	Activity   Activity   `json:"activity"`
	Candidates []Activity `json:"candidates"`
}

// unmatched are the last two weeks' logs with no watch recording joined, where
// the watch recorded some strength work that day.
func (a *API) unmatched(uid int, logs []WorkoutLog) []UnmatchedWorkout {
	acts := a.activitiesLive(uid)
	byID, phone := map[int]Activity{}, map[int]bool{}
	for _, x := range acts {
		byID[x.ID] = x
	}
	for _, l := range logs {
		phone[l.ActivityID] = true
	}
	since := a.S.Now().AddDate(0, 0, -14)
	out := []UnmatchedWorkout{}
	for _, l := range logs {
		mine, ok := byID[l.ActivityID]
		if !ok || l.Separate || mine.GarminActivityID != 0 || l.StartedAt.Before(since) {
			continue
		}
		u := UnmatchedWorkout{Log: l, Activity: mine}
		for _, x := range acts {
			if x.Sport == "strength" && x.GarminActivityID != 0 && !phone[x.ID] &&
				LocalDate(x.StartTime) == LocalDate(mine.StartTime) {
				u.Candidates = append(u.Candidates, x)
			}
		}
		if len(u.Candidates) > 0 {
			out = append(out, u)
		}
	}
	return out
}

// matchWatch joins a log's activity to the watch recording the athlete chose.
// The caller holds the athlete's lock and has checked both exist.
func (a *API) matchWatch(uid, phoneID, watchID int) error {
	acts, sessions, err := a.readTraining(uid)
	if err != nil {
		return err
	}
	acts, sessions = slices.Clone(acts), slices.Clone(sessions)
	mi := slices.IndexFunc(acts, func(x Activity) bool { return x.ID == phoneID })
	wi := slices.IndexFunc(acts, func(x Activity) bool { return x.ID == watchID })
	if prev := acts[wi].PlannedSessionID; prev != nil {
		for i := range sessions {
			if sessions[i].ID != *prev {
				continue
			}
			if acts[mi].PlannedSessionID == nil { // the log was not from the plan: keep the watch's link
				sessions[i].LinkedActivity = &phoneID
			} else if *acts[mi].PlannedSessionID != *prev {
				releaseSession(&sessions[i])
			}
		}
		a.S.SetSessions(uid, sessions)
	}
	acts[mi] = joined(acts[mi], acts[wi])
	acts = slices.Delete(acts, wi, wi+1)
	SortActivities(acts)
	a.S.ReplaceActivities(uid, acts, []int{watchID})
	return nil
}

// releaseSession undoes a session's link to an activity.
func releaseSession(s *PlannedSession) {
	s.LinkedActivity, s.Status, s.LinkNote = nil, "planned", ""
	restoreSessionDate(s)
}

// --- finishing -----------------------------------------------------------------

// logSets are the sets that were done, as an activity stores them.
func logSets(l WorkoutLog) []StrengthSet {
	var out []StrengthSet
	num := map[string]int{}
	for _, e := range l.Exercises {
		for _, s := range e.Sets {
			if !s.Done {
				continue
			}
			num[e.Name]++
			out = append(out, StrengthSet{ID: len(out) + 1, Exercise: e.Name, SetNum: num[e.Name],
				Reps: s.Reps, WeightKg: s.WeightKg, Seconds: s.Seconds, Source: "user"})
		}
	}
	return out
}

// logEnd is when the workout ended: when the athlete said, unless that is long
// after the last set, as when the phone went into a bag unfinished.
func logEnd(l WorkoutLog) time.Time {
	end := *l.FinishedAt
	var last time.Time
	for _, e := range l.Exercises {
		for _, s := range e.Sets {
			if s.Done && s.DoneAt != nil && s.DoneAt.After(last) {
				last = *s.DoneAt
			}
		}
	}
	if last.After(l.StartedAt) && end.Sub(last) > 30*time.Minute {
		return last.Add(5 * time.Minute)
	}
	return end
}

// doneShare is how the workout compares with its plan. Only planned sets are
// counted, so extra work cannot hide what was left out.
func doneShare(l WorkoutLog) (status, note string) {
	planned, done := 0, 0
	for _, e := range l.Exercises {
		for _, s := range e.Sets {
			if s.Planned {
				planned++
				if s.Done {
					done++
				}
			}
		}
	}
	if planned == 0 || float64(done) >= (1-modifiedLoadDelta)*float64(planned) {
		return "completed", "Logged on your phone."
	}
	return "modified", fmt.Sprintf("Logged on your phone: %d of %d planned sets done.", done, planned)
}

// finishWorkout turns a finished log into an activity, or joins it to the
// watch's if that arrived first, and marks the planned session done. The
// caller holds the athlete's lock.
func (a *API) finishWorkout(uid int, l WorkoutLog) (WorkoutLog, error) {
	acts, sessions, err := a.readTraining(uid)
	if err != nil {
		return l, err
	}
	phone, err := a.phoneActivities(uid)
	if err != nil {
		return l, err
	}
	acts, sessions = slices.Clone(acts), slices.Clone(sessions)
	mine := Activity{UserID: uid, Sport: "strength", StartTime: l.StartedAt.Local(),
		DurationS: max(60, int(logEnd(l).Sub(l.StartedAt).Seconds())),
		Name:      l.Title, Intensity: "moderate", LinkSource: "none", StrengthSets: logSets(l)}
	if i := slices.IndexFunc(sessions, func(s PlannedSession) bool { return s.ID == l.SessionID && l.SessionID != 0 }); i >= 0 && sessions[i].Intensity != "" {
		mine.Intensity = sessions[i].Intensity
	}
	mine.Vectors = ScoreVectors(mine.Sport, mine.Intensity, mine.DurationS/60, 0, a.S.Refs(uid).WeightKg, 0)
	mine.Contrib = ScoreContrib(mine.Sport, mine.Vectors)

	at, watches := -1, 0
	for i, x := range acts {
		if x.Sport != "strength" || x.Archived || phone[x.ID] {
			continue
		}
		if x.GarminActivityID == 0 && x.StartTime.Equal(mine.StartTime) {
			at, watches = i, 1 // saved by an attempt that failed before the log was
			break
		}
		if x.GarminActivityID != 0 && !hasUserEdits(x.StrengthSets) && sameWorkout(mine, x) {
			at, watches = i, watches+1
		}
	}
	if watches == 1 {
		mine.ID = acts[at].ID
		if acts[at].GarminActivityID != 0 {
			mine = joined(mine, acts[at])
		}
		acts[at] = mine
	} else { // none, or several, and then the athlete is asked
		mine.ID = a.S.NextID()
		acts = append(acts, mine)
		at = len(acts) - 1
	}
	l.ActivityID = mine.ID
	a.linkLog(uid, l, acts, sessions, at)
	return l, nil
}

// linkLog ties the log's activity to its planned session, taking the session
// over from any other activity, and saves both.
func (a *API) linkLog(uid int, l WorkoutLog, acts []Activity, sessions []PlannedSession, at int) {
	si := slices.IndexFunc(sessions, func(s PlannedSession) bool { return s.ID == l.SessionID && l.SessionID != 0 })
	if si >= 0 {
		id, sid := acts[at].ID, sessions[si].ID
		if prev := acts[at].PlannedSessionID; prev != nil && *prev != sid {
			for i := range sessions { // the watch's guess gives way to the one they opened
				if sessions[i].ID == *prev {
					releaseSession(&sessions[i])
				}
			}
		}
		for i := range acts {
			if i != at && acts[i].PlannedSessionID != nil && *acts[i].PlannedSessionID == sid {
				acts[i].PlannedSessionID, acts[i].LinkSource, acts[i].LinkConfidence = nil, "none", 0
			}
		}
		acts[at].PlannedSessionID, acts[at].LinkSource, acts[at].LinkConfidence = &sid, "user", 1
		sessions[si].LinkedActivity = &id
		sessions[si].Status, sessions[si].LinkNote = doneShare(l)
		moveSessionToActivity(&sessions[si], acts[at])
	}
	SortActivities(acts)
	a.S.SetActivities(uid, acts)
	if si >= 0 {
		a.S.SetSessions(uid, sessions)
	}
}

func (a *API) sessionByID(uid, id int) *PlannedSession {
	if id == 0 {
		return nil
	}
	for _, s := range a.S.Sessions(uid) {
		if s.ID == id {
			return &s
		}
	}
	return nil
}
