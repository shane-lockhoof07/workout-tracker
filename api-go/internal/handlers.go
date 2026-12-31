package internal

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"workout-tracker/internal/ai"
	"workout-tracker/internal/updater"
)

// Store is the interface the handlers need. In the demo it is backed by
// in-memory generated data; in production it is Postgres.
type Store interface {
	EditReads
	Users() []User
	Activities(userID int) []Activity
	// FindActivities is the part of that list a filter asks for, in the same
	// order. Unlike Activities it says when the read failed or was cut short.
	FindActivities(userID int, f ActivityFilter) ([]Activity, error)
	Metrics(userID int) []DailyMetric
	Plans(userID int) []Plan
	Sessions(userID int) []PlannedSession
	// SetSessions saves these sessions and leaves any others as they are.
	// ReplaceSessions also deletes the ones named in gone. SetActivities and
	// ReplaceActivities are the same for activities.
	SetSessions(userID int, s []PlannedSession)
	ReplaceSessions(userID int, s []PlannedSession, gone []int)
	Shifts(userID int) map[string]Shift
	SetShift(userID int, s Shift)
	// SetWorkHours saves an athlete's working day and usual training week,
	// and nothing else of their profile. Empty clears.
	SetWorkHours(userID int, start, end string, weeklyHours float64) error
	Blocks(userID int) []CalendarBlock
	SetBlocks(userID int, blocks []CalendarBlock) error
	Events(userID int) []Event
	SaveEvent(userID int, e Event) Event
	DeleteEvent(userID int, id int) bool
	// SaveEventReview says whether there was such an event. SaveEvent leaves
	// the review alone, so an edit from a stale page cannot lose it.
	SaveEventReview(userID int, id int, review string) (bool, error)
	Targets(userID int) []Target
	SaveTargets(userID int, eventID int, ts []Target)
	// PredictionReviews are the model's last review of each event. Saving one
	// replaces the event's last; it is best-effort, as the next weekly run
	// makes another.
	PredictionReviews(userID int) []StoredReview
	SavePredictionReview(userID int, r StoredReview)
	// DismissedFixes are the suggestions the athlete doesn't want. Dismissing one
	// again replaces it, and RestoreFix brings it back.
	DismissedFixes(userID int) ([]DismissedFix, error)
	DismissFix(userID int, d DismissedFix) error
	RestoreFix(userID, eventID int, fix string) error
	SetActivities(userID int, a []Activity)
	ReplaceActivities(userID int, a []Activity, gone []int)
	SetMetrics(userID int, m []DailyMetric)
	NextID() int
	Tests(userID int) []TestResult
	CustomProtocols(userID int) []CustomProtocol
	SaveCustomProtocol(userID int, c CustomProtocol) CustomProtocol
	DeleteCustomProtocol(userID int, id int) bool
	PinnedTests(userID int) []string
	SetTestPinned(userID int, kind string, pinned bool)
	// ArchivedTests are whole tests, standard or custom, taken out of the
	// library; their results are kept but treated as archived.
	ArchivedTests(userID int) []string
	SetTestArchived(userID int, kind string, archived bool)
	// Preferences are the athlete's standing instructions to the planner.
	Preferences(userID int) PlanPreferences
	SavePreferences(userID int, p PlanPreferences)
	AddPlan(userID int, p Plan)
	TrainingBlocks(userID int) []TrainingBlock
	SaveTrainingBlock(userID int, b TrainingBlock) TrainingBlock
	SaveTest(userID int, t TestResult) TestResult
	DeleteTest(userID int, id int) bool
	SetRefs(userID int, r AthleteRefs)
	Assessments(userID int) []ReadinessAssessment
	SaveAssessment(userID int, a ReadinessAssessment)
	Goals(userID int) []Goal
	SaveGoal(userID int, g Goal) Goal
	DeleteGoal(userID int, id int) bool
	Refs(userID int) AthleteRefs
	UpdateActivity(userID int, a Activity) bool
	// Laps are an activity's, or none if they have not been read yet.
	Laps(userID, activityID int) ([]Lap, error)
	// SaveLaps keeps laps read from Garmin. Best-effort: they can be read again.
	SaveLaps(userID, activityID int, laps []Lap)
	// Recording is an activity from moment to moment, or nil if it has not
	// been read yet. SaveRecording is best-effort, as for laps.
	Recording(userID, activityID int) (*Recording, error)
	SaveRecording(userID, activityID int, rec Recording)
	// BikeSetup is the athlete's trainer, and RideEdits what they said about
	// single rides' power, by activity.
	BikeSetup(userID int) BikeSetup
	SaveBikeSetup(userID int, b BikeSetup) error
	RideEdits(userID int) map[int]RideEdit
	SaveRideEdit(userID, activityID int, e RideEdit) error
	Now() time.Time
	// RecordUsage logs one model call. Best-effort: a failure here must never
	// fail the request that made the call.
	RecordUsage(u ModelUsage)
	// Usage returns recorded calls, newest first, capped at limit.
	Usage(userID, limit int) []ModelUsage
	// SaveFluidIntake records one coaster session. Returns false when the
	// session id has already been stored, which is how a retried POST stays
	// idempotent rather than double-counting the drink.
	SaveFluidIntake(f FluidIntake) (FluidIntake, bool)
	// FluidIntake returns rows on or after `since` (YYYY-MM-DD), newest first.
	FluidIntake(userID int, since string) []FluidIntake
	// PendingGarminPush returns coaster water rows not yet written to
	// Garmin, oldest first so they arrive in the order they happened.
	PendingGarminPush(userID int) []FluidIntake
	// MarkGarminPushed records that a row reached Garmin. Called only after
	// Garmin confirms — a row left unmarked is retried, which is safe;
	// marking one that never landed silently loses the drink.
	MarkGarminPushed(id int64, at string)
	// SetGarminBefore records Garmin's total for the day just before a drink
	// is sent, so a retry can tell whether the write landed.
	SetGarminBefore(id int64, totalML float64) error
	// DeleteDrink takes a drink out of every total and remembers its session
	// id, so it cannot be logged again. garminML is how much of it Garmin
	// holds. ErrNotFound if this user has no such drink.
	DeleteDrink(userID int, id int64, garminML float64) error
	// DrinkDeleted says whether a session id belongs to a deleted drink.
	DrinkDeleted(userID int, sessionID string) bool
	// DrinkRemovals returns deleted drinks that Garmin holds or held, on or
	// after `since`, oldest first.
	DrinkRemovals(userID int, since string) []DrinkRemoval
	// SetRemovalBefore and MarkRemoved are SetGarminBefore and
	// MarkGarminPushed for taking a drink out again.
	SetRemovalBefore(userID int, sessionID string, totalML float64) error
	MarkRemoved(userID int, sessionID, at string)
	// SaveGarminHydration stores one day's total as Garmin holds it.
	SaveGarminHydration(userID int, date string, totalML float64, at string)
	// GarminHydration returns snapshots on or after `since`, by date.
	GarminHydration(userID int, since string) map[string]GarminHydrationDay
}

type API struct {
	S Store
	// Nutrition is the food diary (diary.go).
	Nutrition NutritionStore
	// Meals is the household's meal planner, nil when there is none.
	Meals MealSource
	// Garmin is nil in demo mode; every route that needs it says so rather
	// than failing obscurely.
	Garmin *GarminClient
	// Persistent is true when state is stored in Postgres rather than held in
	// memory. Drives the "demo" badge, which must not appear on a real
	// deployment.
	Persistent bool
	// Revisions holds the last weekly plan-revision decision per user.
	Revisions *RevisionStore
	// Fills tracks background block-filling jobs — generating every week of a
	// block takes minutes, far longer than a request should hold open.
	Fills *FillTracker
	// Jobs runs slow model-backed routes so their results survive a closed
	// tab or a sleeping phone. See jobs.go.
	Jobs *JobRunner
	// Calls logs every model call with its prompt and reply (call_log.go).
	// Nil without a database.
	Calls CallStore
	// RedactPII strips names and contact details before anything goes to a
	// model provider. On by default; see redact.go for what it does and does
	// not remove.
	RedactPII bool
	// Planner is nil when no model service is configured, in which case every
	// AI path uses the deterministic stub instead of failing.
	Planner *PlannerClient
	// NoWeekCorrections skips sending a measurably-off week back to the
	// model (corrections.go). Only the evaluation sets it, to measure a
	// model's first pass on its own.
	NoWeekCorrections bool
	// SplitWeeks has Go decide the week's structure and the model only write
	// the sessions up (structure.go, write.go). StructureOnly skips the
	// writing too, leaving the templates.
	SplitWeeks    bool
	StructureOnly bool
	// Scheduler runs the daily sync and the weekly assessment.
	Scheduler *Scheduler
	// Auth is sign-in: accounts, sessions, limits. See authz.go.
	Auth *AuthConfig
	// Updates shows the version and installs newer ones (update.go).
	Updates *updater.Service
	// Demo is set in public demo mode (see demo_mode.go).
	Demo *DemoConfig
	// AI holds the AI settings (providers, keys, routes, spend limits). Nil
	// in the in-memory demo, where the planner is the deterministic one.
	AI *ai.Store
	// Library is the coach's workout library, offered to the week planner
	// as examples. See library.go.
	Library LibraryStore
	// Workouts holds workouts logged on the phone. See workouts.go.
	Workouts WorkoutStore
	// PRs holds personal-record results and the athlete's own PRs. See prs.go.
	PRs PRStore
	// Maintenance holds equipment jobs and Garmin gear. See maintenance.go.
	Maintenance MaintenanceStore
	// Drinks holds how strong each person's coffee is. See drinks.go.
	Drinks DrinkStore
	// hydrationMu keeps two pushes from sending the same drink twice.
	hydrationMu sync.Mutex
	// gearRead is when each user's gear was last read from Garmin.
	gearRead sync.Map
	// Notify sends phone notifications; nil without a database. See notify.go.
	Notify   *Notifier
	training sync.Map // user id -> *sync.Mutex; see trainingLock
	// whole is the API this is a view of, nil when it is not one (read_once.go).
	whole *API
}

// redactor builds a per-request redactor. Constructed per call rather than
// held, because the label mapping depends on which user is asking — "the
// athlete" must resolve to whoever is looking.
func (a *API) redactor(uid int) *Redactor {
	return NewRedactor(a.S.Users(), uid, a.RedactPII)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func (a *API) health(w http.ResponseWriter, r *http.Request) {
	// Report what is actually true. This was hardcoded to "demo" from the
	// days when demo data was the only mode, which meant a fully live
	// deployment still announced itself as a demo.
	mode := "demo"
	if a.Persistent {
		mode = "live"
	}
	out := map[string]any{"status": "ok", "mode": mode}
	if a.Demo != nil {
		// Published on purpose: the sign-in page shows it.
		out["demo"] = map[string]any{"accounts": a.Demo.Accounts, "password": a.Demo.Password}
	}
	writeJSON(w, 200, out)
}

func (a *API) users(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, a.S.Users())
}

// dashboard is one call that fills the home screen — deliberately chunky, so
// the UI does not fan out into six requests on load.
func (a *API) dashboard(w http.ResponseWriter, r *http.Request) {
	uid := userID(r)
	now := a.S.Now()
	acts := a.activitiesLive(uid)

	from := now.AddDate(0, -6, 0)
	load := ComputeLoadSeries(acts, from, now)
	fit := ComputeDisciplineFitness(acts, from, now)

	weekStart, weekEnd := WeekBounds(now)
	var thisWeek []Activity
	var weekLoad Vectors
	for _, act := range acts {
		if !act.StartTime.Before(weekStart) && act.StartTime.Before(weekEnd.AddDate(0, 0, 1)) {
			thisWeek = append(thisWeek, act)
			weekLoad = weekLoad.Add(act.Vectors)
		}
	}

	sessions := a.sessionsLive(uid)
	today := now.Format("2006-01-02")

	metrics := a.S.Metrics(uid)
	var recent []DailyMetric
	if len(metrics) > 14 {
		recent = metrics[len(metrics)-14:]
	} else {
		recent = metrics
	}

	if recent == nil {
		recent = []DailyMetric{}
	}
	readiness := readinessOrEmpty(a.readinessFor(uid))
	week := dashboardWeek(sessions, acts, now)
	easyWeek, block := false, a.activeBlock(uid)
	if block != nil {
		if bw := block.CurrentWeek(today); bw != nil {
			easyWeek = bw.Recovery || bw.Phase == PhaseTaper
		}
	}
	trend := dashboardTrend(a.complianceFor(uid, trendWeeks), acts, week, now)
	pushing := dashboardLoad(LatestLoad(load), easyWeek)
	known := a.testRecordFor(uid)
	notes := goalNotes(readiness, sessions, acts, a.goalPaths(uid, acts, a.objectives(uid, readiness), block, now), known, today)
	if dismissed, err := a.S.DismissedFixes(uid); err != nil {
		// Suggestions the athlete has seen before are better than no dashboard.
		log.Printf("dashboard: %v", err)
	} else {
		markDismissed(notes, readiness, dismissed)
	}
	writeJSON(w, 200, map[string]any{
		"week":            week,
		"trend":           trend,
		"load":            pushing,
		"days":            dashboardDays(a.withSetNotes(uid, sessions, today), acts, today, 6),
		"plan":            dashboardPlan(block, a.liveEvents(uid), acts, trend, now),
		"gauges":          dashboardGauges(ComputeLoadSeries(acts, now.AddDate(0, 0, -300), now), pushing, metrics, now),
		"goal_notes":      notes,
		"recovery":        recoveryNote(metrics, todaySessions(sessions, today), today),
		"latest_load":     LatestLoad(load),
		"latest_fitness":  LatestFitness(fit),
		"week_activities": len(thisWeek),
		"week_load":       weekLoad,
		"week_hours":      weekHours(thisWeek),
		"today":           todaySessions(sessions, today),
		"upcoming":        upcomingSessions(sessions, today, 5),
		"goals":           dashboardGoals(a.liveGoals(uid)),
		"recent_metrics":  recent,
		"readiness":       readiness,
	})
}

// readinessOrEmpty keeps an empty result serializing as [] — the frontend
// iterates it directly, and null breaks the render.
func readinessOrEmpty(rs []EventReadiness) []EventReadiness {
	if rs == nil {
		return []EventReadiness{}
	}
	return rs
}

func weekHours(acts []Activity) float64 {
	total := 0
	for _, a := range acts {
		total += a.DurationS
	}
	return round1(float64(total) / 3600)
}

func (a *API) activities(w http.ResponseWriter, r *http.Request) {
	uid := userID(r)
	f := ActivityFilter{Sport: r.URL.Query().Get("sport"), Limit: 60}
	// Archived activities are listed only when asked for — to review or
	// restore them — and come back marked.
	switch r.URL.Query().Get("archived") {
	case "include":
	case "only":
		f.Archived = new(true)
	default:
		f.Archived = new(false)
	}
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			f.Limit = n
		}
	}
	acts, err := a.S.FindActivities(uid, f)
	if err != nil {
		activitiesFailed(w, uid, err)
		return
	}
	writeJSON(w, 200, a.withPower(uid, acts))
}

// activityDetail handles GET and PATCH on one activity, including the
// strength-set edits that the plan says must be user-correctable.
func (a *API) activityDetail(w http.ResponseWriter, r *http.Request) {
	uid := userID(r)
	idStr := strings.TrimPrefix(r.URL.Path, "/api/activities/")
	id, err := strconv.Atoi(idStr)
	if err != nil {
		writeJSON(w, 400, map[string]string{"error": "bad id"})
		return
	}

	found, err := a.activityByID(uid, id)
	if err != nil {
		activitiesFailed(w, uid, err)
		return
	}
	if found == nil {
		writeJSON(w, 404, map[string]string{"error": "not found"})
		return
	}

	if r.Method == http.MethodPatch {
		var body struct {
			PackWeightKg *float64      `json:"pack_weight_kg"`
			StrengthSets []StrengthSet `json:"strength_sets"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		updated := *found
		if body.PackWeightKg != nil {
			updated.PackWeightK = *body.PackWeightKg
			// Pack weight changes structural cost, so the vectors must follow.
			refs := a.S.Refs(uid)
			updated.Vectors = ScoreVectors(updated.Sport, updated.Intensity,
				updated.DurationS/60, updated.PackWeightK, refs.WeightKg, updated.ElevGainM)
			updated.Contrib = ScoreContrib(updated.Sport, updated.Vectors)
		}
		if body.StrengthSets != nil {
			// Preserve what Garmin originally said for any set the user edits,
			// so a re-sync can never silently revert the correction.
			byID := map[int]StrengthSet{}
			for _, s := range found.StrengthSets {
				byID[s.ID] = s
			}
			for i, s := range body.StrengthSets {
				if orig, ok := byID[s.ID]; ok && orig.Source == "garmin" {
					if orig.Reps != s.Reps || orig.WeightKg != s.WeightKg {
						body.StrengthSets[i].Edited = true
						if orig.GarminOriginal == nil {
							o := orig
							o.GarminOriginal = nil
							body.StrengthSets[i].GarminOriginal = &o
						}
					}
				}
			}
			updated.StrengthSets = body.StrengthSets
		}
		a.S.UpdateActivity(uid, updated)
		writeJSON(w, 200, a.withPower(uid, []Activity{updated})[0])
		return
	}
	writeJSON(w, 200, a.withPower(uid, []Activity{*found})[0])
}

func (a *API) load(w http.ResponseWriter, r *http.Request) {
	uid := userID(r)
	now := a.S.Now()
	days := 180
	if v := r.URL.Query().Get("days"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			days = n
		}
	}
	pts := ComputeLoadSeries(a.activitiesLive(uid), now.AddDate(0, 0, -days), now)
	if pts == nil {
		pts = []LoadPoint{}
	}
	writeJSON(w, 200, pts)
}

func (a *API) fitness(w http.ResponseWriter, r *http.Request) {
	uid := userID(r)
	now := a.S.Now()
	days := 180
	if v := r.URL.Query().Get("days"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			days = n
		}
	}
	pts := ComputeDisciplineFitness(a.activitiesLive(uid), now.AddDate(0, 0, -days), now)
	if pts == nil {
		pts = []DisciplineFitness{}
	}
	writeJSON(w, 200, pts)
}

// schedule returns everything the calendar and list views need for a range:
// planned sessions, completed activities, shifts, and busy blocks.
func (a *API) schedule(w http.ResponseWriter, r *http.Request) {
	uid := userID(r)
	now := a.S.Now()

	from := now.AddDate(0, 0, -7)
	to := now.AddDate(0, 0, 28)
	if v := r.URL.Query().Get("from"); v != "" {
		if t, err := time.Parse("2006-01-02", v); err == nil {
			from = t
		}
	}
	if v := r.URL.Query().Get("to"); v != "" {
		if t, err := time.Parse("2006-01-02", v); err == nil {
			to = t
		}
	}
	fromS, toS := from.Format("2006-01-02"), to.Format("2006-01-02")

	// Archived sessions are hidden from the calendar unless asked for.
	source := a.sessionsLive(uid)
	if r.URL.Query().Get("archived") == "include" {
		source = a.S.Sessions(uid)
	}
	var sessions []PlannedSession
	for _, s := range source {
		if s.Date >= fromS && s.Date <= toS {
			sessions = append(sessions, s)
		}
	}
	sort.Slice(sessions, func(i, j int) bool {
		return sessions[i].Date+sessions[i].StartTime < sessions[j].Date+sessions[j].StartTime
	})

	var acts []Activity
	for _, act := range a.activitiesLive(uid) {
		d := LocalDate(act.StartTime)
		if d >= fromS && d <= toS {
			acts = append(acts, act)
		}
	}

	shifts := map[string]Shift{}
	for k, v := range a.S.Shifts(uid) {
		if k >= fromS && k <= toS {
			shifts[k] = v
		}
	}

	var blocks []CalendarBlock
	for _, b := range a.S.Blocks(uid) {
		if b.Date >= fromS && b.Date <= toS {
			blocks = append(blocks, b)
		}
	}

	ctx := RuleContext{Shifts: a.S.Shifts(uid)}
	score, warnings := EvaluateWeek(currentWeekOf(sessions, now), ctx)

	// Empty collections must serialize as [] rather than null: the frontend
	// iterates these directly.
	if sessions == nil {
		sessions = []PlannedSession{}
	}
	if acts == nil {
		acts = []Activity{}
	}
	if blocks == nil {
		blocks = []CalendarBlock{}
	}
	if warnings == nil {
		warnings = []Warning{}
	}
	plans := a.S.Plans(uid)
	if plans == nil {
		plans = []Plan{}
	}
	writeJSON(w, 200, map[string]any{
		"from": fromS, "to": toS,
		"sessions": a.withSetNotes(uid, sessions, fromS), "activities": acts,
		"shifts": shifts, "blocks": blocks,
		"plans":         plans,
		"quality_score": score, "warnings": warnings,
	})
}

func currentWeekOf(sessions []PlannedSession, now time.Time) []PlannedSession {
	ws, we := WeekBounds(now)
	a, b := ws.Format("2006-01-02"), we.Format("2006-01-02")
	var out []PlannedSession
	for _, s := range sessions {
		if s.Date >= a && s.Date <= b {
			out = append(out, s)
		}
	}
	return out
}

// moveSession is path 0: the manual drag. It ALWAYS succeeds and returns any
// advisory warnings the move introduced. Nothing here can refuse.
func (a *API) moveSession(w http.ResponseWriter, r *http.Request) {
	uid := userID(r)
	var body struct {
		SessionID int    `json:"session_id"`
		Date      string `json:"date"`
		StartTime string `json:"start_time"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, 400, map[string]string{"error": err.Error()})
		return
	}

	sessions, err := a.S.ReadSessions(uid)
	if err != nil {
		readFailed(w, uid, err)
		return
	}
	for i := range sessions {
		if sessions[i].ID == body.SessionID {
			sessions[i].Date = body.Date
			if body.StartTime != "" {
				sessions[i].StartTime = body.StartTime
			}
			break
		}
	}
	a.S.SetSessions(uid, sessions)

	ctx := RuleContext{Shifts: a.S.Shifts(uid)}
	week := currentWeekOfDate(sessions, body.Date)
	score, warnings := EvaluateWeek(week, ctx)

	writeJSON(w, 200, map[string]any{
		"ok": true, "sessions": sessions,
		"quality_score": score, "warnings": warnings,
		"message": moveMessage(score, warnings),
	})
}

func moveMessage(score float64, warnings []Warning) string {
	if len(warnings) == 0 {
		return "Moved. No sequence conflicts."
	}
	strong := 0
	for _, w := range warnings {
		if w.Severity == "strong" {
			strong++
		}
	}
	if strong > 0 {
		return "Moved. This creates a sequence the plan would rather avoid — see warnings. It's your call."
	}
	return "Moved. Minor sequencing note — see warnings."
}

// weekForRequest resolves which week an adjustment applies to. When no week is
// given it uses the current one, falling back to the next week that still has
// unstarted sessions — late in a week there is usually nothing left to adjust.
func weekForRequest(sessions []PlannedSession, weekStart string, now time.Time) []PlannedSession {
	if weekStart != "" {
		if t, err := time.Parse("2006-01-02", weekStart); err == nil {
			return currentWeekOf(sessions, t)
		}
	}
	week := currentWeekOf(sessions, now)
	planned := 0
	for _, s := range week {
		if s.Status == "planned" {
			planned++
		}
	}
	if planned >= 2 {
		return week
	}
	return currentWeekOf(sessions, now.AddDate(0, 0, 7))
}

func currentWeekOfDate(sessions []PlannedSession, date string) []PlannedSession {
	t, err := time.Parse("2006-01-02", date)
	if err != nil {
		return sessions
	}
	return currentWeekOf(sessions, t)
}

