package internal

import (
	"encoding/json"
	"fmt"
	"math"
	"time"
)

// Disciplines the transfer matrix maps fitness onto. Kept as a slice rather
// than an enum so iteration order is stable in JSON output.
var Disciplines = []string{"swim", "bike", "run", "ruck", "strength"}

// Vectors is the fatigue cost of a session. Every sport, including strength
// and rucking, scores into the same five so constraints are expressible in
// one language across disciplines. See docs/training-model.md §2.
type Vectors struct {
	AerobicLoad     float64 `json:"aerobic_load"`
	Neuromuscular   float64 `json:"neuromuscular"`
	StructuralLower float64 `json:"structural_lower"`
	StructuralUpper float64 `json:"structural_upper"`
	MetabolicStrain float64 `json:"metabolic_strain"`
}

func (v Vectors) Add(o Vectors) Vectors {
	return Vectors{
		v.AerobicLoad + o.AerobicLoad,
		v.Neuromuscular + o.Neuromuscular,
		v.StructuralLower + o.StructuralLower,
		v.StructuralUpper + o.StructuralUpper,
		v.MetabolicStrain + o.MetabolicStrain,
	}
}

func (v Vectors) Scale(f float64) Vectors {
	return Vectors{
		v.AerobicLoad * f, v.Neuromuscular * f, v.StructuralLower * f,
		v.StructuralUpper * f, v.MetabolicStrain * f,
	}
}

type User struct {
	ID            int    `json:"id"`
	Username      string `json:"username"`
	Name          string `json:"name"`
	Email         string `json:"email,omitempty"`
	Role          string `json:"role"`
	Timezone      string `json:"timezone"`
	HomeAltitudeM Metres `json:"home_altitude_m"`
	// ShiftWorker turns on the circadian rules in the solver and shows the
	// shift grid in the UI.
	ShiftWorker bool `json:"shift_worker"`
	// WorkStart/WorkEnd bound a normal working day for non-shift users, in
	// local time. Training is planned around them.
	WorkStart string `json:"work_start,omitempty"`
	WorkEnd   string `json:"work_end,omitempty"`
	// Units drives every distance and weight shown in the UI.
	Units string `json:"units"` // imperial | metric
	// Experience describes training background, which recent volume alone
	// does not capture. Someone with years of long-distance work who is three
	// weeks into a layoff should not be handed a beginner plan — and the
	// trailing-4-week average cannot tell those two athletes apart.
	Experience string `json:"experience"` // new | recreational | experienced | competitive
	// TypicalWeeklyHours is what a normal training week looks like for them
	// when healthy and in a build, as opposed to whatever the last month
	// happened to contain.
	TypicalWeeklyHours float64 `json:"typical_weekly_hours,omitempty"`
}

// Venue is where a session happens. It matters for planning: an indoor trainer
// is fine for recovery and long easy rides but poor for intervals, and a
// treadmill is the fallback a mountain trail is not.
type Venue struct {
	ID         string `json:"id"`
	Label      string `json:"label"`
	Sport      string `json:"sport"`
	Preference int    `json:"preference"` // 1 = preferred, higher = less so
	Indoor     bool   `json:"indoor"`
	Note       string `json:"note,omitempty"`
	// GoodFor / PoorFor list session characters this venue suits or does not.
	GoodFor []string `json:"good_for,omitempty"`
	PoorFor []string `json:"poor_for,omitempty"`
}

