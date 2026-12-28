package internal

import (
	"net/http"
	"time"
)

// Handlers the external tests (package internal_test, which can use the demo
// store) call without going through sign-in.

func (a *API) ChatForTest(w http.ResponseWriter, r *http.Request)  { a.chat(w, r) }
func (a *API) ApplyForTest(w http.ResponseWriter, r *http.Request) { a.applyPlan(w, r) }
func (a *API) WeekForTest(w http.ResponseWriter, r *http.Request)  { a.generateWeek(w, r) }
func (a *API) FillForTest(uid int, b *TrainingBlock, weeks int) FillBlockResult {
	return a.fillBlock(uid, b, nil, weeks)
}

func (a *API) WorkoutsPage(w http.ResponseWriter, r *http.Request) { a.workouts(w, r) }
func (a *API) WorkoutPlan(w http.ResponseWriter, r *http.Request)  { a.workoutPlan(w, r) }
func (a *API) SaveWorkout(w http.ResponseWriter, r *http.Request)  { a.saveWorkout(w, r) }
func (a *API) MatchWorkout(w http.ResponseWriter, r *http.Request) { a.matchWorkout(w, r) }
func (a *API) DecideMax(w http.ResponseWriter, r *http.Request)    { a.decideMax(w, r) }
func (a *API) UndoSwap(w http.ResponseWriter, r *http.Request)     { a.undoSwap(w, r) }
func (a *API) WorkoutFeedback(w http.ResponseWriter, r *http.Request) {
	a.workoutFeedback(w, r)
}
func (a *API) MaintenanceList(w http.ResponseWriter, r *http.Request)   { a.maintenanceList(w, r) }
func (a *API) MaintenanceSave(w http.ResponseWriter, r *http.Request)   { a.maintenanceSave(w, r) }
func (a *API) MaintenanceDelete(w http.ResponseWriter, r *http.Request) { a.maintenanceDelete(w, r) }
func (a *API) MaintenanceDone(w http.ResponseWriter, r *http.Request)   { a.maintenanceDone(w, r) }
func (a *API) MaintenanceUndo(w http.ResponseWriter, r *http.Request)   { a.maintenanceUndo(w, r) }
func (a *API) RefreshWeights(uid int)                                   { a.refreshWeights(uid) }
func (a *API) SyncGarmin(uid, days int) (int, int, int, int, error) {
	return a.syncGarmin(uid, days)
}
func (a *API) SyncCalendar(uid int) (CalendarSync, error)            { return a.syncCalendar(uid) }
func (a *API) ActivityLaps(w http.ResponseWriter, r *http.Request)   { a.activityLaps(w, r) }
func (a *API) ReadNewLaps(uid int)                                   { a.readNewLaps(uid) }
func (a *API) Schedule(w http.ResponseWriter, r *http.Request)       { a.schedule(w, r) }
func (a *API) SetEventGoal(w http.ResponseWriter, r *http.Request)   { a.setEventGoal(w, r) }
func (a *API) DismissFix(w http.ResponseWriter, r *http.Request)     { a.dismissFix(w, r) }
func (a *API) DashboardPage(w http.ResponseWriter, r *http.Request)  { a.dashboard(w, r) }
func (a *API) PlanGoalTest(w http.ResponseWriter, r *http.Request)   { a.planGoalTest(w, r) }
func (a *API) CalendarChoose(w http.ResponseWriter, r *http.Request) { a.calendarChoose(w, r) }
func (a *API) CalendarCallback(w http.ResponseWriter, r *http.Request) {
	a.calendarCallback(w, r)
}
func (a *API) SyncWithings(uid, days int) (int, error) { return a.syncWithings(uid, days) }
func (a *API) WithingsCallback(w http.ResponseWriter, r *http.Request) {
	a.withingsCallback(w, r)
}

func (s *Scheduler) RunReport(u User, now time.Time, last string) string {
	return s.runReport(u, now, last)
}
func (a *API) NotifyStatus(w http.ResponseWriter, r *http.Request)    { a.notifyStatus(w, r) }
func (a *API) NotifyCreate(w http.ResponseWriter, r *http.Request)    { a.notifyCreate(w, r) }
func (a *API) NotifyTest(w http.ResponseWriter, r *http.Request)      { a.notifyTest(w, r) }
func (a *API) NotifyOff(w http.ResponseWriter, r *http.Request)       { a.notifyOff(w, r) }
func (a *API) ReportPage(w http.ResponseWriter, r *http.Request)      { a.report(w, r) }
func (a *API) PRList(w http.ResponseWriter, r *http.Request)          { a.prList(w, r) }
func (a *API) PRHide(w http.ResponseWriter, r *http.Request)          { a.prHide(w, r) }
func (a *API) PRResultCreate(w http.ResponseWriter, r *http.Request)  { a.prResultCreate(w, r) }
func (a *API) PRResultDelete(w http.ResponseWriter, r *http.Request)  { a.prResultDelete(w, r) }
func (a *API) PRTrackerSave(w http.ResponseWriter, r *http.Request)   { a.prTrackerSave(w, r) }
func (a *API) PRTrackerDelete(w http.ResponseWriter, r *http.Request) { a.prTrackerDelete(w, r) }
func (a *API) Wrapped(w http.ResponseWriter, r *http.Request)         { a.wrapped(w, r) }
func (a *API) TestsForTest(w http.ResponseWriter, r *http.Request)    { a.tests(w, r) }

func (a *API) EventsForTest(w http.ResponseWriter, r *http.Request) { a.events(w, r) }
func (a *API) EventReview(w http.ResponseWriter, r *http.Request)   { a.eventReview(w, r) }
func (a *API) PastEventReviews(uid int) []map[string]any            { return a.pastEventReviews(uid) }

func (a *API) OnboardingComplete(w http.ResponseWriter, r *http.Request) { a.onboardingComplete(w, r) }
