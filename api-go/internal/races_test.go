package internal_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"workout-tracker/demo"
	"workout-tracker/internal"
)

func TestThePRIsTheFastestRaceAtEachEvent(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	prs := internal.RacePRs([]internal.RaceResult{
		{ID: 1, Event: "run_5k", Date: "2025-12-21", TimeS: 1320},
		{ID: 2, Event: "run_5k", Date: "2026-05-01", TimeS: 1290, Name: "Spring 5K"},
		{ID: 3, Event: "run_5k", Date: "2026-09-01", TimeS: 1310},
		{ID: 4, Event: "triathlon_70.3", Date: "2026-06-01", TimeS: 20000},
		{ID: 5, Event: "other", Date: "2026-07-01", TimeS: 100, Name: "Stair climb"},
		// A tie stays with the race that set the time first.
		{ID: 7, Event: "run_mile", Date: "2026-03-01", TimeS: 330},
		{ID: 6, Event: "run_mile", Date: "2025-03-01", TimeS: 330},
	}, now)
	if len(prs) != 3 {
		t.Fatalf("%d PRs, want mile, 5K and 70.3: %+v", len(prs), prs)
	}
	if prs[0].ResultID != 6 {
		t.Errorf("mile PR: %+v", prs[0])
	}
	five := prs[1]
	if five.ResultID != 2 || five.Races != 3 || five.Name != "Spring 5K" || five.DistanceM != 5000 || five.AgeDays != 234 {
		t.Errorf("5K PR: %+v", five)
	}
	if prs[2].Event != "triathlon_70.3" || prs[2].Races != 1 {
		t.Errorf("70.3 PR: %+v", prs[2])
	}
}

func TestARaceResultNamesTheFieldThatIsWrong(t *testing.T) {
	// The longest catalog race, at its cutoff, must go in.
	iron := internal.RaceResult{Event: "triathlon_140.6", Date: "2026-04-12", TimeS: 17 * 3600}
	if err := iron.Validate(); err != nil {
		t.Errorf("a 17-hour Ironman was refused: %v", err)
	}
	for field, r := range map[string]internal.RaceResult{
		"event":  {Event: "run_6k", Date: "2026-04-12", TimeS: 1},
		"date":   {Event: "run_5k", Date: "12/04/2026", TimeS: 1},
		"time_s": {Event: "run_5k", Date: "2026-04-12"},
		"name":   {Event: "other", Date: "2026-04-12", TimeS: 1},
		"notes":  {Event: "run_5k", Date: "2026-04-12", TimeS: 1, Notes: strings.Repeat("x", 1001)},
	} {
		if err := r.Validate(); err == nil || !strings.HasPrefix(err.Error(), field+":") {
			t.Errorf("%s: got %v", field, err)
		}
	}
}

func TestLoggingAFasterRaceSaysItIsANewPR(t *testing.T) {
	a := &internal.API{S: demo.NewStore(time.Now(), nil), Races: internal.NewMemRaces()}
	call := func(h func(http.ResponseWriter, *http.Request), method, id string, uid int, body any) *httptest.ResponseRecorder {
		b, _ := json.Marshal(body)
		r := internal.WithUser(httptest.NewRequest(method, "/x", strings.NewReader(string(b))), uid)
		r.SetPathValue("id", id)
		w := httptest.NewRecorder()
		h(w, r)
		return w
	}
	var out struct {
		Result internal.RaceResult `json:"result"`
		PRNote string              `json:"pr_note"`
	}
	logRace := func(date string, secs int) internal.RaceResult {
		t.Helper()
		w := call(a.RaceCreate, "POST", "", 1, internal.RaceResult{Event: "run_5k", Date: date, TimeS: secs})
		out.PRNote = ""
		if w.Code != http.StatusCreated || json.Unmarshal(w.Body.Bytes(), &out) != nil {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		return out.Result
	}

	first := logRace("2025-05-04", 1330)
	if first.ID == 0 || !strings.Contains(out.PRNote, "First 5K") {
		t.Errorf("first: %+v %q", first, out.PRNote)
	}
	if logRace("2025-09-04", 1400); out.PRNote != "" {
		t.Errorf("a slower race said %q", out.PRNote)
	}
	if logRace("2026-05-04", 1288); out.PRNote != "New 5K PR: 0:42 faster than 22:10 (2025-05-04)" {
		t.Errorf("note %q", out.PRNote)
	}

	var page struct {
		Results []internal.RaceResult `json:"results"`
		PRs     []internal.RacePR     `json:"prs"`
	}
	json.Unmarshal(call(a.RaceList, "GET", "", 1, nil).Body.Bytes(), &page)
	if len(page.Results) != 3 || page.Results[0].Date != "2026-05-04" ||
		len(page.PRs) != 1 || page.PRs[0].TimeS != 1288 || page.PRs[0].Races != 3 {
		t.Fatalf("%+v", page)
	}

	// Another athlete's id is not theirs to delete.
	if w := call(a.RaceDelete, "DELETE", strconv.Itoa(first.ID), 2, nil); w.Code != http.StatusNotFound {
		t.Errorf("another athlete deleted it: %d", w.Code)
	}
	if w := call(a.RaceDelete, "DELETE", strconv.Itoa(first.ID), 1, nil); w.Code != http.StatusNoContent {
		t.Errorf("delete: %d", w.Code)
	}
	w := call(a.RaceCreate, "POST", "", 1, internal.RaceResult{Event: "run_5k", Date: "2026-05-04"})
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "time_s") {
		t.Errorf("a result with no time: %d %s", w.Code, w.Body)
	}
}