// reflow is path 1: the free solver.
func (a *API) reflow(w http.ResponseWriter, r *http.Request) {
	uid := userID(r)
	var body struct {
		WeekStart string `json:"week_start"`
	}
	json.NewDecoder(r.Body).Decode(&body)

	now := a.S.Now()
	ws := now
	if body.WeekStart != "" {
		if t, err := time.Parse("2006-01-02", body.WeekStart); err == nil {
			ws = t
		}
	}
	start, end := WeekBounds(ws)

	all := a.sessionsLive(uid)
	var week []PlannedSession
	a1, b1 := start.Format("2006-01-02"), end.Format("2006-01-02")
	for _, s := range all {
		if s.Date >= a1 && s.Date <= b1 && s.Status == "planned" {
			week = append(week, s)
		}
	}

	shifts := a.S.Shifts(uid)
	var user User
	for _, u := range a.S.Users() {
		if u.ID == uid {
			user = u
		}
	}
	windows := usualFirst(Availability(start, end, user, shifts, a.S.Blocks(uid)), a.S.Preferences(uid).TrainingTimes)
	res := Reflow(week, windows, RuleContext{Shifts: shifts})

	writeJSON(w, 200, res)
}

// chat is the conversational replan. Each turn refines a live proposal that is
// never written until the user applies it.
func (a *API) chat(w http.ResponseWriter, r *http.Request) {
	uid := userID(r)
	var req ChatRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, 400, map[string]string{"error": err.Error()})
		return
	}
	req.UserID = uid

	// First turn starts from the saved plan; later turns carry the working set
	// forward so refinements compose instead of resetting.
	if len(req.Sessions) == 0 {
		req.Sessions = weekForRequest(a.sessionsLive(uid), req.WeekStart, a.S.Now())
	}

	call := callFor(r, uid)

	// With the week laid out by Go, a message is read as changes to it and
	// shown to the athlete before anything moves.
	if a.SplitWeeks && a.Planner != nil && a.adjustChat(w, call, req) {
		return
	}

	var ev *EventReadiness
	if rs := a.readinessFor(uid); len(rs) > 0 {
		ev = &rs[0]
	}

	// Strip identity on the way out, restore it on the way back, so the user
	// still reads their own name.
	red := a.redactor(uid)
	safe := red.RedactChat(req)

	var resp ChatResponse
	if a.Planner != nil {
		ctx := map[string]any{}
		if ev != nil {
			ctx["event"] = map[string]any{
				"name": ev.Event.Name, "days_out": ev.DaysOut,
				"readiness": ev.Overall.Score, "biggest_lever": ev.BiggestLever,
			}
		}
		if r, err := a.Planner.For(call).Chat(safe.Message, safe.History, safe.Sessions, ctx); err == nil {
			resp = *r
		} else {
			log.Printf("planner chat failed, using stub: %v", err)
			resp = Respond(safe, RuleContext{Shifts: a.S.Shifts(uid)}, ev, a.S.Refs(uid))
		}
	} else {
		resp = Respond(safe, RuleContext{Shifts: a.S.Shifts(uid)}, ev, a.S.Refs(uid))
	}

	// Whatever produced it, the proposal is scored by the same validator —
	// a model may propose, but it does not get to declare the week sound.
	if resp.Reply.Proposal != nil {
		score, warnings := EvaluateWeek(resp.Reply.Proposal.Sessions,
			RuleContext{Shifts: a.S.Shifts(uid)})
		resp.Reply.Proposal.QualityScore = score
		resp.Reply.Proposal.Warnings = warnings
	}
	red.RestoreChat(&resp)
	// The proposal carries the working sessions forward; those must be the
	// user's own text, not the redacted copies.
	if resp.Reply.Proposal != nil {
		resp.Reply.Proposal.Sessions = restoreSessions(red, resp.Reply.Proposal.Sessions)
	}
	resp.Sessions = restoreSessions(red, resp.Sessions)
	writeJSON(w, 200, resp)
}

// restoreSessions maps placeholders back in session text.
func restoreSessions(r *Redactor, ss []PlannedSession) []PlannedSession {
	for i := range ss {
		ss[i].Title = r.Restore(ss[i].Title)
		ss[i].Description = r.Restore(ss[i].Description)
		ss[i].Rationale = r.Restore(ss[i].Rationale)
	}
	return ss
}

// userSchedule is one user's slice of the combined calendar.
type userSchedule struct {
	User       User             `json:"user"`
	Sessions   []PlannedSession `json:"sessions"`
	Activities []Activity       `json:"activities"`
	Shifts     map[string]Shift `json:"shifts"`
	Blocks     []CalendarBlock  `json:"blocks"`
}

// SharedWindow is a day where both users could train together.
type SharedWindow struct {
	Date    string   `json:"date"`
	Sports  []string `json:"sports"`
	Overlap bool     `json:"overlap"` // already at a similar time
	Note    string   `json:"note"`
}

// combinedSchedule returns every user's sessions over a range, so a household
// can see one calendar. Reads span users (shared visibility); writes never do.
func (a *API) combinedSchedule(w http.ResponseWriter, r *http.Request) {
	now := a.S.Now()
	from := now.AddDate(0, 0, -7)
	to := now.AddDate(0, 0, 28)
	if v := r.URL.Query().Get("from"); v != "" {
		if t, err := time.Parse("2006-01-02", v); err == nil {
			from = t
		}
	}
	if v := r.URL.Query().Get("to"); v != "" {
		if t, err := time.Parse("2006-01-02", v); err == nil {
			to = t
		}
	}
	fromS, toS := from.Format("2006-01-02"), to.Format("2006-01-02")

	var out []userSchedule
	for _, u := range a.S.Users() {
		us := userSchedule{User: u, Shifts: map[string]Shift{}}
		for _, s := range a.sessionsLive(u.ID) {
			if s.Date >= fromS && s.Date <= toS {
				us.Sessions = append(us.Sessions, s)
			}
		}
		for _, act := range a.activitiesLive(u.ID) {
			if d := LocalDate(act.StartTime); d >= fromS && d <= toS {
				us.Activities = append(us.Activities, act)
			}
		}
		for k, v := range a.S.Shifts(u.ID) {
			if k >= fromS && k <= toS {
				us.Shifts[k] = v
			}
		}
		for _, b := range a.S.Blocks(u.ID) {
			if b.Date >= fromS && b.Date <= toS {
				us.Blocks = append(us.Blocks, b)
			}
		}
		sort.Slice(us.Sessions, func(i, j int) bool {
			return us.Sessions[i].Date+us.Sessions[i].StartTime <
				us.Sessions[j].Date+us.Sessions[j].StartTime
		})
		out = append(out, us)
	}

	writeJSON(w, 200, map[string]any{
		"from": fromS, "to": toS,
		"users":          out,
		"shared_windows": sharedWindows(out),
	})
}

// sharedWindows finds days where both users have a session in the same sport —
// the candidates for training together, which is a large part of why a
// household would want one calendar.
func sharedWindows(scheds []userSchedule) []SharedWindow {
	if len(scheds) < 2 {
		return nil
	}
	byDate := map[string]map[int][]PlannedSession{}
	for _, us := range scheds {
		for _, s := range us.Sessions {
			if s.Status != "planned" {
				continue
			}
			if byDate[s.Date] == nil {
				byDate[s.Date] = map[int][]PlannedSession{}
			}
			byDate[s.Date][us.User.ID] = append(byDate[s.Date][us.User.ID], s)
		}
	}

	var out []SharedWindow
	for date, perUser := range byDate {
		if len(perUser) < 2 {
			continue
		}
		// Same sport on the same day is the signal worth surfacing.
		sportsA := map[string][]PlannedSession{}
		var ids []int
		for id := range perUser {
			ids = append(ids, id)
		}
		sort.Ints(ids)
		for _, s := range perUser[ids[0]] {
			sportsA[s.Sport] = append(sportsA[s.Sport], s)
		}

		seen := map[string]bool{}
		for _, s := range perUser[ids[1]] {
			matches, ok := sportsA[s.Sport]
			if !ok || seen[s.Sport] {
				continue
			}
			seen[s.Sport] = true

			overlap := false
			for _, m := range matches {
				if abs(minutesBetween(m.StartTime, s.StartTime)) <= 90 {
					overlap = true
					break
				}
			}
			// Name the actual sport rather than guessing at a verb — a
			// "both riding" note on a strength day reads as a bug.
			note := fmt.Sprintf("Both have a %s session — could train together", s.Sport)
			if overlap {
				note = fmt.Sprintf("Both doing %s within 90 minutes of each other", s.Sport)
			}
			out = append(out, SharedWindow{
				Date: date, Sports: []string{s.Sport},
				Overlap: overlap, Note: note,
			})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Date < out[j].Date })
	return out
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// applyPlan commits a proposed set of sessions. Separating propose from apply
// is what makes every AI path reviewable rather than automatic.
func (a *API) applyPlan(w http.ResponseWriter, r *http.Request) {
	uid := userID(r)
	var body struct {
		Sessions []PlannedSession `json:"sessions"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, 400, map[string]string{"error": err.Error()})
		return
	}

	existing, err := a.S.ReadSessions(uid)
	if err != nil {
		readFailed(w, uid, err)
		return
	}
	updated := map[int]PlannedSession{}
	for _, s := range body.Sessions {
		updated[s.ID] = s
	}
	var out []PlannedSession
	kept := map[int]bool{}
	var gone []int
	for _, s := range existing {
		if u, ok := updated[s.ID]; ok {
			out = append(out, u)
			kept[s.ID] = true
		} else if s.Archived || !inWeekOf(s, body.Sessions) {
			// Archived sessions are carried through untouched: a plan
			// rewriting their week neither sees nor replaces them.
			out = append(out, s)
		} else {
			gone = append(gone, s.ID)
		}
	}
	// Anything newly added by the planner.
	for _, s := range body.Sessions {
		if !kept[s.ID] {
			out = append(out, s)
		}
	}
	a.S.ReplaceSessions(uid, out, gone)
	writeJSON(w, 200, map[string]any{"ok": true, "sessions": out})
}

// inWeekOf reports whether s falls in the same week as the proposed set, which
// is the scope an apply replaces.
func inWeekOf(s PlannedSession, proposed []PlannedSession) bool {
	if len(proposed) == 0 {
		return false
	}
	t, err := time.Parse("2006-01-02", proposed[0].Date)
	if err != nil {
		return false
	}
	ws, we := WeekBounds(t)
	return s.Date >= ws.Format("2006-01-02") && s.Date <= we.Format("2006-01-02")
}

func (a *API) readiness(w http.ResponseWriter, r *http.Request) {
	rs := a.readinessFor(userID(r))
	if rs == nil {
		rs = []EventReadiness{}
	}
	writeJSON(w, 200, rs)
}

// minActivitiesForReadiness is roughly two sessions a week over eight weeks —
// below that, the CTL-style averages have not had time to mean anything.
const minActivitiesForReadiness = 16

// readinessFor returns readiness with cached model reviews applied.
func (a *API) readinessFor(uid int) []EventReadiness {
	out := a.readinessRaw(uid)

	// Apply the model's saved reviews of the predictions. The reviews
	// themselves are made on the weekly assessment run, because this runs on
	// every page load and the inputs move at most daily.
	reviews := map[int]StoredReview{}
	for _, r := range a.S.PredictionReviews(uid) {
		reviews[r.EventID] = r
	}
	for i := range out {
		if r, ok := reviews[out[i].Event.ID]; ok && r.stillApplies(out[i], a.S.Now()) {
			ApplyPredictionReview(&out[i], &r.Review)
			out[i].PredictionSummary = r.Review.Summary
		}
	}
	return out
}

// readinessRaw is the deterministic computation, with no model input at all.
// Kept separate so a review is always built from formula output rather than
// from numbers an earlier review already moved.
func (a *API) readinessRaw(uid int) []EventReadiness {
	now := a.S.Now()
	acts := a.activitiesLive(uid)

	// Last 8 weeks — the window both specificity and the sufficiency check use.
	since := now.AddDate(0, 0, -56)
	var recentActs []Activity
	for _, x := range acts {
		if !x.StartTime.Before(since) {
			recentActs = append(recentActs, x)
		}
	}
	fitPts := ComputeDisciplineFitness(acts, now.AddDate(0, 0, -180), now)
	fitness := LatestFitness(fitPts)

	// Trend: change per day over the last 6 weeks.
	trend := map[string]float64{}
	old := map[string]float64{}
	cutoff := now.AddDate(0, 0, -42).Format("2006-01-02")
	for _, p := range fitPts {
		if p.Date <= cutoff {
			old[p.Discipline] = p.Fitness
		}
	}
	for d, f := range fitness {
		trend[d] = (f - old[d]) / 42.0
	}

	// Specificity: how much of the last 8 weeks was spent in each discipline.
	spec := map[string]float64{}
	counts := map[string]int{}
	total := 0
	for _, act := range acts {
		if act.StartTime.Before(since) || act.Sport == sportWalk {
			continue
		}
		counts[act.Sport]++
		total++
	}
	for _, d := range Disciplines {
		if total > 0 {
			// A discipline seen in ~25% of sessions is fully "specific".
			spec[d] = min1(float64(counts[d]) / float64(total) / 0.25)
		}
	}

	loadPts := ComputeLoadSeries(acts, now.AddDate(0, 0, -60), now)
	tsb := 0.0
	if lp, ok := LatestLoad(loadPts)["aerobic_load"]; ok {
		tsb = lp.TSB
	}

	var user User
	for _, u := range a.S.Users() {
		if u.ID == uid {
			user = u
		}
	}
	// Missing tests are filled from training, marked as estimates: tests
	// sharpen a prediction, they are not the price of having one.
	refs := EstimateRefsFromHistory(a.S.Refs(uid), acts, now)
	targets := a.S.Targets(uid)
	tests := a.testsLive(uid)

	var out []EventReadiness
	// Only events still ahead. A finished race has nothing left to be ready
	// for, and listing it put a months-old event at the top of the dashboard
	// as the "next" one.
	for _, ev := range a.liveEvents(uid) {
		var evTargets []Target
		for _, t := range targets {
			if t.EventID == ev.ID {
				evTargets = append(evTargets, t)
			}
		}
		required := requiredFitness(ev)
		// Taper improves projected freshness for A races.
		projTSB := tsb
		if ev.Priority == "A" {
			projTSB = 12
		}
		r := ComputeReadiness(ev, evTargets, refs, fitness, required,
			trend, projTSB, spec, user.HomeAltitudeM.Int(), now)
		if len(ev.GoalLifts) > 0 && required["strength"] > 0 {
			r.scoreLifts(liftProgress(ev, tests, user.Experience,
				fitness["strength"]/required["strength"], now))
		}

		// Readiness leans on discipline fitness, which needs history. With
		// too little, the score is arithmetic on zeros — and a confident 14%
		// reads as a measurement rather than an absence of one.
		if len(recentActs) < minActivitiesForReadiness {
			r.Insufficient = true
			r.DataNote = fmt.Sprintf(
				"Only %d activities in the last 8 weeks. Readiness needs about %d "+
					"to mean anything — predicted times below come from your "+
					"reference values and are still usable.",
				len(recentActs), minActivitiesForReadiness)
			r.Overall.Score = 0
			for i := range r.Disciplines {
				r.Disciplines[i].Score = 0
			}
		}
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Event.Date < out[j].Event.Date })
	return out
}

// refreshPredictionReviews asks the model to review each event's predictions
// and caches the result.
//
// Called from the weekly assessment, after the nightly sync — the point in the
// cycle where the underlying numbers have just changed. Failures are logged and
// skipped: an unreviewed prediction is the formula's answer, which is correct
// on its own terms.
func (a *API) refreshPredictionReviews(c Call) (int, float64) {
	uid := c.UserID
	if a.Planner == nil {
		return 0, 0
	}
	acts := a.activitiesLive(uid)
	tests := a.testsLive(uid)
	var user User
	for _, u := range a.S.Users() {
		if u.ID == uid {
			user = u
		}
	}

	// Recompute without reviews applied, so a review is never built from
	// numbers a previous review already moved.
	base := a.readinessRaw(uid)
	reviewed := 0
	cost := 0.0
	for _, er := range base {
		if er.Insufficient {
			continue
		}
		brief := BuildPredictionBrief(er, acts, tests, user, a.S.Now())
		red := NewRedactor(a.S.Users(), uid, a.RedactPII)
		rev, err := a.Planner.For(c).ReviewPredictions(red.RedactPredictionBrief(brief))
		if err != nil {
			log.Printf("prediction review for event %d failed: %v", er.Event.ID, err)
			continue
		}
		for i := range rev.Adjustments {
			rev.Adjustments[i].Reason = red.Restore(rev.Adjustments[i].Reason)
		}
		rev.Summary = red.Restore(rev.Summary)
		a.S.SavePredictionReview(uid, StoredReview{EventID: er.Event.ID,
			Review: *rev, Inputs: predictionInputs(er), ReviewedAt: a.S.Now()})
		reviewed++
		cost += rev.CostUSD
	}
	return reviewed, cost
}

func min1(f float64) float64 {
	if f > 1 {
		return 1
	}
	return f
}

func (a *API) shifts(w http.ResponseWriter, r *http.Request) {
	uid := userID(r)
	if r.Method == http.MethodPost {
		var body struct {
			Date      string `json:"date"`
			ShiftType string `json:"shift_type"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		times := map[string][2]string{
			"day12": {"07:00", "19:00"}, "night12": {"19:00", "07:00"},
		}
		s := Shift{
			UserID: uid, Date: body.Date, ShiftType: body.ShiftType,
			Source: "manual", Locked: true, // manual edits survive calendar re-sync
		}
		if t, ok := times[body.ShiftType]; ok {
			s.StartTime, s.EndTime = t[0], t[1]
		}
		a.S.SetShift(uid, s)
		writeJSON(w, 200, map[string]any{"ok": true, "shift": s})
		return
	}
	writeJSON(w, 200, a.S.Shifts(uid))
}

// eventPayload carries an event plus its per-discipline targets, since the two
// are always edited together — a race without a goal time is half an entry.
type eventPayload struct {
	Event
	Targets []Target `json:"targets"`
	// ReviewDue asks how the event went. PRTracker is the PR a race counts
	// toward, and Result what was logged there on the day.
	ReviewDue bool   `json:"review_due"`
	PRTracker string `json:"pr_tracker,omitempty"`
	Result    string `json:"result,omitempty"`
}

// reconcile matches activities to planned sessions. GET previews; POST applies.
// Splitting the two means the nightly job and a curious user run the same code.
func (a *API) reconcile(w http.ResponseWriter, r *http.Request) {
	uid := userID(r)
	defer a.trainingLock(uid)()
	now := a.S.Now()

	from := now.AddDate(0, 0, -28)
	if v := r.URL.Query().Get("days"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			from = now.AddDate(0, 0, -n)
		}
	}
	fromS := from.Format("2006-01-02")

	acts, sessions, err := a.readTraining(uid)
	if err != nil {
		readFailed(w, uid, err)
		return
	}
	var window []Activity
	for _, x := range acts {
		if LocalDate(x.StartTime) >= fromS {
			window = append(window, x)
		}
	}
	var sWindow []PlannedSession
	for _, x := range sessions {
		if x.Date >= fromS {
			sWindow = append(sWindow, x)
		}
	}

	res := Reconcile(window, sWindow, now)

	if r.Method == http.MethodPost {
		// Apply against the full slices so ids resolve, then persist.
		a.saveReconciled(uid, res, acts, sessions)
	}

	writeJSON(w, 200, map[string]any{
		"linked":      res.Linked,
		"suggestions": res.Suggestions,
		"missed":      res.Missed,
		"unplanned":   res.Unplanned,
		"applied":     r.Method == http.MethodPost,
	})
}

