package internal

import (
	"fmt"
	"math"
	"time"
)

// Grading a change to a week: did the week change as asked, and only there?

// AdjustExpect is what a message should do to the week.
type AdjustExpect struct {
	Free      []string            `json:"free,omitempty"`   // dates left empty
	Absent    []string            `json:"absent,omitempty"` // sports gone
	Less      []string            `json:"less,omitempty"`   // fewer minutes
	More      []string            `json:"more,omitempty"`   // more minutes
	NoHard    bool                `json:"no_hard,omitempty"`
	Hours     []float64           `json:"hours,omitempty"`     // low and high, as a share of before
	DayMax    map[string]int      `json:"day_max,omitempty"`   // date to minutes
	On        map[string][]string `json:"on,omitempty"`        // date to sports that must be there
	Unchanged bool                `json:"unchanged,omitempty"` // nothing may move
}

// AdjustEval is one graded change.
type AdjustEval struct {
	ReadSeconds  float64          `json:"read_seconds"`
	TotalSeconds float64          `json:"total_seconds"`
	Missed       []string         `json:"missed,omitempty"`
	Notes        []string         `json:"notes,omitempty"`
	Adjust       *WeekAdjust      `json:"adjust,omitempty"`
	Before       []PlannedSession `json:"before"`
	After        []PlannedSession `json:"after"`
	Templated    int              `json:"templated,omitempty"`
}

// EvalAdjust lays out the athlete's week, applies a message to it and
// grades the result. full uses the app's whole-week chat instead.
func (a *API) EvalAdjust(uid int, weekStart, msg string, want AdjustExpect, full bool) (*AdjustEval, error) {
	setup, err := a.prepareWeekPlan(uid, weekStart)
	if err != nil {
		return nil, err
	}
	before := StructureWeek(setup.brief, setup.kept, setup.shifts)
	a.finishProposal(uid, setup, before)
	out := &AdjustEval{Before: append([]PlannedSession(nil), before...)}
	secs := func(t time.Time) float64 { return math.Round(time.Since(t).Seconds()*10) / 10 }
	started := time.Now()
	if full {
		for i := range before {
			before[i].ID = i + 1
		}
		r, err := a.Planner.Chat(msg, nil, before, map[string]any{})
		if err != nil {
			return nil, err
		}
		out.ReadSeconds = secs(started)
		out.After = r.Sessions
	} else {
		adj, err := a.Planner.ReadRequest(adjustRequest(setup.brief, before, msg))
		if err != nil {
			return nil, err
		}
		ch := ApplyAdjust(setup.brief, before, *adj, setup.kept, setup.shifts)
		out.ReadSeconds = secs(started)
		out.Adjust, out.Notes, out.After = adj, ch.Notes, ch.Sessions
		b := setup.brief
		b.AthleteRequest = msg
		if len(ch.Rewrite) > 0 {
			if _, missed, err := a.WriteSessions(b, out.After, ch.Rewrite); err == nil {
				out.Templated = missed
			} else {
				out.Templated = len(ch.Rewrite)
			}
		}
	}
	out.TotalSeconds = secs(started)
	out.Missed = gradeAdjust(out.Before, out.After, want)
	return out, nil
}

func gradeAdjust(before, after []PlannedSession, want AdjustExpect) []string {
	var miss []string
	fail := func(f string, args ...any) { miss = append(miss, fmt.Sprintf(f, args...)) }
	sum := func(ss []PlannedSession) (map[string]int, map[string]int, int) {
		sport, day, all := map[string]int{}, map[string]int{}, 0
		for _, s := range ss {
			sport[s.Sport] += s.DurationMin
			day[s.Date] += s.DurationMin
			all += s.DurationMin
		}
		return sport, day, all
	}
	bs, _, bt := sum(before)
	as, ad, at := sum(after)
	if len(after) == 0 {
		return []string{"the week is empty"}
	}
	for _, d := range want.Free {
		if ad[d] > 0 {
			fail("%s not free", d)
		}
	}
	for _, s := range want.Absent {
		if as[s] > 0 {
			fail("still has %s", s)
		}
	}
	for _, s := range want.Less {
		if as[s] >= bs[s] {
			fail("no less %s (%d→%d min)", s, bs[s], as[s])
		}
	}
	for _, s := range want.More {
		if as[s] <= bs[s] {
			fail("no more %s (%d→%d min)", s, bs[s], as[s])
		}
	}
	if want.NoHard {
		for _, s := range after {
			if isQuality(s) {
				fail("still hard: %s", s.Title)
			}
		}
	}
	lo, hi := 0.75, 1.25 // a change nobody asked to make the week bigger or smaller
	if len(want.Hours) == 2 {
		lo, hi = want.Hours[0], want.Hours[1]
	}
	if r := float64(at) / float64(bt); r < lo || r > hi {
		fail("hours at %.0f%% of before", r*100)
	}
	for d, m := range want.DayMax {
		if ad[d] > m {
			fail("%d min on %s, at most %d", ad[d], d, m)
		}
	}
	for d, sports := range want.On {
		for _, sp := range sports {
			found := false
			for _, s := range after {
				found = found || s.Date == d && s.Sport == sp
			}
			if !found {
				fail("no %s on %s", sp, d)
			}
		}
	}
	if want.Unchanged {
		key := func(s PlannedSession) string { return fmt.Sprint(s.Date, s.Sport, s.DurationMin, s.Intensity) }
		had := map[string]int{}
		for _, s := range before {
			had[key(s)]++
		}
		for _, s := range after {
			had[key(s)]--
		}
		for _, n := range had {
			if n != 0 {
				fail("the week changed")
				break
			}
		}
	}
	return miss
}
