package internal

import (
	"fmt"
	"log"
	"sync"
	"time"
)

// Scheduled work.
//
// Three jobs, and the ordering between them matters. The sync comes first.
// Then, on Friday and Saturday, next week is written and checked (upkeep.go),
// and on Sunday the week that closed is assessed. Both read compliance and
// fitness, which come from synced activities: run before the day's sync, the
// assessment would quietly report a missed session that had in fact been
// completed.
//
// So the assessment does not run on its own timer. It runs immediately after
// the sync that precedes it, on the day it is due — which also means a failed
// sync postpones the assessment rather than producing a confident wrong answer
// from stale data.
//
// This lives in-process rather than as a k8s CronJob because it needs the
// same in-memory state the API serves. A CronJob would have to reach the API
// over HTTP to do the same work, which is more moving parts for no benefit at
// this size.

type JobRun struct {
	Job        string    `json:"job"`
	UserID     int       `json:"user_id"`
	StartedAt  time.Time `json:"started_at"`
	FinishedAt time.Time `json:"finished_at"`
	OK         bool      `json:"ok"`
	Detail     string    `json:"detail"`
	Err        string    `json:"error,omitempty"`
}

type Scheduler struct {
	api *API

	// SyncHour is when the full daily Garmin pull runs, local time. Early
	// enough that the day's data is complete, late enough not to collide with
	// the other apps' nightly jobs on this box.
	//
	// This is the deep pass: a 30-day window that re-reconciles history and
	// picks up anything edited or backfilled after the fact. The hourly poll
	// below does not replace it.
	SyncHour int
	// PollHours is how often the light catch-up sync runs, in hours. 0
	// disables it and leaves only the daily pass.
	//
	// Separate from the daily job on purpose: RunDaily also triggers the
	// weekly assessment, which runs on Opus per event. Hourly assessments
	// would be both expensive and meaningless — nothing it reads changes that
	// fast.
	PollHours int
	// PollLookbackDays is the window the hourly poll covers. Deliberately
	// short: a watch syncs within minutes, so anything older has already been
	// seen, and re-fetching 30 days twenty-four times a day is wasted work
	// against an API that rate-limits.
	PollLookbackDays int
	// PollStartHour and PollEndHour bound the hourly poll to waking hours.
	// Nobody records a workout at 03:00, and the daily pass at 04:00 catches
	// anything that happened overnight.
	PollStartHour int
	PollEndHour   int
	// AssessmentWeekday is the day the weekly assessment runs, after that
	// day's sync. Sunday: the training week has closed, and there is time to
	// act on it before the next one starts.
	AssessmentWeekday time.Weekday

	mu      sync.Mutex
	history []JobRun
	// lastAssessment tracks when the weekly job last ran per user, so a
	// restart on the right day does not run it twice.
	lastAssessment map[int]time.Time
	// lastPoll tracks the hourly catch-up per user, so a restart does not
	// re-poll immediately and a slow sync cannot overlap the next tick.
	lastPoll map[int]time.Time
	stop     chan struct{}
	running  bool
}

func NewScheduler(api *API) *Scheduler {
	return &Scheduler{
		api:               api,
		SyncHour:          4, // 04:00, before anyone is up, clear of typical nightly backups
		AssessmentWeekday: time.Sunday,
		// Hourly between 06:00 and 22:00 over a 3-day window. Freshness
		// during the hours anyone actually trains, without re-reading a month
		// sixteen times a day.
		PollHours:        1,
		PollLookbackDays: 3,
		PollStartHour:    6,
		PollEndHour:      22,
		lastAssessment:   map[int]time.Time{},
		lastPoll:         map[int]time.Time{},
		stop:             make(chan struct{}),
	}
}