// link is a user confirming, changing, or removing a match. A user link is
// authoritative and the auto-matcher never overrides it.
func (a *API) link(w http.ResponseWriter, r *http.Request) {
	uid := userID(r)
	defer a.trainingLock(uid)()
	var body struct {
		ActivityID       int  `json:"activity_id"`
		PlannedSessionID int  `json:"planned_session_id"`
		Unlink           bool `json:"unlink"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, 400, map[string]string{"error": err.Error()})
		return
	}

	acts, sessions, err := a.readTraining(uid)
	if err != nil {
		readFailed(w, uid, err)
		return
	}

	ai := -1
	for i := range acts {
		if acts[i].ID == body.ActivityID {
			ai = i
		}
	}
	if ai < 0 {
		writeJSON(w, 404, map[string]string{"error": "activity not found"})
		return
	}

	// Clear whatever this activity was previously attached to. A session that
	// had been moved onto this activity's day goes back where it was planned:
	// the activity was the only reason it was elsewhere.
	if prev := acts[ai].PlannedSessionID; prev != nil {
		for i := range sessions {
			if sessions[i].ID == *prev {
				sessions[i].LinkedActivity = nil
				sessions[i].Status = "planned"
				sessions[i].LinkNote = ""
				restoreSessionDate(&sessions[i])
			}
		}
	}

	if body.Unlink {
		acts[ai].PlannedSessionID = nil
		acts[ai].LinkConfidence = 0
		acts[ai].LinkSource = "none"
		a.S.SetActivities(uid, acts)
		a.S.SetSessions(uid, sessions)
		writeJSON(w, 200, map[string]any{"ok": true, "unlinked": true})
		return
	}

	si := -1
	for i := range sessions {
		if sessions[i].ID == body.PlannedSessionID {
			si = i
		}
	}
	if si < 0 {
		writeJSON(w, 404, map[string]string{"error": "session not found"})
		return
	}

	// A session can hold only one activity; detach any previous occupant.
	// The session's date is not restored here — it is about to be moved onto
	// the incoming activity's day anyway.
	if prev := sessions[si].LinkedActivity; prev != nil && *prev != body.ActivityID {
		for i := range acts {
			if acts[i].ID == *prev {
				acts[i].PlannedSessionID = nil
				acts[i].LinkSource = "none"
				acts[i].LinkConfidence = 0
			}
		}
	}

	status, reason := deriveStatus(acts[ai], sessions[si])
	acts[ai].PlannedSessionID = &sessions[si].ID
	acts[ai].LinkSource = "user"
	acts[ai].LinkConfidence = 1
	sessions[si].LinkedActivity = &acts[ai].ID
	sessions[si].Status = status
	sessions[si].LinkNote = reason

	// Linking across days moves the session to the day the work was done, so
	// the calendar shows one entry where the training happened rather than a
	// completed plan on one day and the activity on another.
	wasOn := sessions[si].Date
	moveSessionToActivity(&sessions[si], acts[ai])
	moved := sessions[si].Date != wasOn

	a.S.SetActivities(uid, acts)
	a.S.SetSessions(uid, sessions)
	writeJSON(w, 200, map[string]any{
		"ok": true, "status": status, "reason": reason,
		// The UI says so explicitly: a session silently changing day is
		// alarming, the same move explained is not.
		"moved": moved, "moved_from": sessions[si].PlannedDate,
		"activity": acts[ai], "session": sessions[si],
	})
}

func (a *API) compliance(w http.ResponseWriter, r *http.Request) {
	uid := userID(r)
	weeks := 4
	if v := r.URL.Query().Get("weeks"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			weeks = n
		}
	}
	c := a.complianceFor(uid, weeks)
	if c == nil {
		c = []Compliance{}
	}
	writeJSON(w, 200, c)
}

func (a *API) complianceFor(uid, weeks int) []Compliance {
	now := a.S.Now()
	sessions := a.sessionsLive(uid)
	acts := a.activitiesLive(uid)

	// Include the current week: it is partly done, and late in a week it is
	// the only week with anything to say.
	var out []Compliance
	for i := weeks; i >= 0; i-- {
		ws, we := WeekBounds(now.AddDate(0, 0, -7*i))
		a1, b1 := ws.Format("2006-01-02"), we.Format("2006-01-02")

		today := now.Format("2006-01-02")
		var ss []PlannedSession
		for _, s := range sessions {
			// Scored against the week it was planned for, so a session
			// completed a day late still counts toward the week that asked
			// for it rather than silently improving that week by leaving it.
			d := s.ComplianceDate()
			// A session later today or later this week has not been missed;
			// counting it would make the current week always look bad.
			// Only resolved sessions count. One still "planned" — today's,
			// or yesterday's not yet aged into missed — has not been done or
			// missed; counting it read as "missed 2 of 2 key sessions" on
			// the Monday of a week that had barely started.
			if d >= a1 && d <= b1 && d <= today && s.Status != "planned" {
				ss = append(ss, s)
			}
		}
		var aa []Activity
		for _, x := range acts {
			if d := LocalDate(x.StartTime); d >= a1 && d <= b1 {
				aa = append(aa, x)
			}
		}
		// A week with nothing planned says nothing about compliance, and
		// averaging it in produces a confident 0%.
		if len(ss) == 0 {
			continue
		}
		out = append(out, ComputeCompliance(a1, ss, aa))
	}
	SortCompliance(out)
	return out
}

func (a *API) assessment(w http.ResponseWriter, r *http.Request) {
	as := a.S.Assessments(userID(r))
	if as == nil {
		as = []ReadinessAssessment{}
	}
	writeJSON(w, 200, as)
}

// runAssessment is the weekly job, also invocable on demand. It reconciles
// first — an assessment built on unlinked activities would be reasoning about
// compliance data that does not exist.
// runAssessment is the HTTP entry point. assessAll below does the work so the
// scheduler runs the same code.
func (a *API) runAssessment(w http.ResponseWriter, r *http.Request) {
	uid := userID(r)
	out, err := a.assessAll(callFor(r, uid))
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{
		"assessments": out, "generated_at": a.S.Now(),
	})
}

// assessAll reconciles, then produces an assessment for each upcoming event.
//
// Reconciling first is not optional: the assessment reasons about compliance,
// and compliance is meaningless until activities have been matched to planned
// sessions.
func (a *API) assessAll(c Call) ([]ReadinessAssessment, error) {
	uid := c.UserID
	now := a.S.Now()

	// 1. Reconcile, so compliance is real.
	acts, sessions, err := a.readTraining(uid)
	if err != nil {
		return nil, notRead(uid, err)
	}
	fromS := now.AddDate(0, 0, -28).Format("2006-01-02")
	var aw []Activity
	for _, x := range acts {
		if LocalDate(x.StartTime) >= fromS {
			aw = append(aw, x)
		}
	}
	var sw []PlannedSession
	for _, x := range sessions {
		if x.Date >= fromS {
			sw = append(sw, x)
		}
	}
	rec := Reconcile(aw, sw, now)
	acts, sessions = ApplyReconcile(rec, acts, sessions)
	a.S.SetActivities(uid, acts)
	a.S.SetSessions(uid, sessions)
	// Saved in full above; everything from here on reasons about the athlete,
	// so archived items drop out.
	acts, sessions = liveActivities(acts), liveSessions(sessions)

	// 1b. Refresh the model's review of the race predictions.
	//
	// Here rather than on the readiness page because this is the point where
	// the inputs have just changed, and because the page is loaded many times
	// a week while the numbers behind it move once. Failure is survivable:
	// readiness falls back to the unadjusted formula output.
	if n, cost := a.refreshPredictionReviews(c); n > 0 {
		log.Printf("reviewed predictions for %d event(s), $%.4f", n, cost)
	}

	// 2. Assemble the computed inputs.
	var user User
	for _, u := range a.S.Users() {
		if u.ID == uid {
			user = u
		}
	}
	fitPts := ComputeDisciplineFitness(acts, now.AddDate(0, 0, -180), now)
	fitness := LatestFitness(fitPts)
	trend := map[string]float64{}
	old := map[string]float64{}
	cutoff := now.AddDate(0, 0, -42).Format("2006-01-02")
	for _, p := range fitPts {
		if p.Date <= cutoff {
			old[p.Discipline] = p.Fitness
		}
	}
	for d, f := range fitness {
		trend[d] = (f - old[d]) / 42.0
	}

	weeklyMin := WeeklyMinutesByDiscipline(acts, now.AddDate(0, 0, -56))
	compliance := a.complianceFor(uid, 4)
	goals := a.liveGoals(uid)
	metrics := a.S.Metrics(uid)

	totalMin := 0
	for _, x := range acts {
		if !x.StartTime.Before(now.AddDate(0, 0, -28)) {
			totalMin += x.DurationS / 60
		}
	}
	weeklyHours := round1(float64(totalMin) / 60 / 4)

	// The timeline for the week ahead, which is what the judgment is about.
	ws, _ := WeekBounds(now)
	focus, outline := a.focusFor(uid, ws.Format("2006-01-02"))

	// 3. One assessment per upcoming event.
	var out []ReadinessAssessment
	// Kept for the revision step below, which reasons from the same computed
	// inputs rather than assembling a second, possibly divergent, copy.
	briefByEvent := map[int]ReadinessBrief{}
	for _, ev := range a.readinessFor(uid) {
		if ev.DaysOut < 0 {
			continue
		}
		var evTargets []Target
		for _, t := range a.S.Targets(uid) {
			if t.EventID == ev.Event.ID && t.Active {
				evTargets = append(evTargets, t)
			}
		}
		brief := BuildReadinessBrief(user, ev, evTargets, fitness, trend,
			weeklyMin, compliance, goals, metrics, weeklyHours)
		brief.Preferences = a.preferencesFor(uid)
		brief.Priorities, brief.SeasonOutline = focus, outline
		briefByEvent[ev.Event.ID] = brief

		// The full brief is what gets stored; only the outbound copy is
		// stripped. See redact.go.
		red := a.redactor(uid)
		outbound := red.RedactReadinessBrief(brief)

		var assessment ReadinessAssessment
		if a.Planner != nil {
			if r, err := a.Planner.For(c).Assess(outbound); err == nil {
				assessment = *r
				assessment.EventID = ev.Event.ID
				assessment.GeneratedAt = now.Format(time.RFC3339)
			} else {
				log.Printf("planner assessment failed, using stub: %v", err)
				assessment = StubReadinessAssessment(outbound, ev.Event.ID, now)
			}
		} else {
			assessment = StubReadinessAssessment(outbound, ev.Event.ID, now)
		}
		red.RestoreAssessment(&assessment)

		// 4. Validate before storing — the model may judge, not invent.
		if problems := ValidateAssessment(&assessment, outbound); len(problems) > 0 {
			assessment.Assessment += fmt.Sprintf(
				" [%d validation issue(s) corrected]", len(problems))
		}
		a.S.SaveAssessment(uid, assessment)
		out = append(out, assessment)
	}

	// 5. Having judged where they stand, decide whether the weeks still ahead
	// should change. This is what closes the loop: the plan is written to the
	// event up front, and corrects itself weekly rather than going stale.
	if rev := a.reviseActivePlan(c, out, compliance, briefByEvent, now); rev != nil && rev.NeedsRevision {
		log.Printf("plan revision for user %d: %s (%d week(s) changed, %d regenerated)",
			uid, rev.Severity, rev.Applied, rev.Regenerated)
	}

	return out, nil
}

// reviseActivePlan reviews the remaining weeks of the active block and applies
// any changes the model recommends.
//
// Returns nil when there is nothing to review — no block, no planner, or an
// event already passed. A failure here leaves the plan exactly as written,
// which is always a safe outcome.
func (a *API) reviseActivePlan(c Call, assessments []ReadinessAssessment,
	compliance []Compliance, briefs map[int]ReadinessBrief,
	now time.Time) *PlanRevision {

	uid := c.UserID
	if a.Planner == nil {
		return nil
	}

	var block *TrainingBlock
	blocks := a.S.TrainingBlocks(uid)
	for i := range blocks {
		if blocks[i].Status == "active" {
			block = &blocks[i]
		}
	}
	if block == nil || len(block.Weeks) == 0 {
		return nil
	}

	var ev *Event
	if block.EventID != nil {
		for _, e := range a.S.Events(uid) {
			if e.ID == *block.EventID {
				cp := e
				ev = &cp
			}
		}
	}
	// A block can outlast its last event when it ends at a goal.
	if ev != nil && ev.Date < now.Format("2006-01-02") {
		ev = nil
	}

	ws, _ := WeekBounds(now)
	currentWeek := ws.Format("2006-01-02")

	// Nothing ahead to revise.
	future := 0
	for _, w := range block.Weeks {
		if w.WeekStart > currentWeek {
			future++
		}
	}
	if future == 0 {
		return nil
	}

	// The assessment for this block's event, which is the judgment the
	// revision reasons from.
	var assessment *ReadinessAssessment
	for i := range assessments {
		if ev != nil && assessments[i].EventID == ev.ID {
			assessment = &assessments[i]
		}
	}

	var user User
	for _, u := range a.S.Users() {
		if u.ID == uid {
			user = u
		}
	}

	// Availability for the remaining weeks: a revision that ignores the
	// athlete's actual schedule would recreate the problem it is fixing.
	var avail []WeekAvailability
	if endW := block.Weeks[len(block.Weeks)-1].WeekStart; endW > currentWeek {
		if end, err := time.Parse("2006-01-02", addDays(endW, 6)); err == nil {
			avail = SummariseAvailability(ws, end, user,
				a.S.Shifts(uid), a.S.Blocks(uid))
		}
	}

	var rBrief ReadinessBrief
	if ev != nil {
		rBrief = briefs[ev.ID]
	}
	brief := BuildRevisionBrief(*block, ev, assessment, compliance, rBrief,
		currentWeek, avail, now)
	acts := a.activitiesLive(uid)
	brief.VolumeTrend = summariseVolumeTrend(acts, currentWeek, revisionVolumeWeeks)
	var race *Event
	brief.RecentHours, race = ReferenceHours(acts, a.blockDisciplines(uid, *block, ev),
		a.S.Events(uid), ws, false)
	brief.PostRace = postRaceNote(race)
	brief.Preferences = a.preferencesFor(uid)
	brief.PastEventReviews = a.pastEventReviews(uid)
	brief.Priorities, brief.SeasonOutline = a.focusFor(uid, currentWeek)

	red := NewRedactor(a.S.Users(), uid, a.RedactPII)
	rev, err := a.Planner.For(c).RevisePlan(red.RedactRevisionBrief(brief))
	if err != nil {
		log.Printf("plan revision failed for user %d, plan unchanged: %v", uid, err)
		return nil
	}
	rev.Reason = red.Restore(rev.Reason)
	rev.AthleteMessage = red.Restore(rev.AthleteMessage)
	rev.TargetAdvice = red.Restore(rev.TargetAdvice)
	for i := range rev.Revisions {
		rev.Revisions[i].Why = red.Restore(rev.Revisions[i].Why)
		rev.Revisions[i].Focus = red.Restore(rev.Revisions[i].Focus)
	}
	rev.GeneratedAt = now.Format(time.RFC3339)

	// Validate before touching anything. A rejected revision leaves the week
	// as written, which is always safe.
	rev.Rejected = ValidateRevision(rev, block, currentWeek, ev)
	rev.Rejected = append(rev.Rejected,
		FloorRevisionToRecentVolume(rev, block, brief.RecentHours)...)
	for _, r := range rev.Rejected {
		log.Printf("plan revision for user %d rejected: %s", uid, r)
	}

	// On a block whose peak the athlete set, bigger changes are proposed,
	// not applied. A newer proposal replaces an older undecided one.
	if held := SplitForApproval(rev, block); len(held) > 0 {
		p := *rev
		p.Revisions = held
		p.Applied, p.Regenerated, p.Pending = 0, 0, 0
		block.PendingRevision = &p
		rev.Pending = len(held)
		a.S.SaveTrainingBlock(uid, *block)
		log.Printf("plan revision for user %d: %d week change(s) held for approval", uid, len(held))
	}

	if !rev.NeedsRevision || len(rev.Revisions) == 0 {
		a.storeRevision(uid, rev)
		return rev
	}

	regen := a.weeksWithSessions(uid, ApplyRevision(block, rev))
	block.Warnings = ValidateBlock(*block, ev, user)
	a.S.SaveTrainingBlock(uid, *block)

	// Rewrite the sessions for weeks whose shape changed. Sequential, and
	// bounded — a revision touching twenty weeks would be a redesign, and the
	// prompt asks for the fewest weeks that address the situation.
	if len(regen) > 0 {
		rev.Regenerated = a.regenerateWeeks(c, block, ev, regen, user, now)
	}
	a.storeRevision(uid, rev)
	return rev
}

// maxRevisionRegenerations bounds how many weeks one revision may rewrite.
// Beyond this it is not an adjustment, and rewriting the whole plan weekly is
// the behaviour this design exists to avoid.
const maxRevisionRegenerations = 8

// regenerateWeeks rewrites the sessions for the named weeks.
func (a *API) regenerateWeeks(c Call, block *TrainingBlock, ev *Event,
	weeks []string, user User, now time.Time) int {
	uid := c.UserID

	if len(weeks) > maxRevisionRegenerations {
		log.Printf("revision asked to regenerate %d weeks; capping at %d",
			len(weeks), maxRevisionRegenerations)
		weeks = weeks[:maxRevisionRegenerations]
	}

	wanted := map[string]bool{}
	for _, w := range weeks {
		wanted[w] = true
	}

	acts := a.activitiesLive(uid)
	shifts := a.S.Shifts(uid)
	calBlocks := a.S.Blocks(uid)
	existing := a.sessionsLive(uid)

	byWeek := map[string][]PlannedSession{}
	for _, s := range existing {
		if d, err := time.Parse("2006-01-02", s.Date); err == nil {
			w, _ := WeekBounds(d)
			k := w.Format("2006-01-02")
			byWeek[k] = append(byWeek[k], s)
		}
	}

	var all []PlannedSession
	done := 0
	for i := range block.Weeks {
		bw := &block.Weeks[i]
		if !wanted[bw.WeekStart] {
			continue
		}
		prev := addDays(bw.WeekStart, -7)
		res, _ := a.GenerateOneWeek(GenerateWeekInput{
			WeekStart: bw.WeekStart, User: user, Block: block, BlockWeek: bw,
			Event: ev, Activities: acts, LastWeek: byWeek[prev], Existing: byWeek[bw.WeekStart],
			Shifts: shifts, Blocks: calBlocks, Now: now, Call: c,
		})
		if len(res.Sessions) == 0 {
			continue
		}
		// A revision rewrites weeks nobody is watching. If the model failed
		// and the built-in generator stood in, keep the week as it was: a
		// written week is better than "run 23 min" saved silently over it.
		if res.Stubbed && a.Planner != nil {
			log.Printf("revision: week %s kept as written — generation fell back to the built-in generator", bw.WeekStart)
			continue
		}
		byWeek[bw.WeekStart] = res.Sessions
		all = append(all, res.Sessions...)
		bw.Generated = true
		done++
	}

	if len(all) > 0 {
		plan := Plan{
			ID: a.S.NextID(), UserID: uid,
			WeekStart:   all[0].Date,
			GeneratedAt: now.Format(time.RFC3339),
			Tier:        3, Status: "active",
			Summary: fmt.Sprintf("%d week(s) revised after the weekly assessment", done),
		}
		if err := a.saveFilledWeeks(uid, plan.ID, all); err != nil {
			return 0 // logged; the weeks stay as they were
		}
		a.S.AddPlan(uid, plan)
		a.S.SaveTrainingBlock(uid, *block)
	}
	return done
}

func (a *API) garminStatus(w http.ResponseWriter, r *http.Request) {
	if a.Garmin == nil {
		writeJSON(w, 200, map[string]any{
			"configured": false,
			"note":       "Running in demo mode. Set GARMIN_SERVICE_URL to connect real data.",
		})
		return
	}
	// Reachability is a property of the service; connection is a property of
	// the user. The UI shows both, because "Garmin is down" and "you have not
	// connected yet" need different actions from different people.
	uid := userID(r)
	if _, err := a.Garmin.Health(); err != nil {
		writeJSON(w, 200, map[string]any{
			"configured": true, "reachable": false, "error": err.Error(),
			"user_id": uid,
		})
		return
	}
	auth, err := a.Garmin.TokenStatus(uid)
	if err != nil {
		writeJSON(w, 200, map[string]any{
			"configured": true, "reachable": true, "user_id": uid,
			"auth": map[string]any{"authenticated": false, "reason": err.Error()},
		})
		return
	}
	status, _ := a.Garmin.Status(uid)
	writeJSON(w, 200, map[string]any{
		"configured": true, "reachable": true, "user_id": uid,
		"auth": auth, "sync": status,
	})
}

func (a *API) garminLogin(w http.ResponseWriter, r *http.Request) {
	if a.Garmin == nil {
		writeJSON(w, 400, map[string]string{"error": "garmin service not configured"})
		return
	}
	var body struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	json.NewDecoder(r.Body).Decode(&body)
	uid := userID(r)
	if !a.garminAttempt(w, uid) {
		return
	}
	out, err := a.Garmin.Login(uid, body.Email, body.Password)
	a.audit(r, "garmin.login", "user", strconv.Itoa(uid), map[string]any{"ok": err == nil})
	if err != nil {
		writeJSON(w, 401, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, 200, out)
}

// garminMFA completes a login waiting on a verification code.
//
// Separate from login because the code arrives seconds to minutes later, from
// a phone — the login request cannot block on it, and a web UI has nowhere to
// prompt from mid-request.
func (a *API) garminMFA(w http.ResponseWriter, r *http.Request) {
	if a.Garmin == nil {
		writeJSON(w, 400, map[string]string{"error": "garmin service not configured"})
		return
	}
	var body struct {
		Code string `json:"code"`
	}
	json.NewDecoder(r.Body).Decode(&body)
	if strings.TrimSpace(body.Code) == "" {
		writeJSON(w, 400, map[string]string{"error": "a code is required"})
		return
	}
	uid := userID(r)
	if !a.garminAttempt(w, uid) {
		return
	}
	out, err := a.Garmin.SubmitMFA(uid, body.Code)
	a.audit(r, "garmin.mfa", "user", strconv.Itoa(uid), map[string]any{"ok": err == nil})
	if err != nil {
		writeJSON(w, 401, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, 200, out)
}

// garminLogout disconnects one user's Garmin account, leaving the other's
// session and their synced activities alone.
func (a *API) garminLogout(w http.ResponseWriter, r *http.Request) {
	if a.Garmin == nil {
		writeJSON(w, 400, map[string]string{"error": "garmin service not configured"})
		return
	}
	out, err := a.Garmin.Logout(userID(r))
	a.audit(r, "garmin.logout", "user", strconv.Itoa(userID(r)), map[string]any{"ok": err == nil})
	if err != nil {
		writeJSON(w, 502, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, 200, out)
}

// garminSync pulls recent activities and daily metrics, merges them, and
// reconciles against the plan — the whole ingest loop in one call.
// garminSync is the HTTP entry point; syncGarmin below does the work, so the
// scheduler runs exactly the same code rather than a parallel copy that can
// drift.
func (a *API) garminSync(w http.ResponseWriter, r *http.Request) {
	if a.Garmin == nil {
		writeJSON(w, 400, map[string]string{"error": "garmin service not configured"})
		return
	}
	uid := userID(r)
	days := 30
	if v := r.URL.Query().Get("days"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			days = n
		}
	}

	added, updated, metrics, linked, err := a.syncGarmin(uid, days)
	if err != nil {
		writeJSON(w, 502, map[string]string{"error": err.Error()})
		return
	}
	a.syncHydration(uid, 2, 0)
	writeJSON(w, 200, map[string]any{
		"added": added, "updated": updated, "metrics": metrics,
		"reconciled": map[string]int{"linked": linked},
	})
}

// syncGarmin pulls recent activities and daily metrics, merges them preserving
// user edits, and reconciles against the plan.
func (a *API) syncGarmin(uid, days int) (added, updated, metrics, linked int, err error) {
	if a.Garmin == nil {
		return 0, 0, 0, 0, fmt.Errorf("garmin service not configured")
	}

	incoming, err := a.Garmin.Activities(uid, days, 200)
	if err != nil {
		return 0, 0, 0, 0, err
	}

	refs, err := a.S.ReadRefs(uid)
	if err != nil {
		return 0, 0, 0, 0, notRead(uid, err)
	}
	unlock := a.trainingLock(uid)
	defer unlock()
	existing, err := a.S.ReadActivities(uid)
	if err != nil {
		return 0, 0, 0, 0, notRead(uid, err)
	}
	phone, err := a.phoneActivities(uid)
	if err != nil {
		return 0, 0, 0, 0, notRead(uid, err)
	}
	had := garminIDs(existing)
	// Built from the stored activities rather than an in-memory map, so a
	// restart does not lose the mapping and re-add everything as new. Scoped
	// to this user by construction.
	byGarmin := map[int64]int{}
	for _, ex := range existing {
		if ex.GarminActivityID != 0 {
			byGarmin[ex.GarminActivityID] = ex.ID
		}
	}

	// Fallback identity for activities Garmin returns without an id.
	//
	// Dedup keys on the Garmin activity id, and a zero id looks up key 0,
	// matches nothing, and inserts. Every subsequent sync did it again — 200
	// duplicate rows from a 560-activity history. Sport plus start time is
	// the natural identity for those: two genuinely distinct sessions do not
	// begin at the same second in the same sport.
	// Indexed for EVERY existing activity, not only the id-less ones.
	//
	// The earlier version only indexed rows whose id was zero, which misses
	// the case that actually recurs: a stored activity that HAS an id, and an
	// incoming copy of the same session that does not. The lookup found
	// nothing and inserted, every single sync — one extra row per run, which
	// is why yesterday's session appeared once, Monday's twice and older ones
	// three times.
	bySportTime := map[string]int{}
	for _, x := range existing {
		bySportTime[activityKey(x.Sport, x.StartTime)] = x.ID
	}

	for _, ga := range withLegs(incoming) {
		conv, cerr := ConvertActivity(ga, uid, refs)
		if cerr != nil {
			continue
		}
		// Match on the Garmin id first, then fall back to sport and start
		// time — and fall back even when the incoming activity HAS an id.
		//
		// Garmin does not always return the same id for the same session: a
		// re-upload, an edit in Connect, or the paged endpoint disagreeing
		// with the date-range one all produce a new id for a session already
		// stored. Trusting the id alone means storing it twice.
		var existingID int
		var ok bool
		if ga.GarminActivityID != 0 {
			existingID, ok = byGarmin[ga.GarminActivityID]
		}
		if !ok {
			existingID, ok = bySportTime[activityKey(conv.Sport, conv.StartTime)]
		}
		if ok {
			for i := range existing {
				if existing[i].ID != existingID {
					continue
				}
				// Preserve everything the user owns — a re-sync must never
				// silently revert a correction.
				conv.ID = existing[i].ID
				conv.PackWeightK = existing[i].PackWeightK
				conv.PlannedSessionID = existing[i].PlannedSessionID
				conv.LinkSource = existing[i].LinkSource
				conv.LinkConfidence = existing[i].LinkConfidence
				conv.Archived = existing[i].Archived
				if phone[existing[i].ID] {
					conv.Name = existing[i].Name
				}
				if hasUserEdits(existing[i].StrengthSets) {
					conv.StrengthSets = existing[i].StrengthSets
				}
				if conv.PackWeightK > 0 {
					conv.Vectors = ScoreVectors(conv.Sport, conv.Intensity,
						conv.DurationS/60, conv.PackWeightK, refs.WeightKg, conv.ElevGainM)
					conv.Contrib = ScoreContrib(conv.Sport, conv.Vectors)
				}
				// Count only real changes: the hourly poll sees the same
				// activities again and again, and "200 updated" every hour
				// said nothing about what Garmin actually changed.
				if !sameActivity(existing[i], conv) {
					updated++
				}
				existing[i] = conv
				break
			}
			continue
		}
		// The watch's side of a workout logged on the phone.
		if joinWatch(existing, conv, phone) {
			updated++
			continue
		}
		conv.ID = a.S.NextID()
		conv.GarminActivityID = ga.GarminActivityID
		// Index it either way, so a repeat within this same batch is caught.
		bySportTime[activityKey(conv.Sport, conv.StartTime)] = conv.ID
		if conv.GarminActivityID != 0 {
			byGarmin[conv.GarminActivityID] = conv.ID
		}
		existing = append(existing, conv)
		added++
	}

	archived := archiveSplitRaces(existing, incoming, had)
	// Most polls bring nothing new, and then there is nothing to save.
	if added > 0 || updated > 0 || archived {
		SortActivities(existing)
		a.S.SetActivities(uid, existing)
	}
	unlock() // the next call waits on Garmin

	if daily, derr := a.Garmin.Daily(uid, days); derr == nil {
		if metrics, err = a.mergeDaily(uid, daily); err != nil {
			return added, updated, 0, 0, err
		}
	}
	if gerr := a.syncGear(uid, added > 0); gerr != nil {
		log.Printf("garmin: reading user %d's gear: %v", uid, gerr) // the last read stands
	}

	// Reconcile immediately: newly ingested activities should resolve their
	// planned sessions without waiting for anything else.
	unlock = a.trainingLock(uid)
	defer unlock()
	existing, sessions, err := a.readTraining(uid) // a workout may have been finished meanwhile
	if err != nil {
		return added, updated, metrics, 0, notRead(uid, err)
	}
	now := a.S.Now()
	fromS := now.AddDate(0, 0, -days).Format("2006-01-02")
	var aw []Activity
	for _, x := range existing {
		if LocalDate(x.StartTime) >= fromS {
			aw = append(aw, x)
		}
	}
	var sw []PlannedSession
	for _, x := range sessions {
		if x.Date >= fromS {
			sw = append(sw, x)
		}
	}
	rec := Reconcile(aw, sw, now)
	a.saveReconciled(uid, rec, existing, sessions)
	unlock() // laps wait on Garmin too
	a.readNewLaps(uid)

	return added, updated, metrics, len(rec.Linked), nil
}

func (a *API) mergeDaily(uid int, rows []GarminDaily) (int, error) {
	existing, err := a.S.ReadMetrics(uid)
	if err != nil {
		return 0, notRead(uid, err)
	}
	byDate := map[string]int{}
	for i, m := range existing {
		byDate[m.Date] = i
	}
	n := 0
	for _, r := range rows {
		m := DailyMetric{UserID: uid, Date: r.Date}
		if i, ok := byDate[r.Date]; ok {
			m = existing[i]
		}
		// Only overwrite what Garmin actually returned — a missing HRV reading
		// must not blank an existing one.
		if r.HRVMs != nil {
			m.HRVMs = *r.HRVMs
		}
		if r.RestingHR != nil {
			m.RestingHR = *r.RestingHR
		}
		if r.SleepH != nil {
			m.SleepH = *r.SleepH
		}
		if r.SleepScore != nil {
			m.SleepScore = *r.SleepScore
		}
		if r.BodyBatteryHigh != nil {
			m.BodyBattery = *r.BodyBatteryHigh
		}
		if r.WeightKg != nil && *r.WeightKg > 0 {
			m.WeightKg = *r.WeightKg
		}
		if r.BodyFatPct != nil && *r.BodyFatPct > 0 {
			m.BodyFatPct = *r.BodyFatPct
		}
		if r.TotalKcal != nil && *r.TotalKcal > 0 {
			m.TotalKcal, m.ActiveKcal = *r.TotalKcal, 0
			if r.ActiveKcal != nil {
				m.ActiveKcal = *r.ActiveKcal
			}
		}
		if r.StressAvg != nil {
			m.StressAvg = *r.StressAvg
		}
		if i, ok := byDate[r.Date]; ok {
			existing[i] = m
		} else {
			existing = append(existing, m)
			byDate[r.Date] = len(existing) - 1
		}
		n++
	}
	a.S.SetMetrics(uid, existing)
	a.syncTestsFromGarmin(uid, existing)
	return n, nil
}

// syncTestsFromGarmin turns Garmin measurements into tracked test results.
//
// Weight and resting HR are defined as manual test protocols, but a scale and
// a watch already record both daily — that data was landing in daily_metrics
// and going nowhere, so the Testing page showed empty cards for the two
// measurements the athlete has most of.
//
// Routing through a test result rather than writing refs directly is the
// point: a result carries a date, appears in the trend history, and goes
// through ApplyTestToRefs like any other — so a weight change moves the ruck
// load curve and power-to-weight through the same path a typed one would.
func (a *API) syncTestsFromGarmin(uid int, metrics []DailyMetric) {
	tests, err := a.S.ReadTests(uid)
	if err != nil {
		notRead(uid, err) // logged; the next sync finds them again
		return
	}
	refs, err := a.S.ReadRefs(uid)
	if err != nil {
		notRead(uid, err)
		return
	}
	created := SyncTestsFromMetrics(metrics, tests, a.S.NextID)
	if len(created) == 0 {
		return
	}
	for _, t := range created {
		a.S.SaveTest(uid, t)
	}

	// Apply only the newest of each kind. Replaying ninety days of weigh-ins
	// through refs would log a change for every one and leave the same value
	// at the end.
	newest := map[TestKind]TestResult{}
	for _, t := range created {
		if cur, ok := newest[t.Kind]; !ok || t.Date > cur.Date {
			newest[t.Kind] = t
		}
	}
	var changes []string
	for _, t := range newest {
		updated, ch := ApplyTestToRefs(refs, t)
		refs = updated
		changes = append(changes, ch...)
	}
	if len(changes) > 0 {
		a.S.SetRefs(uid, refs)
		for _, c := range changes {
			log.Printf("user %d: %s (from Garmin)", uid, c)
		}
	}
}

// garminBackfill starts a historical pull and drains it incrementally, so a
// multi-hour run persists as it goes rather than risking everything at the end.
func (a *API) garminBackfill(w http.ResponseWriter, r *http.Request) {
	if a.Garmin == nil {
		writeJSON(w, 400, map[string]string{"error": "garmin service not configured"})
		return
	}
	uid := userID(r)

	if r.Method == http.MethodPost {
		years := 3
		if v := r.URL.Query().Get("years"); v != "" {
			if n, err := strconv.Atoi(v); err == nil && n > 0 {
				years = n
			}
		}
		if err := a.Garmin.StartBackfill(uid, years); err != nil {
			writeJSON(w, 502, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 202, map[string]any{
			"started": true, "years": years,
			"note": "Drain with GET as it runs. Expect hours for three years.",
		})
		return
	}

	// GET drains whatever is ready. Reading comes first: a batch is handed
	// over once, and would be lost if there were nothing to add it to.
	unlock := a.trainingLock(uid)
	defer unlock()
	existing, err := a.S.ReadActivities(uid)
	if err != nil {
		readFailed(w, uid, err)
		return
	}
	phone, err := a.phoneActivities(uid)
	if err != nil {
		readFailed(w, uid, err)
		return
	}
	refs, err := a.S.ReadRefs(uid)
	if err != nil {
		readFailed(w, uid, err)
		return
	}
	batch, more, err := a.Garmin.Drain(uid, 500)
	if err != nil {
		writeJSON(w, 502, map[string]string{"error": err.Error()})
		return
	}

	had := garminIDs(existing)
	seen := map[int64]bool{}
	// Sport plus start time as well as the id, for the same reason as the
	// sync path: Garmin does not always return the same id for a session it
	// has already given us, and an id-only check inserts a second copy.
	seenKey := map[string]bool{}
	for _, ex := range existing {
		if ex.GarminActivityID != 0 {
			seen[ex.GarminActivityID] = true
		}
		seenKey[activityKey(ex.Sport, ex.StartTime)] = true
	}

	added, skipped := 0, 0
	for _, ga := range withLegs(batch) {
		if ga.GarminActivityID != 0 && seen[ga.GarminActivityID] {
			continue
		}
		conv, err := ConvertActivity(ga, uid, refs)
		if err != nil {
			skipped++
			continue
		}
		// Second check, after conversion, because the key needs the parsed
		// sport and start time.
		key := activityKey(conv.Sport, conv.StartTime)
		if seenKey[key] || joinWatch(existing, conv, phone) {
			continue
		}
		conv.ID = a.S.NextID()
		conv.GarminActivityID = ga.GarminActivityID
		if conv.GarminActivityID != 0 {
			seen[conv.GarminActivityID] = true
		}
		seenKey[key] = true
		existing = append(existing, conv)
		added++
	}
	archiveSplitRaces(existing, batch, had)
	SortActivities(existing)
	a.S.SetActivities(uid, existing)
	unlock()

	status, _ := a.Garmin.Status(uid)
	writeJSON(w, 200, map[string]any{
		"added": added, "skipped": skipped, "more": more,
		"total_activities": len(existing), "status": status,
	})
}

// protocols returns the built-in catalog plus this user's custom tests, each
// carrying whether it is pinned to the dashboard.
// garminImport ingests a Garmin export file. Same merge and reconcile path as
// the API sync — only the source differs.
func (a *API) garminImport(w http.ResponseWriter, r *http.Request) {
	if a.Garmin == nil {
		writeJSON(w, 400, map[string]string{"error": "garmin service not configured"})
		return
	}
	uid := userID(r)

	// Small parts in memory, the file itself spooled to /tmp.
	if err := r.ParseMultipartForm(16 << 20); err != nil {
		msg := "could not read the upload"
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeJSON(w, 413, map[string]string{"error": fmt.Sprintf("the file is larger than %d MB", MaxImportBytes>>20)})
			return
		}
		writeJSON(w, 400, map[string]string{"error": msg})
		return
	}
	defer r.MultipartForm.RemoveAll() //nolint:errcheck
	file, header, err := r.FormFile("file")
	if err != nil {
		writeJSON(w, 400, map[string]string{"error": "no file provided"})
		return
	}
	defer file.Close()
	if ext := strings.ToLower(filepath.Ext(header.Filename)); ext != ".zip" && ext != ".csv" && ext != ".fit" {
		writeJSON(w, 400, map[string]string{"error": "expected a .fit, .csv or .zip file"})
		return
	}

	data, err := io.ReadAll(file)
	if err != nil {
		writeJSON(w, 400, map[string]string{"error": err.Error()})
		return
	}

	incoming, stats, err := a.Garmin.Import(header.Filename, data)
	if err != nil {
		writeJSON(w, 422, map[string]string{"error": err.Error()})
		return
	}

	defer a.trainingLock(uid)()
	refs, err := a.S.ReadRefs(uid)
	if err != nil {
		readFailed(w, uid, err)
		return
	}
	existing, sessions, err := a.readTraining(uid)
	if err != nil {
		readFailed(w, uid, err)
		return
	}
	phone, err := a.phoneActivities(uid)
	if err != nil {
		readFailed(w, uid, err)
		return
	}
	had := garminIDs(existing)
	byGarmin := map[int64]bool{}
	for _, x := range existing {
		if x.GarminActivityID != 0 {
			byGarmin[x.GarminActivityID] = true
		}
	}
	// Exports often carry no activity id, so duplicates are caught on
	// sport + start time instead — re-importing the same file must not
	// double every session.
	seen := map[string]bool{}
	for _, x := range existing {
		seen[x.Sport+x.StartTime.Format(time.RFC3339)] = true
	}

	added, dupes, skipped := 0, 0, 0
	for _, ga := range withLegs(incoming) {
		conv, err := ConvertActivity(ga, uid, refs)
		if err != nil {
			skipped++
			continue
		}
		if ga.GarminActivityID != 0 && byGarmin[ga.GarminActivityID] {
			dupes++
			continue
		}
		key := conv.Sport + conv.StartTime.Format(time.RFC3339)
		if seen[key] || joinWatch(existing, conv, phone) {
			dupes++
			continue
		}
		conv.ID = a.S.NextID()
		if ga.GarminActivityID != 0 {
			conv.GarminActivityID = ga.GarminActivityID
			byGarmin[ga.GarminActivityID] = true
		}
		seen[key] = true
		existing = append(existing, conv)
		added++
	}
	archiveSplitRaces(existing, incoming, had)
	SortActivities(existing)
	a.S.SetActivities(uid, existing)

	// Reconcile so imported activities resolve their planned sessions.
	now := a.S.Now()
	rec := Reconcile(existing, sessions, now)
	existing, sessions = ApplyReconcile(rec, existing, sessions)
	a.S.SetActivities(uid, existing)
	a.S.SetSessions(uid, sessions)

	writeJSON(w, 200, map[string]any{
		"added": added, "duplicates": dupes, "skipped": skipped,
		"parsed": stats, "total_activities": len(existing),
		"reconciled": len(rec.Linked),
	})
}

// blocks lists training blocks, newest first.
func (a *API) blocks(w http.ResponseWriter, r *http.Request) {
	uid := userID(r)
	a.refreshBlockBenchmarks(uid)
	bs := a.S.TrainingBlocks(uid)
	if bs == nil {
		bs = []TrainingBlock{}
	}
	tests, acts, now := a.testsLive(uid), a.activitiesLive(uid), a.S.Now()
	for i := range bs {
		if bs[i].Status == "active" && len(bs[i].Benchmarks) > 0 {
			p := ComputeBlockProgress(bs[i], tests, acts, now)
			bs[i].Progress = &p
		}
	}
	// Mark which weeks already have sessions, so the UI can show progress
	// without the caller cross-referencing.
	sessions := a.sessionsLive(uid)
	has := map[string]bool{}
	for _, sess := range sessions {
		if ws, err := time.Parse("2006-01-02", sess.Date); err == nil {
			start, _ := WeekBounds(ws)
			has[start.Format("2006-01-02")] = true
		}
	}
	for i := range bs {
		for j := range bs[i].Weeks {
			bs[i].Weeks[j].Generated = has[bs[i].Weeks[j].WeekStart]
		}
	}
	writeJSON(w, 200, bs)
}

// previewBlock shows what a block would look like without committing to it.
// Seeing twelve weeks laid out is the point — the length is not a setting,
// it is however many weeks remain before the event.
func (a *API) previewBlock(w http.ResponseWriter, r *http.Request) {
	uid := userID(r)
	q := r.URL.Query()
	block, err := a.buildBlockFor(callFor(r, uid), q.Get("event_id"), q.Get("peak_hours"), q.Get("intent"))
	if err != nil {
		writeJSON(w, 400, map[string]string{"error": err.Error()})
		return
	}
	a.PlanBlockBenchmarks(uid, &block)
	// Saving a block is free; generating its weeks is not. Say so while the
	// decision is still in front of the athlete — a 26-week fill is one model
	// call per week and lands in dollars, not cents.
	writeJSON(w, 200, map[string]any{
		"block":                   block,
		"estimated_fill_cost_usd": a.fillCost(len(block.Weeks)),
	})
}

// saveBlockIntent changes what the athlete wants from the plan they are on,
// without replacing it. Priorities shift mid-block — "the swim is fine now,
// it's the bike" — and rebuilding the plan to say so would clear every
// planned session. The next week written reads the new words.
func (a *API) saveBlockIntent(w http.ResponseWriter, r *http.Request) {
	uid := userID(r)
	var body struct {
		Intent string `json:"intent"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, 400, map[string]string{"error": "intent: expected {\"intent\": \"...\"}"})
		return
	}
	intent, err := cleanBlockIntent(body.Intent)
	if err != nil {
		writeJSON(w, 400, map[string]string{"error": err.Error()})
		return
	}
	for _, b := range a.S.TrainingBlocks(uid) {
		if b.Status == "active" {
			b.Intent = intent
			writeJSON(w, 200, a.S.SaveTrainingBlock(uid, b))
			return
		}
	}
	writeJSON(w, 404, map[string]string{"error": "there is no active plan to change"})
}