type Activity struct {
	ID          int       `json:"id"`
	UserID      int       `json:"user_id"`
	Sport       string    `json:"sport"`
	SubSport    string    `json:"sub_sport,omitempty"`
	StartTime   time.Time `json:"start_time"`
	DurationS   int       `json:"duration_s"`
	DistanceM   float64   `json:"distance_m,omitempty"`
	ElevGainM   float64   `json:"elevation_gain_m,omitempty"`
	AvgHR       int       `json:"avg_hr,omitempty"`
	AvgPower    int       `json:"avg_power,omitempty"`
	Name        string    `json:"name"`
	Intensity   string    `json:"intensity"` // easy | moderate | hard | max
	PackWeightK float64   `json:"pack_weight_kg,omitempty"`

	Vectors Vectors            `json:"vectors"`
	Contrib map[string]float64 `json:"contrib"`

	// GarminActivityID is Garmin's own id, kept so a re-sync updates an
	// activity rather than duplicating it. It has to live on the record
	// itself: an in-memory map is empty after a restart, and the first sync
	// afterwards would re-add three years of history as new.
	GarminActivityID int64 `json:"garmin_activity_id,omitempty"`

	PlannedSessionID *int    `json:"planned_session_id,omitempty"`
	LinkConfidence   float64 `json:"link_confidence,omitempty"`
	LinkSource       string  `json:"link_source,omitempty"` // auto | user | none
	// Archived takes the activity out of everything the app reasons from —
	// planning, compliance, load, readiness, linking — while keeping it on
	// record. For a GPS glitch, a duplicate, a dog walk the watch logged as
	// a run: real data, but not training the plan should learn from.
	Archived bool `json:"archived,omitempty"`

	StrengthSets []StrengthSet `json:"strength_sets,omitempty"`

	// Power is a ride's average power, worked out when it is read
	// (bike_power.go). AvgPower is only ever what a power meter recorded.
	Power *RidePower `json:"power,omitempty"`
}

type StrengthSet struct {
	ID       int     `json:"id"`
	Exercise string  `json:"exercise"`
	SetNum   int     `json:"set_num"`
	Reps     int     `json:"reps"`
	WeightKg float64 `json:"weight_kg"`
	// Seconds is a held set's length (a plank), which has no reps.
	Seconds int     `json:"seconds,omitempty"`
	RPE     float64 `json:"rpe,omitempty"`
	Source  string  `json:"source"` // garmin | user | plan
	Edited  bool    `json:"edited"`
	Deleted bool    `json:"deleted"`
	// GarminOriginal retains what Garmin reported so a re-sync never silently
	// reverts a correction and the UI can show the diff.
	GarminOriginal *StrengthSet `json:"garmin_original,omitempty"`
}

// StrengthBlock is a group of exercises performed together. A block with one
// exercise is a straight set; two or more is a superset (or giant set), where
// the exercises rotate with rest only after the last one.
type StrengthBlock struct {
	ID        int             `json:"id"`
	Label     string          `json:"label"`  // "A", "B1/B2", "Superset A"
	Kind      string          `json:"kind"`   // straight | superset | circuit
	Rounds    int             `json:"rounds"` // sets of the whole block
	RestS     int             `json:"rest_s"` // rest after each round
	Exercises []BlockExercise `json:"exercises"`
	Note      string          `json:"note,omitempty"`
}

type BlockExercise struct {
	Name     string  `json:"name"`
	Reps     string  `json:"reps"` // "8", "8-10", "AMRAP", "30s"
	WeightLb float64 `json:"weight_lb,omitempty"`
	RPE      float64 `json:"rpe,omitempty"`
	Tempo    string  `json:"tempo,omitempty"`
	Note     string  `json:"note,omitempty"`
	// Share is the share of the lift's max the weight came from. A weight the
	// athlete typed has none, and is never changed for them (progress.go).
	Share float64 `json:"share,omitempty"`
}

type DailyMetric struct {
	UserID      int     `json:"user_id"`
	Date        string  `json:"date"` // YYYY-MM-DD
	HRVMs       int     `json:"hrv_ms"`
	RestingHR   int     `json:"resting_hr"`
	SleepH      float64 `json:"sleep_h"`
	SleepScore  int     `json:"sleep_score"`
	BodyBattery int     `json:"body_battery_high"`
	StressAvg   int     `json:"stress_avg"`
	// WeightKg is body weight on this date, when a scale reported one. Sparse
	// by nature — most days have none.
	WeightKg   float64 `json:"weight_kg,omitempty"`
	BodyFatPct float64 `json:"body_fat_pct,omitempty"`
	// What Garmin says the day burned, resting included, and the part above
	// resting. 0 when it has not said; today's is so far.
	TotalKcal  float64 `json:"total_kcal,omitempty"`
	ActiveKcal float64 `json:"active_kcal,omitempty"`
}

