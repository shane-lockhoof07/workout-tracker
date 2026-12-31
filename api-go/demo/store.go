package demo

import (
	"maps"
	"slices"
	"sort"
	"sync"
	"time"

	"workout-tracker/internal"
)

// MemStore adapts the generated demo data to internal.Store.
//
// Mutations (moving a session, editing a strength set, setting a shift) are
// held in memory and lost on restart. That is deliberate for a demo: every
// reload returns to a known-good state.
type MemStore struct {
	mu  sync.RWMutex
	s   *Store
	now time.Time
	// usage is the demo store's model-call log, so cost accounting behaves
	// the same way it does against Postgres.
	usage []internal.ModelUsage
	// fluid is the coaster's intake log, kept in memory for the demo.
	fluid []internal.FluidIntake
	internal.MemDeletedDrinks
	// garminHydration mirrors the daily snapshot table, per user per date.
	garminHydration map[int]map[string]internal.GarminHydrationDay
	// laps are by user and activity.
	laps map[[2]int][]internal.Lap
	recs map[[2]int]internal.Recording
	bike map[int]internal.BikeSetup
	ride map[int]map[int]internal.RideEdit
	// reviews are the model's, by user and then event.
	reviews map[int]map[int]internal.StoredReview
	// dismissed are the suggestions each user doesn't want.
	dismissed map[int][]internal.DismissedFix
}

// NewStore builds the in-memory store. liveUsers names accounts whose data
// comes from Garmin, and which therefore start empty.
func NewStore(now time.Time, liveUsers map[int]bool) *MemStore {
	return &MemStore{s: Generate(now, liveUsers), now: now}
}

// NewStoreFrom wraps data that was generated and then adjusted — the planner
// evaluation (cmd/planner-eval) replaces a demo athlete's events, goals and
// history to set up each scenario.
func NewStoreFrom(now time.Time, s *Store) *MemStore {
	return &MemStore{s: s, now: now}
}

// NextID hands out an id unique within the store, for data added to it
// before it is wrapped.
func (s *Store) NextID() int { return s.id() }

func (m *MemStore) Now() time.Time {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.now
}

// SetNow moves the store's clock. The planner evaluation uses it to write
// several weeks in a row, each from the Saturday evening before it.
func (m *MemStore) SetNow(t time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.now = t
}

func (m *MemStore) Users() []internal.User {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.s.Users
}

func (m *MemStore) Activities(uid int) []internal.Activity {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.s.Activities[uid]
}

func (m *MemStore) FindActivities(uid int, f internal.ActivityFilter) ([]internal.Activity, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := []internal.Activity{}
	for _, x := range m.s.Activities[uid] {
		if f.Limit > 0 && len(out) == f.Limit {
			break
		}
		if !f.Match(x) {
			continue
		}
		if f.Brief {
			x.Vectors, x.Contrib, x.StrengthSets = internal.Vectors{}, nil, nil
		}
		out = append(out, x)
	}
	return out, nil
}

func (m *MemStore) Metrics(uid int) []internal.DailyMetric {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.s.Metrics[uid]
}

func (m *MemStore) Plans(uid int) []internal.Plan {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.s.Plans[uid]
}

func (m *MemStore) AddPlan(uid int, p internal.Plan) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.s.Plans[uid] = append(m.s.Plans[uid], p)
}

func (m *MemStore) TrainingBlocks(uid int) []internal.TrainingBlock {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.s.TrainingBlocks[uid]
}

func (m *MemStore) SaveTrainingBlock(uid int, b internal.TrainingBlock) internal.TrainingBlock {
	m.mu.Lock()
	defer m.mu.Unlock()
	b.UserID = uid
	if b.ID == 0 {
		b.ID = m.s.id()
		m.s.TrainingBlocks[uid] = append(m.s.TrainingBlocks[uid], b)
		return b
	}
	for i := range m.s.TrainingBlocks[uid] {
		if m.s.TrainingBlocks[uid][i].ID == b.ID {
			m.s.TrainingBlocks[uid][i] = b
			return b
		}
	}
	m.s.TrainingBlocks[uid] = append(m.s.TrainingBlocks[uid], b)
	return b
}