// restartBlock replaces the current plan with a new one.
//
// Existing future sessions are cleared; past ones are kept, because they are
// the training history everything else is computed from. Superseding rather
// than deleting the old block means "what was I doing before I changed plans"
// stays answerable.
func (a *API) restartBlock(w http.ResponseWriter, r *http.Request) {
	uid := userID(r)
	var body struct {
		EventID   string  `json:"event_id"`
		PeakHours float64 `json:"peak_hours"`
		Reason    string  `json:"reason"`
		// Intent is what the athlete wants the plan to do, in their words.
		// A previewed block carries its own, the one it was designed for.
		Intent string `json:"intent"`
		// Block is the preview the athlete read and approved. When present
		// it is saved as-is: designing again here cost a second model call
		// and saved a different block from the one they had just reviewed.
		Block *TrainingBlock `json:"block"`
	}
	json.NewDecoder(r.Body).Decode(&body)

	var block TrainingBlock
	if body.Block != nil && len(body.Block.Weeks) > 0 {
		var err error
		block, err = a.acceptPreviewedBlock(uid, *body.Block)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
	} else {
		peak := ""
		if body.PeakHours > 0 {
			peak = fmt.Sprintf("%g", body.PeakHours)
		}
		var err error
		block, err = a.buildBlockFor(callFor(r, uid), body.EventID, peak, body.Intent)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
	}

	// Read before anything is saved, so that a failure leaves the old plan whole.
	sessions, err := a.S.ReadSessions(uid)
	if err != nil {
		readFailed(w, uid, err)
		return
	}

	// Retire any active block.
	existing := a.S.TrainingBlocks(uid)
	for i := range existing {
		if existing[i].Status == "active" {
			existing[i].Status = "superseded"
			a.S.SaveTrainingBlock(uid, existing[i])
		}
	}
	if body.Reason != "" {
		block.Note = strings.TrimSpace(body.Reason + " " + block.Note)
	}
	stampDesignedHours(&block)
	block.Progress = nil
	a.PlanBlockBenchmarks(uid, &block)
	// A peak typed by the athlete is a decision the weekly revision must ask
	// before overriding. See SplitForApproval.
	block.PeakSetByAthlete = body.PeakHours > 0
	block.PendingRevision = nil
	saved := a.S.SaveTrainingBlock(uid, block)

	// Clear future sessions only. Past sessions are history — deleting them
	// would rewrite the compliance record and the fitness that depends on it.
	now := a.S.Now()
	today := now.Format("2006-01-02")
	var kept []PlannedSession
	var cleared []int
	for _, sess := range sessions {
		if sess.Date > today && sess.Status == "planned" && !sess.Archived {
			cleared = append(cleared, sess.ID)
			continue
		}
		kept = append(kept, sess)
	}
	a.S.ReplaceSessions(uid, kept, cleared)

	writeJSON(w, 200, map[string]any{
		"block": saved, "cleared_sessions": len(cleared),
		"note": "Past sessions kept as history. Build the first week from the schedule.",
	})
}

// buildBlockFor resolves the event and volume, then lays out the weeks.
func (a *API) buildBlockFor(c Call, eventIDStr, peakStr, intent string) (TrainingBlock, error) {
	uid := c.UserID
	intent, err := cleanBlockIntent(intent)
	if err != nil {
		return TrainingBlock{}, err
	}
	var user User
	for _, u := range a.S.Users() {
		if u.ID == uid {
			user = u
		}
	}

	// What the block builds toward, from the goal timeline: every dated
	// objective that leads the week it falls in, up to the last that matters
	// most. Naming an event only sets where the block ends; what comes before
	// it is still on the way. "none" is a plain four-week cycle.
	now := a.S.Now()
	thisWeek, _ := WeekBounds(now)
	events, goals := a.liveEvents(uid), a.liveGoals(uid)
	prefs := a.S.Preferences(uid)
	objs := a.objectives(uid, a.readinessFor(uid))
	var legs []blockLeg
	switch eventIDStr {
	case "none":
	case "":
		legs = seasonLegs(objs, thisWeek, prefs.FocusChoices, "")
	default:
		id, err := strconv.Atoi(eventIDStr)
		if err != nil {
			return TrainingBlock{}, fmt.Errorf("bad event id")
		}
		var target *Event
		for _, e := range a.S.Events(uid) {
			if e.ID == id {
				cp := e
				target = &cp
			}
		}
		if target == nil {
			return TrainingBlock{}, fmt.Errorf("event not found")
		}
		legs = seasonLegs(objs, thisWeek, prefs.FocusChoices, fmt.Sprintf("event:%d", id))
		if len(legs) == 0 {
			// Past, or of a kind that names no sport.
			legs = []blockLeg{legFor(Objective{Key: fmt.Sprintf("event:%d", id), Name: target.Name,
				Source: "event", Date: target.Date, EndDate: target.EndDate, TaperWeeks: taperWeeks(target)})}
		}
	}
	// The event the block is judged against: the last one it builds to.
	var ev *Event
	var keys []string
	for _, l := range legs {
		keys = append(keys, l.Key)
		for i := range events {
			if l.Key == fmt.Sprintf("event:%d", events[i].ID) {
				ev = &events[i]
			}
		}
	}

	// Volume: recent actual, floored by what they say a normal week is.
	//
	// The event's own disciplines count in full and other training at half:
	// see TrainingBaselineHours for why neither extreme is right.
	acts := a.activitiesLive(uid)
	recent := TrainingBaselineHours(acts, volumeDisciplines(keys, events, goals, now.Format("2006-01-02")), thisWeek, 4)

	// Count sessions, not just minutes: four weeks holding two activities
	// averages out to a number that looks like training and is not.
	recentCount := 0
	since := now.AddDate(0, 0, -28)
	for _, x := range acts {
		if !x.StartTime.Before(since) {
			recentCount++
		}
	}

	starting := recent
	// Too little history to believe. Fall back to what they say a normal week
	// is — a stated 8 hours beats a measured 0.4 from a Garmin that never
	// connected.
	if recentCount < minSessionsToTrustVolume && user.TypicalWeeklyHours > 0 {
		// Not the full stated volume: they may genuinely be detrained. Start
		// at 70% of normal, which is a realistic re-entry either way.
		starting = round1(user.TypicalWeeklyHours * 0.7)
	}
	if starting <= 0 {
		starting = user.TypicalWeeklyHours
	}
	if starting <= 0 {
		starting = 5
	}

	// Just after a race the last four weeks are its taper and rest. The block
	// resumes where training does after a race, not from that trough, and
	// opens with whatever recovery the race is still owed. The race is past,
	// so it is not among the live events.
	var recover int
	var recoverFrom string
	var recoverPeak, normal float64
	if ref, race := ReferenceHours(acts, volumeDisciplines(keys, events, goals, now.Format("2006-01-02")), a.S.Events(uid), thisWeek, true); race != nil {
		recent = ref
		starting = math.Max(starting, ref)
		rd, _ := time.Parse("2006-01-02", race.Date)
		rw, _ := WeekBounds(rd)
		after := int(thisWeek.Sub(rw).Hours()/24) / 7
		// The race week is the first easy week.
		recover = max(0, recoveryAfter(taperWeeks(race))+1-after)
		recoverFrom, recoverPeak = race.Name, round1(ref/reopenShare)
		// Back to their usual week quickly: what they say it is, or what
		// they held before the race if that was more.
		normal = math.Max(user.TypicalWeeklyHours, recoverPeak)
	}

	// Peak volume, which is not the same as typical volume.
	//
	// This used to be TypicalWeeklyHours outright — so a block peaked at
	// exactly what the athlete already does every week, and the "build"
	// climbed to their own baseline. A peak week is meant to exceed a normal
	// one; that is what makes it a peak.
	//
	// The multiplier is modest on purpose: 1.3 is a real step up that stays
	// inside what someone training consistently can absorb, and the weekly
	// ramp and recovery weeks still govern how they get there.
	peak := 0.0
	if peakStr != "" {
		if v, err := strconv.ParseFloat(peakStr, 64); err == nil && v > 0 {
			peak = v
		}
	}
	if peak <= 0 {
		// Build from the larger of their stated normal week and what they
		// have actually been doing. Someone mid-layoff should still peak
		// against the athlete they are, not the fortnight they just had.
		base := user.TypicalWeeklyHours
		if starting > base {
			base = starting
		}
		peak = round1(base * peakMultiplier)
	}
	explicitPeak := peakStr != "" && peak > 0
	// A block that never exceeds where it starts is not a build.
	peak = math.Max(peak, starting)
	plan := blockPlan{Start: thisWeek, Legs: legs, StartingHours: starting, PeakHours: peak,
		PeakSet: explicitPeak, Busy: busyWeeks(objs, legs), Free: map[string]float64{},
		Recover: recover, RecoverFrom: recoverFrom, RecoverPeak: recoverPeak, Normal: normal}
	for _, w := range SummariseAvailability(thisWeek, thisWeek.AddDate(0, 0, 7*(MaxBlockWeeks+blockSlackWeeks)-1), user,
		a.S.Shifts(uid), a.S.Blocks(uid)) {
		plan.Free[w.WeekStart] = w.TrainableHours
	}
	if !explicitPeak {
		// Cap the default at what the runway can reach. 1.3 × a stated
		// ten-hour week is thirteen hours, which eight weeks out from a
		// four-hour start is not a peak anyone arrives at intact. An
		// explicit peak is the athlete's call and is left alone; the
		// validator says if it is aggressive.
		if probe, err := seasonBlock(user, plan, now); err == nil {
			if reach := ReachablePeakHours(starting, buildWeeksAfterFirst(probe)); reach > 0 {
				plan.PeakHours = math.Max(starting, math.Min(peak, reach))
			}
		}
	}
	peak = plan.PeakHours

	// The deterministic block is built first, always. With the split planner
	// it is the block. With PLANNER_MODE=full a model designs its own, and
	// this is the fallback and the dates it must fit.
	base, err := seasonBlock(user, plan, now)
	if err != nil {
		return base, err
	}
	base.Intent = intent
	base.Warnings = append(ValidateBlock(base, ev, user),
		ValidateBlockStart(base.Weeks, recent, base.StartDate)...)
	if a.Planner == nil || a.SplitWeeks {
		return base, nil
	}

	designed, derr := a.designBlock(c, user, ev, base, starting, peak, explicitPeak, acts)
	if derr != nil {
		// A model failure is not a failure of the request: the periodised
		// block is a correct answer, just a less tailored one.
		log.Printf("block design fell back to the built-in periodisation: %v", derr)
		return base, nil
	}
	return designed, nil
}