// LoadPoint is one vector's CTL/ATL/TSB on one day.
type LoadPoint struct {
	Date   string  `json:"date"`
	Vector string  `json:"vector"`
	CTL    float64 `json:"ctl"`
	ATL    float64 `json:"atl"`
	TSB    float64 `json:"tsb"`
	ACWR   float64 `json:"acwr"`
}

type DisciplineFitness struct {
	Date       string  `json:"date"`
	Discipline string  `json:"discipline"`
	Fitness    float64 `json:"fitness"`
}

type PlannedSession struct {
	ID          int    `json:"id"`
	UserID      int    `json:"user_id"`
	PlanID      int    `json:"plan_id"`
	Date        string `json:"date"`
	StartTime   string `json:"start_time"` // HH:MM
	Sport       string `json:"sport"`
	DurationMin int    `json:"duration_min"`
	// DistanceM is the target distance in metres, when the session has one.
	//
	// Zero means the session is prescribed by time alone — strength, and easy
	// runs and rides, which are held to a heart-rate ceiling rather than a
	// distance. Where it is set, matching compares distance instead of
	// elapsed time: a 2,000 m swim with long rests at the wall is still the
	// 2,000 m swim that was planned. See DistanceTargeted.
	DistanceM   float64 `json:"distance_m,omitempty"`
	Intensity   string  `json:"intensity"`
	Title       string  `json:"title"`
	Description string  `json:"description"`
	Rationale   string  `json:"rationale,omitempty"`
	Vectors     Vectors `json:"vectors"`
	// Key marks a session the week is built around; the solver protects
	// these more strongly than filler.
	Key    bool   `json:"key"`
	Status string `json:"status"` // planned | completed | missed | modified | substituted
	// StatusNote is the athlete's own reason for the status — why a session
	// was missed, or what they did instead.
	//
	// Distinct from Rationale, which is why the plan prescribed the session.
	// This is the one input nothing else can supply: "missed, was ill" and
	// "missed, no time" call for opposite responses next week, and the
	// difference is invisible in compliance numbers.
	StatusNote string `json:"status_note,omitempty"`
	// LinkNote is why matching produced the status it did — "Completed, but
	// 37% less load than planned", "Did bike instead of the planned run".
	//
	// Distinct from StatusNote, which is the athlete's own explanation. This
	// one is a measurement the app made and can recompute; overwriting a
	// person's words with it on the next reconcile would be wrong.
	LinkNote string `json:"link_note,omitempty"`
	// SetsNote is how the planned sets went, by the laps. Filled in only when
	// a session is shown (withSetNotes): it is not stored, and neither the
	// status nor the planner goes by it.
	SetsNote string `json:"sets_note,omitempty"`
	// Archived keeps a planned session on record but out of every decision:
	// it is not counted in compliance, not read as last week, not linked to,
	// and not replaced when its week is regenerated.
	Archived bool `json:"archived,omitempty"`
	// Venue is where this session happens — pool, trainer, trail, and so on.
	Venue string `json:"venue,omitempty"`
	// TestKind marks a benchmark test session with the protocol it runs
	// (benchmarks.go). Empty for ordinary training.
	TestKind string `json:"test_kind,omitempty"`
	// Recipe is what the session was made of: the interval set, the way an
	// easy hour is run, the strength movements, as "slot=id" (menu.go).
	Recipe string `json:"recipe,omitempty"`
	// Blocks holds strength work grouped the way it is actually performed.
	// Most lifting here is supersets, so the grouping is structural rather
	// than cosmetic: it changes the time the session takes and how it reads.
	Blocks         []StrengthBlock `json:"blocks,omitempty"`
	SharedWithUser *int            `json:"shared_with_user_id,omitempty"`
	LinkedActivity *int            `json:"linked_activity_id,omitempty"`
	// PlannedDate is where this session was originally scheduled, set only
	// when it has been moved to the day the work was actually done.
	//
	// Linking an activity from a different day moves the session onto that
	// day — otherwise the calendar shows the same training twice, once as a
	// completed plan and once as the activity. Keeping the original date
	// means the move is visible ("planned for Saturday") and reversible when
	// the link is undone.
	//
	// Empty means the session is still where it was planned.
	PlannedDate     string        `json:"planned_date,omitempty"`
	PlannedStrength []StrengthSet `json:"planned_strength,omitempty"`
}

