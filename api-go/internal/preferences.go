package internal

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"
)

// Standing planning preferences.
//
// "Only one swim a week — I'm very comfortable swimming" is not a request
// about one week. Typed into the week dialog it shaped that week and was
// forgotten: the next week came back with three swims, and the weekly
// assessment kept recommending two. A preference the athlete has to repeat
// every Sunday is not a preference the app has.
//
// So they are stored per athlete and sent with every brief that shapes the
// plan — the week, the block design, the weekly revision and the
// assessment — as standing instructions. Frequency bounds are checked
// mechanically as well, so a week that ignores them says so.

// FrequencyPref bounds how many sessions of one discipline a week holds.
// Zero means no bound on that side.
type FrequencyPref struct {
	Min int `json:"min,omitempty"`
	Max int `json:"max,omitempty"`
}

// PlanPreferences are an athlete's standing instructions to the planner.
type PlanPreferences struct {
	// SessionsPerWeek bounds sessions per discipline: {"swim": {"max": 1}}.
	SessionsPerWeek map[string]FrequencyPref `json:"sessions_per_week,omitempty"`
	// Notes are anything else, in the athlete's words — "very comfortable
	// swimming", "no runs on consecutive days", "long ride Saturdays".
	Notes     string `json:"notes,omitempty"`
	UpdatedAt string `json:"updated_at,omitempty"`
}

// maxPreferenceNotes bounds the free text: it goes into every brief.
const maxPreferenceNotes = 1000

var preferenceDisciplines = map[string]bool{
	"swim": true, "bike": true, "run": true, "strength": true, "ruck": true, "hike": true,
}

// Empty reports whether there is nothing to tell the planner.
func (p PlanPreferences) Empty() bool {
	return len(p.SessionsPerWeek) == 0 && strings.TrimSpace(p.Notes) == ""
}

// Normalize checks and tidies preferences before they are saved.
func (p *PlanPreferences) Normalize() error {
	p.Notes = strings.TrimSpace(p.Notes)
	if len(p.Notes) > maxPreferenceNotes {
		return fmt.Errorf("keep notes under %d characters — they go into every plan request", maxPreferenceNotes)
	}
	clean := map[string]FrequencyPref{}
	for d, f := range p.SessionsPerWeek {
		d = strings.ToLower(strings.TrimSpace(d))
		if !preferenceDisciplines[d] {
			return fmt.Errorf("%q is not a discipline the planner writes", d)
		}
		if f.Min < 0 || f.Max < 0 || f.Min > 14 || f.Max > 14 {
			return fmt.Errorf("%s: sessions per week must be between 0 and 14", d)
		}
		if f.Max > 0 && f.Min > f.Max {
			return fmt.Errorf("%s: at least %d but at most %d is not possible", d, f.Min, f.Max)
		}
		if f.Min == 0 && f.Max == 0 {
			continue // no bound either way
		}
		clean[d] = f
	}
	p.SessionsPerWeek = clean
	if len(clean) == 0 {
		p.SessionsPerWeek = nil
	}
	return nil
}

// preferencesFor returns the athlete's preferences for a brief, or nil when
// there are none — an empty section is noise every model reads.
func (a *API) preferencesFor(uid int) *PlanPreferences {
	p := a.S.Preferences(uid)
	if p.Empty() {
		return nil
	}
	return &p
}

// PreferenceWarnings checks a week against the athlete's frequency bounds.
//
// `week` is every live session in the week the proposal lands in — what is
// already done plus what is proposed — since "one swim a week" counts the
// one done on Monday. Advisory, like every other week rule: shown, never
// silently enforced, because the athlete may have asked for the exception.
func PreferenceWarnings(week []PlannedSession, p *PlanPreferences) []Warning {
	if p == nil || len(p.SessionsPerWeek) == 0 {
		return nil
	}
	count := map[string]int{}
	for _, s := range week {
		if s.Status != "missed" && !s.Archived {
			count[s.Sport]++
		}
	}
	discs := make([]string, 0, len(p.SessionsPerWeek))
	for d := range p.SessionsPerWeek {
		discs = append(discs, d)
	}
	sort.Strings(discs)
	var out []Warning
	for _, d := range discs {
		f := p.SessionsPerWeek[d]
		n := count[d]
		switch {
		case f.Max > 0 && n > f.Max:
			out = append(out, Warning{Rule: "preference_frequency", Severity: "strong",
				Message: fmt.Sprintf("%d %s sessions this week; your preference is at most %d.", n, d, f.Max)})
		case f.Min > 0 && n < f.Min:
			out = append(out, Warning{Rule: "preference_frequency", Severity: "moderate",
				Message: fmt.Sprintf("%d %s session(s) this week; your preference is at least %d.", n, d, f.Min)})
		}
	}
	return out
}

// weekSessionsWith is the live sessions in a week, with a proposal in place
// of the sessions it would replace — what the week holds if it is saved.
func weekSessionsWith(kept []PlannedSession, proposal []PlannedSession) []PlannedSession {
	out := append([]PlannedSession(nil), kept...)
	return append(out, proposal...)
}

// preferences serves GET and PUT /api/preferences.
func (a *API) preferences(w http.ResponseWriter, r *http.Request) {
	uid := userID(r)
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, 200, a.S.Preferences(uid))
	case http.MethodPut, http.MethodPost:
		var p PlanPreferences
		if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
			writeJSON(w, 400, map[string]string{"error": "bad preferences"})
			return
		}
		if err := p.Normalize(); err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		p.UpdatedAt = a.S.Now().Format(time.RFC3339)
		a.S.SavePreferences(uid, p)
		writeJSON(w, 200, p)
	default:
		writeJSON(w, 405, map[string]string{"error": "GET or PUT"})
	}
}
