package internal

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"testing"
)

func TestAViewHasEverythingTheAPIHas(t *testing.T) {
	a := &API{}
	v := reflect.ValueOf(a).Elem()
	for i := range v.NumField() {
		if f := v.Field(i); f.CanSet() && f.Kind() == reflect.Bool {
			f.SetBool(true)
		} else if f.CanSet() && f.Kind() == reflect.Pointer {
			f.Set(reflect.New(f.Type().Elem()))
		} else if f.CanSet() && f.Type() != reflect.TypeFor[Store]() {
			// An interface: anything non-nil that fits is hard to make here, so
			// these are checked by name below.
			continue
		}
	}
	a.S, a.Nutrition, a.Library, a.Workouts, a.PRs = sessionStore{}, NewMemNutrition(), NewMemLibrary(), NewMemWorkouts(), noPRs{}
	a.Maintenance, a.Drinks, a.Meals, a.Calls = noMaintenance{}, &MemDrinks{}, DemoMeals{}, noCalls{}
	view := reflect.ValueOf(a.view()).Elem()
	for i := range v.NumField() {
		name := v.Type().Field(i).Name
		if !v.Type().Field(i).IsExported() || name == "S" { // locks, and the store it wraps
			continue
		}
		if v.Field(i).IsZero() {
			t.Errorf("%s: give it a value in this test", name)
		} else if view.Field(i).IsZero() {
			t.Errorf("%s: view() leaves it out", name)
		}
	}
	if a.view().root() != a || a.view().view().root() != a {
		t.Error("a view's locks are not the API's")
	}
}

type (
	noPRs         struct{ PRStore }
	noMaintenance struct{ MaintenanceStore }
	noCalls       struct{ CallStore }
)

// countingStore is one athlete's lists, counting how often they are read.
type countingStore struct {
	Store
	acts  []Activity
	reads int
}

func (s *countingStore) Activities(int) []Activity { s.reads++; return slices.Clone(s.acts) }
func (s *countingStore) SetActivities(_ int, a []Activity) {
	s.acts = a
}

func TestAGetReadsAListOnceAndTheNextGetReadsItAgain(t *testing.T) {
	st := &countingStore{acts: []Activity{{ID: 1}, {ID: 2}}}
	a := &API{S: st}
	h := a.readOnce(func(a *API, _ http.ResponseWriter, _ *http.Request) {
		first := a.S.Activities(1)
		first[0], first[1] = first[1], first[0] // as sorting it would
		if again := a.S.Activities(1); again[0].ID != 1 {
			t.Error("one caller's sorting changed another's list")
		}
		a.activitiesLive(1)
	})
	get := func(method string) int {
		before := st.reads
		h(httptest.NewRecorder(), httptest.NewRequest(method, "/", nil))
		return st.reads - before
	}
	if n := get("GET"); n != 1 {
		t.Errorf("a GET read the list %d times, want 1", n)
	}
	if n := get("GET"); n != 1 {
		t.Errorf("the next GET read it %d times, want 1: it must not see the last one's", n)
	}
	st.acts = []Activity{{ID: 1}, {ID: 2}}
	if n := get("POST"); n != 3 {
		t.Errorf("a POST read it %d times, want 3: what is saved must start from a fresh read", n)
	}
}

func TestSavingThroughAViewIsSeenByTheNextRead(t *testing.T) {
	a := (&API{S: &countingStore{acts: []Activity{{ID: 1}}}}).view()
	a.S.Activities(1)
	a.S.SetActivities(1, []Activity{{ID: 1}, {ID: 2}})
	if n := len(a.S.Activities(1)); n != 2 {
		t.Errorf("read %d activities after saving 2", n)
	}
}