// Start begins the scheduler. Safe to call once; further calls are ignored.
func (s *Scheduler) Start() {
	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return
	}
	s.running = true
	s.mu.Unlock()

	if s.PollHours > 0 {
		log.Printf("scheduler: daily sync at %02d:00 (30d), catch-up poll every %dh "+
			"between %02d:00 and %02d:00 (%dd), weekly assessment on %s after the daily sync",
			s.SyncHour, s.PollHours, s.PollStartHour, s.PollEndHour,
			s.PollLookbackDays, s.AssessmentWeekday)
	} else {
		log.Printf("scheduler: daily sync at %02d:00, weekly assessment on %s after the sync",
			s.SyncHour, s.AssessmentWeekday)
	}

	go s.loop()
	go s.reportLoop()
}

func (s *Scheduler) Stop() {
	close(s.stop)
}

func (s *Scheduler) loop() {
	// Tick every 15 minutes rather than sleeping until the next run: a laptop
	// suspend or a clock change would otherwise leave a long sleep pointing at
	// the wrong time, and the job would silently never fire.
	ticker := time.NewTicker(15 * time.Minute)
	defer ticker.Stop()

	lastRunDay := map[int]string{}

	for {
		select {
		case <-s.stop:
			return
		case <-ticker.C:
			now := time.Now()
			today := now.Format("2006-01-02")

			for _, u := range s.api.S.Users() {
				// The daily pass takes precedence. It is the deep sync and
				// the only thing that triggers the weekly assessment, so a
				// light poll must never stand in for it.
				if now.Hour() == s.SyncHour && lastRunDay[u.ID] != today {
					lastRunDay[u.ID] = today
					s.RunDaily(u.ID, now)
					s.mu.Lock()
					s.lastPoll[u.ID] = now
					s.mu.Unlock()
					continue
				}
				if s.pollDue(u.ID, now) {
					s.RunPoll(u.ID, now)
				}
				s.RunCalendar(u.ID)
				// Coaster water, every tick. Cheap when there is nothing
				// pending — one query — and the coaster dumps its whole NVS
				// queue at once when WiFi returns, so this wants to run more
				// often than the poll rather than on its own schedule.
				s.RunHydrationPush(u.ID, now)
			}
		}
	}
}

// RunDaily performs the day's work for one user: sync, then the weekly
// assessment if it is due. Exported so it can be triggered manually — useful
// for testing the ordering without waiting for 4am.
func (s *Scheduler) RunDaily(uid int, now time.Time) {
	// A panic in scheduled work would otherwise stop every future run with no
	// trace — the worst failure mode for a background job, because nothing
	// looks broken until data is a week stale.
	defer func() {
		if rec := recover(); rec != nil {
			s.record(JobRun{
				Job: "daily", UserID: uid,
				StartedAt: now, FinishedAt: time.Now(),
				Err: fmt.Sprintf("panic: %v", rec),
			})
		}
	}()

	log.Printf("scheduler: daily run starting for user %d", uid)
	syncRun := s.runSync(uid)
	s.record(syncRun)
	if syncRun.OK {
		// Water is often logged after the fact, and the chart covers a month.
		s.api.syncHydration(uid, 3, 30)
	}
	// After Garmin, so the scale's own reading wins over a copy of it.
	s.runWithings(uid, 30)

	if !syncRun.OK {
		// A failed sync means the assessment would read stale data. Better to
		// skip it and try tomorrow than to report confidently on yesterday.
		log.Printf("scheduler: sync failed for user %d, postponing assessment", uid)
		s.runUpkeep(uid, false)
		return
	}
	s.runUpkeep(uid, true)

	if !s.assessmentDue(uid, now) {
		return
	}
	s.record(s.runAssessment(uid))

	s.mu.Lock()
	s.lastAssessment[uid] = now
	s.mu.Unlock()
}

// assessmentDue reports whether the weekly assessment should run today.
func (s *Scheduler) assessmentDue(uid int, now time.Time) bool {
	if now.Weekday() != s.AssessmentWeekday {
		return false
	}
	s.mu.Lock()
	last, ok := s.lastAssessment[uid]
	s.mu.Unlock()
	if !ok {
		return true
	}
	// Guard against a restart on the same day running it twice.
	return now.Sub(last) > 24*time.Hour
}