func (m *MemStore) Sessions(uid int) []internal.PlannedSession {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]internal.PlannedSession, len(m.s.Sessions[uid]))
	copy(out, m.s.Sessions[uid])
	return out
}

func (m *MemStore) SetSessions(uid int, s []internal.PlannedSession) {
	m.ReplaceSessions(uid, s, nil)
}

func (m *MemStore) ReplaceSessions(uid int, s []internal.PlannedSession, gone []int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.s.Sessions[uid] = withUnnamed(s, m.s.Sessions[uid], gone, func(x internal.PlannedSession) int { return x.ID })
}

// OnlySessions and OnlyActivities make a list all there is, for tests that
// start from a history of their own.
func (m *MemStore) OnlySessions(uid int, s []internal.PlannedSession) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.s.Sessions[uid] = s
}

func (m *MemStore) OnlyActivities(uid int, a []internal.Activity) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.s.Activities[uid] = a
}

// withUnnamed is list with the stored rows that are neither in it nor in gone,
// which stay stored, as in Postgres.
func withUnnamed[T any](list, stored []T, gone []int, id func(T) int) []T {
	named := map[int]bool{}
	for _, x := range gone {
		named[x] = true
	}
	for _, x := range list {
		named[id(x)] = true
	}
	out := slices.Clone(list)
	for _, x := range stored {
		if !named[id(x)] {
			out = append(out, x)
		}
	}
	return out
}

func (m *MemStore) Shifts(uid int) map[string]internal.Shift {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := map[string]internal.Shift{}
	for k, v := range m.s.Shifts[uid] {
		out[k] = v
	}
	return out
}

func (m *MemStore) SetShift(uid int, sh internal.Shift) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.s.Shifts[uid] == nil {
		m.s.Shifts[uid] = map[string]internal.Shift{}
	}
	if sh.ShiftType == "off" {
		delete(m.s.Shifts[uid], sh.Date)
		return
	}
	m.s.Shifts[uid][sh.Date] = sh
}

func (m *MemStore) Blocks(uid int) []internal.CalendarBlock {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.s.Blocks[uid]
}

func (m *MemStore) SetBlocks(uid int, blocks []internal.CalendarBlock) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.s.Blocks[uid] = blocks
	return nil
}

func (m *MemStore) Events(uid int) []internal.Event {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.s.Events[uid]
}

func (m *MemStore) Targets(uid int) []internal.Target {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.s.Targets[uid]
}

func (m *MemStore) Refs(uid int) internal.AthleteRefs {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.s.Refs[uid]
}

func (m *MemStore) SetActivities(uid int, a []internal.Activity) {
	m.ReplaceActivities(uid, a, nil)
}

func (m *MemStore) ReplaceActivities(uid int, a []internal.Activity, gone []int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.s.Activities[uid] = withUnnamed(a, m.s.Activities[uid], gone, func(x internal.Activity) int { return x.ID })
}

func (m *MemStore) SetMetrics(uid int, mt []internal.DailyMetric) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.s.Metrics[uid] = mt
}

func (m *MemStore) NextID() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.s.id()
}

func (m *MemStore) Tests(uid int) []internal.TestResult {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.s.Tests[uid]
}

func (m *MemStore) CustomProtocols(uid int) []internal.CustomProtocol {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.s.Customs[uid]
}

func (m *MemStore) SaveCustomProtocol(uid int, c internal.CustomProtocol) internal.CustomProtocol {
	m.mu.Lock()
	defer m.mu.Unlock()
	c.UserID = uid
	if c.ID == 0 {
		c.ID = m.s.id()
		c.CreatedAt = m.now.Format(time.RFC3339)
		c.Kind = internal.CustomKind(c.ID)
		m.s.Customs[uid] = append(m.s.Customs[uid], c)
		return c
	}
	c.Kind = internal.CustomKind(c.ID)
	for i := range m.s.Customs[uid] {
		if m.s.Customs[uid][i].ID == c.ID {
			c.CreatedAt = m.s.Customs[uid][i].CreatedAt
			m.s.Customs[uid][i] = c
			return c
		}
	}
	m.s.Customs[uid] = append(m.s.Customs[uid], c)
	return c
}

