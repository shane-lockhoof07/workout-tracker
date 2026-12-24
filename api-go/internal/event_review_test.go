package internal_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"workout-tracker/internal"
)

type eventView struct {
	ID        int     `json:"id"`
	Name      string  `json:"name"`
	Review    *string `json:"review"`
	ReviewDue bool    `json:"review_due"`
	PRTracker string  `json:"pr_tracker"`
	Result    string  `json:"result"`
}

// newEventsPage is an athlete with only the given events.
func newEventsPage(t *testing.T, events ...internal.Event) (prPage, []int) {
	p := newPRPage(t)
	for _, e := range p.a.S.Events(p.uid) {
		p.a.S.DeleteEvent(p.uid, e.ID)
	}
	var ids []int
	for _, e := range events {
		ids = append(ids, p.a.S.SaveEvent(p.uid, e).ID)
	}
	return p, ids
}

func (p prPage) events() map[string]eventView {
	p.Helper()
	var all []eventView
	w := p.call(p.a.EventsForTest, "GET", "", nil)
	if err := json.Unmarshal(w.Body.Bytes(), &all); err != nil {
		p.Fatalf("events: %v %s", err, w.Body)
	}
	out := map[string]eventView{}
	for _, e := range all {
		out[e.Name] = e
	}
	return out
}

func (p prPage) review(id int, body any) int {
	return p.call(p.a.EventReview, "PUT", itoa(id), body).Code
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

func run(name, date string, metres float64) internal.Event {
	return internal.Event{Name: name, Kind: "run", Date: date,
		SubEvents: []internal.SubEvent{{Discipline: "run", DistanceM: metres}}}
}

func TestAnEventIsAskedAboutOnceItIsOverAndUntilAnswered(t *testing.T) {
	hunt := internal.Event{Name: "under way", Kind: "hunt", Date: daysAgo(3), EndDate: daysAgo(-2)}
	p, ids := newEventsPage(t, run("last week", daysAgo(7), 10000), run("skipped", daysAgo(7), 10000),
		run("today", daysAgo(0), 10000), run("long ago", daysAgo(60), 10000), hunt)
	for name, want := range map[string]bool{"last week": true, "skipped": true, "today": false,
		"long ago": false, "under way": false} {
		if got := p.events()[name].ReviewDue; got != want {
			t.Errorf("%s: due = %v, want %v", name, got, want)
		}
	}

	if c := p.review(ids[0], map[string]any{"review": "  Went out too fast. "}); c != http.StatusOK {
		t.Fatalf("review: %d", c)
	}
	if c := p.review(ids[1], map[string]any{"review": ""}); c != http.StatusOK {
		t.Fatalf("skip: %d", c)
	}
	got := p.events()
	if e := got["last week"]; e.ReviewDue || e.Review == nil || *e.Review != "Went out too fast." {
		t.Errorf("answered: %+v", e)
	}
	if got["skipped"].ReviewDue {
		t.Error("an event the athlete had nothing to say about is asked about again")
	}
	// An old one can still be added, and an answer changed.
	if c := p.review(ids[3], map[string]any{"review": "Hot."}); c != http.StatusOK {
		t.Errorf("adding later: %d", c)
	}
	if p.review(ids[0], map[string]any{"review": "Even splits."}); *p.events()["last week"].Review != "Even splits." {
		t.Error("the review was not changed")
	}
}

func TestEditingAnEventKeepsItsReview(t *testing.T) {
	e := run("race", daysAgo(7), 10000)
	p, ids := newEventsPage(t, e)
	p.review(ids[0], map[string]any{"review": "Good day."})
	e.ID, e.Location = ids[0], "Denver"
	if saved := p.a.S.SaveEvent(p.uid, e); saved.Review == nil || *saved.Review != "Good day." {
		t.Errorf("saved: %+v", saved)
	}
}

func TestABadReviewIsRefusedByName(t *testing.T) {
	p, ids := newEventsPage(t, run("race", daysAgo(7), 10000))
	if c := p.review(ids[0], map[string]any{}); c != http.StatusBadRequest {
		t.Errorf("no review: %d", c)
	}
	w := p.call(p.a.EventReview, "PUT", itoa(ids[0]), map[string]any{"review": strings.Repeat("é", 4001)})
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "review:") {
		t.Errorf("too long: %d %s", w.Code, w.Body)
	}
	if c := p.review(ids[0], map[string]any{"review": strings.Repeat("é", 4000)}); c != http.StatusOK {
		t.Errorf("as long as allowed: %d", c)
	}
	if c := p.review(999999, map[string]any{"review": "x"}); c != http.StatusNotFound {
		t.Errorf("no such event: %d", c)
	}
}

