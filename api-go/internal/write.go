package internal

import (
	"fmt"
	"log"
	"strings"
)

// The writing half of the split planner (structure.go is the other): a
// model fills in what each session is, inside a day, sport, length and
// intensity it cannot change.
//
// The prompt is a small fraction of the whole-week one, because the rules
// about hours, splits and spacing have already been applied. That is what
// makes it quick enough to wait for on modest hardware.

// WriteRequest is what the writer is given.
type WriteRequest struct {
	Goal        string           `json:"goal,omitempty"`
	Phase       string           `json:"phase,omitempty"`
	Focus       string           `json:"focus,omitempty"`
	Recovery    bool             `json:"recovery_week,omitempty"`
	Experience  string           `json:"experience,omitempty"`
	Units       string           `json:"units,omitempty"`
	Goals       []map[string]any `json:"goals,omitempty"`
	Performance map[string]any   `json:"performance,omitempty"`
	Notes       string           `json:"athlete_notes,omitempty"`
	Request     string           `json:"athlete_request,omitempty"`
	LastWeek    []string         `json:"last_week,omitempty"`
	References  []map[string]any `json:"reference_workouts,omitempty"`
	Sessions    []WriteSlot      `json:"sessions"`
}

// WriteSlot is one session to write.
type WriteSlot struct {
	N         int    `json:"n"`
	Day       string `json:"day"`
	Sport     string `json:"sport"`
	Minutes   int    `json:"minutes"`
	Intensity string `json:"intensity"`
	Purpose   string `json:"purpose"`
	// Where is the venue and what it is good for.
	Where string `json:"where,omitempty"`
	// Parts are the session's parts and the work in each. The writer says
	// how to do it.
	Parts []WritePart `json:"parts"`
}

// WrittenSession is one session as the writer returns it.
type WrittenSession struct {
	N     int    `json:"n"`
	Title string `json:"title"`
	// Parts is the text for each of the slot's parts, in order.
	Parts []string `json:"parts"`
	Why   string   `json:"why"`
}

// WriteResult is the writer's reply.
type WriteResult struct {
	Summary  string           `json:"summary"`
	Sessions []WrittenSession `json:"sessions"`
	Provider string           `json:"provider"`
	Model    string           `json:"model"`
	CostUSD  float64          `json:"cost_usd"`
}

var purposeText = map[string]string{
	purposeLong:    "the week's long session, steady endurance",
	purposeQuality: "the week's harder work in this sport",
	purposeEasy:    "easy volume: conversational throughout",
	purposeMain:    "the main lift, with a few accessories",
	purposeSupport: "general strength that leaves the legs fresh for the other sports",
}

// WriteSessions has the planner write up the sessions at idx, in place.
// Tests keep their protocol. A session the writer skipped, or did not write
// part for part, keeps its template. It returns the reply and how many
// sessions kept a template.
func (a *API) WriteSessions(b WeekBrief, sessions []PlannedSession, idx []int) (*WriteResult, int, error) {
	req := writeRequest(b, sessions, idx)
	if len(req.Sessions) == 0 {
		return &WriteResult{}, 0, nil
	}
	res, err := a.Planner.WriteWeek(req, b.Background)
	if err != nil {
		return nil, len(req.Sessions), err
	}
	got := map[int]WrittenSession{}
	for _, w := range res.Sessions {
		got[w.N] = w
	}
	missed := 0
	for _, sl := range req.Sessions {
		w, ok := got[sl.N]
		s := &sessions[sl.N-1]
		if !ok || !applyWritten(b, s, w) {
			missed++
		}
	}
	return res, missed, nil
}

// applyWritten adds a written session's words to what is already decided. A
// title or a cue with a number the session does not have is left out: the
// sets, paces and loads are Go's (sets.go). It reports whether the writer
// answered for every part.
func applyWritten(b WeekBrief, s *PlannedSession, w WrittenSession) bool {
	parts := sessionParts(b, *s)
	if len(w.Parts) != len(parts) || strings.TrimSpace(w.Title) == "" {
		log.Printf("written session %q has %d parts, not %d: keeping the template", w.Title, len(w.Parts), len(parts))
		return false
	}
	brick, before := isBrick(*s), *s
	cues := make([]string, len(parts))
	for i, text := range w.Parts {
		if text = strings.Join(strings.Fields(text), " "); onlyKnownNumbers(text, *s, parts) {
			cues[i] = text
		}
	}
	if title := strings.TrimSpace(w.Title); onlyKnownNumbers(title, *s, parts) &&
		(!brick || strings.Contains(strings.ToLower(title), "brick")) {
		s.Title = title
	}
	s.Description = partsText(parts, cues)
	if !brick && isBrick(*s) { // words that would make an ordinary ride read as a brick
		s.Title, s.Description = before.Title, partsText(parts, nil)
	}
	if why := strings.TrimSpace(w.Why); why != "" {
		s.Rationale = why
	}
	return true
}

