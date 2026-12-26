package internal

import (
	"fmt"
	"math"
	"time"
)

// Model-adjusted race predictions.
//
// The formulas stay authoritative. Riegel, critical swim speed and the
// power/drag solution are fitted to real physiology, and the run exponent is
// fitted to this athlete's own time trials — a model asked to produce a finish
// time outright would produce a plausible number with nothing behind it, and
// it would differ between runs on identical input.
//
// What a formula cannot see is the course and the context: 1,900 ft of
// climbing, an exponent fitted on track sessions being applied to trail, six
// weeks of flat long runs before a hilly race, a test that is four months old.
// That is judgment, and it is what the model is asked for.
//
// So the model returns an adjustment in seconds and its reasoning, never a
// time. Both numbers are kept: the base prediction is always visible next to
// the adjusted one, because a prediction you cannot decompose is one you
// cannot argue with.

// MaxAdjustmentPct bounds how far a model may move a prediction.
//
// Not a safety rail so much as a tell. Within a few percent the model is doing
// what it was asked — weighing terrain and specificity. Beyond about 8% it is
// either working from inputs that are wrong, in which case the fix is the
// inputs, or it is speculating. Clamping keeps a bad call from propagating
// into readiness scores, and the clamp is reported rather than hidden.
const MaxAdjustmentPct = 8.0

// MaxScoreDelta bounds the readiness-score nudge. The computed score is four
// weighted components; a model that could move it 40 points would be replacing
// the calculation rather than correcting it.
const MaxScoreDelta = 15

// PredictionAdjustment is one discipline's model-suggested correction.
type PredictionAdjustment struct {
	Discipline  string `json:"discipline"`
	AdjustmentS int    `json:"adjustment_s"`
	Reason      string `json:"reason"`
	Confidence  string `json:"confidence"`
	// Clamped records that the model asked for more than MaxAdjustmentPct and
	// was limited. Surfaced, not swallowed: it means the model and the formula
	// disagree strongly, which is worth seeing.
	Clamped    bool `json:"clamped,omitempty"`
	RequestedS int  `json:"requested_s,omitempty"`
}

// ReadinessNote is a model-suggested correction to a computed readiness score.
type ReadinessNote struct {
	Discipline string `json:"discipline"`
	ScoreDelta int    `json:"score_delta"`
	Why        string `json:"why"`
}

// PredictionReview is what the model returns for one event.
type PredictionReview struct {
	Adjustments   []PredictionAdjustment `json:"adjustments"`
	ReadinessNote []ReadinessNote        `json:"readiness_notes,omitempty"`
	Summary       string                 `json:"summary"`
	Provider      string                 `json:"provider,omitempty"`
	Model         string                 `json:"model,omitempty"`
	CostUSD       float64                `json:"cost_usd,omitempty"`
	Stubbed       bool                   `json:"stubbed"`
}

// PredictionBrief is what the model is given. Every number here was computed.
type PredictionBrief struct {
	Event struct {
		Name       string           `json:"name"`
		Kind       string           `json:"kind"`
		DaysOut    int              `json:"days_out"`
		Location   string           `json:"location,omitempty"`
		AltitudeFt string           `json:"altitude_ft,omitempty"`
		Legs       []map[string]any `json:"legs,omitempty"`
	} `json:"event"`
	Predictions []map[string]any `json:"predictions"`
	// Training tells the model what the athlete has actually been doing, which
	// is how it judges whether the prediction's assumptions hold — flat long
	// runs before a hilly race, say.
	Training     []map[string]any `json:"recent_training"`
	Tests        []map[string]any `json:"reference_tests,omitempty"`
	AltitudeNote string           `json:"altitude_note,omitempty"`
}