func (s *Scheduler) runSync(uid int) JobRun {
	run := JobRun{Job: "garmin_sync", UserID: uid, StartedAt: time.Now()}

	if s.api.Garmin == nil {
		run.FinishedAt = time.Now()
		run.Detail = "no Garmin service configured"
		// Not an error: an unconfigured Garmin should not block the
		// assessment, which can still run on whatever data exists.
		run.OK = true
		return run
	}

	added, updated, metrics, linked, err := s.api.syncGarmin(uid, 30)
	run.FinishedAt = time.Now()
	if err != nil {
		run.Err = err.Error()
		return run
	}
	run.OK = true
	run.Detail = fmt.Sprintf(
		"%d added, %d updated, %d metric days, %d linked to planned sessions",
		added, updated, metrics, linked)
	return run
}

func (s *Scheduler) runAssessment(uid int) JobRun {
	run := JobRun{Job: "readiness_assessment", UserID: uid, StartedAt: time.Now()}

	assessments, err := s.api.assessAll(NewCall(uid))
	run.FinishedAt = time.Now()
	if err != nil {
		run.Err = err.Error()
		return run
	}
	run.OK = true
	run.Detail = fmt.Sprintf("%d event(s) assessed", len(assessments))
	return run
}

// runUpkeep keeps next week written (upkeep.go). After the sync, because what
// the week should hold depends on what was done; recorded only when there was
// something to look at.
func (s *Scheduler) runUpkeep(uid int, synced bool) {
	run := JobRun{Job: "plan_upkeep", UserID: uid, StartedAt: time.Now()}
	detail, err := s.api.KeepPlan(uid, synced)
	if err == nil && detail == "" {
		return
	}
	run.FinishedAt = time.Now()
	run.OK, run.Detail = err == nil, detail
	if err != nil {
		run.Err = err.Error()
	}
	s.record(run)
}

func (s *Scheduler) record(r JobRun) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.history = append(s.history, r)
	// Keep the last 50; this is for eyeballing what happened, not an audit log.
	if len(s.history) > 50 {
		s.history = s.history[len(s.history)-50:]
	}

	dur := r.FinishedAt.Sub(r.StartedAt).Round(time.Second)
	if r.OK {
		log.Printf("scheduler: %s user=%d ok in %v — %s", r.Job, r.UserID, dur, r.Detail)
	} else {
		log.Printf("scheduler: %s user=%d FAILED in %v — %s", r.Job, r.UserID, dur, r.Err)
	}
}

// Status reports what the scheduler has done and when it next runs.
func (s *Scheduler) Status() map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()

	hist := make([]JobRun, len(s.history))
	copy(hist, s.history)
	if hist == nil {
		hist = []JobRun{}
	}

	now := time.Now()
	next := time.Date(now.Year(), now.Month(), now.Day(), s.SyncHour, 0, 0, 0, now.Location())
	if !next.After(now) {
		next = next.AddDate(0, 0, 1)
	}

	// The next assessment is the first sync on the assessment weekday.
	nextAssessment := next
	for nextAssessment.Weekday() != s.AssessmentWeekday {
		nextAssessment = nextAssessment.AddDate(0, 0, 1)
	}

	out := map[string]any{
		"running":            s.running,
		"sync_hour":          s.SyncHour,
		"assessment_weekday": s.AssessmentWeekday.String(),
		"next_sync":          next,
		"next_assessment":    nextAssessment,
		"plan_upkeep": "next week is written on " + upkeepDraftDay.String() +
			" and checked again on " + upkeepFinalDay.String(),
		"recent_runs": hist,
		"note": "The assessment runs immediately after that day's sync, " +
			"so it never reads yesterday's data.",
	}

	if s.PollHours > 0 {
		polls := map[string]any{
			"every_hours":   s.PollHours,
			"lookback_days": s.PollLookbackDays,
			"between":       fmt.Sprintf("%02d:00–%02d:00", s.PollStartHour, s.PollEndHour),
		}
		last := map[string]string{}
		for uid, t := range s.lastPoll {
			last[fmt.Sprintf("%d", uid)] = t.Format(time.RFC3339)
		}
		if len(last) > 0 {
			polls["last_poll"] = last
		}
		out["catch_up_poll"] = polls
	} else {
		out["catch_up_poll"] = "disabled"
	}
	return out
}