// designBlock asks the model to lay out the weeks, then checks what comes back.
//
// The model gets the dates, the athlete's history, their commitments and their
// other events. It decides phases, hours, where recovery falls and how the
// taper is shaped. Go then validates the ramp and taper, repairs anything
// structurally malformed, and attaches the warnings — advisory, never
// rejecting, the same contract as the sequence rules.
func (a *API) designBlock(c Call, user User, ev *Event, base TrainingBlock,
	starting, peak float64, explicitPeak bool, acts []Activity) (TrainingBlock, error) {

	uid := c.UserID
	brief := map[string]any{
		"weeks_available":      len(base.Weeks),
		"start_week":           base.StartDate,
		"experience":           user.Experience,
		"typical_weekly_hours": user.TypicalWeeklyHours,
		"recent_weekly_hours":  starting,
		"suggested_peak_hours": peak,
		// The athlete typed this peak, rather than it being derived. It is
		// then a decision, not a suggestion.
		"peak_hours_set_by_athlete": explicitPeak,
		"shift_worker":              user.ShiftWorker,
		"units":                     user.Units,
	}
	if ev != nil {
		brief["event"] = map[string]any{
			"name": ev.Name, "kind": ev.Kind, "date": ev.Date,
			"priority":            ev.Priority,
			"altitude_ft":         fmt.Sprintf("%.0f", MetresToFeet(float64(ev.AltitudeM))),
			"typical_taper_weeks": taperWeeks(ev),
		}
	}
	brief["recent_training"] = summariseTrainingByDiscipline(acts, user, a.S.Now())
	if d := planDisciplines(ev); len(d) > 0 {
		brief["recent_weekly_hours_counts"] = d
	}
	// Where the athlete stands in numbers, so the block can be pitched at
	// the event's real demand — and so the gaps in testing are visible when
	// the arc is decided, not discovered in week eight.
	if perf := a.performanceFor(uid, user); perf != nil {
		brief["performance"] = perf
	}
	if p := a.preferencesFor(uid); p != nil {
		brief["athlete_preferences"] = p
	}
	if base.Intent != "" {
		brief["block_intent"] = base.Intent
	}
	if p := a.pastEventReviews(uid); len(p) > 0 {
		brief["past_event_reviews"] = p
	}

	// Which disciplines this athlete's calendar actually supports. A block is
	// where the discipline mix is decided, so leaving this to the week prompt
	// alone meant every week inherited a ruck emphasis the athlete had no
	// event to justify.
	liveEv, liveGoals := a.liveEvents(uid), a.liveGoals(uid)
	if g := disciplineGuidanceOrNil(liveEv, liveGoals...); g != nil {
		brief["discipline_guidance"] = g
	}
	// The athlete's goals, so the block's emphasis serves what they actually
	// want and not only the event's distances.
	if g := goalsForBrief(liveGoals, liveEv); len(g) > 0 {
		brief["goals"] = g
	}

	// Say plainly when there is not enough history to plan from.
	//
	// recent_weekly_hours is a 28-day average, and an athlete whose Garmin
	// never connected has one near zero. Without this the model reads that as
	// "trains almost nothing" and designs a block to match — which is how a
	// 70.3 build came out peaking at 8 hours with 4-hour base weeks.
	//
	// Their stated typical week is the better estimate in that case, and the
	// model needs to be told which number to trust.
	recentSessions := 0
	since := a.S.Now().AddDate(0, 0, -28)
	for _, x := range acts {
		if !x.StartTime.Before(since) {
			recentSessions++
		}
	}
	if recentSessions < minSessionsToTrustVolume {
		brief["history_warning"] = fmt.Sprintf(
			"Only %d activities in the last 28 days — not enough to describe "+
				"this athlete's real volume. recent_weekly_hours is unreliable; "+
				"plan from typical_weekly_hours (%.1f h) instead, and build "+
				"conservatively because the starting point is genuinely unknown.",
			recentSessions, user.TypicalWeeklyHours)
		brief["recent_hours_reliable"] = false
	} else {
		brief["recent_hours_reliable"] = true
	}

	// Per-week availability, so recovery weeks can land where the athlete is
	// least able to train anyway. Without this the model knows only
	// shift_worker true/false, which is not enough to place anything.
	if start, err := time.Parse("2006-01-02", base.StartDate); err == nil {
		end := start.AddDate(0, 0, len(base.Weeks)*7)
		avail := SummariseAvailability(start, end, user,
			a.S.Shifts(uid), a.S.Blocks(uid))
		if len(avail) > 0 {
			brief["weekly_availability"] = avail
			brief["availability_note"] = "trainable_hours is capped at " +
				"3h per day: a free evening is not three hours of training. " +
				"long_session_days counts days with an unbroken 3-hour window."
		}
	}
	if user.WorkStart != "" && user.WorkEnd != "" {
		brief["work_hours"] = user.WorkStart + "–" + user.WorkEnd
	}

	// Other events in the window are the main reason a mechanical block goes
	// wrong: a hunt in week 9 is a disrupted week whether or not the plan
	// admits it, and the model can place the recovery week there instead of
	// fighting it.
	var others []map[string]any
	end := base.EndDate
	for _, e := range a.S.Events(uid) {
		if ev != nil && e.ID == ev.ID {
			continue
		}
		if e.Date < base.StartDate || e.Date > end {
			continue
		}
		others = append(others, map[string]any{
			"name": e.Name, "kind": e.Kind, "date": e.Date,
			"end_date": e.EndDate, "priority": e.Priority,
		})
	}
	if len(others) > 0 {
		brief["other_events_in_window"] = others
	}
	// Which objective leads when, and the built-in design's answer to it.
	if f, outline := a.focusFor(uid, base.StartDate); f != nil {
		f, outline = NewRedactor(a.S.Users(), uid, a.RedactPII).Timeline(f, outline)
		brief["priorities"], brief["season_outline"] = f, outline
	}
	var stages []map[string]any
	for _, w := range base.Weeks {
		if n := len(stages); w.Toward != "" && (n == 0 || stages[n-1]["toward"] != w.Toward) {
			stages = append(stages, map[string]any{"from_week": w.Index, "toward": w.Toward})
		}
	}
	if len(stages) > 1 {
		brief["stages"] = stages
	}

	red := NewRedactor(a.S.Users(), uid, a.RedactPII)
	design, err := a.Planner.For(c).DesignBlock(red.RedactMap(brief))
	if err != nil {
		return base, err
	}
	if len(design.Weeks) == 0 {
		return base, fmt.Errorf("model returned no weeks")
	}

	out := base
	out.Weeks = design.Weeks
	if design.Name != "" {
		out.Name = design.Name
	}
	if design.PeakHours > 0 {
		out.PeakHours = design.PeakHours
	}
	out.Note = design.Rationale
	// What could derail it, in the model's words. Asked for and returned,
	// but dropped here, so the preview never showed it.
	out.Risks = design.Risks
	out.Provider = design.Provider
	out.Model = design.Model
	out.CostUSD = design.CostUSD

	// Structural repair first — dates and indices are Go's to assign, and a
	// week the model numbered wrongly would never match a calendar week.
	repaired := RepairBlock(&out, base.StartDate, len(base.Weeks))
	for i := range out.Weeks {
		out.Weeks[i].Toward, out.Weeks[i].TowardKey = base.Weeks[i].Toward, base.Weeks[i].TowardKey
	}
	out.Warnings = ValidateBlock(out, ev, user)
	out.Warnings = append(out.Warnings,
		ValidateBlockStart(out.Weeks, starting, base.StartDate)...)
	if explicitPeak {
		got := 0.0
		for _, w := range out.Weeks {
			if w.Phase != PhaseTaper {
				got = math.Max(got, w.Hours)
			}
		}
		if math.Abs(got-peak) > 0.5 {
			out.Warnings = append(out.Warnings, BlockWarning{
				Rule: "peak_not_as_set", Severity: "strong",
				Message: fmt.Sprintf("You set the peak at %.1fh; this design peaks at %.1fh. "+
					"Redesign, or save it knowing it differs.", peak, got),
			})
		}
	}
	if repaired > 0 {
		log.Printf("block design: repaired %d structural issue(s)", repaired)
	}
	return out, nil
}

func (a *API) schedulerStatus(w http.ResponseWriter, r *http.Request) {
	if a.Scheduler == nil {
		writeJSON(w, 200, map[string]any{"running": false, "note": "scheduler disabled"})
		return
	}
	writeJSON(w, 200, a.Scheduler.Status())
}

// schedulerRun triggers today's work immediately — the same sync-then-assess
// sequence the timer runs, so the ordering can be verified without waiting
// for 4am.
func (a *API) schedulerRun(w http.ResponseWriter, r *http.Request) {
	if a.Scheduler == nil {
		writeJSON(w, 400, map[string]string{"error": "scheduler disabled"})
		return
	}
	uid := userID(r)
	// Force the assessment regardless of weekday when asked explicitly.
	force := r.URL.Query().Get("force_assessment") == "true"

	go func() {
		defer func() {
			if rec := recover(); rec != nil {
				log.Printf("scheduler: panic during manual run: %v", rec)
				a.Scheduler.record(JobRun{
					Job: "manual_run", UserID: uid,
					StartedAt: time.Now(), FinishedAt: time.Now(),
					Err: fmt.Sprintf("panic: %v", rec),
				})
			}
		}()
		// A full sync takes around a minute; log the start so a slow run is
		// distinguishable from one that never fired.
		log.Printf("scheduler: manual run starting for user %d (force=%v)", uid, force)
		now := a.S.Now()
		if force {
			a.Scheduler.mu.Lock()
			delete(a.Scheduler.lastAssessment, uid)
			a.Scheduler.mu.Unlock()
			run := a.Scheduler.runSync(uid)
			a.Scheduler.record(run)
			if run.OK {
				a.Scheduler.record(a.Scheduler.runAssessment(uid))
			}
			return
		}
		a.Scheduler.RunDaily(uid, now)
	}()

	writeJSON(w, 202, map[string]any{
		"started": true,
		"note":    "Sync first, then the assessment if it is due. Poll /api/scheduler/status.",
	})
}

func (a *API) plannerStatus(w http.ResponseWriter, r *http.Request) {
	if a.Planner == nil {
		writeJSON(w, 200, map[string]any{
			"configured": false,
			"note":       "No model service configured — AI paths use the deterministic fallback.",
		})
		return
	}
	h, err := a.Planner.Health()
	if err != nil {
		writeJSON(w, 200, map[string]any{
			"configured": true, "reachable": false, "error": err.Error(),
		})
		return
	}
	writeJSON(w, 200, map[string]any{"configured": true, "reachable": true, "planner": h})
}

// onboardingState reports how far through setup a user is, so the walkthrough
// can resume rather than restart.
func (a *API) onboardingState(w http.ResponseWriter, r *http.Request) {
	uid := userID(r)
	now := a.S.Now()

	acts := a.activitiesBrief(uid)
	since := now.AddDate(0, 0, -56)
	recent := 0
	for _, x := range acts {
		if !x.StartTime.Before(since) {
			recent++
		}
	}

	// Per user: whether Jordan has connected says nothing about whether Alex
	// has, and marking her step done because of his account would skip the
	// one thing onboarding exists to make her do.
	garminConnected := false
	if a.Garmin != nil {
		if h, err := a.Garmin.TokenStatus(uid); err == nil {
			garminConnected, _ = h["authenticated"].(bool)
		}
	}

	steps := []map[string]any{
		{
			"id": "garmin", "title": "Connect Garmin",
			"description": "Pull your training history so the plan starts from what you actually do.",
			"done":        garminConnected && len(acts) > 0,
			"detail":      fmt.Sprintf("%d activities imported", len(acts)),
		},
		{
			"id": "events", "title": "Add an event",
			"description": "What you're training for. Readiness and race predictions need a target.",
			"done":        len(a.S.Events(uid)) > 0,
			"detail":      fmt.Sprintf("%d event(s)", len(a.S.Events(uid))),
		},
		{
			"id": "plan", "title": "Build your first week",
			"description": "A conversation about what you want, then a plan you can start on.",
			"done":        len(a.sessionsLive(uid)) > 0,
			"detail":      fmt.Sprintf("%d planned session(s)", len(a.sessionsLive(uid))),
		},
	}

	complete := true
	current := ""
	for _, st := range steps {
		if done, _ := st["done"].(bool); !done {
			complete = false
			if current == "" {
				current = st["id"].(string)
			}
		}
	}

	writeJSON(w, 200, map[string]any{
		"steps": steps, "complete": complete, "current_step": current,
		"activities": len(acts), "recent_activities": recent,
		"garmin_connected": garminConnected,
		"planner_ready":    a.Planner != nil,
	})
}

// onboardingChat runs the conversational setup, grounded in what the user has
// actually been training rather than a blank form.
func (a *API) onboardingChat(w http.ResponseWriter, r *http.Request) {
	uid := userID(r)
	var body struct {
		Message string        `json:"message"`
		History []ChatMessage `json:"history"`
	}
	json.NewDecoder(r.Body).Decode(&body)

	profile := a.trainingProfile(uid)
	red := a.redactor(uid)

	if a.Planner == nil {
		writeJSON(w, 200, StubOnboard(body.Message, body.History, profile))
		return
	}

	// Redact the conversation, not the computed profile — the profile carries
	// no names, only volumes and dates.
	safeMsg := red.Text(body.Message)
	var safeHist []ChatMessage
	for _, m := range body.History {
		m.Text = red.Text(m.Text)
		safeHist = append(safeHist, m)
	}

	// Upcoming events, so the model can design the block week one belongs to
	// rather than a week that leads nowhere. Names are redacted; the dates and
	// distances are the part that matters here.
	// Empty rather than nil, for the same reason as the history above.
	events := []map[string]any{}
	today := a.S.Now().Format("2006-01-02")
	for _, e := range a.S.Events(uid) {
		if e.Date < today {
			continue
		}
		weeks := 0
		if d, err := time.Parse("2006-01-02", e.Date); err == nil {
			weeks = int(d.Sub(a.S.Now()).Hours() / 24 / 7)
		}
		ev := map[string]any{
			"name": red.Text(e.Name), "kind": e.Kind, "date": e.Date,
			"priority": e.Priority, "weeks_away": weeks,
			"altitude_ft": fmt.Sprintf("%.0f", MetresToFeet(float64(e.AltitudeM))),
		}
		if len(e.SubEvents) > 0 {
			var legs []map[string]any
			for _, se := range e.SubEvents {
				legs = append(legs, map[string]any{
					"discipline":        se.Discipline,
					"distance":          FormatDistance(se.DistanceM, se.Discipline),
					"elevation_gain_ft": fmt.Sprintf("%.0f", MetresToFeet(se.ElevGainM)),
				})
			}
			ev["legs"] = legs
		}
		events = append(events, ev)
	}

	turn, err := a.Planner.For(callFor(r, uid)).Onboard(safeMsg, safeHist, profile, events)
	if err != nil {
		log.Printf("planner onboarding failed, using stub: %v", err)
		writeJSON(w, 200, StubOnboard(body.Message, body.History, profile))
		return
	}
	turn.Reply = red.Restore(turn.Reply)
	for i := range turn.Observations {
		turn.Observations[i] = red.Restore(turn.Observations[i])
	}
	// An empty block is not a block. The schema makes every field required, so
	// a model that has nothing to say yet returns a husk — name "", zero
	// hours, no weeks — which would render as a real plan with no content.
	if turn.Block != nil && len(turn.Block.Weeks) == 0 {
		turn.Block = nil
	}

	// A turn that asks for something must give the user a way to answer.
	//
	// The model sometimes writes its questions into the prose instead of the
	// questions field — reading naturally, and leaving the interface with
	// nothing to render. The result is a reply that asks about the athlete's
	// hunts and no visible way to reply, which is a dead end rather than a
	// conversation. Prompting alone cannot guarantee this, so it is enforced
	// here.
	if turn.Phase == "asking" && len(turn.Questions) == 0 && len(turn.Sessions) == 0 {
		turn.Questions = []OnboardQuestion{{
			ID:       "open",
			Question: "Anything you want to add before I build the plan?",
			Why:      "Answer in your own words, or say \"go ahead\" to continue.",
		}}
		log.Printf("onboarding: model asked in prose with no questions field; "+
			"added an open prompt (user %d)", uid)
	}
	// The block's rationale and per-week focus lines are model prose, so they
	// carry whatever placeholders went in.
	if turn.Block != nil {
		turn.Block.Rationale = red.Restore(turn.Block.Rationale)
		turn.Block.Name = red.Restore(turn.Block.Name)
		for i := range turn.Block.Weeks {
			turn.Block.Weeks[i].Focus = red.Restore(turn.Block.Weeks[i].Focus)
			turn.Block.Weeks[i].Note = red.Restore(turn.Block.Weeks[i].Note)
		}
	}
	writeJSON(w, 200, turn)
}

// trainingProfile summarises what someone has actually been doing. This is the
// input that stops a first plan being generic.
func (a *API) trainingProfile(uid int) map[string]any {
	now := a.S.Now()
	acts := a.activitiesLive(uid)

	window := func(days int) map[string]any {
		since := now.AddDate(0, 0, -days)
		mins := map[string]int{}
		count := 0
		total := 0
		var longest int
		for _, x := range acts {
			if x.StartTime.Before(since) || x.Sport == sportWalk {
				continue
			}
			m := x.DurationS / 60
			mins[x.Sport] += m
			total += m
			count++
			if m > longest {
				longest = m
			}
		}
		weeks := float64(days) / 7
		perWeek := map[string]int{}
		for k, v := range mins {
			perWeek[k] = int(float64(v) / weeks)
		}
		return map[string]any{
			"sessions":                  count,
			"sessions_per_week":         round1(float64(count) / weeks),
			"hours_per_week":            round1(float64(total) / 60 / weeks),
			"minutes_per_week_by_sport": perWeek,
			"longest_session_min":       longest,
		}
	}

	var user User
	for _, u := range a.S.Users() {
		if u.ID == uid {
			user = u
		}
	}

	fitPts := ComputeDisciplineFitness(acts, now.AddDate(0, 0, -180), now)
	loadPts := ComputeLoadSeries(acts, now.AddDate(0, 0, -60), now)

	metrics := a.S.Metrics(uid)
	var sleep, hrv, n float64
	for i := len(metrics) - 1; i >= 0 && i > len(metrics)-15; i-- {
		if metrics[i].SleepH > 0 {
			sleep += metrics[i].SleepH
			n++
		}
		if metrics[i].HRVMs > 0 {
			hrv += float64(metrics[i].HRVMs)
		}
	}
	recovery := map[string]any{}
	if n > 0 {
		recovery["avg_sleep_h"] = round1(sleep / n)
		recovery["avg_hrv_ms"] = int(hrv / n)
	}

	// Only events still ahead: a finished race is history, and it read to
	// the model as something to train for.
	liveEv, liveGoals := a.liveEvents(uid), a.liveGoals(uid)
	var events []map[string]any
	for _, e := range liveEv {
		d, _ := time.Parse("2006-01-02", e.Date)
		events = append(events, map[string]any{
			"name": e.Name, "kind": e.Kind, "date": e.Date,
			"days_out":    int(d.Sub(now).Hours() / 24),
			"priority":    e.Priority,
			"altitude_ft": int(MetresToFeet(float64(e.AltitudeM.Int()))),
		})
	}

	shifts := a.S.Shifts(uid)
	work := map[string]any{"shift_worker": user.ShiftWorker}
	if user.WorkStart != "" {
		work["weekday_hours"] = user.WorkStart + "–" + user.WorkEnd
	}
	// Actual per-week availability for the next month, not just a count of
	// recorded shifts. A number of shifts tells the model a schedule exists;
	// it needs to know which days are gone to plan around them.
	avail := SummariseAvailability(now, now.AddDate(0, 0, 28), user,
		shifts, a.S.Blocks(uid))
	if len(avail) > 0 {
		work["next_4_weeks"] = avail
		work["note"] = "trainable_hours caps each day at 3h; " +
			"long_session_days counts days with an unbroken 3-hour window"
	}

	// A shift pattern the model can reason about, not just a list of windows.
	//
	// Four nights a week is the single biggest constraint on a night-shift worker's
	// training, and it is invisible in an hour count: the windows around a
	// twelve-hour shift look open and are competing with sleep. The block
	// designer is told this; onboarding writes week one directly, so it needs
	// telling too.
	if user.ShiftWorker {
		nights, days := 0, 0
		horizon := now.AddDate(0, 0, 28).Format("2006-01-02")
		todayS := now.Format("2006-01-02")
		for d, sh := range shifts {
			if d < todayS || d > horizon {
				continue
			}
			switch sh.ShiftType {
			case "night12":
				nights++
			case "day12":
				days++
			}
		}
		work["shifts_next_4_weeks"] = map[string]any{
			"night_shifts": nights, "day_shifts": days,
			"per_week": round1(float64(nights+days) / 4),
		}
		work["shift_guidance"] = "A shift day is twelve hours at work. Plan " +
			"easy, short work there or nothing — never a quality session, " +
			"nothing over about 90 minutes. Accept worse spacing to achieve " +
			"this: a well-spaced plan they cannot follow is worth less than a " +
			"compromised one they can."
	}

	// Say when the trailing average cannot be trusted, the same way the block
	// brief does — otherwise a quiet month reads as "trains almost nothing"
	// and the first week is built to match.
	recentCount := 0
	since28 := now.AddDate(0, 0, -28)
	for _, x := range acts {
		if !x.StartTime.Before(since28) {
			recentCount++
		}
	}
	historyReliable := recentCount >= minSessionsToTrustVolume

	return map[string]any{
		// Background, which recent volume cannot express: someone mid-layoff
		// and someone genuinely new look identical in a trailing average.
		"experience":            user.Experience,
		"typical_weekly_hours":  user.TypicalWeeklyHours,
		"recent_hours_reliable": historyReliable,
		"last_4_weeks":          window(28),
		"last_12_weeks":         window(84),
		"discipline_fitness":    LatestFitness(fitPts),
		"current_load":          LatestLoad(loadPts),
		"recovery":              recovery,
		"events":                events,
		"goals":                 goalsForBrief(liveGoals, liveEv),
		"discipline_guidance":   disciplineGuidance(liveEv, liveGoals...),
		"availability":          work,
		"home_altitude_band":    altitudeBand(int(MetresToFeet(float64(user.HomeAltitudeM.Int())))),
		"units":                 "imperial",
	}
}

