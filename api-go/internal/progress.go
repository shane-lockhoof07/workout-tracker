package internal

import (
	"encoding/json"
	"fmt"
	"log"
	"maps"
	"math"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"
)

// What the logged sets say about the next ones.
//
// A tested max is measured every couple of months; training happens every few
// days. Between tests each lift has a working max, which starts at the tested
// one and follows the log: every planned rep made moves it up a little, reps
// missed twice running move it back. The plan's percentages are of that.
//
// It is worked out afresh from the logs each time rather than stored, so
// correcting a test or a log corrects everything after it.

const (
	// progressStep is the rise after a heavy session with every rep made: 5 lb
	// on a 200 lb lift.
	progressStep = 0.025
	// backOff is the drop after two misses running.
	backOff = 0.05
	// mostProgress is how far a working max may drift from the tested one
	// before a test should settle it.
	mostProgress = 1.15
	leastWorking = 0.80
	// heavyShare is the least share of the working max that says anything
	// about it. A light set made in full is what light sets are for.
	heavyShare = 0.70
	// moveStep is the rise, in pounds, for an exercise without a tested max,
	// after two sessions with every rep made.
	// and moveStepKg the same on a metric plate.
	moveStep   = 5
	moveStepKg = 2.5
	// suggestDays is how long a better max stays on offer.
	suggestDays = 21
	// swapsToLearn is how many times running an exercise is swapped before
	// the plan takes the hint.
	swapsToLearn = 2
	// effortDays is how long how a workout felt counts for, and sameFeel how
	// many running must agree. One may only have been a bad night.
	effortDays = 28
	sameFeel   = 2
)

// TrainingState is what an athlete's logs and recent weeks tell the planner.
type TrainingState struct {
	Lifts map[string]LiftState   // by exerciseKey: lifts with a tested max
	Swaps map[string]LearnedSwap // by exerciseKey of what was planned
	// Recent are the menu picks of the last two weeks (menu.go).
	Recent map[string]bool
	// PhaseWeek is which loading week of its phase the planned week is, from
	// 1. 0 when there is no block.
	PhaseWeek int
	// Effort is 1 when the last lifting was too easy, -1 when it was too
	// hard, by the athlete's own word.
	Effort int
}

// LiftState is a lift's tested and working max, in pounds.
type LiftState struct {
	Name            string
	Tested, Working float64
	Note            string
}

// MoveState is what to load an untested exercise with next time.
type MoveState struct {
	WeightKg float64
	Note     string
}

// LearnedSwap is an exercise the athlete keeps replacing.
type LearnedSwap struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// effort is how one exercise of one log went against its plan.
type effort struct {
	planned, made, missed int
	// target is the planned weight, and lifted the least weight used in the
	// sets that were done.
	target, lifted float64
	heaviest       float64
}

func readEffort(e LogExercise) effort {
	out := effort{}
	for _, s := range e.Sets {
		if s.Done {
			out.heaviest = max(out.heaviest, s.WeightKg)
		}
		want := s.TargetReps + s.TargetSeconds
		if want == 0 {
			continue
		}
		out.planned++
		out.target = max(out.target, s.TargetKg)
		if !s.Done {
			continue
		}
		if out.lifted == 0 || s.WeightKg < out.lifted {
			out.lifted = s.WeightKg
		}
		if s.Reps+s.Seconds < want || s.WeightKg < s.TargetKg*0.98 {
			out.missed++
		} else {
			out.made++
		}
	}
	return out
}

// finishedLogs are the logs that count, oldest first.
func finishedLogs(logs []WorkoutLog) []WorkoutLog {
	var out []WorkoutLog
	for _, l := range logs {
		if l.FinishedAt != nil {
			out = append(out, l)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].StartedAt.Before(out[j].StartedAt) })
	return out
}