func writeRequest(b WeekBrief, sessions []PlannedSession, idx []int) WriteRequest {
	r := WriteRequest{Phase: b.Phase, Focus: b.Focus, Recovery: b.Recovery, Experience: b.Experience,
		Units: b.Units, Goals: b.Goals, Request: b.AthleteRequest, References: b.ReferenceWorkouts}
	if b.Preferences != nil {
		r.Notes = b.Preferences.Notes
	}
	if l := leadObjective(b); l != nil {
		r.Goal = l.Name
		if l.WeeksOut != nil {
			r.Goal += fmt.Sprintf(", %d weeks away", *l.WeeksOut)
		}
		if r.Phase == "" {
			r.Phase = l.Phase
		}
	}
	days := map[string]string{}
	for _, d := range b.Availability {
		days[d.Date] = d.Weekday
	}
	longest := map[string]int{}
	for _, s := range sessions {
		longest[s.Sport] = max(longest[s.Sport], s.DurationMin)
	}
	sports := map[string]bool{}
	for _, i := range idx {
		s := sessions[i]
		if s.TestKind != "" {
			continue
		}
		sports[s.Sport] = true
		r.Sessions = append(r.Sessions, WriteSlot{N: i + 1, Day: days[s.Date], Sport: s.Sport,
			Minutes: s.DurationMin, Intensity: s.Intensity, Purpose: purposeText[sessionPurpose(s, false)],
			Where: whereText(b, s), Parts: sessionParts(b, s)})
	}
	// Only the numbers these sessions can use.
	r.Performance = map[string]any{}
	for sport := range sports {
		if v, ok := b.Performance[sport]; ok {
			r.Performance[sport] = v
		}
	}
	if v, ok := b.Performance["strength_1rm"]; ok && sports["strength"] {
		r.Performance["strength_1rm"] = v
	}
	// The athlete's own tests name their hills, loops and courses.
	if tests, ok := b.Performance["custom_tests"].([]map[string]any); ok {
		var mine []map[string]any
		for _, t := range tests {
			if d, _ := t["discipline"].(string); d == "" || sports[d] {
				mine = append(mine, t)
			}
		}
		if len(mine) > 0 {
			r.Performance["custom_tests"] = mine
		}
	}
	for _, s := range b.LastWeek {
		if sp, _ := s["sport"].(string); sports[sp] {
			r.LastWeek = append(r.LastWeek, fmt.Sprintf("%v, %v min, %v", s["title"], s["duration_min"], s["intensity"]))
		}
	}
	return r
}

// startingWeek is the week a request is read against: the proposal being
// refined, or a fresh layout. Reading and applying must start from the same
// one, because the changes name sessions by number.
func startingWeek(setup *weekPlanSetup, brief WeekBrief) []PlannedSession {
	if len(brief.PreviousProposal) > 0 {
		out := append([]PlannedSession(nil), brief.PreviousProposal...)
		SortSessions(out)
		return out
	}
	return StructureWeek(brief, setup.kept, setup.shifts)
}

// splitWeek writes a week the split way: the structure computed, the
// athlete's request made as changes to it, and the sessions written up. Each
// model step that fails leaves a usable week behind it.
func (a *API) splitWeek(setup *weekPlanSetup, brief WeekBrief) *WeekResult {
	sessions := startingWeek(setup, brief)
	refining := len(brief.PreviousProposal) > 0
	out := &WeekResult{Model: "structure", Summary: structureSummary(brief, sessions)}
	idx := make([]int, 0, len(sessions))
	if msg := readMessage(brief); msg != "" {
		// What the athlete has already been shown and agreed to is used as it
		// is; anything else is read now.
		adj := setup.adjust
		var err error
		if adj == nil && a.Planner != nil {
			if adj, err = a.Planner.ReadRequest(adjustRequest(brief, sessions, msg)); err == nil {
				out.CostUSD += adj.CostUSD
				for _, s := range adj.Describe(sessions) {
					out.Notes = append(out.Notes, "Understood: "+s+".")
				}
			}
		}
		if adj == nil {
			out.Notes = append(out.Notes, "Your request could not be read, so the week does not reflect it.")
			if err != nil {
				log.Printf("reading the request failed: %v", err)
				out.StubReason = err.Error()
			}
		} else {
			ch := ApplyAdjust(brief, sessions, *adj, setup.kept, setup.shifts)
			sessions = ch.Sessions
			out.Notes = append(out.Notes, ch.Notes...)
			if refining {
				idx = append(idx, ch.Rewrite...)
			}
		}
	}
	out.Sessions = sessions
	out.Summary = structureSummary(brief, sessions)
	if a.Planner == nil {
		out.Notes = append(out.Notes, "No AI is connected, so the workouts have their built-in text.")
		return out
	}
	if a.StructureOnly {
		return out
	}
	// Refining rewrites only what changed; what the athlete has read stays.
	if !refining {
		for i := range sessions {
			idx = append(idx, i)
		}
	}
	res, missed, err := a.WriteSessions(brief, sessions, idx)
	out.Templated = missed
	if err != nil {
		log.Printf("writing the sessions failed, keeping the templates: %v", err)
		out.StubReason = err.Error()
		out.Notes = append(out.Notes, "The AI could not be reached, so the workouts have their built-in text.")
		return out
	}
	out.Model, out.Provider = res.Model, res.Provider
	out.CostUSD += res.CostUSD
	if s := strings.TrimSpace(res.Summary); s != "" && !refining {
		out.Summary = s
	}
	return out
}

// whereText names the session's venue and what it is good for.
func whereText(b WeekBrief, s PlannedSession) string {
	id := s.Venue
	if id == "" {
		id = sessionVenue(b, s)
	}
	v, ok := VenueByID(id)
	if !ok {
		return ""
	}
	if v.Note == "" {
		return v.Label
	}
	return v.Label + ". " + v.Note
}

// sessionVenue is where a session is best done. Climbs need a hill.
func sessionVenue(b WeekBrief, s PlannedSession) string {
	if s.Sport == "run" && hilly(b) && isQuality(s) && s.TestKind == "" {
		return "trail"
	}
	if isBrick(s) {
		return "road" // a trainer is no place to run from
	}
	return DefaultVenue(s.Sport, s.Intensity, s.DurationMin, s.Key)
}

func structureSummary(b WeekBrief, sessions []PlannedSession) string {
	s := fmt.Sprintf("%d sessions, %.1f hours", len(sessions), sessionHours(sessions))
	if l := leadObjective(b); l != nil {
		s += ", led by " + l.Name
	}
	return s + "."
}
