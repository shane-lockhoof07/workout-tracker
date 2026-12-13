package internal

// The workout library: sessions written by a coach (the admin), kept as
// models for the planner.
//
// The planner writes every session itself, and the difference between a good
// model and a small local one shows most in the writing: "45 min tempo" from
// one, a warm-up, a main set with targets and a cool-down from the other. A
// handful of well-written examples matching the week in hand closes much of
// that gap — and lets the household's own way of training (the hill loop
// they actually use, the strength circuit that works for them) reach the
// plan without being re-explained every week.
//
// Selection is deterministic and lives here, not in the model: which
// examples are relevant is decided from the same facts the brief carries
// (sports in play, the block's phase, the athlete's goals), so it is
// testable and cheap. No embeddings — a library of tens or hundreds of
// sessions is matched better by sport, phase and tags than by vector
// similarity.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// LibraryWorkout is one reference session.
type LibraryWorkout struct {
	ID          int     `json:"id"`
	Sport       string  `json:"sport"`
	Title       string  `json:"title"`
	Description string  `json:"description"`
	Intensity   string  `json:"intensity"`
	DurationMin int     `json:"duration_min,omitempty"`
	DistanceM   float64 `json:"distance_m,omitempty"`
	// Phases the session suits: base, build, peak, taper, recovery,
	// maintenance. Empty means any.
	Phases []string `json:"phases,omitempty"`
	// Tags are free-form and lower-case: "intervals", "long", "hills",
	// "brick", "hunt prep". "brick" is only offered to multi-sport athletes;
	// the rest are matched against the athlete's goals.
	Tags []string `json:"tags,omitempty"`
	// Notes is the coach's word on when to use it — shown to the model.
	Notes string `json:"notes,omitempty"`
	// Blocks are a strength workout's sets, which the workout screen counts
	// off. Weights are shares of each athlete's own max, never pounds: the
	// library is for everyone in the household.
	Blocks []StrengthBlock `json:"blocks,omitempty"`
	// Active entries are offered to the planner; inactive ones are kept but
	// not used.
	Active    bool   `json:"active"`
	UpdatedAt string `json:"updated_at,omitempty"`
}

// LibraryStore keeps the library. Postgres in production (db.Library), in
// memory for the demo and tests.
type LibraryStore interface {
	ListWorkouts(ctx context.Context) ([]LibraryWorkout, error)
	SaveWorkout(ctx context.Context, w LibraryWorkout) (LibraryWorkout, error)
	DeleteWorkout(ctx context.Context, id int) (bool, error)
}

var (
	librarySports = map[string]bool{
		"run": true, "bike": true, "swim": true, "ruck": true,
		"strength": true, "hike": true, "other": true,
	}
	libraryIntensities = map[string]bool{"easy": true, "moderate": true, "hard": true, "max": true}
	libraryPhases      = map[string]bool{
		"base": true, "build": true, "peak": true, "taper": true,
		"recovery": true, "maintenance": true,
	}
)

const (
	maxLibraryTitle       = 120
	maxLibraryDescription = 3000
	maxLibraryNotes       = 500
	maxLibraryTags        = 12
	// What the planner is shown, per week. Enough to set a standard; more
	// is prompt the model reads before it can start writing.
	referenceWorkoutsPerWeek  = 4
	referenceWorkoutsPerSport = 2
	// A long description is trimmed in the brief rather than refused at
	// entry: the admin may want the detail on record.
	referenceDescriptionChars = 1200
)

