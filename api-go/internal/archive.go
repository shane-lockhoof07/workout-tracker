package internal

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"sort"
	"strings"
)

// Archiving.
//
// Some recorded data is real but should not shape the plan: a GPS glitch, a
// duplicate upload, a walk the watch logged as a run, a test done while ill,
// a planned session that no longer applies, a test the athlete has stopped
// using. Deleting loses the record — and a deleted activity comes straight
// back on the next Garmin sync — so these are flagged instead.
//
// The rule is simple and applies everywhere: anything that reasons about the
// athlete reads through the live* helpers below, which drop archived items.
// Only three kinds of code see archived items — the store's
// read-modify-write paths (which must carry them through, or saving would
// delete them), the lists the UI shows (which mark them), and the archive
// endpoint itself.

// liveActivities drops archived activities.
func liveActivities(xs []Activity) []Activity {
	out := make([]Activity, 0, len(xs))
	for _, x := range xs {
		if !x.Archived {
			out = append(out, x)
		}
	}
	return out
}

// liveSessions drops archived planned sessions.
func liveSessions(xs []PlannedSession) []PlannedSession {
	out := make([]PlannedSession, 0, len(xs))
	for _, x := range xs {
		if !x.Archived {
			out = append(out, x)
		}
	}
	return out
}

// liveTests drops archived results, and every result of an archived test.
func liveTests(xs []TestResult, archivedKinds []string) []TestResult {
	gone := map[TestKind]bool{}
	for _, k := range archivedKinds {
		gone[TestKind(k)] = true
	}
	out := make([]TestResult, 0, len(xs))
	for _, x := range xs {
		if !x.Archived && !gone[x.Kind] {
			out = append(out, x)
		}
	}
	return out
}

func (a *API) activitiesLive(uid int) []Activity { return liveActivities(a.S.Activities(uid)) }
func (a *API) sessionsLive(uid int) []PlannedSession {
	return liveSessions(a.S.Sessions(uid))
}
func (a *API) testsLive(uid int) []TestResult {
	return liveTests(a.allTests(uid), a.S.ArchivedTests(uid))
}

// refGroups lists, for each reference value, the test kinds that set it.
// Archiving or deleting one of these results recomputes the value from what
// remains — otherwise planning keeps prescribing from an FTP the athlete has
// just said not to trust.
var refGroups = [][]TestKind{
	{TestFTP20},
	{TestCSS},
	{TestRunThresh, TestRunTT},
	{TestBodyComp},
}

// recomputeRefs rebuilds the reference values that come from tests in the
// given kind's group, from the latest live, applied result in that group.
//
// Only the affected group is touched. Body weight also arrives from the
// scale, so when no live body-composition test remains it is left as it is
// rather than zeroed; the test-only values (FTP, CSS, run reference) are
// cleared, because no value is better than one the athlete has disowned.
func (a *API) recomputeRefs(uid int, kind TestKind) {
	var group []TestKind
	for _, g := range refGroups {
		for _, k := range g {
			if k == kind {
				group = g
			}
		}
	}
	if group == nil {
		return
	}
	in := map[TestKind]bool{}
	for _, k := range group {
		in[k] = true
	}
	// Without all of them the wrong result would set the value, or none would.
	tests, err := a.readTestsLive(uid)
	if err != nil {
		notRead(uid, err) // logged; the value in use stays
		return
	}
	refs, err := a.S.ReadRefs(uid)
	if err != nil {
		notRead(uid, err)
		return
	}
	var cands []TestResult
	for _, t := range tests {
		if in[t.Kind] && t.Applied {
			cands = append(cands, t)
		}
	}
	sort.SliceStable(cands, func(i, j int) bool { return cands[i].Date < cands[j].Date })

	switch group[0] {
	case TestFTP20:
		refs.FTPWatts = 0
	case TestCSS:
		refs.SwimCSSPer100S = 0
	case TestRunThresh:
		refs.RunRefDistanceM, refs.RunRefTimeS = 0, 0
	case TestBodyComp:
		if len(cands) == 0 {
			return
		}
	}
	if n := len(cands); n > 0 {
		refs, _ = ApplyTestToRefs(refs, cands[n-1])
	}
	a.S.SetRefs(uid, refs)
}

