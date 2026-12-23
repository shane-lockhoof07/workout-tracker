package internal_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"workout-tracker/demo"
	"workout-tracker/internal"
)

// prPage drives the PR and test routes as one athlete who starts with nothing.
type prPage struct {
	*testing.T
	a   *internal.API
	uid int
}

func newPRPage(t *testing.T) prPage {
	s := demo.Generate(time.Now(), nil)
	s.Tests, s.Customs = map[int][]internal.TestResult{}, map[int][]internal.CustomProtocol{}
	s.TrainingBlocks = map[int][]internal.TrainingBlock{}
	return prPage{t, &internal.API{S: demo.NewStoreFrom(time.Now(), s), PRs: internal.NewMemPRs()}, 1}
}

func (p prPage) call(h http.HandlerFunc, method, id string, body any) *httptest.ResponseRecorder {
	b, _ := json.Marshal(body)
	r := internal.WithUser(httptest.NewRequest(method, "/x", strings.NewReader(string(b))), p.uid)
	r.SetPathValue("id", id)
	w := httptest.NewRecorder()
	h(w, r)
	return w
}

type prLogged struct {
	ID      int      `json:"id"`
	Note    string   `json:"note"`
	Changes []string `json:"changes"`
}

func (p prPage) log(body map[string]any) prLogged {
	p.Helper()
	w := p.call(p.a.PRResultCreate, "POST", "", body)
	var out prLogged
	if w.Code != http.StatusCreated || json.Unmarshal(w.Body.Bytes(), &out) != nil {
		p.Fatalf("log %v: %d %s", body, w.Code, w.Body)
	}
	return out
}

func (p prPage) logTest(body map[string]any) {
	p.Helper()
	if w := p.call(p.a.TestsForTest, "POST", "", body); w.Code != http.StatusCreated {
		p.Fatalf("test %v: %d %s", body, w.Code, w.Body)
	}
}

func (p prPage) track(body map[string]any) internal.PRTracker {
	p.Helper()
	w := p.call(p.a.PRTrackerSave, "POST", "", body)
	var out internal.PRTracker
	if w.Code != http.StatusCreated || json.Unmarshal(w.Body.Bytes(), &out) != nil {
		p.Fatalf("track %v: %d %s", body, w.Code, w.Body)
	}
	return out
}

func (p prPage) card(key string) internal.PRView {
	p.Helper()
	var page struct {
		Trackers []internal.PRView `json:"trackers"`
	}
	json.Unmarshal(p.call(p.a.PRList, "GET", "", nil).Body.Bytes(), &page)
	for _, t := range page.Trackers {
		if t.Key == key {
			return t
		}
	}
	p.Fatalf("no card %q", key)
	return internal.PRView{}
}

func (p prPage) tests(kind internal.TestKind) (out []internal.TestResult) {
	var all []internal.TestResult
	json.Unmarshal(p.call(p.a.TestsForTest, "GET", "", nil).Body.Bytes(), &all)
	for _, t := range all {
		if t.Kind == kind {
			out = append(out, t)
		}
	}
	return out
}

func daysAgo(n int) string { return time.Now().AddDate(0, 0, -n).Format("2006-01-02") }

func TestEveryAthleteStartsWithTheUsualPRs(t *testing.T) {
	var got []string
	for _, d := range internal.PRDefaults {
		got = append(got, d.Label)
	}
	want := "Mile, 3K, 5K, 10K, Half marathon, Marathon, 50K, Sprint triathlon, Olympic triathlon, " +
		"70.3, 140.6, Bench, Squat, Deadlift, Pull-ups"
	if s := strings.Join(got, ", "); s != want {
		t.Errorf("defaults: %s", s)
	}
}