// normaliseWorkout validates and tidies an entry from the admin page.
func normaliseWorkout(w LibraryWorkout) (LibraryWorkout, error) {
	w.Sport = strings.ToLower(strings.TrimSpace(w.Sport))
	w.Title = strings.TrimSpace(w.Title)
	w.Description = strings.TrimSpace(w.Description)
	w.Intensity = strings.ToLower(strings.TrimSpace(w.Intensity))
	w.Notes = strings.TrimSpace(w.Notes)
	switch {
	case !librarySports[w.Sport]:
		return w, fmt.Errorf("sport must be one of run, bike, swim, ruck, strength, hike, other")
	case w.Title == "":
		return w, errors.New("a title is required")
	case len(w.Title) > maxLibraryTitle:
		return w, fmt.Errorf("the title is longer than %d characters", maxLibraryTitle)
	case w.Description == "" && (w.Sport != "strength" || len(w.Blocks) == 0):
		return w, errors.New("a description is required — it is the part the planner learns from")
	case len(w.Description) > maxLibraryDescription:
		return w, fmt.Errorf("the description is longer than %d characters", maxLibraryDescription)
	case len(w.Notes) > maxLibraryNotes:
		return w, fmt.Errorf("the notes are longer than %d characters", maxLibraryNotes)
	case w.DurationMin < 0 || w.DurationMin > 24*60:
		return w, errors.New("duration must be between 0 and 1440 minutes")
	case w.DistanceM < 0 || w.DistanceM > 500000:
		return w, errors.New("distance is out of range")
	}
	if w.Sport != "strength" {
		w.Blocks = nil
	}
	var err error
	if w.Blocks, err = normaliseBlocks(w.Blocks); err != nil {
		return w, err
	}
	if len(w.Blocks) > 0 && w.DurationMin == 0 {
		w.DurationMin = EstimateBlockMinutes(w.Blocks)
	}
	if w.Intensity == "" {
		w.Intensity = "moderate"
	}
	if !libraryIntensities[w.Intensity] {
		return w, errors.New("intensity must be easy, moderate, hard or max")
	}
	phases := []string{}
	seen := map[string]bool{}
	for _, p := range w.Phases {
		p = strings.ToLower(strings.TrimSpace(p))
		if p == "" || seen[p] {
			continue
		}
		if !libraryPhases[p] {
			return w, fmt.Errorf("unknown phase %q", p)
		}
		seen[p] = true
		phases = append(phases, p)
	}
	w.Phases = phases
	tags := []string{}
	seen = map[string]bool{}
	for _, t := range w.Tags {
		t = strings.ToLower(strings.TrimSpace(t))
		if t == "" || seen[t] || len(t) > 40 {
			continue
		}
		seen[t] = true
		tags = append(tags, t)
	}
	if len(tags) > maxLibraryTags {
		return w, fmt.Errorf("at most %d tags", maxLibraryTags)
	}
	w.Tags = tags
	return w, nil
}

// --- selection ---------------------------------------------------------------

// pickReferenceWorkouts chooses the library sessions worth showing the
// planner for one week.
//
// A session qualifies when its sport is in play for this athlete (and not
// discouraged), its phases include this week's (or it names none), and it
// is not a brick for someone with no multi-sport event, nor a hard session
// in a recovery week. Among those, one whose tags or title echo the
// athlete's goals ranks higher, and so does one written for this exact
// phase. At most two per sport, so one discipline cannot crowd out the rest.
func pickReferenceWorkouts(lib []LibraryWorkout, b *WeekBrief, ev *Event) []map[string]any {
	perSport := map[string]int{}
	var out []map[string]any
	for _, w := range suitableWorkouts(lib, b, ev) {
		if len(out) >= referenceWorkoutsPerWeek {
			break
		}
		if perSport[w.Sport] >= referenceWorkoutsPerSport {
			continue
		}
		perSport[w.Sport]++
		out = append(out, referenceWorkoutFacts(w))
	}
	return out
}