// archive serves POST /api/archive:
//
//	{"type": "activity"|"session"|"test_result", "id": 123, "archived": true}
//	{"type": "test", "kind": "ftp_20"|"custom_42", "archived": true}
func (a *API) archive(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]string{"error": "POST only"})
		return
	}
	uid := userID(r)
	var body struct {
		Type     string `json:"type"`
		ID       int    `json:"id"`
		Kind     string `json:"kind"`
		Archived bool   `json:"archived"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, 400, map[string]string{"error": "bad request"})
		return
	}

	notFound := func() { writeJSON(w, 404, map[string]string{"error": "not found"}) }
	switch body.Type {
	case "activity":
		acts, sessions, err := a.readTraining(uid)
		if err != nil {
			readFailed(w, uid, err)
			return
		}
		for _, x := range acts {
			if x.ID != body.ID {
				continue
			}
			x.Archived = body.Archived
			if body.Archived && x.PlannedSessionID != nil {
				// An archived activity no longer stands for its planned
				// session: unlink it, so the session reads as what it now
				// is — missed, or open to another match.
				for i := range sessions {
					if sessions[i].ID == *x.PlannedSessionID {
						sessions[i].LinkedActivity = nil
						sessions[i].LinkNote = ""
						restoreSessionDate(&sessions[i])
						if isDoneStatus(sessions[i].Status) {
							sessions[i].Status = "planned"
						}
					}
				}
				a.S.SetSessions(uid, sessions)
				x.PlannedSessionID = nil
				x.LinkSource, x.LinkConfidence = "none", 0
			}
			a.S.UpdateActivity(uid, x)
			writeJSON(w, 200, x)
			return
		}
		notFound()

	case "session":
		acts, sessions, err := a.readTraining(uid)
		if err != nil {
			readFailed(w, uid, err)
			return
		}
		for i := range sessions {
			if sessions[i].ID != body.ID {
				continue
			}
			sessions[i].Archived = body.Archived
			if body.Archived && sessions[i].LinkedActivity != nil {
				// Free the activity it was matched to, so the training still
				// counts — as unplanned work, or against another session.
				for j := range acts {
					if acts[j].ID == *sessions[i].LinkedActivity {
						acts[j].PlannedSessionID = nil
						acts[j].LinkSource, acts[j].LinkConfidence = "none", 0
						a.S.UpdateActivity(uid, acts[j])
					}
				}
				sessions[i].LinkedActivity = nil
				sessions[i].LinkNote = ""
			}
			a.S.SetSessions(uid, sessions)
			writeJSON(w, 200, sessions[i])
			return
		}
		notFound()

	case "test_result":
		tests, err := a.S.ReadTests(uid)
		if err != nil {
			readFailed(w, uid, err)
			return
		}
		for _, t := range tests {
			if t.ID != body.ID {
				continue
			}
			t.Archived = body.Archived
			saved := a.S.SaveTest(uid, t)
			a.recomputeRefs(uid, t.Kind)
			writeJSON(w, 200, saved)
			return
		}
		notFound()

	case "test":
		kind := TestKind(body.Kind)
		if _, ok := ProtocolFor(kind); !ok {
			found := false
			for _, c := range a.S.CustomProtocols(uid) {
				if c.Kind == kind {
					found = true
				}
			}
			if !found {
				notFound()
				return
			}
		}
		set := map[string]bool{}
		for _, k := range a.S.ArchivedTests(uid) {
			set[k] = true
		}
		if body.Archived {
			set[body.Kind] = true
			// An archived test cannot also be pinned to the dashboard.
			var pins []string
			for _, p := range a.S.PinnedTests(uid) {
				if p != body.Kind {
					pins = append(pins, p)
				}
			}
			a.S.SetPinnedTests(uid, pins)
		} else {
			delete(set, body.Kind)
		}
		kinds := make([]string, 0, len(set))
		for k := range set {
			kinds = append(kinds, k)
		}
		sort.Strings(kinds)
		a.S.SetArchivedTests(uid, kinds)
		a.recomputeRefs(uid, kind)
		writeJSON(w, 200, map[string]any{"kind": body.Kind, "archived": body.Archived})

	default:
		writeJSON(w, 400, map[string]string{"error": "type must be activity, session, test_result or test"})
	}
}

// migrateCustomResults keeps a custom test's history meaningful when the test
// is edited.
//
// Results are stored in the test's unit, so a unit change converts them —
// 3.1 mi becomes 4.99 km rather than 3.1 km. A change of value type cannot be
// converted (a time is not a distance), so it is refused once results exist:
// the athlete makes a new test instead, and the old history stays true.
func (a *API) migrateCustomResults(uid, id int, next CustomProtocol) error {
	customs, err := a.S.ReadCustomProtocols(uid)
	if err != nil {
		return notRead(uid, err)
	}
	tests, err := a.S.ReadTests(uid)
	if err != nil {
		return notRead(uid, err)
	}
	var prev *CustomProtocol
	for _, c := range customs {
		if c.ID == id {
			c.Normalize() // as customs() does
			cp := c
			prev = &cp
		}
	}
	if prev == nil {
		return nil
	}
	kind := CustomKind(id)
	var results []TestResult
	for _, t := range tests {
		if t.Kind == kind {
			results = append(results, t)
		}
	}
	if len(results) == 0 {
		return nil
	}
	if prev.ValueType != next.ValueType {
		return fmt.Errorf("this test has %d result(s) recorded as %s; its type cannot change. "+
			"Create a new test for %s instead", len(results),
			strings.ReplaceAll(prev.ValueType, "_", " "), strings.ReplaceAll(next.ValueType, "_", " "))
	}
	if prev.Unit == next.Unit {
		return nil
	}
	for _, t := range results {
		v, ok := t.Derived["value"]
		if !ok {
			continue
		}
		conv, ok := ConvertCustomValue(next.ValueType, prev.Unit, next.Unit, v)
		if !ok {
			// A free-text number's unit is only a label; nothing to convert.
			continue
		}
		conv = math.Round(conv*1000) / 1000
		derived := map[string]float64{}
		for k, x := range t.Derived {
			derived[k] = x
		}
		derived["value"] = conv
		t.Derived = derived
		if t.Inputs != nil {
			inputs := map[string]float64{}
			for k, x := range t.Inputs {
				inputs[k] = x
			}
			if _, ok := inputs["value"]; ok {
				inputs["value"] = conv
			}
			t.Inputs = inputs
		}
		t.Display = map[string]string{"value": CustomDisplay(next, conv)}
		a.S.SaveTest(uid, t)
	}
	return nil
}