// workingMax replays the logs since a lift was tested.
func workingMax(name string, tested float64, testedOn string, logs []WorkoutLog) LiftState {
	st := LiftState{Name: name, Tested: tested, Working: tested}
	key, misses := exerciseKey(name), 0
	for _, l := range logs {
		if LocalDate(l.StartedAt) <= testedOn {
			continue
		}
		for _, e := range l.Exercises {
			if exerciseKey(e.Name) != key {
				continue
			}
			f := readEffort(e)
			target := KgToPounds(f.target)
			if f.planned == 0 || target < heavyShare*st.Working*0.97 {
				continue
			}
			switch {
			case f.missed > 0:
				misses++
				if misses >= 2 {
					st.Working, misses = st.Working*(1-backOff), 0
					st.Note = "backed off after two sessions of missed reps"
				} else {
					st.Note = "held, as you missed reps last time"
				}
			case f.made == f.planned:
				misses = 0
				step := 1 + progressStep
				if up := f.lifted / f.target; up > step { // they went heavier, and made it
					step = min(up, 1+3*progressStep)
				}
				st.Working *= step
				st.Note = "up, as you made every rep last time"
			default: // stopped early: says nothing either way
			}
			st.Working = min(tested*mostProgress, max(tested*leastWorking, st.Working))
		}
	}
	return st
}

// nextMoves works out the next weight for exercises with no tested max.
func nextMoves(logs []WorkoutLog, lifts map[string]LiftState, units string) map[string]MoveState {
	step := PoundsToKg(moveStep)
	if units == "metric" {
		step = moveStepKg
	}
	out, streak := map[string]MoveState{}, map[string]int{}
	lastAt := map[string]float64{}
	for _, l := range logs {
		for _, e := range l.Exercises {
			key := exerciseKey(e.Name)
			if _, tested := lifts[key]; tested {
				continue
			}
			f := readEffort(e)
			if f.heaviest <= 0 {
				continue
			}
			if f.heaviest != lastAt[key] {
				streak[key] = 0
			}
			lastAt[key] = f.heaviest
			if f.planned > 0 && f.made == f.planned && f.lifted == f.heaviest {
				streak[key]++
			} else {
				streak[key] = 0
			}
			st := MoveState{WeightKg: f.heaviest}
			if streak[key] >= 2 {
				st.WeightKg += step
				st.Note = "up, as you made every rep twice running"
			}
			out[key] = st
		}
	}
	return out
}

// learnSwaps finds the exercises whose last plannings were all swapped away.
func learnSwaps(logs []WorkoutLog) map[string]LearnedSwap {
	run, last := map[string]int{}, map[string]LearnedSwap{}
	for _, l := range logs {
		for _, e := range l.Exercises {
			if e.SwappedFrom != "" && !e.SwapUndone {
				k := exerciseKey(e.SwappedFrom)
				run[k]++
				last[k] = LearnedSwap{From: e.SwappedFrom, To: e.Name}
			} else if readEffort(e).made > 0 {
				run[exerciseKey(e.Name)] = 0 // done as planned
			}
		}
	}
	out := map[string]LearnedSwap{}
	for k, s := range last {
		if run[k] >= swapsToLearn && exerciseKey(s.To) != k {
			out[k] = s
		}
	}
	return out
}

// liftingEffort reads how the last workouts they rated felt.
func liftingEffort(logs []WorkoutLog, weekStart string) int {
	from, feel, n := addDays(weekStart, -effortDays), "", 0
	for i := len(logs) - 1; i >= 0 && n < sameFeel; i-- {
		l := logs[i]
		if l.Feel == "" {
			continue
		}
		if LocalDate(l.StartedAt) < from || feel != "" && l.Feel != feel {
			return 0
		}
		feel, n = l.Feel, n+1
	}
	if n < sameFeel {
		return 0
	}
	return map[string]int{"too_easy": 1, "too_hard": -1}[feel]
}

// phaseWeek counts the loading weeks of the phase weekStart falls in.
func phaseWeek(block *TrainingBlock, weekStart string) int {
	if block == nil {
		return 0
	}
	n := 0
	var phase BlockPhase
	for _, w := range block.Weeks {
		if w.Phase != phase {
			phase, n = w.Phase, 0
		}
		if !w.Recovery {
			n++
		}
		if w.WeekStart == weekStart {
			return n
		}
	}
	return 0
}