func (m *MemStore) DeleteCustomProtocol(uid, id int) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	kind := internal.CustomKind(id)
	for i, c := range m.s.Customs[uid] {
		if c.ID == id {
			m.s.Customs[uid] = append(m.s.Customs[uid][:i], m.s.Customs[uid][i+1:]...)
			// Results for a deleted protocol have nothing to chart against.
			var keep []internal.TestResult
			for _, t := range m.s.Tests[uid] {
				if t.Kind != kind {
					keep = append(keep, t)
				}
			}
			m.s.Tests[uid] = keep
			var pins []string
			for _, k := range m.s.Pinned[uid] {
				if k != string(kind) {
					pins = append(pins, k)
				}
			}
			m.s.Pinned[uid] = pins
			return true
		}
	}
	return false
}

func (m *MemStore) PinnedTests(uid int) []string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.s.Pinned[uid]
}

func (m *MemStore) SetTestPinned(uid int, kind string, on bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.s.Pinned[uid] = withKind(m.s.Pinned[uid], kind, on)
}

func (m *MemStore) SaveTest(uid int, t internal.TestResult) internal.TestResult {
	m.mu.Lock()
	defer m.mu.Unlock()
	t.UserID = uid
	if t.ID == 0 {
		t.ID = m.s.id()
		m.s.Tests[uid] = append(m.s.Tests[uid], t)
		return t
	}
	for i := range m.s.Tests[uid] {
		if m.s.Tests[uid][i].ID == t.ID {
			m.s.Tests[uid][i] = t
			return t
		}
	}
	m.s.Tests[uid] = append(m.s.Tests[uid], t)
	return t
}

func (m *MemStore) DeleteTest(uid, id int) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, t := range m.s.Tests[uid] {
		if t.ID == id {
			m.s.Tests[uid] = append(m.s.Tests[uid][:i], m.s.Tests[uid][i+1:]...)
			return true
		}
	}
	return false
}

func (m *MemStore) SetRefs(uid int, r internal.AthleteRefs) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.s.Refs[uid] = r
}

func (m *MemStore) Assessments(uid int) []internal.ReadinessAssessment {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.s.Assessments[uid]
}

// SaveAssessment keeps one assessment per event — the latest supersedes the
// previous, which is what a weekly job wants.
func (m *MemStore) SaveAssessment(uid int, a internal.ReadinessAssessment) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.s.Assessments[uid] {
		if m.s.Assessments[uid][i].EventID == a.EventID {
			m.s.Assessments[uid][i] = a
			return
		}
	}
	m.s.Assessments[uid] = append(m.s.Assessments[uid], a)
}

func (m *MemStore) UpdateActivity(uid int, a internal.Activity) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.s.Activities[uid] {
		if m.s.Activities[uid][i].ID == a.ID {
			m.s.Activities[uid][i] = a
			return true
		}
	}
	return false
}

func (m *MemStore) Laps(uid, activityID int) ([]internal.Lap, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.laps[[2]int{uid, activityID}], nil
}

func (m *MemStore) SaveLaps(uid, activityID int, laps []internal.Lap) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.laps == nil {
		m.laps = map[[2]int][]internal.Lap{}
	}
	m.laps[[2]int{uid, activityID}] = laps
}

func (m *MemStore) Recording(uid, activityID int) (*internal.Recording, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if rec, ok := m.recs[[2]int{uid, activityID}]; ok {
		return &rec, nil
	}
	return nil, nil
}

func (m *MemStore) SaveRecording(uid, activityID int, rec internal.Recording) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.recs == nil {
		m.recs = map[[2]int]internal.Recording{}
	}
	m.recs[[2]int{uid, activityID}] = rec
}

func (m *MemStore) PredictionReviews(uid int) []internal.StoredReview {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return slices.Collect(maps.Values(m.reviews[uid]))
}