type Plan struct {
	ID          int     `json:"id"`
	UserID      int     `json:"user_id"`
	WeekStart   string  `json:"week_start"`
	GeneratedAt string  `json:"generated_at"`
	Tier        int     `json:"tier"` // 0 manual | 1 solver | 2 adjust | 3 a written week (model or Go)
	Model       string  `json:"model,omitempty"`
	Summary     string  `json:"summary"`
	CostUSD     float64 `json:"cost_usd"`
	Status      string  `json:"status"`
}

type Shift struct {
	ID        int    `json:"id"`
	UserID    int    `json:"user_id"`
	Date      string `json:"date"`
	ShiftType string `json:"shift_type"` // off | day12 | night12 | pto
	StartTime string `json:"start_time,omitempty"`
	EndTime   string `json:"end_time,omitempty"`
	Source    string `json:"source"` // gcal | manual
	Locked    bool   `json:"locked"`
}

type CalendarBlock struct {
	ID        int    `json:"id"`
	UserID    int    `json:"user_id"`
	Date      string `json:"date"`
	StartTime string `json:"start_time"`
	EndTime   string `json:"end_time"`
	Busy      bool   `json:"busy"`
	Label     string `json:"label"`
}

type Event struct {
	ID               int    `json:"id"`
	UserID           int    `json:"user_id"`
	Name             string `json:"name"`
	Kind             string `json:"kind"` // triathlon | run | hunt | strength | other
	Date             string `json:"date"`
	EndDate          string `json:"end_date,omitempty"`
	Priority         string `json:"priority"` // A | B | C
	Location         string `json:"location"`
	AltitudeM        Metres `json:"altitude_m"`
	ArriveDaysBefore int    `json:"arrive_days_before"`
	Notes            string `json:"notes,omitempty"`
	// Review is how it went, in the athlete's words: nil until they say,
	// empty when they had nothing to add. Only SaveEventReview changes it.
	Review *string `json:"review,omitempty"`
	// SubEvents holds per-discipline distances for multi-sport events.
	SubEvents []SubEvent `json:"sub_events,omitempty"`
	// GoalLifts is what a strength event is for; other kinds have times.
	GoalLifts []GoalLift `json:"goal_lifts,omitempty"`
}

// Metres is an integer distance that tolerates a float on the wire.
//
// Altitudes are entered in feet and converted, so the client naturally sends
// 17.0688 for 56 ft. Rejecting that surfaced a raw Go decode error to someone
// filling in a form — the conversion is the client's business, and the server
// should accept the number and round it.
type Metres int

func (m *Metres) UnmarshalJSON(b []byte) error {
	var f float64
	if err := json.Unmarshal(b, &f); err != nil {
		return fmt.Errorf("altitude must be a number: %w", err)
	}
	*m = Metres(math.Round(f))
	return nil
}

func (m Metres) MarshalJSON() ([]byte, error) {
	return json.Marshal(int(m))
}

func (m Metres) Int() int { return int(m) }

type SubEvent struct {
	Discipline string  `json:"discipline"`
	DistanceM  float64 `json:"distance_m"`
	ElevGainM  float64 `json:"elevation_gain_m,omitempty"`
}

// Goal is a training intention that isn't itself a dated event — "get my swim
// CSS under 1:45", "deadlift 180kg", "stay healthy through hunt season". Goals
// can stand alone or attach to an event.
type Goal struct {
	ID          int    `json:"id"`
	UserID      int    `json:"user_id"`
	Name        string `json:"name"`
	Kind        string `json:"kind"` // performance | body_comp | consistency | health | skill
	Discipline  string `json:"discipline,omitempty"`
	TargetDate  string `json:"target_date,omitempty"`
	EventID     *int   `json:"event_id,omitempty"`
	Description string `json:"description,omitempty"`
	// Metric and TargetValue make a goal measurable where that is possible.
	// Plenty of real goals are not, so both are optional.
	Metric       string  `json:"metric,omitempty"`
	TargetValue  float64 `json:"target_value,omitempty"`
	CurrentValue float64 `json:"current_value,omitempty"`
	Unit         string  `json:"unit,omitempty"`
	Priority     string  `json:"priority"` // A | B | C
	Active       bool    `json:"active"`
	CreatedAt    string  `json:"created_at"`
}