// testedLifts reads the tested maxes and their dates from a profile.
func testedLifts(perf map[string]any, logs []WorkoutLog) map[string]LiftState {
	out := map[string]LiftState{}
	list, _ := perf["strength_1rm"].([]map[string]any)
	for _, m := range list {
		name, _ := m["lift"].(string)
		lb, _ := m["one_rm_lb"].(float64)
		on, _ := m["tested"].(string)
		if name != "" && lb > 0 {
			out[exerciseKey(name)] = workingMax(name, lb, on, logs)
		}
	}
	return out
}

// trainingState gathers it for the week starting weekStart. lastWeek is the
// week before, which may not be saved yet when a whole block is being filled;
// kept is what the week being planned already holds and will not change.
func (a *API) trainingState(uid int, user User, block *TrainingBlock, weekStart string, lastWeek, kept []PlannedSession) *TrainingState {
	logs := finishedLogs(a.workoutLogs(uid))
	t := &TrainingState{PhaseWeek: phaseWeek(block, weekStart)}
	t.Lifts = testedLifts(a.performanceFor(uid, user), logs)
	t.Swaps = learnSwaps(logs)
	t.Effort = liftingEffort(logs, weekStart)
	t.Recent = recentPicks(weekStart, slices.Concat(a.sessionsLive(uid), lastWeek), kept)
	return t
}

// recentPicks are the menu picks of the two weeks before weekStart, and of the
// sessions already kept in the week itself: without those, refilling a week on
// Friday could repeat Monday's movements. The week's other sessions are about
// to be replaced, so theirs are free to use.
func recentPicks(weekStart string, before, kept []PlannedSession) map[string]bool {
	out := map[string]bool{}
	from := addDays(weekStart, -14)
	add := func(s PlannedSession) {
		for _, p := range strings.Split(s.Recipe, ";") {
			out[p] = p != ""
		}
	}
	for _, s := range before {
		if s.Date >= from && s.Date < weekStart {
			add(s)
		}
	}
	for _, s := range kept {
		add(s)
	}
	return out
}

// withRecent is the brief with its own copy of the recent picks, to add to.
func withRecent(b WeekBrief) WeekBrief {
	t := TrainingState{}
	if b.Training != nil {
		t = *b.Training
	}
	if t.Recent = maps.Clone(t.Recent); t.Recent == nil {
		t.Recent = map[string]bool{}
	}
	b.Training = &t
	return b
}

// keepShares drops the share from any exercise the athlete changed, so that
// the weight they typed stays theirs.
func keepShares(was, now []StrengthBlock) {
	type planned struct {
		name          string
		weight, share float64
	}
	ours := map[planned]bool{}
	for _, b := range was {
		for _, e := range b.Exercises {
			ours[planned{e.Name, e.WeightLb, e.Share}] = true
		}
	}
	for _, b := range now {
		for i, e := range b.Exercises {
			if e.Share > 0 && !ours[planned{e.Name, e.WeightLb, e.Share}] {
				b.Exercises[i].Share, b.Exercises[i].Note = 0, ""
			}
		}
	}
}