func (m *MemStore) SavePredictionReview(uid int, r internal.StoredReview) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.reviews == nil {
		m.reviews = map[int]map[int]internal.StoredReview{}
	}
	if m.reviews[uid] == nil {
		m.reviews[uid] = map[int]internal.StoredReview{}
	}
	m.reviews[uid][r.EventID] = r
}

func (m *MemStore) DismissedFixes(uid int) ([]internal.DismissedFix, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return slices.Clone(m.dismissed[uid]), nil
}

func (m *MemStore) DismissFix(uid int, d internal.DismissedFix) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.restoreFix(uid, d.EventID, d.Fix)
	if m.dismissed == nil {
		m.dismissed = map[int][]internal.DismissedFix{}
	}
	m.dismissed[uid] = append(m.dismissed[uid], d)
	return nil
}

func (m *MemStore) RestoreFix(uid, eventID int, fix string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.restoreFix(uid, eventID, fix)
	return nil
}

// restoreFix needs the lock held.
func (m *MemStore) restoreFix(uid, eventID int, fix string) {
	if m.dismissed != nil {
		m.dismissed[uid] = slices.DeleteFunc(m.dismissed[uid], func(d internal.DismissedFix) bool {
			return d.EventID == eventID && d.Fix == fix
		})
	}
}

func (m *MemStore) SaveEvent(uid int, e internal.Event) internal.Event {
	m.mu.Lock()
	defer m.mu.Unlock()
	e.UserID, e.Review = uid, nil // only SaveEventReview writes a review
	if e.ID == 0 {
		e.ID = m.s.id()
		m.s.Events[uid] = append(m.s.Events[uid], e)
		return e
	}
	for i := range m.s.Events[uid] {
		if m.s.Events[uid][i].ID == e.ID {
			e.Review = m.s.Events[uid][i].Review
			m.s.Events[uid][i] = e
			return e
		}
	}
	// An update for an id we do not hold is treated as a create, so a client
	// working from stale state still ends up with its event saved.
	m.s.Events[uid] = append(m.s.Events[uid], e)
	return e
}

func (m *MemStore) SaveEventReview(uid, id int, review string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.s.Events[uid] {
		if m.s.Events[uid][i].ID == id {
			m.s.Events[uid][i].Review = &review
			return true, nil
		}
	}
	return false, nil
}

func (m *MemStore) DeleteEvent(uid, id int) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, e := range m.s.Events[uid] {
		if e.ID == id {
			m.s.Events[uid] = append(m.s.Events[uid][:i], m.s.Events[uid][i+1:]...)
			// Targets belong to the event; leaving them would strand rows that
			// nothing can reach.
			var keep []internal.Target
			for _, t := range m.s.Targets[uid] {
				if t.EventID != id {
					keep = append(keep, t)
				}
			}
			m.s.Targets[uid] = keep
			// Goals outlive the event they were attached to — "break 5:30" is
			// still a goal after the race is cancelled. Clear the dangling
			// reference rather than deleting the goal.
			for j := range m.s.Goals[uid] {
				if m.s.Goals[uid][j].EventID != nil && *m.s.Goals[uid][j].EventID == id {
					m.s.Goals[uid][j].EventID = nil
				}
			}
			return true
		}
	}
	return false
}

// SaveTargets replaces the active targets for one event. Superseded rows are
// deactivated rather than deleted: revising a target is normal, and the history
// is worth keeping (docs/training-model.md §2, Targets).
func (m *MemStore) SaveTargets(uid, eventID int, ts []internal.Target) {
	m.mu.Lock()
	defer m.mu.Unlock()

	version := 1
	for i := range m.s.Targets[uid] {
		if m.s.Targets[uid][i].EventID == eventID {
			if v := m.s.Targets[uid][i].Version; v >= version {
				version = v + 1
			}
			m.s.Targets[uid][i].Active = false
		}
	}
	for _, t := range ts {
		if t.TargetTimeS <= 0 {
			continue
		}
		m.s.Targets[uid] = append(m.s.Targets[uid], internal.Target{
			ID: m.s.id(), EventID: eventID, Discipline: t.Discipline,
			TargetTimeS: t.TargetTimeS, Version: version, Active: true,
		})
	}
}