// ApplyPredictionReview folds model adjustments into computed readiness.
//
// Returns the number of adjustments actually applied. The originals are kept
// on each Readiness so the UI can always show both.
func ApplyPredictionReview(er *EventReadiness, rev *PredictionReview) int {
	if rev == nil {
		return 0
	}
	applied := 0

	byDiscipline := map[string]*Readiness{}
	byDiscipline[""] = &er.Overall
	for i := range er.Disciplines {
		byDiscipline[er.Disciplines[i].Discipline] = &er.Disciplines[i]
	}

	for i := range rev.Adjustments {
		adj := &rev.Adjustments[i]
		r, ok := byDiscipline[adj.Discipline]
		if !ok || r.PredictedTimeS <= 0 {
			// A discipline the event does not have. The model was told the
			// list; inventing one means the rest of its output is suspect for
			// that entry, so drop it rather than guessing which was meant.
			continue
		}

		limit := int(math.Round(float64(r.PredictedTimeS) * MaxAdjustmentPct / 100))
		secs := adj.AdjustmentS
		if abs(secs) > limit {
			adj.Clamped = true
			adj.RequestedS = secs
			secs = sign(secs) * limit
			adj.AdjustmentS = secs
		}
		if secs == 0 {
			continue
		}

		r.BasePredictedS = r.PredictedTimeS
		r.PredictedTimeS += secs
		r.PredictionAdj = secs
		r.PredictionNote = adj.Reason

		// The confidence interval moves with the prediction; leaving it
		// anchored to the base would put the adjusted time outside its own
		// range.
		if r.CILowS > 0 {
			r.CILowS += secs
		}
		if r.CIHighS > 0 {
			r.CIHighS += secs
		}

		// Delta against target has to be recomputed — it is the number that
		// drives the verdict, and a stale one would contradict the times shown
		// beside it.
		if r.TargetTimeS > 0 {
			r.DeltaPct = float64(r.PredictedTimeS-r.TargetTimeS) /
				float64(r.TargetTimeS) * 100
		}
		applied++
	}

	// For a multi-sport event the overall time is the sum of its legs plus
	// transitions. Adjusting a leg without rolling the change up would leave
	// the total contradicting the legs printed directly beneath it — the kind
	// of inconsistency that makes someone stop trusting the whole page.
	//
	// Only when the model did not adjust the overall directly: an explicit
	// overall adjustment is a judgment about the race as a whole (a hot day,
	// a hard transition area) and should not be double-counted with the legs.
	if len(er.Disciplines) > 0 && er.Overall.PredictionAdj == 0 {
		legSum := 0
		for _, d := range er.Disciplines {
			legSum += d.PredictionAdj
		}
		if legSum != 0 && er.Overall.PredictedTimeS > 0 {
			er.Overall.BasePredictedS = er.Overall.PredictedTimeS
			er.Overall.PredictedTimeS += legSum
			er.Overall.PredictionAdj = legSum
			er.Overall.PredictionNote = "Sum of the per-discipline adjustments below."
			if er.Overall.CILowS > 0 {
				er.Overall.CILowS += legSum
			}
			if er.Overall.CIHighS > 0 {
				er.Overall.CIHighS += legSum
			}
			if er.Overall.TargetTimeS > 0 {
				er.Overall.DeltaPct = float64(er.Overall.PredictedTimeS-er.Overall.TargetTimeS) /
					float64(er.Overall.TargetTimeS) * 100
			}
		}
	}

	for _, n := range rev.ReadinessNote {
		r, ok := byDiscipline[n.Discipline]
		if !ok {
			continue
		}
		d := n.ScoreDelta
		if d > MaxScoreDelta {
			d = MaxScoreDelta
		}
		if d < -MaxScoreDelta {
			d = -MaxScoreDelta
		}
		if d == 0 {
			continue
		}
		r.BaseScore = r.Score
		r.Score = clampInt(r.Score+d, 0, 100)
		r.ScoreNote = n.Why
		applied++
	}
	return applied
}