// refreshWeights brings the strength sessions still ahead up to the working
// maxes, so a week written before a good session does not prescribe last
// week's weights. A weight the athlete typed has no share, and is left. The
// caller holds the athlete's lock.
func (a *API) refreshWeights(uid int) {
	user := a.userByID(uid)
	lifts := testedLifts(a.performanceFor(uid, user), finishedLogs(a.workoutLogs(uid)))
	stored, err := a.S.ReadSessions(uid)
	if err != nil {
		notRead(uid, err) // logged; the next workout brings them up to date
		return
	}
	sessions := slices.Clone(stored)
	today, changed := a.S.Now().Format("2006-01-02"), false
	for i := range sessions {
		s := &sessions[i]
		if s.Date < today || s.Status != "planned" || s.Archived || s.TestKind != "" || len(s.Blocks) == 0 {
			continue
		}
		var blocks []StrengthBlock
		b, _ := json.Marshal(s.Blocks) // a copy: the store's slices are shared
		if json.Unmarshal(b, &blocks) != nil {
			continue
		}
		touched := false
		for bi := range blocks {
			for ei := range blocks[bi].Exercises {
				e := &blocks[bi].Exercises[ei]
				st, ok := lifts[exerciseKey(e.Name)]
				if !ok || e.Share <= 0 {
					continue
				}
				l := lift{name: e.Name, max: st.Working, state: st}
				next := round1(l.pounds(user.Units, e.Share))
				if next == e.WeightLb {
					continue
				}
				now := l.at(user.Units, e.Share)
				for _, of := range []string{maxWords, workingWords} {
					was := fmt.Sprintf("%s (%.0f%% of %s)", loadText(user.Units, e.WeightLb), e.Share*100, of)
					s.Description = strings.ReplaceAll(s.Description, was, now)
				}
				e.WeightLb, e.Note, touched = next, l.note(e.Share), true
			}
		}
		if touched {
			s.Blocks, changed = blocks, true
		}
	}
	if !changed {
		return
	}
	// A week the nightly job drafted is still its draft afterwards: this is
	// not the athlete's edit (upkeep.go).
	block, drafts := a.activeBlock(uid), []int{}
	if block != nil {
		for i, w := range block.Weeks {
			if w.Draft != nil && w.Draft.Saved == sessionsKey(weekOf(stored, w.WeekStart), true) {
				drafts = append(drafts, i)
			}
		}
	}
	a.S.SetSessions(uid, sessions)
	if len(drafts) == 0 {
		return
	}
	saved, err := a.S.ReadSessions(uid)
	if err != nil {
		notRead(uid, err) // the drafts read as edited, and are left alone
		return
	}
	for _, i := range drafts {
		d := *block.Weeks[i].Draft
		d.Saved = sessionsKey(weekOf(saved, block.Weeks[i].WeekStart), true)
		block.Weeks[i].Draft = &d
	}
	a.S.SaveTrainingBlock(uid, *block)
}

// --- a better max, for the athlete to accept -----------------------------------

// barLifts are the lifts worth a max even before one has been tested.
var barLifts = map[string]bool{"back squat": true, "front squat": true, "squat": true, "deadlift": true,
	"trap bar deadlift": true, "bench press": true, "overhead press": true, "barbell row": true}

// MaxSuggestion is a logged set that says a lift's max is out of date.
type MaxSuggestion struct {
	LogID    string  `json:"log_id"`
	Lift     string  `json:"lift"`
	Date     string  `json:"date"`
	WeightLb float64 `json:"weight_lb"`
	Reps     int     `json:"reps"`
	MaxLb    float64 `json:"max_lb"`
	// WasLb is the working max now, 0 when the lift has none.
	WasLb float64 `json:"was_lb,omitempty"`
}

// maxSuggestions finds each lift's best recent set, where it estimates a max
// above the one in use. Formulas read long sets badly, so only up to 8 reps.
func maxSuggestions(logs []WorkoutLog, lifts map[string]LiftState, testedOn map[string]string, now time.Time) []MaxSuggestion {
	best := map[string]MaxSuggestion{}
	since := LocalDate(now.AddDate(0, 0, -suggestDays))
	for _, l := range logs {
		date := LocalDate(l.StartedAt)
		if date < since {
			continue
		}
		for _, e := range l.Exercises {
			key := exerciseKey(e.Name)
			st, tested := lifts[key]
			if e.Each || date <= testedOn[key] || !tested && !barLifts[key] || slices.Contains(l.MaxDismissed, key) {
				continue
			}
			for _, s := range e.Sets {
				if !s.Done || s.Reps < 1 || s.Reps > 8 || s.WeightKg <= 0 {
					continue
				}
				lb := round1(KgToPounds(s.WeightKg))
				derived, _ := ComputeTest(TestOneRM, map[string]float64{"weight_lb": lb, "reps": float64(s.Reps)})
				est := derived["one_rm_lb"]
				if est <= st.Working*1.01 || est <= best[key].MaxLb {
					continue
				}
				best[key] = MaxSuggestion{LogID: l.ID, Lift: or(st.Name, e.Name), Date: date, WeightLb: lb,
					Reps: s.Reps, MaxLb: est, WasLb: math.Round(st.Working)}
			}
		}
	}
	out := make([]MaxSuggestion, 0, len(best))
	for _, s := range best {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Lift < out[j].Lift })
	return out
}