func TestARaceShowsThePRItCountsTowardAndItsResult(t *testing.T) {
	p, _ := newEventsPage(t,
		run("half", daysAgo(7), 21100), // the event form's half, not the PR's 21,097.5
		run("odd distance", daysAgo(7), 12345),
		internal.Event{Name: "tri", Kind: "triathlon_70.3", Date: daysAgo(14)},
		internal.Event{Name: "hunt", Kind: "hunt", Date: daysAgo(14)})
	p.log(map[string]any{"tracker": "run_half", "date": daysAgo(7), "value": 5400})
	p.log(map[string]any{"tracker": "triathlon_70.3", "date": daysAgo(400), "value": 20000})

	got := p.events()
	if e := got["half"]; e.PRTracker != "run_half" || e.Result != "1:30:00" {
		t.Errorf("half: %+v", e)
	}
	if e := got["tri"]; e.PRTracker != "triathlon_70.3" || e.Result != "" {
		t.Errorf("another day's result counted for this race: %+v", e)
	}
	for _, name := range []string{"odd distance", "hunt"} {
		if e := got[name]; e.PRTracker != "" || e.Result != "" {
			t.Errorf("%s: %+v", name, e)
		}
	}
}

func TestThePlannerReadsTheLatestReviewsWithTargetAndResult(t *testing.T) {
	p, ids := newEventsPage(t, run("race", daysAgo(7), 10000), run("unsaid", daysAgo(8), 10000),
		run("b", daysAgo(100), 10000), run("c", daysAgo(200), 10000), run("d", daysAgo(300), 10000),
		run("postponed", daysAgo(-30), 10000))
	if got := p.a.PastEventReviews(p.uid); got != nil {
		t.Errorf("nothing written yet: %v", got)
	}
	p.a.S.SaveTargets(p.uid, ids[0], []internal.Target{{EventID: ids[0], TargetTimeS: 2700, Version: 1, Active: true}})
	p.log(map[string]any{"tracker": "run_10k", "date": daysAgo(7), "value": 2820})
	p.review(ids[1], map[string]any{"review": ""})
	for _, i := range []int{0, 2, 3, 4, 5} {
		p.review(ids[i], map[string]any{"review": strings.Repeat("legs went ", 100)})
	}

	got := p.a.PastEventReviews(p.uid)
	var names []string
	for _, e := range got {
		names = append(names, e["name"].(string))
	}
	if s := strings.Join(names, " "); s != "race b c" {
		t.Fatalf("events: %q", s)
	}
	if got[0]["target_time"] != "45:00" || got[0]["result"] != "47:00" {
		t.Errorf("race: %v", got[0])
	}
	if n := len(got[0]["review"].(string)); n > 600 {
		t.Errorf("a long review went to the planner whole: %d bytes", n)
	}
}

func TestAWeekIsPlannedWithTheReviews(t *testing.T) {
	p, ids := newEventsPage(t, run("Autumn 10k", daysAgo(7), 10000))
	p.review(ids[0], map[string]any{"review": "Faded on the hills."})
	w := p.call(p.a.WeekForTest, "POST", "", map[string]any{"mode": "preview"})
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Faded on the hills.") {
		t.Errorf("the week's brief does not carry the review: %d", w.Code)
	}
}