// onboardingComplete stores the first week the conversation produced.
func (a *API) onboardingComplete(w http.ResponseWriter, r *http.Request) {
	uid := userID(r)
	var body struct {
		Sessions []PlannedSession `json:"sessions"`
		Summary  string           `json:"summary"`
		// Block is the arc week one belongs to, when the athlete named a
		// target event. Saving it here is what makes onboarding produce a
		// plan rather than a week.
		Block *BlockDesign `json:"block,omitempty"`
		// Preferences are the focus the athlete chose in the conversation.
		Preferences *PlanPreferences `json:"preferences,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, 400, map[string]string{"error": err.Error()})
		return
	}
	if len(body.Sessions) == 0 {
		writeJSON(w, 400, map[string]string{"error": "no sessions to save"})
		return
	}

	sessions, err := a.S.ReadSessions(uid)
	if err != nil {
		readFailed(w, uid, err)
		return
	}
	if err := a.saveOnboardingFocus(uid, body.Preferences); err != nil {
		writeJSON(w, 400, map[string]string{"error": err.Error()})
		return
	}

	now := a.S.Now()
	ws, _ := WeekBounds(now)
	refs := a.S.Refs(uid)

	plan := Plan{
		ID: a.S.NextID(), UserID: uid,
		WeekStart:   ws.Format("2006-01-02"),
		GeneratedAt: now.Format(time.RFC3339),
		Tier:        3, Status: "active", Summary: body.Summary,
	}

	for _, s := range body.Sessions {
		s.ID = a.S.NextID()
		s.UserID, s.PlanID = uid, plan.ID
		s.Status = "planned"
		if s.Venue == "" {
			s.Venue = DefaultVenue(s.Sport, s.Intensity, s.DurationMin, s.Key)
		}
		s.Vectors = ScoreVectors(s.Sport, s.Intensity, s.DurationMin, 0, refs.WeightKg, 0)
		sessions = append(sessions, s)
	}
	a.S.SetSessions(uid, sessions)
	a.S.AddPlan(uid, plan)

	score, warnings := EvaluateWeek(body.Sessions, RuleContext{Shifts: a.S.Shifts(uid)})

	// Save the block the first week belongs to, validated the same way a
	// block designed later would be.
	resp := map[string]any{
		"ok": true, "sessions": len(body.Sessions),
		"quality_score": score, "warnings": warnings,
	}
	if body.Block != nil && len(body.Block.Weeks) > 0 {
		block, bw := a.saveOnboardingBlock(uid, *body.Block, ws.Format("2006-01-02"))
		resp["block"] = block
		resp["block_warnings"] = bw

		// Fill the rest of the block in the background.
		//
		// Not inline: twenty-odd sequential model calls take minutes, and the
		// browser would time out long before finishing. The first week is
		// already saved above, so the athlete has something to start on
		// immediately while the rest arrives.
		if a.Fills != nil {
			a.Fills.Start(uid, block.ID, func() FillBlockResult {
				return a.fillBlockAndSave(uid, block.ID)
			})
			resp["filling"] = map[string]any{
				"started": true,
				"weeks":   len(block.Weeks),
				"note": "Generating the remaining weeks. Poll " +
					"/api/plan/fill/status to follow progress.",
			}
		}
	}
	writeJSON(w, 200, resp)
}

// fillBlockAndSave generates every remaining week of a block and stores them.
func (a *API) fillBlockAndSave(uid, blockID int) FillBlockResult {
	return a.fillBlockAndSaveOpts(uid, blockID, false)
}

func (a *API) fillBlockAndSaveOpts(uid, blockID int, replacePlanned bool) FillBlockResult {
	var block *TrainingBlock
	blocks := a.S.TrainingBlocks(uid)
	for i := range blocks {
		if blocks[i].ID == blockID {
			block = &blocks[i]
		}
	}
	if block == nil {
		return FillBlockResult{}
	}

	var ev *Event
	if block.EventID != nil {
		for _, e := range a.S.Events(uid) {
			if e.ID == *block.EventID {
				cp := e
				ev = &cp
			}
		}
	}

	res := a.fillBlockOpts(uid, block, ev, 0, replacePlanned)
	if len(res.Sessions) > 0 {
		plan := Plan{
			ID: a.S.NextID(), UserID: uid, WeekStart: block.StartDate,
			GeneratedAt: a.S.Now().Format(time.RFC3339),
			Tier:        3, Status: "active",
			Summary: fmt.Sprintf("%d weeks generated from the block", res.WeeksFilled),
			CostUSD: res.CostUSD,
		}
		if err := a.saveFilledWeeks(uid, plan.ID, res.Sessions); err != nil {
			res.Problems = append(res.Problems, err.Error())
			return res
		}
		a.S.AddPlan(uid, plan)
		// Persist the Generated flags fillBlock set.
		a.S.SaveTrainingBlock(uid, *block)
	}
	return res
}

// saveOnboardingBlock stores the block produced during setup.
//
// The model reasons in week numbers; dates, ids and the event link are Go's to
// assign. Validation is the same as for any other block — advisory warnings
// attached, nothing rejected — because a first-time athlete is exactly who
// benefits from seeing "this ramps faster than is usually wise" rather than
// having it silently smoothed.
func (a *API) saveOnboardingBlock(uid int, d BlockDesign, startWeek string) (TrainingBlock, []BlockWarning) {
	var user User
	for _, u := range a.S.Users() {
		if u.ID == uid {
			user = u
		}
	}

	// Link to the nearest upcoming A-race, which is what the block was
	// designed against.
	var ev *Event
	today := a.S.Now().Format("2006-01-02")
	for _, e := range a.S.Events(uid) {
		if e.Date < today {
			continue
		}
		if ev == nil || (e.Priority == "A" && ev.Priority != "A") ||
			(e.Priority == ev.Priority && e.Date < ev.Date) {
			cp := e
			ev = &cp
		}
	}

	block := TrainingBlock{
		ID: a.S.NextID(), UserID: uid,
		Name:      d.Name,
		StartDate: startWeek,
		Weeks:     d.Weeks,
		PeakHours: d.PeakHours,
		Status:    "active",
		CreatedAt: a.S.Now().Format(time.RFC3339),
		Note:      d.Rationale,
		Risks:     d.Risks,
		Provider:  d.Provider, Model: d.Model, CostUSD: d.CostUSD,
	}
	if ev != nil {
		block.EventID = &ev.ID
	}

	RepairBlock(&block, startWeek, 0)
	if n := len(block.Weeks); n > 0 {
		block.EndDate = addDays(block.Weeks[n-1].WeekStart, 6)
	}
	block.Warnings = ValidateBlock(block, ev, user)
	stampDesignedHours(&block)
	a.PlanBlockBenchmarks(uid, &block)

	saved := a.S.SaveTrainingBlock(uid, block)
	return saved, block.Warnings
}

func (a *API) protocols(w http.ResponseWriter, r *http.Request) {
	uid := userID(r)
	pinned := map[string]bool{}
	for _, k := range a.S.PinnedTests(uid) {
		pinned[k] = true
	}

	archived := map[string]bool{}
	for _, k := range a.S.ArchivedTests(uid) {
		archived[k] = true
	}

	type protoOut struct {
		Protocol
		Pinned   bool `json:"pinned"`
		Custom   bool `json:"custom"`
		Archived bool `json:"archived,omitempty"`
	}
	out := []protoOut{}
	for _, p := range Protocols {
		k := string(p.Kind)
		out = append(out, protoOut{p, pinned[k], false, archived[k]})
	}
	for _, c := range a.customs(uid) {
		k := string(c.Kind)
		out = append(out, protoOut{ProtocolFromCustom(c), pinned[k], true, archived[k]})
	}
	writeJSON(w, 200, out)
}

// customs is the user's custom tests with value types resolved, so a test
// saved before types existed reads as the type its unit implies.
func (a *API) customs(uid int) []CustomProtocol {
	cs := a.S.CustomProtocols(uid)
	out := make([]CustomProtocol, len(cs))
	for i, c := range cs {
		c.Normalize()
		out[i] = c
	}
	return out
}

// withCustomDisplay re-renders custom results from their test's value type.
// Display is stored at save time, and results logged before the test had a
// type were stored as the bare number — a time showing as "1042".
func withCustomDisplay(ts []TestResult, customs []CustomProtocol) []TestResult {
	byKind := map[TestKind]CustomProtocol{}
	for _, c := range customs {
		byKind[c.Kind] = c
	}
	out := make([]TestResult, len(ts))
	for i, t := range ts {
		if c, ok := byKind[t.Kind]; ok {
			if v, ok := t.Derived["value"]; ok {
				t.Display = map[string]string{"value": CustomDisplay(c, v)}
			}
		}
		out[i] = t
	}
	return out
}

func (a *API) customProtocols(w http.ResponseWriter, r *http.Request) {
	uid := userID(r)
	if r.Method == http.MethodPost {
		var c CustomProtocol
		if err := json.NewDecoder(r.Body).Decode(&c); err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		if strings.TrimSpace(c.Name) == "" {
			writeJSON(w, 400, map[string]string{"error": "name is required"})
			return
		}
		if strings.TrimSpace(c.Measures) == "" {
			writeJSON(w, 400, map[string]string{"error": "say what this measures"})
			return
		}
		if err := c.Normalize(); err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		c.UserID = uid
		writeJSON(w, 201, a.S.SaveCustomProtocol(uid, c))
		return
	}
	writeJSON(w, 200, a.customs(uid))
}

func (a *API) customProtocolDetail(w http.ResponseWriter, r *http.Request) {
	uid := userID(r)
	id, err := strconv.Atoi(strings.TrimPrefix(r.URL.Path, "/api/protocols/custom/"))
	if err != nil {
		writeJSON(w, 400, map[string]string{"error": "bad id"})
		return
	}
	switch r.Method {
	case http.MethodPatch, http.MethodPut:
		var c CustomProtocol
		if err := json.NewDecoder(r.Body).Decode(&c); err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		if err := c.Normalize(); err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		c.ID, c.UserID = id, uid
		if err := a.migrateCustomResults(uid, id, c); errors.Is(err, errNotRead) {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		} else if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, a.S.SaveCustomProtocol(uid, c))
	case http.MethodDelete:
		if !a.S.DeleteCustomProtocol(uid, id) {
			writeJSON(w, 404, map[string]string{"error": "not found"})
			return
		}
		writeJSON(w, 200, map[string]bool{"ok": true})
	default:
		writeJSON(w, 405, map[string]string{"error": "method not allowed"})
	}
}

// pinProtocol toggles whether a test appears on the dashboard.
func (a *API) pinProtocol(w http.ResponseWriter, r *http.Request) {
	uid := userID(r)
	var body struct {
		Kind   string `json:"kind"`
		Pinned bool   `json:"pinned"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, 400, map[string]string{"error": err.Error()})
		return
	}
	a.S.SetTestPinned(uid, body.Kind, body.Pinned)
	writeJSON(w, 200, map[string]any{"pinned": a.S.PinnedTests(uid)})
}

func (a *API) tests(w http.ResponseWriter, r *http.Request) {
	uid := userID(r)

	if r.Method == http.MethodPost {
		var body struct {
			Kind       TestKind           `json:"kind"`
			Date       string             `json:"date"`
			Inputs     map[string]float64 `json:"inputs"`
			Notes      string             `json:"notes"`
			Conditions string             `json:"conditions"`
			Apply      bool               `json:"apply"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		proto, ok := ProtocolFor(body.Kind)
		var custom *CustomProtocol
		if !ok {
			// A custom test resolves through the user's own catalog.
			found := false
			for _, c := range a.customs(uid) {
				if c.Kind == body.Kind {
					proto, found = ProtocolFromCustom(c), true
					custom = &c
					break
				}
			}
			if !found {
				writeJSON(w, 400, map[string]string{"error": "unknown test kind"})
				return
			}
		}
		for _, in := range proto.Inputs {
			if in.Required && body.Inputs[in.Key] <= 0 {
				writeJSON(w, 400, map[string]string{
					"error": fmt.Sprintf("%s is required", in.Label)})
				return
			}
		}
		if body.Date == "" {
			body.Date = a.S.Now().Format("2006-01-02")
		}

		derived, display := ComputeTest(body.Kind, body.Inputs)
		if len(derived) == 0 {
			writeJSON(w, 400, map[string]string{
				"error": "those inputs do not produce a result — check them"})
			return
		}
		if custom != nil {
			display["value"] = CustomDisplay(*custom, derived["value"])
		}

		t := TestResult{
			UserID: uid, Kind: body.Kind, Date: body.Date, Inputs: body.Inputs,
			Derived: derived, Display: display, Notes: body.Notes,
			Conditions: body.Conditions, Caveat: proto.Caveat,
		}

		var changes []string
		if body.Apply && len(proto.Updates) > 0 {
			was, err := a.S.ReadRefs(uid)
			if err != nil {
				readFailed(w, uid, err)
				return
			}
			refs, ch := ApplyTestToRefs(was, t)
			a.S.SetRefs(uid, refs)
			changes = ch
			t.Applied = true
		}
		saved := a.S.SaveTest(uid, t)

		// A new time trial may change the fitted Riegel exponent, which
		// changes every run prediction — worth telling the user.
		if body.Kind == TestRunTT {
			changes = append(changes, a.refitRunExponent(uid)...)
		}

		// A result may be the baseline an active block was waiting for.
		a.refreshBlockBenchmarks(uid)

		writeJSON(w, 201, map[string]any{"test": saved, "changes": changes})
		return
	}

	writeJSON(w, 200, withCustomDisplay(a.allTests(uid), a.customs(uid)))
}

// refitRunExponent fits the run exponent to the time trials on record, and
// says so when it changed.
func (a *API) refitRunExponent(uid int) []string {
	tests, err := a.readTestsLive(uid)
	if err != nil {
		notRead(uid, err) // logged; the exponent in use stays
		return nil
	}
	refs, err := a.S.ReadRefs(uid)
	if err != nil {
		notRead(uid, err)
		return nil
	}
	exp, n, fitted := FitRiegelExponent(tests)
	if !fitted || refs.RunExponent == exp {
		return nil
	}
	refs.RunExponent = exp
	a.S.SetRefs(uid, refs)
	return []string{fmt.Sprintf("Riegel exponent refitted to %.3f from %d time trials", exp, n)}
}

func (a *API) testDetail(w http.ResponseWriter, r *http.Request) {
	uid := userID(r)
	id, err := strconv.Atoi(strings.TrimPrefix(r.URL.Path, "/api/tests/"))
	if err != nil {
		writeJSON(w, 400, map[string]string{"error": "bad id"})
		return
	}
	if r.Method == http.MethodDelete {
		var kind TestKind
		for _, t := range a.S.Tests(uid) {
			if t.ID == id {
				kind = t.Kind
			}
		}
		if !a.S.DeleteTest(uid, id) {
			writeJSON(w, 404, map[string]string{"error": "not found"})
			return
		}
		// The reference it set goes with it. Deleting an FTP test used to
		// leave its watts in place, still driving predictions and plans.
		a.recomputeRefs(uid, kind)
		writeJSON(w, 200, map[string]bool{"ok": true})
		return
	}
	for _, t := range a.S.Tests(uid) {
		if t.ID == id {
			writeJSON(w, 200, t)
			return
		}
	}
	writeJSON(w, 404, map[string]string{"error": "not found"})
}

// fitnessProfile is the summary the dashboard shows: current measured values,
// their trends, what is stale, and what is worth testing next.
func (a *API) fitnessProfile(w http.ResponseWriter, r *http.Request) {
	uid := userID(r)
	now := a.S.Now()
	tests := a.testsLive(uid)
	refs := a.S.Refs(uid)

	customs := a.customs(uid)
	pinned := a.S.PinnedTests(uid)
	exp, nTT, fitted := FitRiegelExponent(tests)

	trends := BuildTrends(tests, now, customs)
	if trends == nil {
		trends = []TestTrend{}
	}
	archivedKinds := a.S.ArchivedTests(uid)
	gone := map[TestKind]bool{}
	for _, k := range archivedKinds {
		gone[TestKind(k)] = true
	}
	// An archived test is never due: the athlete has said they are not
	// doing it.
	due := []Protocol{}
	for _, p := range DueTests(tests, now, customs) {
		if !gone[p.Kind] {
			due = append(due, p)
		}
	}
	if pinned == nil {
		pinned = []string{}
	}
	writeJSON(w, 200, map[string]any{
		"trends":     trends,
		"one_rm":     OneRMTrends(tests, now),
		"due":        due,
		"test_count": len(tests),
		"pinned":     pinned,
		"archived":   archivedKinds,
		"refs": map[string]any{
			"ftp_w":              refs.FTPWatts,
			"swim_css_per_100yd": fmtPace(refs.SwimCSSPer100S * 0.9144),
			"run_ref":            fmt.Sprintf("%s in %s", FormatDistance(refs.RunRefDistanceM, "run"), FormatDuration(int(refs.RunRefTimeS))),
			"weight_lb":          math.Round(KgToPounds(refs.WeightKg)),
			"riegel_exponent":    refs.RunExponent,
		},
		"riegel": map[string]any{
			"exponent": exp, "time_trials": nTT, "fitted": fitted,
			"note": riegelNote(nTT, fitted, exp),
		},
	})
}

func riegelNote(n int, fitted bool, exp float64) string {
	if fitted {
		return fmt.Sprintf(
			"Fitted to your own %d time trials (exponent %.3f). Race predictions use this "+
				"rather than the population default.", n, exp)
	}
	return fmt.Sprintf(
		"Using the population default of 1.06. Log %d more run time trial(s) at different "+
			"distances and predictions will be fitted to you instead.", 3-n)
}

func (a *API) venues(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, Venues)
}

// availability exposes what the solver sees, so "why is nothing on Tuesday?"
// has a visible answer.
func (a *API) availability(w http.ResponseWriter, r *http.Request) {
	uid := userID(r)
	now := a.S.Now()
	from, to := WeekBounds(now)
	if v := r.URL.Query().Get("week_start"); v != "" {
		if t, err := time.Parse("2006-01-02", v); err == nil {
			from, to = WeekBounds(t)
		}
	}
	var user User
	for _, u := range a.S.Users() {
		if u.ID == uid {
			user = u
		}
	}
	writeJSON(w, 200, Availability(from, to, user, a.S.Shifts(uid), a.S.Blocks(uid)))
}

// editSession is the manual editor: change a session's time, duration, sport,
// intensity, venue, or its strength blocks. Like every manual path it warns
// but never blocks.
func (a *API) editSession(w http.ResponseWriter, r *http.Request) {
	uid := userID(r)
	var body struct {
		SessionID   int             `json:"session_id"`
		Date        *string         `json:"date"`
		StartTime   *string         `json:"start_time"`
		DurationMin *int            `json:"duration_min"`
		DistanceM   *float64        `json:"distance_m"`
		Sport       *string         `json:"sport"`
		Intensity   *string         `json:"intensity"`
		Venue       *string         `json:"venue"`
		Title       *string         `json:"title"`
		Description *string         `json:"description"`
		Key         *bool           `json:"key"`
		Blocks      []StrengthBlock `json:"blocks"`
		// Status lets a session be marked done by hand.
		//
		// Reconcile sets this automatically by matching a Garmin activity,
		// which covers most sessions and none of the ones a watch never
		// recorded — a lift logged on paper, a swim with the watch left in
		// the bag, a hike where the battery died. Without a manual path those
		// count as missed, which quietly corrupts compliance and everything
		// the weekly assessment concludes from it.
		Status *string `json:"status"`
		// StatusNote is the athlete's reason — "was ill", "shift ran over",
		// "did it Thursday instead". The one input nothing else supplies.
		StatusNote *string `json:"status_note"`
		Delete     bool    `json:"delete"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, 400, map[string]string{"error": err.Error()})
		return
	}

	sessions, err := a.S.ReadSessions(uid)
	if err != nil {
		readFailed(w, uid, err)
		return
	}
	refs := a.S.Refs(uid)
	idx := -1
	for i := range sessions {
		if sessions[i].ID == body.SessionID {
			idx = i
			break
		}
	}
	if idx < 0 {
		writeJSON(w, 404, map[string]string{"error": "not found"})
		return
	}

	if body.Delete {
		sessions = append(sessions[:idx], sessions[idx+1:]...)
		a.S.ReplaceSessions(uid, sessions, []int{body.SessionID})
		score, warnings := EvaluateWeek(currentWeekOfDate(sessions, sessions[0].Date), RuleContext{Shifts: a.S.Shifts(uid)})
		writeJSON(w, 200, map[string]any{
			"ok": true, "deleted": true, "sessions": sessions,
			"quality_score": score, "warnings": warnings,
		})
		return
	}

	s := &sessions[idx]
	if body.Status != nil {
		if !validSessionStatus(*body.Status) {
			writeJSON(w, 400, map[string]string{
				"error": "status must be planned, completed, missed, modified or substituted",
			})
			return
		}
		s.Status = *body.Status
		// Marking a session done by hand means the athlete is the source of
		// truth for it. Clear any auto-link so the next reconcile does not
		// overwrite the decision with its own guess.
		if *body.Status != "planned" {
			s.LinkedActivity = nil
			// The link note explains a match that no longer exists. Leaving
			// it would attribute a measurement to a status the athlete set by
			// hand — "37% less load than planned" against a session nothing
			// is linked to.
			s.LinkNote = ""
		}
		// Back to planned means the reason no longer applies — and a session
		// that had followed an activity onto another day goes home, since the
		// link that moved it is gone.
		if *body.Status == "planned" {
			s.StatusNote = ""
			s.LinkNote = ""
			restoreSessionDate(s)
		}
	}
	if body.StatusNote != nil {
		s.StatusNote = strings.TrimSpace(*body.StatusNote)
	}
	if body.Date != nil {
		// An explicit date is the athlete's decision about where this session
		// belongs, which supersedes any automatic move. Keeping the old
		// "planned for …" note would then describe a move nobody made, and
		// unlinking later would drag the session back to a day they had
		// already rejected.
		if *body.Date != s.Date {
			s.PlannedDate = ""
		}
		s.Date = *body.Date
	}
	if body.StartTime != nil {
		s.StartTime = *body.StartTime
	}
	if body.DurationMin != nil {
		s.DurationMin = *body.DurationMin
	}
	// Set as given, not scaled with duration: an explicit distance is the
	// athlete's prescription, and 0 clears it back to time-only.
	if body.DistanceM != nil {
		s.DistanceM = math.Max(0, *body.DistanceM)
	}
	if body.Sport != nil {
		s.Sport = *body.Sport
		if s.Sport != "strength" {
			s.Blocks = nil
		}
	}
	if body.Intensity != nil {
		s.Intensity = *body.Intensity
	}
	if body.Venue != nil {
		s.Venue = *body.Venue
	}
	if body.Title != nil {
		s.Title = *body.Title
	}
	if body.Description != nil {
		s.Description = *body.Description
	}
	if body.Key != nil {
		s.Key = *body.Key
	}
	if body.Blocks != nil {
		keepShares(s.Blocks, body.Blocks)
		s.Blocks = body.Blocks
		// Superset structure changes how long the session takes, so duration
		// follows the blocks unless the user set it explicitly this call.
		if body.DurationMin == nil {
			if est := EstimateBlockMinutes(body.Blocks); est > 0 {
				s.DurationMin = est
			}
		}
	}
	// Any change to sport, intensity or duration invalidates the load vectors.
	s.Vectors = ScoreVectors(s.Sport, s.Intensity, s.DurationMin, 0, refs.WeightKg, 0)

	a.S.SetSessions(uid, sessions)
	week := currentWeekOfDate(sessions, s.Date)
	score, warnings := EvaluateWeek(week, RuleContext{Shifts: a.S.Shifts(uid)})

	writeJSON(w, 200, map[string]any{
		"ok": true, "session": *s, "sessions": sessions,
		"quality_score": score, "warnings": warnings,
		"venue_advice": VenueAdvice(s.Venue, s.Intensity, s.DurationMin),
	})
}