func TestAPRCardRanksByOverallAndEachPartByItself(t *testing.T) {
	p := newPRPage(t)
	race := func(date string, swim, bike int) prLogged {
		return p.log(map[string]any{"tracker": "triathlon_70.3", "date": date, "value": 0,
			"parts": map[string]any{"swim": swim, "t1": 300, "bike": bike, "t2": 200, "run": 7000}})
	}
	if out := race("2024-06-01", 2400, 10500); out.Note != "First 70.3 logged: 5:40:00 is your PR" {
		t.Errorf("first: %q", out.Note)
	}
	if out := race("2025-06-01", 2500, 10000); out.Note != "New 70.3 PR: 6:40 faster than 5:40:00 (2024-06-01)" {
		t.Errorf("second: %q", out.Note)
	}
	if out := race("2026-06-01", 2300, 10300); out.Note != "" {
		t.Errorf("a slower race said %q", out.Note)
	}

	c := p.card("triathlon_70.3")
	if len(c.Results) != 3 || c.Results[0].Date != "2025-06-01" || c.Results[0].Display != "5:33:20" {
		t.Fatalf("best first: %+v", c.Results)
	}
	if c.Latest.Date != "2026-06-01" || c.Latest.Rank != 2 || c.VsBest != "1:40 slower" || c.VsLast != "1:40 slower" {
		t.Errorf("latest: %+v, vs best %q, vs last %q", c.Latest, c.VsBest, c.VsLast)
	}
	// The slowest swim belongs to the fastest race.
	if c.Results[0].Parts["swim"].Rank != 3 || c.Latest.Parts["swim"].Rank != 1 || c.Latest.Parts["swim"].Display != "38:20" {
		t.Errorf("swim ranks: %+v / %+v", c.Results[0].Parts, c.Latest.Parts)
	}
	if c.Trend == nil || len(c.Trend.Points) != 3 || c.Trend.HigherIsBetter {
		t.Errorf("trend: %+v", c.Trend)
	}
}

func TestATimeTrialAndARaceAtItsDistanceShareTheirResults(t *testing.T) {
	p := newPRPage(t)
	// A 5K is logged as 3.1 miles on the test.
	p.logTest(map[string]any{"kind": "run_time_trial", "date": daysAgo(90), "apply": true,
		"inputs": map[string]any{"distance_mi": 3.1, "time_s": 1330}})
	c := p.card("run_5k")
	if len(c.Results) != 1 || c.Results[0].Value != 1330 || !c.Results[0].FromTest {
		t.Fatalf("the time trial is not on the 5K card: %+v", c.Results)
	}

	out := p.log(map[string]any{"tracker": "run_5k", "date": daysAgo(3), "value": 1290, "name": "Park run", "apply": true})
	if !strings.HasPrefix(out.Note, "New 5K PR: 0:40 faster than 22:10") || len(out.Changes) == 0 {
		t.Errorf("%+v", out)
	}
	tests := p.tests(internal.TestRunTT)
	if len(tests) != 2 || tests[1].FromPR != "5K" || tests[1].Notes != "Park run" || tests[1].Inputs["time_s"] != 1290 {
		t.Fatalf("the race is not on the test's card: %+v", tests)
	}
	if s := p.a.S.Refs(1).RunRefTimeS; s != 1290 {
		t.Errorf("run reference %v, want the race", s)
	}
	if n := len(p.card("run_5k").Results); n != 2 {
		t.Errorf("%d results on the 5K card, want each once", n)
	}
	if n := len(p.card("run_10k").Results); n != 0 {
		t.Errorf("a 5K counted as a 10K")
	}

	// Deleting the race takes it off both cards, and the reference goes back.
	if w := p.call(p.a.PRResultDelete, "DELETE", fmt.Sprint(out.ID), nil); w.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", w.Code, w.Body)
	}
	if len(p.tests(internal.TestRunTT)) != 1 || p.a.S.Refs(1).RunRefTimeS != 1330 {
		t.Errorf("still there: %+v", p.a.S.Refs(1))
	}
}

func TestAnOldRaceDoesNotReplaceANewerReference(t *testing.T) {
	p := newPRPage(t)
	p.logTest(map[string]any{"kind": "run_time_trial", "date": daysAgo(10), "apply": true,
		"inputs": map[string]any{"distance_mi": 6.2, "time_s": 2700}})
	p.log(map[string]any{"tracker": "run_mile", "date": "2016-05-01", "value": 290, "apply": true})
	if r := p.a.S.Refs(1); r.RunRefTimeS != 2700 {
		t.Errorf("a race from 2016 became the reference: %+v", r)
	}
	// Not offered to the predictions, so it does not bend the fade curve.
	exp := p.a.S.Refs(1).RunExponent
	p.log(map[string]any{"tracker": "run_half", "date": "2015-05-01", "value": 5900})
	p.log(map[string]any{"tracker": "run_marathon", "date": "2014-05-01", "value": 12600})
	if got := p.a.S.Refs(1).RunExponent; got != exp {
		t.Errorf("exponent moved from %v to %v", exp, got)
	}
}

