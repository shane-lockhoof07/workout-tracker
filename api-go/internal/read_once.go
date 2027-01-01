package internal

import (
	"net/http"
	"slices"
	"sync"
)

// A page is worked out by many helpers, and each asks the store for the lists
// it needs. That keeps them simple, but the dashboard alone read the whole
// training history eight times over, which was most of the time it took.
//
// readOnce serves a GET from a view of the API that reads each list once and
// hands the same one to every helper. It lasts for the request and no longer,
// so the next one sees what has been saved since. Anything but a GET gets the
// API itself: code that changes a list and saves it must always start from a
// fresh read.
func (a *API) readOnce(h func(*API, http.ResponseWriter, *http.Request)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if isRead(r.Method) {
			h(a.view(), w, r)
			return
		}
		h(a, w, r)
	}
}

// view is the API over a store that remembers what it has read. Its fields are
// copied by name because the locks must not be; TestAViewHasEverythingTheAPIHas
// catches one that is forgotten.
func (a *API) view() *API {
	return &API{
		S:                 &onceStore{Store: a.S},
		whole:             a.root(),
		Nutrition:         a.Nutrition,
		Meals:             a.Meals,
		Garmin:            a.Garmin,
		Persistent:        a.Persistent,
		Revisions:         a.Revisions,
		Fills:             a.Fills,
		Jobs:              a.Jobs,
		Calls:             a.Calls,
		RedactPII:         a.RedactPII,
		Planner:           a.Planner,
		NoWeekCorrections: a.NoWeekCorrections,
		SplitWeeks:        a.SplitWeeks,
		StructureOnly:     a.StructureOnly,
		Scheduler:         a.Scheduler,
		Auth:              a.Auth,
		Updates:           a.Updates,
		Demo:              a.Demo,
		AI:                a.AI,
		Library:           a.Library,
		Workouts:          a.Workouts,
		PRs:               a.PRs,
		Maintenance:       a.Maintenance,
		Drinks:            a.Drinks,
		Notify:            a.Notify,
	}
}

// root is the API a view was made from, which holds the locks.
func (a *API) root() *API {
	if a.whole != nil {
		return a.whole
	}
	return a
}

// onceStore reads each of an athlete's lists once. Callers get their own copy
// of the list, as from the database, so sorting one does not disturb another;
// what the rows point to is shared, as it is in the demo's store.
//
// Saving through it works and drops what was read, but the handlers it is for
// only read.
type onceStore struct {
	Store
	users      once[User]
	activities once[Activity]
	sessions   once[PlannedSession]
	metrics    once[DailyMetric]
	blocks     once[TrainingBlock]
	events     once[Event]
	goals      once[Goal]
	tests      once[TestResult]
}

func (s *onceStore) Users() []User {
	return s.users.get(0, func(int) []User { return s.Store.Users() })
}
func (s *onceStore) Activities(uid int) []Activity {
	return s.activities.get(uid, s.Store.Activities)
}
func (s *onceStore) Sessions(uid int) []PlannedSession {
	return s.sessions.get(uid, s.Store.Sessions)
}
func (s *onceStore) Metrics(uid int) []DailyMetric { return s.metrics.get(uid, s.Store.Metrics) }
func (s *onceStore) TrainingBlocks(uid int) []TrainingBlock {
	return s.blocks.get(uid, s.Store.TrainingBlocks)
}
func (s *onceStore) Events(uid int) []Event     { return s.events.get(uid, s.Store.Events) }
func (s *onceStore) Goals(uid int) []Goal       { return s.goals.get(uid, s.Store.Goals) }
func (s *onceStore) Tests(uid int) []TestResult { return s.tests.get(uid, s.Store.Tests) }

func (s *onceStore) SetActivities(uid int, a []Activity) {
	s.Store.SetActivities(uid, a)
	s.activities.forget(uid)
}
func (s *onceStore) UpdateActivity(uid int, a Activity) bool {
	defer s.activities.forget(uid)
	return s.Store.UpdateActivity(uid, a)
}
func (s *onceStore) SetSessions(uid int, p []PlannedSession) {
	s.Store.SetSessions(uid, p)
	s.sessions.forget(uid)
}
func (s *onceStore) SetMetrics(uid int, m []DailyMetric) {
	s.Store.SetMetrics(uid, m)
	s.metrics.forget(uid)
}
func (s *onceStore) SetWorkHours(uid int, start, end string, weeklyHours float64) error {
	defer s.users.forget(0)
	return s.Store.SetWorkHours(uid, start, end, weeklyHours)
}
func (s *onceStore) SaveTrainingBlock(uid int, b TrainingBlock) TrainingBlock {
	defer s.blocks.forget(uid)
	return s.Store.SaveTrainingBlock(uid, b)
}
func (s *onceStore) SaveEvent(uid int, e Event) Event {
	defer s.events.forget(uid)
	return s.Store.SaveEvent(uid, e)
}
func (s *onceStore) DeleteEvent(uid, id int) bool {
	defer s.events.forget(uid)
	defer s.goals.forget(uid)
	return s.Store.DeleteEvent(uid, id)
}
func (s *onceStore) SaveEventReview(uid, id int, review string) (bool, error) {
	defer s.events.forget(uid)
	return s.Store.SaveEventReview(uid, id, review)
}
func (s *onceStore) SaveGoal(uid int, g Goal) Goal {
	defer s.goals.forget(uid)
	return s.Store.SaveGoal(uid, g)
}
func (s *onceStore) DeleteGoal(uid, id int) bool {
	defer s.goals.forget(uid)
	return s.Store.DeleteGoal(uid, id)
}
func (s *onceStore) SaveTest(uid int, t TestResult) TestResult {
	defer s.tests.forget(uid)
	return s.Store.SaveTest(uid, t)
}
func (s *onceStore) DeleteTest(uid, id int) bool {
	defer s.tests.forget(uid)
	return s.Store.DeleteTest(uid, id)
}
func (s *onceStore) DeleteCustomProtocol(uid, id int) bool {
	defer s.tests.forget(uid)
	return s.Store.DeleteCustomProtocol(uid, id)
}

// once is a list per athlete, read when it is first asked for.
type once[T any] struct {
	mu   sync.Mutex
	read map[int][]T
}

func (o *once[T]) get(uid int, read func(int) []T) []T {
	o.mu.Lock()
	defer o.mu.Unlock()
	list, ok := o.read[uid]
	if !ok {
		if o.read == nil {
			o.read = map[int][]T{}
		}
		list = read(uid)
		o.read[uid] = list
	}
	return slices.Clone(list)
}

func (o *once[T]) forget(uid int) {
	o.mu.Lock()
	defer o.mu.Unlock()
	delete(o.read, uid)
}