func (a *API) events(w http.ResponseWriter, r *http.Request) {
	uid := userID(r)

	if r.Method == http.MethodPost {
		var body eventPayload
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		if msg := validateEvent(body.Event); msg != "" {
			writeJSON(w, 400, map[string]string{"error": msg})
			return
		}
		body.Event.UserID = uid
		saved := a.S.SaveEvent(uid, body.Event)
		a.S.SaveTargets(uid, saved.ID, activeTargets(body.Targets))
		writeJSON(w, 201, a.eventWithTargets(uid, saved))
		return
	}

	// GET returns events with their targets attached, which is what every
	// editing surface needs.
	out := []eventPayload{}
	records := a.raceRecords(uid)
	for _, e := range a.S.Events(uid) {
		out = append(out, a.eventPayload(uid, e, records))
	}
	writeJSON(w, 200, out)
}

// activeTargets stamps incoming targets as the live ones for their event.
//
// Every read path filters on Active, and nothing was setting it — clients send
// a discipline and a time, not bookkeeping. So targets saved correctly, then
// vanished on read, which looks exactly like a save that failed.
//
// Version is stamped for the same reason: it exists so a changed goal keeps
// its history rather than overwriting it, and a target with no version cannot
// be ordered against its predecessors.
func activeTargets(ts []Target) []Target {
	out := make([]Target, 0, len(ts))
	for _, t := range ts {
		if t.TargetTimeS <= 0 {
			// A blank field is not a goal. Storing it would score the athlete
			// against zero seconds.
			continue
		}
		t.Active = true
		if t.Version <= 0 {
			t.Version = 1
		}
		out = append(out, t)
	}
	return out
}

func (a *API) eventWithTargets(uid int, e Event) eventPayload {
	return a.eventPayload(uid, e, a.raceRecords(uid))
}

func (a *API) eventPayload(uid int, e Event, records raceRecords) eventPayload {
	var ts []Target
	for _, t := range a.S.Targets(uid) {
		if t.EventID == e.ID && t.Active {
			ts = append(ts, t)
		}
	}
	p := eventPayload{Event: e, Targets: ts, ReviewDue: reviewDue(e, a.S.Now().Format("2006-01-02"))}
	p.PRTracker, p.Result = records.forEvent(e)
	return p
}

func (a *API) eventDetail(w http.ResponseWriter, r *http.Request) {
	uid := userID(r)
	id, err := strconv.Atoi(strings.TrimPrefix(r.URL.Path, "/api/events/"))
	if err != nil {
		writeJSON(w, 400, map[string]string{"error": "bad id"})
		return
	}

	switch r.Method {
	case http.MethodPatch, http.MethodPut:
		var body eventPayload
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		if msg := validateEvent(body.Event); msg != "" {
			writeJSON(w, 400, map[string]string{"error": msg})
			return
		}
		body.Event.ID, body.Event.UserID = id, uid
		saved := a.S.SaveEvent(uid, body.Event)
		a.S.SaveTargets(uid, id, activeTargets(body.Targets))
		writeJSON(w, 200, a.eventWithTargets(uid, saved))
	case http.MethodDelete:
		if !a.S.DeleteEvent(uid, id) {
			writeJSON(w, 404, map[string]string{"error": "not found"})
			return
		}
		writeJSON(w, 200, map[string]bool{"ok": true})
	default:
		for _, e := range a.S.Events(uid) {
			if e.ID == id {
				writeJSON(w, 200, a.eventWithTargets(uid, e))
				return
			}
		}
		writeJSON(w, 404, map[string]string{"error": "not found"})
	}
}

// validateEvent rejects only what would break the readiness model. Everything
// judgemental — an ambitious target, a tight taper — is the user's call and is
// surfaced as advice in the UI instead.
func validateEvent(e Event) string {
	if strings.TrimSpace(e.Name) == "" {
		return "name is required"
	}
	if _, err := time.Parse("2006-01-02", e.Date); err != nil {
		return "date must be YYYY-MM-DD"
	}
	if e.EndDate != "" {
		end, err := time.Parse("2006-01-02", e.EndDate)
		if err != nil {
			return "end date must be YYYY-MM-DD"
		}
		if start, _ := time.Parse("2006-01-02", e.Date); end.Before(start) {
			return "end date is before the start date"
		}
	}
	for _, se := range e.SubEvents {
		if se.DistanceM <= 0 {
			return "each leg needs a distance"
		}
	}
	return validateGoalLifts(e.GoalLifts)
}

func (a *API) goals(w http.ResponseWriter, r *http.Request) {
	uid := userID(r)
	if r.Method == http.MethodPost {
		var g Goal
		if err := json.NewDecoder(r.Body).Decode(&g); err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		if strings.TrimSpace(g.Name) == "" {
			writeJSON(w, 400, map[string]string{"error": "name is required"})
			return
		}
		g.UserID = uid
		// Stamp creation server-side; the client does not send it, and an
		// empty created_at makes a goal impossible to order or age.
		if g.CreatedAt == "" {
			g.CreatedAt = a.S.Now().Format("2006-01-02")
		}
		writeJSON(w, 201, a.S.SaveGoal(uid, g))
		return
	}
	goals := a.S.Goals(uid)
	if goals == nil {
		goals = []Goal{}
	}
	writeJSON(w, 200, goals)
}

func (a *API) goalDetail(w http.ResponseWriter, r *http.Request) {
	uid := userID(r)
	id, err := strconv.Atoi(strings.TrimPrefix(r.URL.Path, "/api/goals/"))
	if err != nil {
		writeJSON(w, 400, map[string]string{"error": "bad id"})
		return
	}
	switch r.Method {
	case http.MethodPatch, http.MethodPut:
		var g Goal
		if err := json.NewDecoder(r.Body).Decode(&g); err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		g.ID, g.UserID = id, uid
		writeJSON(w, 200, a.S.SaveGoal(uid, g))
	case http.MethodDelete:
		if !a.S.DeleteGoal(uid, id) {
			writeJSON(w, 404, map[string]string{"error": "not found"})
			return
		}
		writeJSON(w, 200, map[string]bool{"ok": true})
	default:
		for _, g := range a.S.Goals(uid) {
			if g.ID == id {
				writeJSON(w, 200, g)
				return
			}
		}
		writeJSON(w, 404, map[string]string{"error": "not found"})
	}
}

// weekPlanRequest is what the generate-week dialog sends.
//
// One endpoint serves the whole dialog rather than three, because every mode
// needs the same setup — which block week this is, what last week held, what
// the athlete's availability looks like — and splitting it three ways meant
// three chances for the preview to describe a different week than the one
// generated.
type weekPlanRequest struct {
	WeekStart string `json:"week_start"`
	// Replace clears existing planned sessions in the week first. Without
	// it, generating twice would double the week rather than redo it.
	Replace bool `json:"replace"`
	// Mode selects how far to go:
	//
	//   preview — assemble the brief and return it, without calling a model.
	//             Free and instant; this is what opens the dialog.
	//   read    — say how the request would change the week, without
	//             changing it (plan_chat.go).
	//   propose — generate a week and return it without saving, so the
	//             athlete can read it and ask for changes.
	//   commit  — generate and save. The default, so existing callers and
	//             the fill-block path keep working unchanged.
	Mode string `json:"mode"`
	// Context is what the athlete typed: "fewer swims, more bikes", "my
	// knee is sore", "keep Saturday free". Passed to the model as the
	// athlete's own words.
	Context string `json:"context"`
	// Proposal is a previously proposed week being refined or committed.
	// On commit it is saved as-is rather than regenerated, so what the
	// athlete approved is exactly what lands on the calendar.
	Proposal []PlannedSession `json:"proposal"`
	// ProposalSummary travels with it, so a committed proposal keeps the
	// summary the athlete read rather than acquiring a new one.
	ProposalSummary string `json:"proposal_summary"`
	// Answers are the athlete's replies to questions the planner asked on
	// the previous round.
	Answers []WeekAnswer `json:"answers"`
	// Adjust is the request as mode "read" returned it, once the athlete has
	// agreed that is what they meant.
	Adjust *WeekAdjust `json:"adjust"`
}

// weekPlanSetup is everything both the preview and the generation need.
type weekPlanSetup struct {
	user      User
	weekStart string
	weekEnd   string
	sb        time.Time
	block     *TrainingBlock
	bw        *BlockWeek
	ev        *Event
	inWeek    []PlannedSession
	others    []PlannedSession
	kept      []PlannedSession
	brief     WeekBrief
	shifts    map[string]Shift
	now       time.Time
	// The athlete's events and goals that are not over yet — the only ones
	// that should shape a week.
	events []Event
	goals  []Goal
	// adjust is the athlete's request as changes they have agreed to.
	adjust *WeekAdjust
}

// prepareWeekPlan assembles the context for one week.
//
// Split out of generateWeek so the dialog's preview shows exactly the brief
// the generation will use. When the two were built separately they drifted,
// and a preview that lies about what the model is being told is worse than no
// preview at all.
func (a *API) prepareWeekPlan(uid int, weekStart string) (*weekPlanSetup, error) {
	now := a.S.Now()
	if weekStart == "" {
		ws, _ := WeekBounds(now)
		weekStart = ws.Format("2006-01-02")
	}
	start, err := time.Parse("2006-01-02", weekStart)
	if err != nil {
		return nil, fmt.Errorf("bad week_start")
	}
	// Normalise to the week's actual start, so a mid-week date does not
	// produce a Wednesday-to-Tuesday week.
	sb, _ := WeekBounds(start)
	weekStart = sb.Format("2006-01-02")
	weekEnd := sb.AddDate(0, 0, 6).Format("2006-01-02")

	s := &weekPlanSetup{
		weekStart: weekStart, weekEnd: weekEnd, sb: sb, now: now,
	}
	for _, u := range a.S.Users() {
		if u.ID == uid {
			s.user = u
		}
	}

	all, err := a.S.ReadSessions(uid)
	if err != nil {
		return nil, notRead(uid, err)
	}
	var existing []PlannedSession
	for _, ps := range all {
		// Archived sessions ride along untouched — kept when the week is
		// saved, never read, never replaced.
		if ps.Archived {
			s.others = append(s.others, ps)
			continue
		}
		existing = append(existing, ps)
		if ps.Date >= weekStart && ps.Date <= weekEnd {
			s.inWeek = append(s.inWeek, ps)
		} else {
			s.others = append(s.others, ps)
		}
	}
	// What survives a regeneration.
	//
	// Completed sessions are training history and are never rewritten — the
	// load model is computed from them. Days that have already passed are
	// kept too, whatever their status: a Tuesday session still marked
	// "planned" on Thursday is a record of what was asked for and missed, and
	// replacing it would rewrite the week's compliance to flatter it.
	todayS := now.Format("2006-01-02")
	for _, ps := range s.inWeek {
		if isDoneStatus(ps.Status) || ps.Date < todayS {
			s.kept = append(s.kept, ps)
		}
	}

	// Find the block week this belongs to, if any.
	for i, b := range a.S.TrainingBlocks(uid) {
		if b.Status != "active" {
			continue
		}
		for j := range b.Weeks {
			if b.Weeks[j].WeekStart == weekStart {
				blocks := a.S.TrainingBlocks(uid)
				s.block = &blocks[i]
				s.bw = &s.block.Weeks[j]
			}
		}
	}
	if s.block != nil && s.block.EventID != nil {
		for _, e := range a.S.Events(uid) {
			if e.ID == *s.block.EventID {
				cp := e
				s.ev = &cp
			}
		}
	}

	// The previous week's sessions, so the model progresses rather than
	// restarts from scratch each time.
	prevStart := sb.AddDate(0, 0, -7).Format("2006-01-02")
	var lastWeek []PlannedSession
	for _, ps := range existing {
		if ps.Date >= prevStart && ps.Date < weekStart {
			lastWeek = append(lastWeek, ps)
		}
	}

	acts := a.activitiesLive(uid)
	s.shifts = a.S.Shifts(uid)
	s.ev = a.weekEvent(uid, s.bw, s.ev)
	feedback := feedbackByActivity(a.workoutLogs(uid))
	s.brief = BuildWeekBrief(weekStart, s.user, s.block, s.bw, s.ev, acts,
		lastWeek, s.shifts, a.S.Blocks(uid), now, feedback)
	s.brief.Compliance = complianceSummary(a.complianceFor(uid, PlanningLookbackWeeks))
	s.brief.VolumeTrend = summariseVolumeTrend(acts, weekStart, PlanningLookbackWeeks)
	s.events, s.goals = a.liveEvents(uid), a.liveGoals(uid)
	s.brief.Disciplines = disciplineGuidanceOrNil(s.events, s.goals...)
	s.brief.Performance = a.performanceFor(uid, s.user)
	s.brief.Preferences = a.preferencesFor(uid)
	pruneVenues(&s.brief)
	s.brief.UpcomingEvents = upcomingEventsFor(s.events, weekStart)
	s.brief.PastEventReviews = a.pastEventReviews(uid)
	s.brief.Goals = goalsForBrief(s.goals, s.events)
	a.attachFocus(uid, &s.brief)
	a.attachBenchmarks(uid, &s.brief, s.bw)
	s.brief.Benchmarks = withoutKeptTests(s.brief.Benchmarks, s.kept)
	a.attachLibrary(&s.brief, s.ev)
	s.brief.Training = a.trainingState(uid, s.user, s.block, weekStart, nil, s.kept)

	// Mid-week regeneration plans the days that are left, not the whole week.
	if todayS > weekStart && todayS <= weekEnd {
		s.brief.PlanFrom = todayS
		s.brief.DaysRemaining = daysBetweenDates(todayS, weekEnd) + 1
		s.brief.ThisWeekSoFar = summariseWeekSoFar(existing, acts, weekStart, todayS, feedback)
		s.brief.Availability = markPastDaysUnavailable(s.brief.Availability, todayS)
	}
	return s, nil
}

// generateWeek writes one week of sessions onto the calendar.
//
// Works with or without an event. When the week falls inside an active block,
// that block's hours, phase and focus drive it. When there is no block — no
// event on the calendar, someone just staying fit — it generates a maintenance
// week from their own trailing volume.
//
// Three modes, driven by the dialog: preview shows what the model will be
// told, propose returns a week without saving it, and commit saves. See
// weekPlanRequest.
//
// POST so it is not triggered by a page load: this one costs money.
func (a *API) generateWeek(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]string{"error": "POST only"})
		return
	}
	uid := userID(r)
	var body weekPlanRequest
	json.NewDecoder(r.Body).Decode(&body)

	setup, err := a.prepareWeekPlan(uid, body.WeekStart)
	if errors.Is(err, errNotRead) {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if err != nil {
		writeJSON(w, 400, map[string]string{"error": err.Error()})
		return
	}
	weekStart, now := setup.weekStart, setup.now

	// Preview costs nothing and touches nothing: it opens the dialog.
	if body.Mode == "preview" {
		writeJSON(w, 200, weekPreview(setup))
		return
	}

	// The already-has-sessions guard applies only when something is about to
	// be written. Proposing is read-only, and refusing to even show the
	// athlete an alternative would make the dialog useless on any week that
	// already has a plan — which is every week they would want to change.
	reading := body.Mode == "read"
	if reading && (!a.SplitWeeks || a.Planner == nil) {
		// The whole-week planner takes the athlete's words as they are.
		writeJSON(w, 200, map[string]any{"confirm": false})
		return
	}
	commit := body.Mode != "propose" && !reading
	if commit && len(setup.inWeek) > 0 && !body.Replace {
		writeJSON(w, 409, map[string]any{
			"error":    "this week already has sessions",
			"existing": len(setup.inWeek),
			"hint":     "pass replace: true to regenerate it",
		})
		return
	}

	var result *WeekResult

	// Committing a proposal the athlete already approved saves it as-is.
	// Regenerating here would hand back a different week than the one they
	// read and accepted, which is the one thing the dialog exists to prevent.
	if commit && len(body.Proposal) > 0 {
		result = &WeekResult{
			Sessions: body.Proposal,
			Summary:  body.ProposalSummary,
		}
	} else {
		brief := setup.brief
		brief.Call = callFor(r, uid)
		brief.AthleteRequest = strings.TrimSpace(body.Context)
		// Proposing is the dialog: the athlete is there to answer. A commit
		// without a proposal is a one-shot write, where nobody is.
		brief.CanAsk = !commit

		// Two A objectives competing for these weeks is a question for the
		// athlete, asked by Go before any model is called. An answer is
		// saved as a standing preference and the focus recomputed.
		applied := map[string]bool{}
		if c := focusConflict(brief.Priorities); c != nil {
			q := focusQuestion(c)
			answered := false
			for _, ans := range body.Answers {
				if strings.TrimSpace(ans.Question) != q.Question || strings.TrimSpace(ans.Answer) == "" {
					continue
				}
				// An answer that names neither goal is not asked again:
				// the sooner one leads for now, and the planner reads the
				// athlete's own words with the other answers.
				answered = true
				if choice, ok := parseFocusAnswer(c, ans.Answer); ok {
					if err := a.rememberFocusChoice(uid, FocusChoice{
						Between: c.Keys, Choice: choice, Names: c.Names,
					}); err != nil {
						log.Printf("week %s: saving focus choice: %v", weekStart, err)
					}
					a.attachFocus(uid, &brief)
					setup.brief.Priorities = brief.Priorities
					applied[q.Question] = true
				}
			}
			if c := focusConflict(brief.Priorities); c != nil && !commit && !answered && !reading {
				writeJSON(w, 200, map[string]any{
					"week_start": weekStart,
					"mode":       setup.brief.Mode,
					"sessions":   []PlannedSession{},
					"questions":  []WeekQuestion{focusQuestion(c)},
					"proposed":   true,
					"asking":     true,
				})
				return
			}
		}
		for _, ans := range body.Answers {
			if applied[strings.TrimSpace(ans.Question)] {
				continue // the timeline's own question, already applied
			}
			if strings.TrimSpace(ans.Answer) != "" {
				brief.Answers = append(brief.Answers, WeekAnswer{
					Question: strings.TrimSpace(ans.Question),
					Answer:   strings.TrimSpace(ans.Answer),
				})
			}
		}
		// A week being refined goes back with the proposal attached, so the
		// model revises what it wrote rather than starting over and losing
		// everything the athlete did not object to.
		if len(body.Proposal) > 0 {
			brief.PreviousProposal = body.Proposal
		}
		if reading {
			if readMessage(brief) == "" {
				writeJSON(w, 200, map[string]any{"confirm": false})
				return
			}
			adj, said, err := a.ReadWeekRequest(uid, setup, brief)
			if err != nil {
				log.Printf("week %s: reading the request: %v", weekStart, err)
				writeJSON(w, 200, map[string]any{"confirm": false, "error": err.Error()})
				return
			}
			writeJSON(w, 200, map[string]any{"confirm": true, "understood": said, "adjust": adj,
				"question": adj.Question, "reply": adj.Reply, "cost_usd": adj.CostUSD})
			return
		}
		setup.adjust = body.Adjust
		result = a.runWeekGeneration(uid, setup, brief)
	}

	sessions, problems := validateWeekSessionsFrom(result.Sessions, weekStart, setup.brief.PlanFrom)
	// The planner could not write a week it believed in without knowing
	// something only the athlete can say. That is an answer, not a failure:
	// hand the questions back and write nothing.
	if len(sessions) == 0 && len(result.Questions) > 0 && !commit {
		writeJSON(w, 200, map[string]any{
			"week_start": weekStart,
			"mode":       setup.brief.Mode,
			"sessions":   []PlannedSession{},
			"questions":  result.Questions,
			"summary":    result.Summary,
			"notes":      result.Notes,
			"model":      result.Model,
			"cost_usd":   result.CostUSD,
			"proposed":   true,
			"asking":     true,
		})
		return
	}
	if len(sessions) == 0 {
		writeJSON(w, 502, map[string]any{
			"error": "no usable sessions were produced", "problems": problems,
		})
		return
	}
	problems = append(problems, UnjustifiedSessions(sessions, setup.events, setup.goals...)...)

	// Score even when proposing: the athlete is shown the quality score and
	// warnings before deciding, and those are computed from the vectors.
	score, warnings := a.finishProposal(uid, setup, sessions)

	resp := map[string]any{
		"week_start":     weekStart,
		"mode":           setup.brief.Mode,
		"sessions":       sessions,
		"summary":        result.Summary,
		"notes":          result.Notes,
		"questions":      result.Questions,
		"quality_score":  score,
		"warnings":       warnings,
		"repaired":       problems,
		"kept_completed": len(setup.kept),
		"stubbed":        result.Stubbed,
		"stub_reason":    result.StubReason,
		"model":          result.Model,
		"cost_usd":       result.CostUSD,
	}

	if !commit {
		// Nothing written. The athlete reads this, and either asks for
		// changes or sends it back with mode "commit".
		resp["proposed"] = true
		writeJSON(w, 200, resp)
		return
	}

	// Score and store. Vectors are always recomputed here rather than trusted
	// from the model — a session's fatigue cost is arithmetic on sport,
	// intensity and duration, and it feeds everything downstream.
	plan := Plan{
		ID: a.S.NextID(), UserID: uid, WeekStart: weekStart,
		GeneratedAt: now.Format(time.RFC3339), Tier: 3, Status: "active",
		Summary: result.Summary, Model: result.Model, CostUSD: result.CostUSD,
	}
	for i := range sessions {
		sessions[i].ID = a.S.NextID()
		sessions[i].PlanID = plan.ID
	}

	final := append(setup.others, setup.kept...)
	final = append(final, sessions...)
	SortSessions(final)
	var gone []int
	for _, s := range setup.inWeek {
		if !slices.ContainsFunc(setup.kept, func(k PlannedSession) bool { return k.ID == s.ID }) {
			gone = append(gone, s.ID)
		}
	}
	a.S.ReplaceSessions(uid, final, gone)
	a.S.AddPlan(uid, plan)

	resp["saved"] = true
	writeJSON(w, 200, resp)
}

// finishProposal readies a planner's sessions for the athlete, in place —
// owner, status, a venue, vectors — and scores the week against every
// advisory rule.
//
// Shared by the week dialog and the planner evaluation (eval.go), so a score
// in the evaluation is the score the athlete would have been shown.
func (a *API) finishProposal(uid int, setup *weekPlanSetup, sessions []PlannedSession) (float64, []Warning) {
	refs := a.S.Refs(uid)
	for i := range sessions {
		s := &sessions[i]
		s.UserID = uid
		s.Status = "planned"
		if s.Venue == "" {
			s.Venue = DefaultVenue(s.Sport, s.Intensity, s.DurationMin, s.Key)
		}
		s.Vectors = ScoreVectors(s.Sport, s.Intensity, s.DurationMin, 0, refs.WeightKg, 0)
	}
	score, warnings := EvaluateWeek(sessions, RuleContext{Shifts: setup.shifts})
	week := weekSessionsWith(setup.kept, sessions)
	warnings = append(warnings, PreferenceWarnings(week, setup.brief.Preferences)...)
	warnings = append(warnings, FocusShareWarnings(week, setup.brief.Priorities)...)
	return score, warnings
}

