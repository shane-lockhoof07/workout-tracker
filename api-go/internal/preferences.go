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
	Notes string `json:"notes,omitempty"`
	// SportWeights is the kind of training they want when nothing is
	// scheduled, and what fills the time around what is: 0 none, 1 a
	// little, 2 some, 3 a lot. It becomes the general-focus objective in
	// the goal timeline (timeline.go).
	SportWeights map[string]int `json:"sport_weights,omitempty"`
	// StrengthStyle is what lifting is for: StrengthMuscle, StrengthMax, or
	// "" for strength that supports everything else. It sets the reps and
	// loads (sets.go).
	StrengthStyle string `json:"strength_style,omitempty"`
	// FocusChoices are the athlete's answers when two A objectives competed
	// for the same weeks, kept so each conflict is asked about once.
	FocusChoices []FocusChoice `json:"focus_choices,omitempty"`
	// ManualWeeks turns off the nightly job that writes next week
	// (upkeep.go): the athlete generates each week themselves.
	ManualWeeks bool `json:"manual_weeks,omitempty"`
	// TrainingTimes is when they usually train. Set on the Shifts page
	// (training_times.go), not with the rest of these.
	TrainingTimes *TrainingTimes `json:"training_times,omitempty"`
	UpdatedAt     string         `json:"updated_at,omitempty"`
}

const (
	StrengthMuscle = "muscle"
	StrengthMax    = "max"
)

// maxPreferenceNotes bounds the free text: it goes into every brief.
const maxPreferenceNotes = 1000

var preferenceDisciplines = map[string]bool{
	"swim": true, "bike": true, "run": true, "strength": true, "ruck": true, "hike": true,
}

// Empty reports whether there is nothing to tell the planner.
func (p PlanPreferences) Empty() bool {
	return len(p.SessionsPerWeek) == 0 && strings.TrimSpace(p.Notes) == "" &&
		len(p.SportWeights) == 0 && p.StrengthStyle == "" && len(p.FocusChoices) == 0 && p.TrainingTimes == nil
}

// maxFocusChoices bounds the stored conflict answers. Old ones are about
// objectives that have passed; the newest are kept.
const maxFocusChoices = 20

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

	weights := map[string]int{}
	for d, w := range p.SportWeights {
		d = strings.ToLower(strings.TrimSpace(d))
		if !preferenceDisciplines[d] {
			return fmt.Errorf("%q is not a discipline the planner writes", d)
		}
		if w < 0 || w > 3 {
			return fmt.Errorf("%s: the amount must be between 0 (none) and 3 (a lot)", d)
		}
		if w > 0 {
			weights[d] = w
		}
	}
	p.SportWeights = weights
	if len(weights) == 0 {
		p.SportWeights = nil
	}

	switch p.StrengthStyle {
	case "", StrengthMuscle, StrengthMax:
	default:
		return fmt.Errorf("strength_style: %q is not one of muscle or max", p.StrengthStyle)
	}

	var choices []FocusChoice
	for _, c := range p.FocusChoices {
		if len(c.Between) != 2 || c.Between[0] == c.Between[1] {
			return fmt.Errorf("a focus choice must be between two objectives")
		}
		if c.Choice != FocusBalance && c.Choice != c.Between[0] && c.Choice != c.Between[1] {
			return fmt.Errorf("a focus choice must pick one of its two objectives, or balance")
		}
		c.Between = append([]string(nil), c.Between...)
		sort.Strings(c.Between)
		// The newest answer about a pair replaces an older one.
		kept := choices[:0]
		for _, o := range choices {
			if conflictKey(o.Between) != conflictKey(c.Between) {
				kept = append(kept, o)
			}
		}
		choices = append(kept, c)
	}
	if len(choices) > maxFocusChoices {
		choices = choices[len(choices)-maxFocusChoices:]
	}
	p.FocusChoices = choices
	return nil
}

// rememberFocusChoice stores an answer to a focus conflict.
func (a *API) rememberFocusChoice(uid int, c FocusChoice) error {
	p, err := a.S.ReadPreferences(uid)
	if err != nil {
		return notRead(uid, err)
	}
	p.FocusChoices = append(p.FocusChoices, c)
	if err := p.Normalize(); err != nil {
		return err
	}
	p.UpdatedAt = a.S.Now().Format(time.RFC3339)
	a.S.SavePreferences(uid, p)
	return nil
}

// saveOnboardingFocus keeps the focus chosen at setup, so the weeks after the
// first follow it. It fills in only what the athlete has not set themselves:
// setup can be run again, and must not undo their form.
func (a *API) saveOnboardingFocus(uid int, chosen *PlanPreferences) error {
	if chosen == nil {
		return nil
	}
	p, err := a.S.ReadPreferences(uid)
	if err != nil {
		return notRead(uid, err)
	}
	if len(p.SportWeights) > 0 || p.StrengthStyle != "" {
		return nil
	}
	p.SportWeights, p.StrengthStyle = chosen.SportWeights, chosen.StrengthStyle
	if err := p.Normalize(); err != nil {
		return err
	}
	p.UpdatedAt = a.S.Now().Format(time.RFC3339)
	a.S.SavePreferences(uid, p)
	return nil
}

// preferencesFor returns the athlete's preferences for a brief, or nil when
// there are none — an empty section is noise every model reads.
func (a *API) preferencesFor(uid int) *PlanPreferences {
	p := a.S.Preferences(uid)
	// Focus choices reach the planner through the goal timeline, already
	// applied; as raw keys they are noise.
	p.FocusChoices = nil
	p.ManualWeeks = false // for the scheduler, not for a planner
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
		// The form saves the whole of what it was given.
		p, err := a.S.ReadPreferences(uid)
		if err != nil {
			readFailed(w, uid, err)
			return
		}
		writeJSON(w, 200, p)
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
		// This form does not show the training times, so it cannot change them.
		was, err := a.S.ReadPreferences(uid)
		if err != nil {
			readFailed(w, uid, err)
			return
		}
		p.TrainingTimes = was.TrainingTimes
		p.UpdatedAt = a.S.Now().Format(time.RFC3339)
		a.S.SavePreferences(uid, p)
		writeJSON(w, 200, p)
	default:
		writeJSON(w, 405, map[string]string{"error": "GET or PUT"})
	}
}