func (a *API) maxSuggestionsFor(uid int, all []WorkoutLog) []MaxSuggestion {
	logs, perf, on := finishedLogs(all), a.performanceFor(uid, a.userByID(uid)), map[string]string{}
	list, _ := perf["strength_1rm"].([]map[string]any)
	for _, m := range list {
		name, _ := m["lift"].(string)
		on[exerciseKey(name)], _ = m["tested"].(string)
	}
	return maxSuggestions(logs, testedLifts(perf, logs), on, time.Now())
}

// decideMax takes or turns down a suggested max. Taken, it is a test result
// like one typed in, and the sessions ahead follow it.
func (a *API) decideMax(w http.ResponseWriter, r *http.Request) {
	if !a.workoutsReady(w) {
		return
	}
	uid := userID(r)
	var in struct {
		Lift   string `json:"lift"`
		Accept bool   `json:"accept"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid request"})
		return
	}
	defer a.trainingLock(uid)()
	logs := a.workoutLogs(uid)
	at := slices.IndexFunc(logs, func(l WorkoutLog) bool { return l.ID == r.PathValue("id") })
	offers := a.maxSuggestionsFor(uid, logs)
	oi := slices.IndexFunc(offers, func(s MaxSuggestion) bool {
		return s.LogID == r.PathValue("id") && exerciseKey(s.Lift) == exerciseKey(in.Lift)
	})
	if at < 0 || oi < 0 {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "That suggestion is no longer open"})
		return
	}
	s := offers[oi]
	if !in.Accept {
		// All of them: turning down the best set is not asking for the next.
		for i := range logs {
			if logs[i].FinishedAt == nil {
				continue
			}
			logs[i].MaxDismissed = append(slices.Clone(logs[i].MaxDismissed), exerciseKey(s.Lift))
			if err := a.Workouts.SaveWorkoutLog(uid, logs[i]); err != nil {
				workoutsFailed(w, err)
				return
			}
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		return
	}
	inputs := map[string]float64{"weight_lb": s.WeightLb, "reps": float64(s.Reps)}
	derived, display := ComputeTest(TestOneRM, inputs)
	a.S.SaveTest(uid, TestResult{ID: a.S.NextID(), UserID: uid, Kind: TestOneRM, Date: s.Date, Inputs: inputs,
		Derived: derived, Display: display, Applied: true, Conditions: "From a logged workout", Notes: s.Lift})
	log.Printf("user %d: %s max now %.0f lb, from a logged set", uid, s.Lift, s.MaxLb)
	a.refreshWeights(uid)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// undoSwap has the plan offer an exercise again after the athlete had
// replaced it often enough to lose it.
func (a *API) undoSwap(w http.ResponseWriter, r *http.Request) {
	if !a.workoutsReady(w) {
		return
	}
	uid := userID(r)
	var in struct {
		From string `json:"from"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.From == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid request"})
		return
	}
	defer a.trainingLock(uid)()
	for _, l := range a.workoutLogs(uid) {
		touched := false
		l.Exercises = slices.Clone(l.Exercises)
		for i := range l.Exercises {
			if e := &l.Exercises[i]; e.SwappedFrom != "" && exerciseKey(e.SwappedFrom) == exerciseKey(in.From) {
				e.SwapUndone, touched = true, true
			}
		}
		if touched {
			if err := a.Workouts.SaveWorkoutLog(uid, l); err != nil {
				workoutsFailed(w, err)
				return
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func swapList(m map[string]LearnedSwap) []LearnedSwap {
	out := make([]LearnedSwap, 0, len(m))
	for _, s := range m {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].From < out[j].From })
	return out
}