// runWeekGeneration calls the planner, falling back to the built-in generator.
func (a *API) runWeekGeneration(uid int, setup *weekPlanSetup, brief WeekBrief) *WeekResult {
	if brief.Call.UserID == 0 {
		brief.Call = NewCall(uid)
	}
	if a.Planner != nil {
		red := NewRedactor(a.S.Users(), uid, a.RedactPII)
		if setup.ev != nil && brief.Event != nil {
			brief.Event["name"] = red.Text(setup.ev.Name)
		}
		// The athlete's own words go to the provider too, so they are
		// redacted like any other free text. So does a proposal being
		// refined: its titles and descriptions have already had real names
		// restored into them on the way out.
		redactWeekFreeText(red, &brief)
		if len(brief.PreviousProposal) > 0 {
			brief.PreviousProposal = red.RedactSessions(brief.PreviousProposal)
		}

		if a.SplitWeeks {
			res := a.splitWeek(setup, brief)
			for i := range res.Sessions {
				res.Sessions[i].Title = red.Restore(res.Sessions[i].Title)
				res.Sessions[i].Description = red.Restore(res.Sessions[i].Description)
				res.Sessions[i].Rationale = red.Restore(res.Sessions[i].Rationale)
			}
			for i := range res.Notes {
				res.Notes[i] = red.Restore(res.Notes[i])
			}
			res.Summary = red.Restore(res.Summary)
			return res
		}

		res, gerr := a.Planner.For(brief.Call).GenerateWeek(brief)
		if gerr != nil {
			log.Printf("week generation failed, using the built-in generator: %v", gerr)
			// Carry the reason out to the caller. The fallback keeps the app
			// working through a planner outage; hiding the outage does not.
			out := StubWeek(brief)
			out.StubReason = gerr.Error()
			out.Sessions, _ = EnsureBenchmarks(brief, out.Sessions)
			return out
		} else {
			res = a.correctWeek(uid, setup, brief, res, red)
			if emptyWeek(brief, res) {
				log.Printf("week generation returned no sessions twice, using the built-in generator")
				out := StubWeek(brief)
				out.StubReason = "the planner returned an empty week"
				out.Sessions, _ = EnsureBenchmarks(brief, out.Sessions)
				return out
			}
			if len(res.Sessions) > 0 {
				res.Sessions, _ = EnsureBenchmarks(brief, res.Sessions)
			}
			for i := range res.Corrections {
				res.Corrections[i] = red.Restore(res.Corrections[i])
			}
			for i := range res.Sessions {
				res.Sessions[i].Title = red.Restore(res.Sessions[i].Title)
				res.Sessions[i].Description = red.Restore(res.Sessions[i].Description)
				res.Sessions[i].Rationale = red.Restore(res.Sessions[i].Rationale)
			}
			res.Summary = red.Restore(res.Summary)
			restoreWeekQuestions(red, res)
			return res
		}
	}
	if a.SplitWeeks {
		return a.splitWeek(setup, brief)
	}
	out := StubWeek(brief)
	out.StubReason = "no planner service is configured (PLANNER_SERVICE_URL is unset)"
	out.Sessions, _ = EnsureBenchmarks(brief, out.Sessions)
	return out
}

// weekPreview describes, in the athlete's terms, what the model will be told.
//
// The brief itself is included for anyone who wants it, but the dialog leads
// with the plain-language version: "12 weeks out from Lakeside 70.3, build phase,
// 9.5 hours" is what someone can actually check, and a JSON blob is not.
func weekPreview(setup *weekPlanSetup) map[string]any {
	b := setup.brief

	out := map[string]any{
		"week_start":        setup.weekStart,
		"week_end":          setup.weekEnd,
		"mode":              b.Mode,
		"brief":             b,
		"existing_sessions": len(setup.inWeek),
		"completed_kept":    len(setup.kept),
		// What a regeneration would actually replace: the sessions that are
		// neither already done nor on a day that has passed. Reporting the
		// whole week here told the athlete their completed Monday was about
		// to be rewritten, which was never true and is alarming.
		"would_replace": len(setup.inWeek) - len(setup.kept),
	}

	// Plain-language summary lines, in the order they matter.
	var facts []map[string]string
	add := func(label, value string) {
		if value != "" {
			facts = append(facts, map[string]string{"label": label, "value": value})
		}
	}

	if b.Mode == "block" {
		phase := b.Phase
		if b.Recovery {
			phase += " (recovery week)"
		}
		add("Phase", phase)
		if b.TotalWeeks > 0 {
			add("Week", fmt.Sprintf("%d of %d", b.WeekIndex+1, b.TotalWeeks))
		}
		add("Target volume", fmt.Sprintf("%.1f hours", b.TargetHours))
		add("Focus", b.Focus)
		if setup.ev != nil {
			weeks := ""
			if wa, ok := b.Event["weeks_away"].(int); ok {
				weeks = fmt.Sprintf(", %d weeks away", wa)
			}
			add("Event", setup.ev.Name+weeks)
		}
	} else {
		// Distinguish "nothing to train for" from "something to train for that
		// has no plan built toward it". Reporting the second as the first is
		// what made a 70.3 twelve weeks out look invisible to the planner.
		if len(b.UpcomingEvents) > 0 {
			next := b.UpcomingEvents[0]
			add("Mode", fmt.Sprintf(
				"Maintenance — no training block covers this week, "+
					"even though %v is %v weeks away",
				next["name"], next["weeks_away"]))
			add("Not planned for", fmt.Sprintf(
				"%v on %v. Build a block from Goals & Events to train toward it.",
				next["name"], next["date"]))
		} else {
			add("Mode", "Maintenance — no event on the calendar")
		}
		add("Target volume", fmt.Sprintf("%.1f hours", b.MaintenanceHours))
	}

	// Mid-week: say which days are actually being planned, and what is
	// already banked. Regenerating on a Thursday and being shown a
	// seven-day brief is how someone ends up expecting their Monday to be
	// rewritten.
	if b.PlanFrom != "" {
		add("Planning", fmt.Sprintf("%s onward — %d day(s) left this week",
			b.PlanFrom, b.DaysRemaining))
		done, missed := 0, 0
		var mins int
		for _, s := range b.ThisWeekSoFar {
			st, _ := s["status"].(string)
			switch {
			case st == "missed":
				missed++
			case isDoneStatus(st) || st == "unplanned":
				done++
				if m, ok := s["duration_min"].(int); ok {
					mins += m
				}
			}
		}
		if len(b.ThisWeekSoFar) > 0 {
			part := fmt.Sprintf("%d done (%.1f h)", done, float64(mins)/60)
			if missed > 0 {
				part += fmt.Sprintf(", %d missed", missed)
			}
			add("Already this week", part)
		}
	}

	// Availability is the constraint athletes most often want to check.
	trainable, shiftDays := 0, 0
	for _, d := range b.Availability {
		if len(d.Windows) > 0 {
			trainable++
		}
		if d.Note != "" {
			shiftDays++
		}
	}
	add("Days available", fmt.Sprintf("%d of 7", trainable))
	if shiftDays > 0 {
		add("Work days to plan around", fmt.Sprintf("%d", shiftDays))
	}

	if n := len(b.LastWeek); n > 0 {
		done := 0
		for _, s := range b.LastWeek {
			if st, _ := s["status"].(string); isDoneStatus(st) {
				done++
			}
		}
		add("Last week", fmt.Sprintf("%d of %d sessions completed", done, n))
	}
	if n := len(b.PastEventReviews); n > 0 {
		var names []string
		for _, e := range b.PastEventReviews {
			names = append(names, fmt.Sprint(e["name"]))
		}
		add("Your event reviews", strings.Join(names, " · "))
	}
	if b.Disciplines != nil && b.Disciplines.Note != "" {
		add("Discipline guidance", b.Disciplines.Note)
	}
	if p := b.Performance; p != nil {
		var known []string
		if bike, ok := p["bike"].(map[string]any); ok {
			known = append(known, fmt.Sprintf("FTP %v W", bike["ftp_w"]))
		}
		if swim, ok := p["swim"].(map[string]any); ok {
			known = append(known, fmt.Sprintf("swim CSS %v", swim["css"]))
		}
		if run, ok := p["run"].(map[string]any); ok {
			known = append(known, fmt.Sprintf("run threshold %v", run["threshold_pace"]))
		}
		if lifts, ok := p["strength_1rm"].([]map[string]any); ok {
			known = append(known, fmt.Sprintf("%d lift 1RM(s)", len(lifts)))
		}
		if ct, ok := p["custom_tests"].([]map[string]any); ok {
			known = append(known, fmt.Sprintf("%d custom test(s)", len(ct)))
		}
		if len(known) > 0 {
			add("Test values used", strings.Join(known, " · "))
		}
	}

	out["facts"] = facts
	return out
}

// fillBlock generates sessions for every week of a block.
//
// One model call per week rather than one call for the whole block: twenty-odd
// weeks of written sessions is far past what a single response holds, and
// quality degrades badly toward the end of a long generation. Sequential
// rather than parallel because each week needs the previous one — a plan whose
// weeks all progress from the same baseline is twenty copies of week one.
//
// Weeks that already contain completed work are skipped rather than rewritten;
// that is training history.
func (a *API) fillBlock(uid int, block *TrainingBlock, ev *Event,
	maxWeeks int) FillBlockResult {
	return a.fillBlockOpts(uid, block, ev, maxWeeks, false)
}

// fillBlockOpts is fillBlock with the option to rewrite weeks that already
// hold a plan.
//
// replacePlanned exists so a deliberate "rebuild this block" stays possible
// after the accidental version was closed off. It is never the default: a
// fill is one model call per week, and the accidental path cost several
// dollars in a single afternoon with nothing on screen to say it was running.
func (a *API) fillBlockOpts(uid int, block *TrainingBlock, ev *Event,
	maxWeeks int, replacePlanned bool) FillBlockResult {

	var out FillBlockResult
	if block == nil || len(block.Weeks) == 0 {
		return out
	}

	var user User
	for _, u := range a.S.Users() {
		if u.ID == uid {
			user = u
		}
	}
	now := a.S.Now()
	acts := a.activitiesLive(uid)
	shifts := a.S.Shifts(uid)
	calBlocks := a.S.Blocks(uid)
	stored, err := a.S.ReadSessions(uid)
	if err != nil { // a week that could not be read would look empty, and be replaced
		out.Problems = append(out.Problems, notRead(uid, err).Error())
		return out
	}
	existing := liveSessions(stored)

	// Index what is already on the calendar, so weeks holding real work are
	// left alone.
	byWeek := map[string][]PlannedSession{}
	for _, s := range existing {
		if d, err := time.Parse("2006-01-02", s.Date); err == nil {
			ws, _ := WeekBounds(d)
			k := ws.Format("2006-01-02")
			byWeek[k] = append(byWeek[k], s)
		}
	}

	today := now.Format("2006-01-02")
	// Accumulates as we go: week N's generation must see week N-1's output.
	generated := map[string][]PlannedSession{}
	var all []PlannedSession

	for i := range block.Weeks {
		bw := &block.Weeks[i]
		if maxWeeks > 0 && out.WeeksFilled >= maxWeeks {
			break
		}
		weekEnd := addDays(bw.WeekStart, 6)
		// A week wholly in the past is history, not a plan.
		if weekEnd < today {
			out.WeeksSkipped++
			continue
		}
		// Leave alone any week that already has a plan.
		//
		// Completed work is obvious — that is training history. Weeks that
		// merely hold *planned* sessions matter just as much here, because a
		// fill is one model call per week: re-running it over an
		// already-filled thirteen-week block regenerated nearly every week at
		// about ten cents each, and did it silently in the background. That
		// is how a single day reached $3.72 of week generation.
		//
		// Regenerating one week on purpose is what the Generate week button
		// is for, and it asks first.
		existingWeek := byWeek[bw.WeekStart]
		hasDone := weekHasPlan(existingWeek)
		anyDone := weekHasCompleted(existingWeek)
		reason := "kept — already planned"
		if anyDone {
			reason = "kept — already has completed sessions"
		}
		// Completed work is never rewritten, whatever was asked for.
		if replacePlanned && !anyDone {
			hasDone = false
		}
		if hasDone {
			out.WeeksSkipped++
			out.PerWeek = append(out.PerWeek, FilledWeek{
				WeekStart: bw.WeekStart, Index: bw.Index, Phase: string(bw.Phase),
				Sessions: len(existingWeek),
				Summary:  reason,
			})
			continue
		}

		// Last week: what this run just produced if available, else whatever
		// was already on the calendar.
		prev := addDays(bw.WeekStart, -7)
		lastWeek := generated[prev]
		if lastWeek == nil {
			lastWeek = byWeek[prev]
		}

		res, problems := a.GenerateOneWeek(GenerateWeekInput{
			WeekStart: bw.WeekStart, User: user, Block: block, BlockWeek: bw,
			Event: ev, Activities: acts, LastWeek: lastWeek, Existing: existingWeek,
			Shifts: shifts, Blocks: calBlocks, Now: now,
		})
		out.Problems = append(out.Problems, problems...)
		out.CostUSD += res.CostUSD
		if res.Stubbed {
			out.Stubbed = true
		}

		if len(res.Sessions) == 0 {
			out.PerWeek = append(out.PerWeek, FilledWeek{
				WeekStart: bw.WeekStart, Index: bw.Index,
				Phase: string(bw.Phase), Failed: true,
				Summary: "no sessions produced",
			})
			continue
		}

		mins := 0
		for _, s := range res.Sessions {
			mins += s.DurationMin
		}
		generated[bw.WeekStart] = res.Sessions
		all = append(all, res.Sessions...)
		bw.Generated = true
		out.WeeksFilled++
		// Report as we go: a poller watching a 20-week fill needs to see
		// movement, not a binary running/finished.
		if a.Fills != nil {
			a.Fills.Progress(uid, out.WeeksFilled, len(block.Weeks))
		}
		out.PerWeek = append(out.PerWeek, FilledWeek{
			WeekStart: bw.WeekStart, Index: bw.Index, Phase: string(bw.Phase),
			Sessions: len(res.Sessions), Hours: round1(float64(mins) / 60),
			Summary: res.Summary,
		})
	}

	out.Sessions = all
	return out
}

// saveFilledWeeks scores and stores what fillBlock produced.
//
// Planned sessions in the affected weeks are replaced; completed ones and
// everything outside those weeks are kept.
func (a *API) saveFilledWeeks(uid int, planID int, sessions []PlannedSession) error {
	if len(sessions) == 0 {
		return nil
	}
	stored, err := a.S.ReadSessions(uid)
	if err != nil {
		return notRead(uid, err)
	}
	touched := map[string]bool{}
	for _, s := range sessions {
		if d, err := time.Parse("2006-01-02", s.Date); err == nil {
			ws, _ := WeekBounds(d)
			touched[ws.Format("2006-01-02")] = true
		}
	}

	refs := a.S.Refs(uid)
	var keep []PlannedSession
	var gone []int
	for _, s := range stored {
		d, err := time.Parse("2006-01-02", s.Date)
		if err != nil {
			keep = append(keep, s)
			continue
		}
		ws, _ := WeekBounds(d)
		inTouched := touched[ws.Format("2006-01-02")]
		done := s.Status == "completed" || s.Status == "modified" ||
			s.Status == "substituted"
		// A day gone by is a record of what was asked, as in the week dialog.
		past := s.Date < a.S.Now().Format("2006-01-02")
		if !inTouched || done || past || s.Archived {
			keep = append(keep, s)
		} else {
			gone = append(gone, s.ID)
		}
	}

	for i := range sessions {
		s := &sessions[i]
		s.ID = a.S.NextID()
		s.UserID, s.PlanID = uid, planID
		s.Status = "planned"
		if s.Venue == "" {
			s.Venue = DefaultVenue(s.Sport, s.Intensity, s.DurationMin, s.Key)
		}
		// Vectors are always recomputed rather than trusted from the model:
		// fatigue cost is arithmetic, and everything downstream reads it.
		s.Vectors = ScoreVectors(s.Sport, s.Intensity, s.DurationMin, 0, refs.WeightKg, 0)
		keep = append(keep, *s)
	}
	SortSessions(keep)
	a.S.ReplaceSessions(uid, keep, gone)
	return nil
}

// fillPlan generates sessions for every remaining week of the active block.
//
// The same work onboarding kicks off automatically, exposed for the case where
// someone wants it later — a restarted plan, or a block whose fill failed.
func (a *API) fillPlan(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]string{"error": "POST only"})
		return
	}
	uid := userID(r)

	var body struct {
		// Replace rewrites weeks that already hold a plan. Off by default:
		// a fill is one model call per week, and doing it by accident is
		// what made a single day cost several dollars.
		Replace bool `json:"replace"`
	}
	json.NewDecoder(r.Body).Decode(&body)

	var block *TrainingBlock
	for i, b := range a.S.TrainingBlocks(uid) {
		if b.Status == "active" {
			blocks := a.S.TrainingBlocks(uid)
			block = &blocks[i]
		}
	}
	if block == nil {
		writeJSON(w, 400, map[string]string{
			"error": "no active training block — create one first",
		})
		return
	}
	if a.Fills == nil {
		writeJSON(w, 500, map[string]string{"error": "fill tracker unavailable"})
		return
	}

	id := block.ID
	replace := body.Replace
	if !a.Fills.Start(uid, id, func() FillBlockResult {
		return a.fillBlockAndSaveOpts(uid, id, replace)
	}) {
		writeJSON(w, 409, map[string]string{
			"error": "a fill is already running for this user",
		})
		return
	}
	writeJSON(w, 202, map[string]any{
		"started": true, "block_id": id, "weeks": len(block.Weeks),
		"estimated_cost_usd": a.fillCost(len(block.Weeks)),
		"note":               "Generating weeks in the background. Poll /api/plan/fill/status.",
	})
}

// fillStatus reports on the background fill.
func (a *API) fillStatus(w http.ResponseWriter, r *http.Request) {
	if a.Fills == nil {
		writeJSON(w, 200, map[string]any{"running": false})
		return
	}
	st := a.Fills.Status(userID(r))
	if st == nil {
		writeJSON(w, 200, map[string]any{"running": false, "never_run": true})
		return
	}
	writeJSON(w, 200, st)
}

// storeRevision records the latest revision decision for the dashboard.
func (a *API) storeRevision(uid int, rev *PlanRevision) {
	if a.Revisions != nil {
		a.Revisions.put(uid, rev)
	}
}

// planRevision reports the most recent weekly revision decision.
func (a *API) planRevision(w http.ResponseWriter, r *http.Request) {
	uid := userID(r)
	// A proposal awaiting approval lives on the block, not in the
	// in-memory store, so it is shown even after a restart.
	var pending *PlanRevision
	if b := a.activeBlock(uid); b != nil {
		pending = b.PendingRevision
	}
	var rev *PlanRevision
	if a.Revisions != nil {
		rev = a.Revisions.get(uid)
	}
	if rev == nil {
		writeJSON(w, 200, map[string]any{"never_run": true, "pending_approval": pending})
		return
	}
	out := *rev
	out.PendingApproval = pending
	writeJSON(w, 200, out)
}

// activeBlock returns the user's active training block, or nil.
func (a *API) activeBlock(uid int) *TrainingBlock {
	blocks := a.S.TrainingBlocks(uid)
	for i := range blocks {
		if blocks[i].Status == "active" {
			return &blocks[i]
		}
	}
	return nil
}

// decideRevision serves POST /api/plan/revision/decide {"approve": bool}:
// the athlete's answer to a proposal held for approval.
//
// Approving re-validates first — a week may have started since the proposal
// was made, and changing a week being lived is still refused — then applies
// and rewrites the affected weeks, which is model calls and so runs as a
// durable job from the UI. Dismissing simply clears it.
func (a *API) decideRevision(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]string{"error": "POST only"})
		return
	}
	uid := userID(r)
	var body struct {
		Approve bool `json:"approve"`
	}
	json.NewDecoder(r.Body).Decode(&body)

	block := a.activeBlock(uid)
	if block == nil || block.PendingRevision == nil {
		writeJSON(w, 404, map[string]string{"error": "no proposal is waiting"})
		return
	}
	pending := *block.PendingRevision
	block.PendingRevision = nil

	if !body.Approve {
		a.S.SaveTrainingBlock(uid, *block)
		writeJSON(w, 200, map[string]any{"dismissed": true})
		return
	}

	var ev *Event
	if block.EventID != nil {
		for _, e := range a.S.Events(uid) {
			if e.ID == *block.EventID {
				cp := e
				ev = &cp
			}
		}
	}
	now := a.S.Now()
	ws, _ := WeekBounds(now)
	pending.Rejected = ValidateRevision(&pending, block, ws.Format("2006-01-02"), ev)
	regen := a.weeksWithSessions(uid, ApplyRevision(block, &pending))
	var user User
	for _, u := range a.S.Users() {
		if u.ID == uid {
			user = u
		}
	}
	block.Warnings = ValidateBlock(*block, ev, user)
	a.S.SaveTrainingBlock(uid, *block)
	if len(regen) > 0 && a.Planner != nil {
		pending.Regenerated = a.regenerateWeeks(callFor(r, uid), block, ev, regen, user, now)
	}
	writeJSON(w, 200, map[string]any{
		"applied": pending.Applied, "regenerated": pending.Regenerated,
		"rejected": pending.Rejected,
	})
}

// spend totals what the model calls have actually cost.
//
// Every call records its own cost on the plan or block it produced, so this is
// what was charged rather than what the budgets imply. It exists because the
// per-week figure in the UI made each call look trivial while a block fill —
// one call per week, unbounded — quietly ran into dollars.
func (a *API) spend(w http.ResponseWriter, r *http.Request) {
	uid := userID(r)

	byModel := map[string]struct {
		Calls int     `json:"calls"`
		USD   float64 `json:"usd"`
	}{}
	var weekTotal float64
	weeks := 0
	for _, p := range a.S.Plans(uid) {
		if p.CostUSD <= 0 {
			continue
		}
		weeks++
		weekTotal += p.CostUSD
		m := p.Model
		if m == "" {
			m = "(unknown)"
		}
		e := byModel[m]
		e.Calls++
		e.USD = round4(e.USD + p.CostUSD)
		byModel[m] = e
	}

	var blockTotal float64
	blocks := 0
	for _, b := range a.S.TrainingBlocks(uid) {
		if b.CostUSD <= 0 {
			continue
		}
		blocks++
		blockTotal += b.CostUSD
	}

	// The per-call log, which covers routes that save no artefact — the
	// onboarding chat above all, which is Opus with a 32k budget, multi-turn,
	// and used to be entirely invisible here while dominating the bill.
	byRoute := map[string]map[string]any{}
	var logged float64
	stubbedCalls := 0
	for _, u := range a.S.Usage(uid, 5000) {
		logged += u.CostUSD
		if u.Stubbed {
			stubbedCalls++
		}
		e := byRoute[u.Route]
		if e == nil {
			e = map[string]any{"calls": 0, "usd": 0.0}
		}
		e["calls"] = e["calls"].(int) + 1
		e["usd"] = round4(e["usd"].(float64) + u.CostUSD)
		byRoute[u.Route] = e
	}

	out := map[string]any{
		"generated_weeks":    weeks,
		"weeks_usd":          round4(weekTotal),
		"designed_blocks":    blocks,
		"blocks_usd":         round4(blockTotal),
		"artefact_total_usd": round4(weekTotal + blockTotal),
		"by_model":           byModel,
		"by_route":           byRoute,
		"logged_total_usd":   round4(logged),
		"stubbed_calls":      stubbedCalls,
		"per_week_estimate":  perWeekGenerationCostUSD,
		"note": "logged_total_usd counts every model call. The artefact totals " +
			"only cover calls that saved a plan or block, and miss the " +
			"onboarding chat, assessments and predictions entirely.",
	}
	if logged == 0 && weekTotal+blockTotal > 0 {
		out["warning"] = "No per-call log yet — it starts from the next call. " +
			"Spend before that is only visible where it saved an artefact."
	}
	writeJSON(w, 200, out)
}

// weekHasPlan reports whether a week already holds sessions.
//
// The rule a fill skips on. Any session counts, not just completed ones: a
// week the athlete already has a plan for is one a fill would spend a model
// call rewriting.
func weekHasPlan(week []PlannedSession) bool { return len(week) > 0 }

// weekHasCompleted reports whether any session in the week is training
// history, which is never rewritten whatever was asked for.
func weekHasCompleted(week []PlannedSession) bool {
	for _, s := range week {
		if isDoneStatus(s.Status) {
			return true
		}
	}
	return false
}

// weeksWithSessions keeps only the weeks that already have live sessions.
//
// A revision's "regenerate" means rewrite what is there. On weeks never
// written it became filling them — three to six weeks ahead, a slow model
// call each — when the design is to write weeks a week or two out, by which
// time they pick up the revised focus anyway.
func (a *API) weeksWithSessions(uid int, weeks []string) []string {
	has := map[string]bool{}
	for _, s := range a.sessionsLive(uid) {
		if d, err := time.Parse("2006-01-02", s.Date); err == nil {
			ws, _ := WeekBounds(d)
			has[ws.Format("2006-01-02")] = true
		}
	}
	var out []string
	for _, w := range weeks {
		if has[w] {
			out = append(out, w)
		}
	}
	return out
}