// normaliseBlocks validates a strength workout's sets and keeps only what the
// editor can set.
func normaliseBlocks(in []StrengthBlock) ([]StrengthBlock, error) {
	if len(in) > 10 {
		return nil, errors.New("at most 10 blocks")
	}
	var out []StrengthBlock
	for _, b := range in {
		nb := StrengthBlock{Kind: "straight", Rounds: b.Rounds, RestS: b.RestS, Note: oneLine(b.Note)}
		for _, e := range b.Exercises {
			ne := BlockExercise{Name: oneLine(e.Name), Reps: oneLine(e.Reps), Share: e.Share, Note: oneLine(e.Note)}
			switch {
			case ne.Name == "" || len(ne.Name) > 100:
				return nil, errors.New("each exercise needs a name of up to 100 characters")
			case ne.Reps == "" || len(ne.Reps) > 20:
				return nil, fmt.Errorf("%s needs its reps, such as 8, 10 ea or 30s", ne.Name)
			case ne.Share != 0 && (ne.Share < 0.3 || ne.Share > 1):
				return nil, fmt.Errorf("%s: the share of the max must be between 30 and 100%%", ne.Name)
			case len(ne.Note) > 200:
				return nil, fmt.Errorf("%s: the note is longer than 200 characters", ne.Name)
			}
			nb.Exercises = append(nb.Exercises, ne)
		}
		switch n := len(nb.Exercises); {
		case n == 0 || n > 6:
			return nil, errors.New("each block needs 1 to 6 exercises")
		case nb.Rounds < 1 || nb.Rounds > 10:
			return nil, errors.New("each block needs 1 to 10 sets")
		case nb.RestS < 0 || nb.RestS > 600:
			return nil, errors.New("rest must be between 0 and 600 seconds")
		case len(nb.Note) > 200:
			return nil, errors.New("a block's note is longer than 200 characters")
		case n > 1 && b.Kind == "circuit":
			nb.Kind = "circuit"
		case n > 1:
			nb.Kind = "superset"
		}
		out = append(out, nb)
	}
	labelBlocks(out)
	return out, nil
}

// suitableWorkouts are the active entries for this athlete's sports, phase
// and goals, best match first.
func suitableWorkouts(lib []LibraryWorkout, b *WeekBrief, ev *Event) []LibraryWorkout {
	if len(lib) == 0 {
		return nil
	}
	sports := briefSports(b, ev)
	if b.Disciplines != nil {
		for _, d := range b.Disciplines.Discouraged {
			delete(sports, d)
		}
	}
	phase := "maintenance"
	if b.Mode == "block" && b.Phase != "" {
		phase = b.Phase
	}
	if b.Recovery {
		phase = "recovery"
	}
	multi := briefIsMultisport(b, ev)
	words := goalWords(b.Goals)

	type cand struct {
		w     LibraryWorkout
		score int
	}
	var cands []cand
	for _, w := range lib {
		if !w.Active || (len(sports) > 0 && !sports[w.Sport]) {
			continue
		}
		score := 1
		if len(w.Phases) > 0 {
			if !hasString(w.Phases, phase) {
				continue
			}
			score += 2
		}
		if hasString(w.Tags, "brick") && !multi {
			continue
		}
		if phase == "recovery" && (w.Intensity == "hard" || w.Intensity == "max") {
			continue
		}
		for _, t := range w.Tags {
			if words[t] {
				score += 2
			} else {
				for _, part := range strings.Fields(t) {
					if words[part] {
						score++
						break
					}
				}
			}
		}
		for _, part := range strings.Fields(strings.ToLower(w.Title)) {
			if len(part) > 3 && words[part] {
				score++
			}
		}
		cands = append(cands, cand{w, score})
	}
	sort.SliceStable(cands, func(i, j int) bool {
		if cands[i].score != cands[j].score {
			return cands[i].score > cands[j].score
		}
		return cands[i].w.ID < cands[j].w.ID
	})

	out := make([]LibraryWorkout, len(cands))
	for i, c := range cands {
		out[i] = c.w
	}
	return out
}