func (m *MemStore) Goals(uid int) []internal.Goal {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.s.Goals[uid]
}

func (m *MemStore) SaveGoal(uid int, g internal.Goal) internal.Goal {
	m.mu.Lock()
	defer m.mu.Unlock()
	g.UserID = uid
	if g.ID == 0 {
		g.ID = m.s.id()
		g.CreatedAt = m.now.Format(time.RFC3339)
		g.Active = true
		m.s.Goals[uid] = append(m.s.Goals[uid], g)
		return g
	}
	for i := range m.s.Goals[uid] {
		if m.s.Goals[uid][i].ID == g.ID {
			g.CreatedAt = m.s.Goals[uid][i].CreatedAt
			m.s.Goals[uid][i] = g
			return g
		}
	}
	m.s.Goals[uid] = append(m.s.Goals[uid], g)
	return g
}

func (m *MemStore) DeleteGoal(uid, id int) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, g := range m.s.Goals[uid] {
		if g.ID == id {
			m.s.Goals[uid] = append(m.s.Goals[uid][:i], m.s.Goals[uid][i+1:]...)
			return true
		}
	}
	return false
}

// RecordUsage keeps model calls in memory for the demo store.
func (m *MemStore) RecordUsage(u internal.ModelUsage) {
	m.mu.Lock()
	defer m.mu.Unlock()
	u.ID = int64(len(m.usage) + 1)
	if u.CreatedAt == "" {
		u.CreatedAt = m.now.Format(time.RFC3339)
	}
	m.usage = append(m.usage, u)
}

func (m *MemStore) Usage(uid, limit int) []internal.ModelUsage {
	m.mu.Lock()
	defer m.mu.Unlock()
	if limit <= 0 {
		limit = 200
	}
	var out []internal.ModelUsage
	// Newest first, matching the database implementation.
	for i := len(m.usage) - 1; i >= 0 && len(out) < limit; i-- {
		if m.usage[i].UserID == uid {
			out = append(out, m.usage[i])
		}
	}
	return out
}

// SaveFluidIntake records one coaster session.
//
// Rejects a session id already stored, matching the UNIQUE constraint the
// database enforces: the coaster retries from its NVS queue and will post the
// same session twice, and counting it twice is the bug that behaviour exists
// to prevent.
func (m *MemStore) SaveFluidIntake(f internal.FluidIntake) (internal.FluidIntake, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, e := range m.fluid {
		if e.SessionID == f.SessionID {
			return e, false
		}
	}
	if m.DrinkDeleted(f.UserID, f.SessionID) {
		return f, false
	}
	// Past the highest, not the count: a deleted drink leaves a gap.
	f.ID = 1
	for _, e := range m.fluid {
		f.ID = max(f.ID, e.ID+1)
	}
	if f.CreatedAt == "" {
		f.CreatedAt = m.now.Format(time.RFC3339)
	}
	m.fluid = append(m.fluid, f)
	return f, true
}

// FluidIntake returns rows on or after since, newest first.
func (m *MemStore) FluidIntake(uid int, since string) []internal.FluidIntake {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := []internal.FluidIntake{}
	// Newest first, matching the database implementation.
	for i := len(m.fluid) - 1; i >= 0; i-- {
		f := m.fluid[i]
		if f.UserID == uid && f.LocalDate >= since {
			out = append(out, f)
		}
	}
	return out
}

// PendingGarminPush returns coaster water not yet pushed, oldest first.
func (m *MemStore) PendingGarminPush(uid int) []internal.FluidIntake {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := []internal.FluidIntake{}
	for _, f := range m.fluid {
		if f.UserID == uid && f.Kind == "water" && f.ClockSynced &&
			f.GarminPushedAt == "" {
			out = append(out, f)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].EndedAt < out[j].EndedAt })
	return out
}