func TestALiftSharesItsResultsWithTheOneRepMaxTest(t *testing.T) {
	p := newPRPage(t)
	p.logTest(map[string]any{"kind": "one_rm", "date": daysAgo(60), "notes": "Bench Press",
		"inputs": map[string]any{"weight_lb": 200, "reps": 5}})
	c := p.card("lift_bench")
	if len(c.Results) != 1 || !c.Results[0].Estimated || c.Results[0].Name != "200 lb × 5" {
		t.Fatalf("estimated 1RM on the bench card: %+v", c.Results)
	}
	p.log(map[string]any{"tracker": "lift_bench", "date": daysAgo(1), "value": 245})
	c = p.card("lift_bench")
	if c.Results[0].Display != "245 lb" || c.Results[0].Estimated {
		t.Errorf("a real single should lead, unestimated: %+v", c.Results[0])
	}
	tests := p.tests(internal.TestOneRM)
	if len(tests) != 2 || tests[1].Derived["one_rm_lb"] != 245 || tests[1].Notes != "Bench Press" {
		t.Errorf("on the 1RM test, under the name already used: %+v", tests)
	}
	if n := len(p.card("lift_squat").Results); n != 0 {
		t.Errorf("a bench counted as a squat")
	}
}

func TestACustomPRSharesResultsWithTheTestItIsLinkedTo(t *testing.T) {
	p := newPRPage(t)
	test := p.a.S.SaveCustomProtocol(1, internal.CustomProtocol{UserID: 1, Name: "1 mile open water",
		Measures: "Time", ValueType: internal.ValueTime})
	p.logTest(map[string]any{"kind": test.Kind, "date": daysAgo(50), "inputs": map[string]any{"value": 1900}})
	body := map[string]any{"label": "Open water mile", "sport": "swim", "value_type": "time",
		"parts": []any{map[string]any{"name": "Out"}, map[string]any{"name": "Back"}},
		"link":  map[string]any{"kind": test.Kind}}
	tr := p.track(body)
	p.log(map[string]any{"tracker": tr.Key, "date": daysAgo(2), "value": 1850,
		"parts": map[string]any{tr.Parts[0].Key: 900}})

	c := p.card(tr.Key)
	if len(c.Results) != 2 || c.LinkLabel != "1 mile open water" || c.VsLast != "0:50 faster" {
		t.Fatalf("%+v", c)
	}
	tests := p.tests(test.Kind)
	if len(tests) != 2 || tests[1].Display["value"] != "30:50" || tests[1].FromPR != "Open water mile" {
		t.Fatalf("%+v", tests)
	}

	// Renaming a part keeps its times; unlinking keeps what was logged here.
	body["parts"] = []any{map[string]any{"key": tr.Parts[0].Key, "name": "Outbound"}, map[string]any{"name": "Return"}}
	delete(body, "link")
	if w := p.call(p.a.PRTrackerSave, "PUT", fmt.Sprint(tr.ID), body); w.Code != http.StatusOK {
		t.Fatalf("edit: %d %s", w.Code, w.Body)
	}
	c = p.card(tr.Key)
	if len(c.Results) != 1 || c.Results[0].Parts[tr.Parts[0].Key].Display != "15:00" || c.Parts[0].Name != "Outbound" {
		t.Errorf("after the edit: %+v", c)
	}
	if n := len(p.tests(test.Kind)); n != 1 {
		t.Errorf("%d results on the test, want its own one", n)
	}
	body["value_type"] = "distance"
	if w := p.call(p.a.PRTrackerSave, "PUT", fmt.Sprint(tr.ID), body); !strings.Contains(w.Body.String(), "value_type:") {
		t.Errorf("seconds became metres: %d %s", w.Code, w.Body)
	}
}

func TestChangingAPRsUnitOnlyChangesHowItReads(t *testing.T) {
	p := newPRPage(t)
	body := map[string]any{"label": "Overhead press", "sport": "strength", "value_type": "weight",
		"unit": "lb", "higher_is_better": true, "link": map[string]any{"kind": "one_rm", "lift": "Overhead press"}}
	tr := p.track(body)
	p.log(map[string]any{"tracker": tr.Key, "date": daysAgo(2), "value": 135})
	rs, _ := p.a.PRs.ListPRResults(1)
	if v := rs[0].Value; v < 61.2 || v > 61.3 {
		t.Errorf("stored %v, want kg", v)
	}
	if d := p.card(tr.Key).Results[0].Display; d != "135 lb" {
		t.Errorf("shown as %q", d)
	}
	body["unit"] = "kg"
	p.call(p.a.PRTrackerSave, "PUT", fmt.Sprint(tr.ID), body)
	if d := p.card(tr.Key).Results[0].Display; d != "61.23 kg" {
		t.Errorf("in kg: %q", d)
	}
}