// BuildPredictionBrief assembles what the model needs to review predictions.
func BuildPredictionBrief(er EventReadiness, acts []Activity,
	tests []TestResult, user User, now time.Time) PredictionBrief {

	var b PredictionBrief
	b.Event.Name = er.Event.Name
	b.Event.Kind = er.Event.Kind
	b.Event.DaysOut = er.DaysOut
	b.Event.Location = er.Event.Location
	b.Event.AltitudeFt = fmt.Sprintf("%.0f", MetresToFeet(float64(er.Event.AltitudeM)))
	b.AltitudeNote = er.AltitudeNote

	for _, se := range er.Event.SubEvents {
		b.Event.Legs = append(b.Event.Legs, map[string]any{
			"discipline":     se.Discipline,
			"distance":       FormatDistance(se.DistanceM, se.Discipline),
			"elevation_gain": fmt.Sprintf("%.0f ft", MetresToFeet(se.ElevGainM)),
		})
	}

	add := func(r Readiness) {
		if r.PredictedTimeS <= 0 {
			return
		}
		m := map[string]any{
			"discipline":  r.Discipline,
			"predicted":   FormatDuration(r.PredictedTimeS),
			"predicted_s": r.PredictedTimeS,
			"range":       FormatDuration(r.CILowS) + "–" + FormatDuration(r.CIHighS),
			"readiness":   r.Score,
			"method":      predictionMethod(r.Discipline),
		}
		if r.TargetTimeS > 0 {
			m["target"] = FormatDuration(r.TargetTimeS)
			m["delta_pct"] = round1(r.DeltaPct)
		}
		b.Predictions = append(b.Predictions, m)
	}
	add(er.Overall)
	for _, d := range er.Disciplines {
		add(d)
	}

	// Recent training by discipline, so the model can see whether the
	// preparation matches what the course demands.
	b.Training = summariseTrainingByDiscipline(acts, user, now)

	// Reference tests, with their age — a prediction resting on a four-month-old
	// test deserves less confidence than one from last week.
	for _, t := range tests {
		if len(b.Tests) >= 6 {
			break
		}
		b.Tests = append(b.Tests, map[string]any{
			"kind": string(t.Kind), "date": t.Date, "values": t.Display,
		})
	}
	return b
}

func predictionMethod(discipline string) string {
	switch discipline {
	case "run", "":
		return "Riegel endurance exponent, fitted to this athlete's time trials where available; steeper beyond the marathon"
	case "swim":
		return "critical swim speed"
	case "bike":
		return "power/drag solution at estimated FTP"
	default:
		return "computed"
	}
}