// referenceWorkoutFacts is one library session as the model reads it.
func referenceWorkoutFacts(w LibraryWorkout) map[string]any {
	desc := w.Description
	if len(desc) > referenceDescriptionChars {
		desc = strings.TrimSpace(desc[:referenceDescriptionChars]) + " …"
	}
	for _, b := range w.Blocks {
		desc += "\n- " + blockText(b, nil)
	}
	m := map[string]any{
		"sport": w.Sport, "title": w.Title, "intensity": w.Intensity,
		"description": strings.TrimSpace(desc),
	}
	if w.DurationMin > 0 {
		m["duration_min"] = w.DurationMin
	}
	if w.DistanceM > 0 {
		m["distance_m"] = w.DistanceM
	}
	if len(w.Tags) > 0 {
		m["tags"] = w.Tags
	}
	if w.Notes != "" {
		m["when_to_use"] = w.Notes
	}
	return m
}

// briefSports is the set of disciplines in play for the week being written.
func briefSports(b *WeekBrief, ev *Event) map[string]bool {
	out := map[string]bool{}
	for _, d := range b.RecentByDisc {
		if s, _ := d["discipline"].(string); s != "" {
			out[s] = true
		}
	}
	for _, s := range b.LastWeek {
		if sp, _ := s["sport"].(string); sp != "" {
			out[sp] = true
		}
	}
	for _, g := range b.Goals {
		if s, _ := g["discipline"].(string); s != "" {
			out[s] = true
		}
	}
	if b.Priorities != nil {
		for s, v := range b.Priorities.SportShares {
			if v > 0 {
				out[s] = true
			}
		}
	}
	if ev != nil {
		for _, se := range ev.SubEvents {
			out[se.Discipline] = true
		}
	}
	return out
}

var multisportWords = []string{"triathlon", "duathlon", "aquathlon", "multisport", "multi-sport", "70.3", "ironman"}

// briefIsMultisport mirrors the planner's own test for whether brick rules
// apply (service-planner/app/prompts.py, is_multisport), so a brick example
// is never offered where the prompt does not ask for bricks.
func briefIsMultisport(b *WeekBrief, ev *Event) bool {
	var kinds []string
	if ev != nil {
		kinds = append(kinds, ev.Kind)
	}
	for _, e := range b.UpcomingEvents {
		if k, _ := e["kind"].(string); k != "" {
			kinds = append(kinds, k)
		}
	}
	for _, g := range b.Goals {
		n, _ := g["name"].(string)
		d, _ := g["description"].(string)
		kinds = append(kinds, n+" "+d)
	}
	for _, k := range kinds {
		k = strings.ToLower(k)
		for _, w := range multisportWords {
			if strings.Contains(k, w) {
				return true
			}
		}
	}
	return false
}

// goalWords is the lower-case vocabulary of the athlete's goals, for
// matching against tags: a goal "climb faster on hills" lifts a session
// tagged "hills".
func goalWords(goals []map[string]any) map[string]bool {
	out := map[string]bool{}
	for _, g := range goals {
		for _, k := range []string{"name", "description", "discipline", "kind"} {
			s, _ := g[k].(string)
			for _, f := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
				return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '.')
			}) {
				if len(f) > 2 {
					out[f] = true
					// "hills" and "hill" should meet.
					out[strings.TrimSuffix(f, "s")] = true
				}
			}
		}
	}
	return out
}

func hasString(xs []string, x string) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}

// attachLibrary gives the brief the workouts that suit it, and the few shown
// as examples. A library that cannot be read leaves the brief without them
// rather than failing the week.
func (a *API) attachLibrary(b *WeekBrief, ev *Event) {
	if a.Library == nil {
		return
	}
	lib, err := a.Library.ListWorkouts(context.Background())
	if err != nil {
		return
	}
	b.Library = suitableWorkouts(lib, b, ev)
	b.ReferenceWorkouts = pickReferenceWorkouts(lib, b, ev)
}

// --- in-memory store ---------------------------------------------------------