// MarkGarminPushed records that a row reached Garmin.
func (m *MemStore) MarkGarminPushed(id int64, at string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.fluid {
		if m.fluid[i].ID == id {
			m.fluid[i].GarminPushedAt = at
			return
		}
	}
}

// DeleteDrink takes a drink out of the log and remembers it.
func (m *MemStore) DeleteDrink(uid int, id int64, garminML float64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, f := range m.fluid {
		if f.UserID == uid && f.ID == id {
			m.Remember(f, garminML)
			m.fluid = append(m.fluid[:i], m.fluid[i+1:]...)
			return nil
		}
	}
	return internal.ErrNotFound
}

// SetGarminBefore records Garmin's total just before a drink is sent.
func (m *MemStore) SetGarminBefore(id int64, totalML float64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.fluid {
		if m.fluid[i].ID == id {
			m.fluid[i].GarminBeforeML = &totalML
		}
	}
	return nil
}

// SaveGarminHydration stores one day's total as Garmin holds it.
func (m *MemStore) SaveGarminHydration(uid int, date string, totalML float64, at string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.garminHydration == nil {
		m.garminHydration = map[int]map[string]internal.GarminHydrationDay{}
	}
	if m.garminHydration[uid] == nil {
		m.garminHydration[uid] = map[string]internal.GarminHydrationDay{}
	}
	m.garminHydration[uid][date] = internal.GarminHydrationDay{
		Date: date, TotalML: totalML, SyncedAt: at,
	}
}

// GarminHydration returns snapshots on or after since, keyed by date.
func (m *MemStore) GarminHydration(uid int, since string) map[string]internal.GarminHydrationDay {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := map[string]internal.GarminHydrationDay{}
	for d, v := range m.garminHydration[uid] {
		if d >= since {
			out[d] = v
		}
	}
	return out
}

func (m *MemStore) ArchivedTests(uid int) []string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return append([]string(nil), m.s.ArchivedTests[uid]...)
}

func (m *MemStore) SetTestArchived(uid int, kind string, on bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.s.ArchivedTests[uid] = withKind(m.s.ArchivedTests[uid], kind, on)
}

func (m *MemStore) BikeSetup(uid int) internal.BikeSetup {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.bike[uid]
}

func (m *MemStore) SaveBikeSetup(uid int, b internal.BikeSetup) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.bike == nil {
		m.bike = map[int]internal.BikeSetup{}
	}
	m.bike[uid] = b
	return nil
}

func (m *MemStore) RideEdits(uid int) map[int]internal.RideEdit {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return maps.Clone(m.ride[uid])
}

func (m *MemStore) SaveRideEdit(uid, activityID int, e internal.RideEdit) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ride == nil {
		m.ride = map[int]map[int]internal.RideEdit{}
	}
	if m.ride[uid] == nil {
		m.ride[uid] = map[int]internal.RideEdit{}
	}
	m.ride[uid][activityID] = e
	return nil
}

func (m *MemStore) Preferences(uid int) internal.PlanPreferences {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.s.Preferences[uid]
}

func (m *MemStore) SavePreferences(uid int, p internal.PlanPreferences) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.s.Preferences[uid] = p
}

func (m *MemStore) SetWorkHours(uid int, start, end string, weeklyHours float64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	// A new slice: Users hands out the old one.
	m.s.Users = slices.Clone(m.s.Users)
	for i := range m.s.Users {
		if u := &m.s.Users[i]; u.ID == uid {
			u.WorkStart, u.WorkEnd, u.TypicalWeeklyHours = start, end, weeklyHours
		}
	}
	return nil
}

// addUser appends a user (an account created in the demo's admin page).
func (m *MemStore) addUser(u internal.User) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.s.Users = append(m.s.Users, u)
}

// withKind is a new list of test kinds with one added or taken out.
func withKind(kinds []string, kind string, on bool) []string {
	out := slices.DeleteFunc(slices.Clone(kinds), func(k string) bool { return k == kind })
	if on {
		out = append(out, kind)
		slices.Sort(out)
	}
	return out
}