// pollDue reports whether the light catch-up sync should run for a user now.
//
// Bounded to waking hours and to one run per interval. The interval is checked
// against the last poll rather than the clock hour, so a sync that runs long
// cannot cause two to overlap.
func (s *Scheduler) pollDue(uid int, now time.Time) bool {
	if s.PollHours <= 0 || s.api.Garmin == nil {
		return false
	}
	if h := now.Hour(); h < s.PollStartHour || h >= s.PollEndHour {
		return false
	}

	s.mu.Lock()
	last, seen := s.lastPoll[uid]
	s.mu.Unlock()
	if !seen {
		return true
	}
	return now.Sub(last) >= time.Duration(s.PollHours)*time.Hour
}

// RunPoll is the light catch-up sync: recent activities only, no assessment.
//
// Exported so it can be triggered by hand. Deliberately narrow — the daily
// pass still does the deep 30-day reconcile, and this only exists so the
// dashboard is not a day stale when somebody finishes a ride at lunchtime.
func (s *Scheduler) RunPoll(uid int, now time.Time) {
	defer func() {
		if rec := recover(); rec != nil {
			s.record(JobRun{
				Job: "garmin_poll", UserID: uid,
				StartedAt: now, FinishedAt: time.Now(),
				Err: fmt.Sprintf("panic: %v", rec),
			})
		}
	}()

	s.mu.Lock()
	s.lastPoll[uid] = now
	s.mu.Unlock()

	run := JobRun{Job: "garmin_poll", UserID: uid, StartedAt: time.Now()}
	days := s.PollLookbackDays
	if days <= 0 {
		days = 3
	}
	added, updated, metrics, linked, err := s.api.syncGarmin(uid, days)
	run.FinishedAt = time.Now()
	s.runWithings(uid, days)
	if err != nil {
		run.Err = err.Error()
		s.record(run)
		return
	}
	s.api.syncHydration(uid, 2, 0)
	run.OK = true
	run.Detail = fmt.Sprintf(
		"%d added, %d updated, %d metric days, %d linked (%d-day window)",
		added, updated, metrics, linked, days)

	// A poll that found nothing is the normal case and does not deserve a log
	// line every hour; only record the ones that changed something.
	if added > 0 || updated > 0 || linked > 0 {
		s.record(run)
	} else {
		s.mu.Lock()
		s.history = append(s.history, run)
		if len(s.history) > 50 {
			s.history = s.history[len(s.history)-50:]
		}
		s.mu.Unlock()
	}
}

// RunHydrationPush writes any pending coaster water to Garmin.
//
// Runs on every tick rather than on its own cadence: the work is one query
// when there is nothing to do, and the coaster releases a burst of queued
// sessions the moment WiFi comes back. Exported so the button on the fluid
// page and a test can drive the same path.
func (s *Scheduler) RunHydrationPush(uid int, now time.Time) {
	defer func() {
		if rec := recover(); rec != nil {
			s.record(JobRun{
				Job: "hydration_push", UserID: uid,
				StartedAt: now, FinishedAt: time.Now(),
				Err: fmt.Sprintf("panic: %v", rec),
			})
		}
	}()

	if s.api.Garmin == nil {
		return
	}
	res := s.api.PushHydration(uid, false)
	// Nothing pending is the normal case and does not deserve a record every
	// fifteen minutes.
	if res.Pushed == 0 && res.Reconciled == 0 && res.Err == "" {
		return
	}

	run := JobRun{
		Job: "hydration_push", UserID: uid,
		StartedAt: now, FinishedAt: time.Now(),
		OK: res.Err == "", Err: res.Err,
		Detail: fmt.Sprintf("%d pushed, %d already in Garmin, %.0f ml",
			res.Pushed, res.Reconciled, res.TotalML),
	}
	s.record(run)
}