func TestAHiddenPRKeepsItsResults(t *testing.T) {
	p := newPRPage(t)
	p.log(map[string]any{"tracker": "pull_ups", "date": daysAgo(2), "value": 14})
	p.call(p.a.PRHide, "POST", "", map[string]any{"key": "pull_ups", "hidden": true})
	if c := p.card("pull_ups"); !c.Hidden || len(c.Results) != 1 {
		t.Errorf("%+v", c)
	}
	p.call(p.a.PRHide, "POST", "", map[string]any{"key": "pull_ups", "hidden": false})
	if p.card("pull_ups").Hidden {
		t.Error("still hidden")
	}
}

func TestAPRRefusalNamesTheField(t *testing.T) {
	p := newPRPage(t)
	// The longest default, at its cutoff, must go in.
	p.log(map[string]any{"tracker": "triathlon_140.6", "date": "2026-04-12", "value": 17 * 3600})
	for field, body := range map[string]map[string]any{
		"tracker": {"tracker": "run_6k", "date": "2026-04-12", "value": 1},
		"date":    {"tracker": "run_5k", "date": "12/04/2026", "value": 1},
		"value":   {"tracker": "triathlon_70.3", "date": "2026-04-12", "parts": map[string]any{"swim": 2000}},
		"parts": {"tracker": "triathlon_70.3", "date": "2026-04-12", "value": 20000,
			"parts": map[string]any{"bike": 21000}},
		"notes": {"tracker": "run_5k", "date": "2026-04-12", "value": 1, "notes": strings.Repeat("x", 1001)},
	} {
		w := p.call(p.a.PRResultCreate, "POST", "", body)
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), `"`+field+":") {
			t.Errorf("%s: %d %s", field, w.Code, w.Body)
		}
	}
	for field, body := range map[string]map[string]any{
		"label": {"value_type": "time"},
		"unit":  {"label": "X", "value_type": "furlongs"},
		"parts": {"label": "X", "value_type": "time", "parts": []any{map[string]any{"name": "Run"}, map[string]any{"name": "run"}}},
		"link":  {"label": "X", "value_type": "time", "link": map[string]any{"kind": "custom_404"}},
	} {
		w := p.call(p.a.PRTrackerSave, "POST", "", body)
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), `"`+field+":") {
			t.Errorf("%s: %d %s", field, w.Code, w.Body)
		}
	}
}

func TestAnAthleteCannotTouchAnothersPRs(t *testing.T) {
	p := newPRPage(t)
	tr := p.track(map[string]any{"label": "Mine", "value_type": "time"})
	mine := p.log(map[string]any{"tracker": tr.Key, "date": daysAgo(1), "value": 60})
	other := prPage{t, p.a, 2}
	for what, w := range map[string]*httptest.ResponseRecorder{
		"delete result":  other.call(p.a.PRResultDelete, "DELETE", fmt.Sprint(mine.ID), nil),
		"edit tracker":   other.call(p.a.PRTrackerSave, "PUT", fmt.Sprint(tr.ID), map[string]any{"label": "Theirs", "value_type": "time"}),
		"delete tracker": other.call(p.a.PRTrackerDelete, "DELETE", fmt.Sprint(tr.ID), nil),
	} {
		if w.Code != http.StatusNotFound {
			t.Errorf("%s: %d", what, w.Code)
		}
	}
	if w := other.call(p.a.PRResultCreate, "POST", "", map[string]any{"tracker": tr.Key, "date": daysAgo(1), "value": 1}); w.Code != http.StatusBadRequest {
		t.Errorf("logged on another's PR: %d", w.Code)
	}
	if w := p.call(p.a.PRTrackerDelete, "DELETE", fmt.Sprint(tr.ID), nil); w.Code != http.StatusNoContent {
		t.Errorf("own delete: %d", w.Code)
	}
	if rs, _ := p.a.PRs.ListPRResults(1); len(rs) != 0 {
		t.Errorf("results outlived their PR: %+v", rs)
	}
}