// MemLibrary is the library held in memory, for the demo and tests.
type MemLibrary struct {
	mu   sync.Mutex
	next int
	rows []LibraryWorkout
}

func NewMemLibrary() *MemLibrary { return &MemLibrary{next: 1} }

func (m *MemLibrary) ListWorkouts(context.Context) ([]LibraryWorkout, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]LibraryWorkout, len(m.rows))
	copy(out, m.rows)
	return out, nil
}

func (m *MemLibrary) SaveWorkout(_ context.Context, w LibraryWorkout) (LibraryWorkout, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	w.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	if w.ID == 0 {
		w.ID = m.next
		m.next++
		m.rows = append(m.rows, w)
		return w, nil
	}
	for i := range m.rows {
		if m.rows[i].ID == w.ID {
			m.rows[i] = w
			return w, nil
		}
	}
	return w, ErrWorkoutNotFound
}

func (m *MemLibrary) DeleteWorkout(_ context.Context, id int) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.rows {
		if m.rows[i].ID == id {
			m.rows = append(m.rows[:i], m.rows[i+1:]...)
			return true, nil
		}
	}
	return false, nil
}

// ErrWorkoutNotFound is returned when updating an entry that does not exist.
var ErrWorkoutNotFound = errors.New("workout not found")

// --- admin handlers ----------------------------------------------------------

func (a *API) libraryReady(w http.ResponseWriter) bool {
	if a.Library == nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "the workout library is not available"})
		return false
	}
	return true
}

func (a *API) libraryAudit(r *http.Request, action string, w LibraryWorkout) {
	if a.Auth == nil || a.Auth.Store == nil {
		return
	}
	a.audit(r, action, "library_workout", strconv.Itoa(w.ID),
		map[string]any{"title": w.Title, "sport": w.Sport})
}

// libraryList serves GET /api/admin/library: every entry, inactive included.
func (a *API) libraryList(w http.ResponseWriter, r *http.Request) {
	if !a.libraryReady(w) {
		return
	}
	lib, err := a.Library.ListWorkouts(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not read the library"})
		return
	}
	sort.SliceStable(lib, func(i, j int) bool {
		if lib[i].Sport != lib[j].Sport {
			return lib[i].Sport < lib[j].Sport
		}
		return strings.ToLower(lib[i].Title) < strings.ToLower(lib[j].Title)
	})
	writeJSON(w, http.StatusOK, lib)
}

// libraryCreate serves POST /api/admin/library.
func (a *API) libraryCreate(w http.ResponseWriter, r *http.Request) {
	a.librarySave(w, r, 0)
}

// libraryUpdate serves PATCH /api/admin/library/{id}: the whole entry, as
// the editor holds it.
func (a *API) libraryUpdate(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || id <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad id"})
		return
	}
	a.librarySave(w, r, id)
}

func (a *API) librarySave(w http.ResponseWriter, r *http.Request, id int) {
	if !a.libraryReady(w) {
		return
	}
	var in LibraryWorkout
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "could not read the workout"})
		return
	}
	in.ID = id
	clean, err := normaliseWorkout(in)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	saved, err := a.Library.SaveWorkout(r.Context(), clean)
	if errors.Is(err, ErrWorkoutNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not save the workout"})
		return
	}
	action, code := "library.updated", http.StatusOK
	if id == 0 {
		action, code = "library.created", http.StatusCreated
	}
	a.libraryAudit(r, action, saved)
	writeJSON(w, code, saved)
}

// libraryDelete serves DELETE /api/admin/library/{id}.
func (a *API) libraryDelete(w http.ResponseWriter, r *http.Request) {
	if !a.libraryReady(w) {
		return
	}
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || id <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad id"})
		return
	}
	ok, err := a.Library.DeleteWorkout(r.Context(), id)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not delete the workout"})
		return
	}
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
		return
	}
	a.libraryAudit(r, "library.deleted", LibraryWorkout{ID: id})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