type Target struct {
	ID          int    `json:"id"`
	EventID     int    `json:"event_id"`
	Discipline  string `json:"discipline,omitempty"` // empty = overall
	TargetTimeS int    `json:"target_time_s"`
	Version     int    `json:"version"`
	Active      bool   `json:"active"`
}

// Readiness is one discipline's (or overall's) score for an event.
type Readiness struct {
	Discipline     string             `json:"discipline"` // "" = overall
	Score          int                `json:"readiness"`
	TargetTimeS    int                `json:"target_time_s,omitempty"`
	PredictedTimeS int                `json:"predicted_time_s,omitempty"`
	CILowS         int                `json:"ci_low_s,omitempty"`
	CIHighS        int                `json:"ci_high_s,omitempty"`
	DeltaPct       float64            `json:"delta_pct"`
	Components     map[string]float64 `json:"components"`
	Limiter        string             `json:"limiter,omitempty"`
	Note           string             `json:"note,omitempty"`
	Trajectory     string             `json:"trajectory"` // ahead | on_track | behind | at_risk
	AltitudeAdjPct float64            `json:"altitude_adjustment_pct"`
	// TargetDemand is how much of the distance's training the target asks
	// for: 1.35 is 35% more. 0 when there is no target to compare.
	TargetDemand float64 `json:"target_demand,omitempty"`

	// Model review of the formula's output. Both numbers are kept, always:
	// a prediction you cannot decompose into "the formula said X, the model
	// added Y because Z" is one you cannot argue with.
	//
	// Zero means unreviewed — either no model is configured, or the model
	// looked and had nothing to add, which is a good outcome rather than a
	// failure.
	BasePredictedS int    `json:"base_predicted_time_s,omitempty"`
	PredictionAdj  int    `json:"prediction_adjustment_s,omitempty"`
	PredictionNote string `json:"prediction_note,omitempty"`
	BaseScore      int    `json:"base_readiness,omitempty"`
	ScoreNote      string `json:"score_note,omitempty"`
}

type EventReadiness struct {
	Event   Event `json:"event"`
	DaysOut int   `json:"days_out"`
	// Insufficient is set when there is not enough training history to score
	// against. Reporting 14% readiness from no data is worse than reporting
	// nothing: it looks like a measurement.
	Insufficient bool        `json:"insufficient_data"`
	DataNote     string      `json:"data_note,omitempty"`
	Overall      Readiness   `json:"overall"`
	Disciplines  []Readiness `json:"disciplines,omitempty"`
	BiggestLever string      `json:"biggest_lever,omitempty"`
	// Lifts is a strength event's goal lifts, with where each one stands.
	Lifts        []LiftProgress `json:"lifts,omitempty"`
	AltitudeNote string         `json:"altitude_note,omitempty"`
	// PredictionSummary is the model's one-line verdict on whether the
	// formulas' picture is right. Empty when unreviewed.
	PredictionSummary string `json:"prediction_summary,omitempty"`
}

// Warning is an advisory sequence-rule violation. Nothing in the system
// blocks on these — they lower the quality score and surface in the UI.
// See docs/training-model.md §3, Sequence rules.
type Warning struct {
	Rule     string `json:"rule"`
	Severity string `json:"severity"` // mild | moderate | strong
	Message  string `json:"message"`
	Date     string `json:"date,omitempty"`
}

// SolveResult is what the reflow solver returns: always an arrangement,
// plus how good it thinks that arrangement is.
type SolveResult struct {
	Sessions        []PlannedSession `json:"sessions"`
	QualityScore    float64          `json:"quality_score"`
	Warnings        []Warning        `json:"warnings"`
	SuggestEscalate bool             `json:"suggest_escalate"`
	EscalateReason  string           `json:"escalate_reason,omitempty"`
	Explanation     string           `json:"explanation"`
}