func sign(n int) int {
	if n < 0 {
		return -1
	}
	return 1
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// trainingSummaryDays is the window summariseTrainingByDiscipline covers.
//
// Eight weeks: long enough that a holiday or an illness does not dominate,
// short enough to describe current form rather than last season's.
const trainingSummaryDays = 56

// summariseTrainingByDiscipline describes the last eight weeks per discipline.
//
// Elevation is the reason this exists. Weekly minutes tell the model whether a
// discipline is getting stimulus; average and maximum elevation per session
// tell it whether the athlete has trained for the course they are about to
// race. Someone with 5 hours a week of running and 40 ft of climbing per run
// is not prepared for a race with 1,900 ft, and no formula sees that.
func summariseTrainingByDiscipline(acts []Activity, user User, now time.Time) []map[string]any {
	// Filter to the window this claims to describe.
	//
	// This used to sum the entire activity history and divide by eight — with
	// three years of data that reported roughly six times the athlete's real
	// weekly volume to every model that reads it, including the one designing
	// their block. The field names said 8wk; only the arithmetic did.
	since := now.AddDate(0, 0, -trainingSummaryDays)
	var recent []Activity
	for _, a := range acts {
		if !a.StartTime.Before(since) {
			recent = append(recent, a)
		}
	}
	acts = recent

	type agg struct {
		sessions int
		minutes  int
		metres   float64
		elevM    float64
		maxElevM float64
		longestS int
	}
	byDisc := map[string]*agg{}

	for _, a := range acts {
		d := disciplineOf(a.Sport)
		if d == "" {
			continue
		}
		g := byDisc[d]
		if g == nil {
			g = &agg{}
			byDisc[d] = g
		}
		g.sessions++
		g.minutes += a.DurationS / 60
		g.metres += a.DistanceM
		g.elevM += a.ElevGainM
		if a.ElevGainM > g.maxElevM {
			g.maxElevM = a.ElevGainM
		}
		if a.DurationS > g.longestS {
			g.longestS = a.DurationS
		}
	}

	out := []map[string]any{}
	for d, g := range byDisc {
		if g.sessions == 0 {
			continue
		}
		m := map[string]any{
			"discipline":      d,
			"sessions_8wk":    g.sessions,
			"weekly_minutes":  g.minutes / 8,
			"longest_session": FormatDuration(g.longestS),
			"total_distance":  FormatDistance(g.metres, d),
		}
		// Only meaningful where the sport has elevation at all.
		if d == "run" || d == "bike" || d == "hike" || d == "ruck" {
			m["avg_elevation_per_session"] = fmt.Sprintf("%.0f ft",
				MetresToFeet(g.elevM/float64(g.sessions)))
			m["biggest_climb"] = fmt.Sprintf("%.0f ft", MetresToFeet(g.maxElevM))
		}
		out = append(out, m)
	}
	return out
}

// disciplineOf maps a sport onto the disciplines predictions are made for.
func disciplineOf(sport string) string {
	switch sport {
	case "run", "bike", "swim", "ruck", "hike", "strength":
		return sport
	default:
		return ""
	}
}

// --- keeping reviews --------------------------------------------------------
//
// Readiness is recomputed on every page load. Calling a model there would mean
// paying for a call each time someone opens the dashboard, for an answer that
// changes at most daily: the inputs are eight-week training averages and a
// course profile that does not move.
//
// So reviews are made on the weekly assessment run (after the nightly sync,
// where the data has just changed), saved, and applied until the next one or
// until what they judged has changed.

// StoredReview is the last review of one event, with what it was a review of.
type StoredReview struct {
	EventID    int
	Review     PredictionReview
	Inputs     PredictionInputs
	ReviewedAt time.Time
}

// PredictionInputs is what a review depends on.
type PredictionInputs struct {
	// Goal is what the athlete set: the date, course, targets and lifts. Any
	// change to it is a different question.
	Goal string `json:"goal"`
	// Times and Scores are the predicted times and scores, which move a little every
	// day. "" is the overall.
	Times  map[string]int `json:"times"`
	Scores map[string]int `json:"scores"`
}

const (
	// reviewMaxAge: training moves, and a judgment about specificity made a
	// fortnight ago may no longer describe what the athlete has been doing.
	reviewMaxAge = 14 * 24 * time.Hour
	// How far a prediction or a score may drift before the review was of
	// something else. An exact match lost the review to one day's training.
	reviewTimeDrift  = 0.03
	reviewScoreDrift = 8
)

func predictionInputs(er EventReadiness) PredictionInputs {
	in := PredictionInputs{Times: map[string]int{}, Scores: map[string]int{}}
	goal := fmt.Sprintf("%s|%s|%d|%d|%v|%v", er.Event.Date, er.Event.Kind, er.Event.AltitudeM,
		er.Event.ArriveDaysBefore, er.Event.SubEvents, er.Event.GoalLifts)
	add := func(key string, r Readiness) {
		goal += fmt.Sprintf("|%s:%d", key, r.TargetTimeS)
		in.Times[key], in.Scores[key] = r.PredictedTimeS, r.Score
	}
	add("", er.Overall)
	for _, d := range er.Disciplines {
		add(d.Discipline, d)
	}
	in.Goal = goal
	return in
}

// stillApplies says whether the review describes the event as it is now.
func (s StoredReview) stillApplies(er EventReadiness, now time.Time) bool {
	in := predictionInputs(er)
	if in.Goal != s.Inputs.Goal || now.Sub(s.ReviewedAt) > reviewMaxAge {
		return false
	}
	for k, t := range in.Times {
		was := s.Inputs.Times[k]
		if math.Abs(float64(t-was)) > reviewTimeDrift*float64(was) {
			return false
		}
	}
	for k, v := range in.Scores {
		if math.Abs(float64(v-s.Inputs.Scores[k])) > reviewScoreDrift {
			return false
		}
	}
	return true
}