// ModelUsage is one model call, recorded for cost accounting.
//
// Written wherever a call is made rather than onto the artefact it produced,
// because the routes that cost the most — a multi-turn onboarding chat on
// Opus with a 32k budget — produce no artefact at all and were therefore
// invisible in the spend report while dominating the bill.
type ModelUsage struct {
	ID           int64   `json:"id"`
	UserID       int     `json:"user_id"`
	Route        string  `json:"route"`
	Provider     string  `json:"provider,omitempty"`
	Model        string  `json:"model,omitempty"`
	InputTokens  int     `json:"input_tokens"`
	OutputTokens int     `json:"output_tokens"`
	CostUSD      float64 `json:"cost_usd"`
	LatencyMs    int     `json:"latency_ms"`
	Stubbed      bool    `json:"stubbed"`
	CreatedAt    string  `json:"created_at"`
}

// FluidIntake is one coaster session: a mug of water or coffee, drunk over a
// while and posted when the device decides the session is over.
//
// SessionID is the device's own id and is the idempotency key — the coaster
// retries from an NVS queue and cannot distinguish "never arrived" from
// "reply lost", so the same session will sometimes be posted twice.
type FluidIntake struct {
	ID        int64  `json:"id"`
	UserID    int    `json:"user_id"`
	SessionID string `json:"session_id"`
	// "water" or "caffeine".
	Kind string `json:"kind"`
	// "coaster", "manual" or "garmin". Kept so Garmin-polled hydration can
	// share this table later without being counted as something we measured.
	Source string `json:"source"`

	// Label is what was drunk, when it was chosen by name; empty otherwise.
	Label string `json:"label,omitempty"`

	VolumeML   float64 `json:"volume_ml"`
	Grams      float64 `json:"grams,omitempty"`
	CaffeineMG float64 `json:"caffeine_mg"`

	StartedAt string `json:"started_at,omitempty"`
	EndedAt   string `json:"ended_at"`
	LocalDate string `json:"local_date"`

	Sips        int     `json:"sips"`
	Refills     int     `json:"refills"`
	DurationS   int     `json:"duration_s"`
	DriftGrams  float64 `json:"drift_grams"`
	BatteryPct  int     `json:"battery_pct,omitempty"`
	Firmware    string  `json:"firmware,omitempty"`
	ClockSynced bool    `json:"clock_synced"`

	GarminPushedAt string `json:"garmin_pushed_at,omitempty"`
	// GarminBeforeML is Garmin's total for the day just before this drink was
	// last sent; nil if it never was.
	GarminBeforeML *float64 `json:"-"`
	CreatedAt      string   `json:"created_at,omitempty"`
}

// DrinkRemoval is a deleted drink's water, to be taken out of Garmin.
type DrinkRemoval struct {
	SessionID, LocalDate string
	VolumeML             float64
	// BeforeML is Garmin's total just before the last try; nil if none.
	BeforeML *float64
	// RemovedAt is empty until Garmin confirms.
	RemovedAt string
}

// FluidDay is one calendar day's totals, which is what the page charts.
//
// WaterML is Garmin's figure when we have one, since that includes water
// logged by hand in the Garmin app as well as what the coaster pushed.
// CoasterWaterML is what we measured ourselves, kept so the page can fall
// back to it — clearly labelled — when Garmin is unreachable.
type FluidDay struct {
	Date            string  `json:"date"`
	WaterML         float64 `json:"water_ml"`
	CoasterWaterML  float64 `json:"coaster_water_ml"`
	WaterFromGarmin bool    `json:"water_from_garmin"`
	// WaterWaitingML is the part of WaterML that Garmin does not hold yet.
	WaterWaitingML float64 `json:"water_waiting_ml"`
	GarminSyncedAt string  `json:"garmin_synced_at,omitempty"`
	CaffeineMG     float64 `json:"caffeine_mg"`
	CoffeeML       float64 `json:"coffee_ml"`
	Drinks         int     `json:"drinks"`
}

// GarminHydrationDay is one day's water total as Garmin holds it.
//
// Kept apart from FluidIntake on purpose: this includes water the coaster
// pushed *and* anything logged by hand in the Garmin app, so treating it as
// intake rows would double-count our own writes.
type GarminHydrationDay struct {
	Date     string  `json:"date"`
	TotalML  float64 `json:"total_ml"`
	SyncedAt string  `json:"synced_at"`
}
