package internal

import (
	"fmt"
	"math"
	"strings"
	"time"
)

// Fitness testing protocols.
//
// Everything else in this app *infers* fitness from training history. A test
// measures it. That matters because the inferred numbers drift: the load model
// says whether you are training more, not whether you got faster, and the race
// predictions are only as good as the reference performances behind them.
//
// A completed test therefore updates AthleteRefs, which feeds straight into
// race prediction and readiness. That is the whole reason this is worth
// building rather than a notes field.
//
// Every formula below is a published protocol with its source noted. Where a
// protocol has known bias — CSS overestimates lactate threshold, Cooper is a
// population regression — that is recorded on the result rather than hidden.

type TestKind string

const (
	TestFTP20     TestKind = "ftp_20"
	TestCSS       TestKind = "css"
	TestRunThresh TestKind = "run_threshold_30"
	TestCooper    TestKind = "cooper_12"
	TestOneRM     TestKind = "one_rm"
	TestRunTT     TestKind = "run_time_trial"
	TestRestingHR TestKind = "resting_hr"
	TestBodyComp  TestKind = "body_comp"
	TestRuckTT    TestKind = "ruck_time_trial"
)

// Protocol describes a test well enough that the UI can present it and a user
// can run it without looking anything up.
type Protocol struct {
	Kind        TestKind    `json:"kind"`
	Name        string      `json:"name"`
	Discipline  string      `json:"discipline"`
	Measures    string      `json:"measures"`
	Duration    string      `json:"duration"`
	Description string      `json:"description"`
	Steps       []string    `json:"steps"`
	Inputs      []TestInput `json:"inputs"`
	// Caveat states the protocol's known limitation. Every field test has one,
	// and hiding it makes the number look more precise than it is.
	Caveat string `json:"caveat"`
	Source string `json:"source"`
	// Updates names the AthleteRefs fields a result writes through to.
	Updates []string `json:"updates,omitempty"`
	// RetestAfterDays is how long before the result is stale enough to matter.
	RetestAfterDays int `json:"retest_after_days"`
	// ValueType is set for custom tests only, so the editor can reopen one
	// with the type it was created with. See CustomProtocol.ValueType.
	ValueType string `json:"value_type,omitempty"`
}

type TestInput struct {
	Key      string `json:"key"`
	Label    string `json:"label"`
	Unit     string `json:"unit"`
	Kind     string `json:"kind"` // duration | number | text
	Hint     string `json:"hint,omitempty"`
	Required bool   `json:"required"`
}

// CustomProtocol is a user-defined test. The built-in catalog covers the
// standard protocols; this covers everything else — a benchmark workout, a
// gym-specific assessment, a repeatable route. The app cannot know the formula,
// so a custom test records what the user measured and charts it.
type CustomProtocol struct {
	ID         int    `json:"id"`
	UserID     int    `json:"user_id"`
	Name       string `json:"name"`
	Discipline string `json:"discipline,omitempty"`
	Measures   string `json:"measures"`
	// ValueType is what kind of quantity the result is: time, distance,
	// weight, reps, pace, power, heart_rate, speed or number. It decides how a result is entered and shown —
	// a time is typed as mm:ss and stored in seconds, not typed as a bare
	// number the athlete has to convert and then cannot read back.
	ValueType string `json:"value_type"`
	// Unit qualifies the value type: mi/km/m/yd/ft for a distance, lb/kg for a
	// weight, free text for a plain number. A time or a rep count has none.
	Unit string `json:"unit"`
	// HigherIsBetter decides which direction the trend colours as improvement.
	// There is no way to infer it — a time going down is progress, a weight
	// going up is progress — so the user says.
	HigherIsBetter  bool     `json:"higher_is_better"`
	Description     string   `json:"description,omitempty"`
	Steps           []string `json:"steps,omitempty"`
	RetestAfterDays int      `json:"retest_after_days"`
	// Kind is "custom_<id>", so results key the same way built-ins do.
	Kind      TestKind `json:"kind"`
	Pinned    bool     `json:"pinned"`
	CreatedAt string   `json:"created_at"`
}

// TestResult is one performed test.
type TestResult struct {
	ID     int                `json:"id"`
	UserID int                `json:"user_id"`
	Kind   TestKind           `json:"kind"`
	Date   string             `json:"date"`
	Inputs map[string]float64 `json:"inputs"`
	// Derived values, computed by the protocol.
	Derived    map[string]float64 `json:"derived"`
	Display    map[string]string  `json:"display"`
	Notes      string             `json:"notes,omitempty"`
	Conditions string             `json:"conditions,omitempty"` // altitude, heat, fatigue
	// Applied records whether this result was written through to AthleteRefs.
	Applied bool   `json:"applied"`
	Caveat  string `json:"caveat,omitempty"`
	// Archived keeps a result on record but out of trends, references and
	// planning — a botched test, one done ill, a value entered wrong.
	Archived bool `json:"archived,omitempty"`
	// FromPR names the PR this result was logged on, when it was not logged
	// as a test. It is read through the PR's link (prs.go), never stored here.
	FromPR string `json:"from_pr,omitempty"`
	prKey  string
}

// notForPredictions says a result is on the test's card only: a race logged on
// a PR that the athlete did not offer to the predictions. A 5K from ten years
// ago says nothing about how today's pace fades.
func (t TestResult) notForPredictions() bool {
	return t.Kind == TestRunTT && t.FromPR != "" && !t.Applied
}

// Protocols is the catalog. Kept as data so the UI can render the whole
// library without knowing anything about individual tests.
var Protocols = []Protocol{
	{
		Kind: TestFTP20, Name: "20-minute FTP test", Discipline: "bike",
		Measures: "Functional threshold power", Duration: "~60 min including warm-up",
		Description: "The standard field estimate of cycling threshold. Twenty minutes " +
			"all-out, then take 95% of the average — the discount accounts for 20 minutes " +
			"being sustainable at slightly above true threshold.",
		Steps: []string{
			"20 min easy warm-up, then 3× 1 min fast spin-ups with 1 min easy",
			"5 min all-out effort to clear the legs, then 10 min easy",
			"20 min time trial — even pacing, hardest sustainable effort",
			"10 min cool-down",
		},
		Inputs: []TestInput{
			{Key: "avg_power_w", Label: "Average power", Unit: "W", Kind: "number", Required: true},
			{Key: "avg_hr", Label: "Average heart rate", Unit: "bpm", Kind: "number"},
		},
		Caveat:  "Pacing skill affects this as much as fitness. A first test is usually low.",
		Source:  "Allen & Coggan; validated against critical power testing",
		Updates: []string{"FTPWatts"}, RetestAfterDays: 42,
	},
	{
		Kind: TestCSS, Name: "Critical Swim Speed", Discipline: "swim",
		Measures: "Threshold swim pace", Duration: "~45 min including warm-up",
		Description: "Two time trials — 400 and 200 — give the pace you can hold " +
			"more or less indefinitely. This is the number every swim interval set " +
			"should be built from.",
		Steps: []string{
			"400 yd easy warm-up with some drill work",
			"400 yd time trial, hard but evenly paced",
			"Easy 200 recovery — at least 5 min",
			"200 yd time trial, all out",
		},
		Inputs: []TestInput{
			{Key: "t400_s", Label: "400 time", Unit: "mm:ss", Kind: "duration", Required: true},
			{Key: "t200_s", Label: "200 time", Unit: "mm:ss", Kind: "duration", Required: true},
		},
		Caveat: "CSS overestimates true lactate threshold by roughly 5%. Fine as a " +
			"training anchor; do not read it as a physiological measurement.",
		Source:  "Wakayoshi et al.; overestimate of MLSS ~5.3%",
		Updates: []string{"SwimCSSPer100S"}, RetestAfterDays: 42,
	},
	{
		Kind: TestRunThresh, Name: "30-minute run threshold", Discipline: "run",
		Measures: "Threshold pace and heart rate", Duration: "~50 min including warm-up",
		Description: "Thirty minutes at the hardest sustainable pace. Average heart " +
			"rate over the final 20 minutes is your threshold HR; average pace is " +
			"threshold pace.",
		Steps: []string{
			"15 min easy warm-up with a few strides",
			"30 min time trial on flat ground or a track, evenly paced",
			"Record average pace, and average HR for the last 20 min only",
			"10 min cool-down",
		},
		Inputs: []TestInput{
			{Key: "distance_mi", Label: "Distance covered", Unit: "mi", Kind: "number", Required: true},
			{Key: "avg_hr_last20", Label: "Avg HR (final 20 min)", Unit: "bpm", Kind: "number"},
		},
		Caveat:  "Heat, altitude, and terrain all shift this. Note the conditions.",
		Source:  "Joe Friel / Daniels lactate threshold field test",
		Updates: []string{"RunRefDistanceM", "RunRefTimeS"}, RetestAfterDays: 42,
	},
	{
		Kind: TestCooper, Name: "Cooper 12-minute run", Discipline: "run",
		Measures: "Estimated VO₂max", Duration: "~30 min including warm-up",
		Description: "Cover as much ground as you can in twelve minutes. Simple, " +
			"brutal, and well correlated with measured VO₂max.",
		Steps: []string{
			"10 min easy warm-up",
			"Run 12 minutes, covering as much distance as possible",
			"Record total distance",
		},
		Inputs: []TestInput{
			{Key: "distance_mi", Label: "Distance in 12 min", Unit: "mi", Kind: "number", Required: true},
		},
		Caveat: "A population regression, not a measurement — expect a few points of " +
			"error against lab testing, and more if you pace it badly.",
		Source:          "Cooper (1968); VO₂max = 35.97·miles − 11.29",
		RetestAfterDays: 56,
	},
	{
		Kind: TestRunTT, Name: "Run time trial", Discipline: "run",
		Measures: "Race-equivalent performance", Duration: "Varies",
		Description: "A hard effort over a known distance. This is the single most " +
			"useful input to race prediction — the Riegel exponent is fitted from " +
			"these, so two or three at different distances materially improve every " +
			"predicted finish time.",
		Steps: []string{
			"Warm up properly — this is a race effort",
			"Run the distance as fast as you can, evenly paced",
			"Record the exact distance and time",
		},
		Inputs: []TestInput{
			{Key: "distance_mi", Label: "Distance", Unit: "mi", Kind: "number", Required: true},
			{Key: "time_s", Label: "Time", Unit: "h:mm:ss", Kind: "duration", Required: true},
		},
		Caveat: "Course profile and conditions matter. A hilly effort is not comparable " +
			"to a flat one.",
		Source:          "Direct measurement",
		Updates:         []string{"RunRefDistanceM", "RunRefTimeS", "RunExponent"},
		RetestAfterDays: 56,
	},
	{
		Kind: TestOneRM, Name: "Estimated 1RM", Discipline: "strength",
		Measures: "Maximal strength", Duration: "~20 min per lift",
		Description: "A set taken close to failure at a known weight estimates your " +
			"one-rep max without the risk of actually attempting one.",
		Steps: []string{
			"Warm up thoroughly with progressively heavier sets",
			"Pick a weight you expect to manage for 3–8 reps",
			"Take the set to within 1 rep of failure",
			"Record the weight and reps completed",
		},
		Inputs: []TestInput{
			{Key: "weight_lb", Label: "Weight", Unit: "lb", Kind: "number", Required: true},
			{Key: "reps", Label: "Reps completed", Unit: "reps", Kind: "number", Required: true},
			{Key: "rpe", Label: "RPE", Unit: "1-10", Kind: "number",
				Hint: "10 = could not have done another rep"},
		},
		Caveat:          "Accuracy falls off above about 8 reps. Below 5 reps it is quite good.",
		Source:          "Epley and Brzycki formulas, averaged",
		RetestAfterDays: 56,
	},
	{
		Kind: TestRuckTT, Name: "Loaded ruck time trial", Discipline: "ruck",
		Measures: "Loaded carrying capacity", Duration: "Varies",
		Description: "A known distance under a known pack weight. The specific test " +
			"for hunting fitness, where the question is not how fast you run but how " +
			"well you move under load over rough ground.",
		Steps: []string{
			"Load the pack to a weight you would actually carry",
			"Cover a known route at a hard but sustainable effort",
			"Record distance, elevation, pack weight, and time",
		},
		Inputs: []TestInput{
			{Key: "distance_mi", Label: "Distance", Unit: "mi", Kind: "number", Required: true},
			{Key: "time_s", Label: "Time", Unit: "h:mm:ss", Kind: "duration", Required: true},
			{Key: "pack_lb", Label: "Pack weight", Unit: "lb", Kind: "number", Required: true},
			{Key: "elev_gain_ft", Label: "Elevation gain", Unit: "ft", Kind: "number"},
		},
		Caveat:          "Only comparable against the same route and pack weight.",
		Source:          "Direct measurement",
		RetestAfterDays: 56,
	},
	{
		Kind: TestRestingHR, Name: "Resting heart rate", Discipline: "",
		Measures: "Autonomic recovery baseline", Duration: "5 min",
		Description: "Measured first thing, before getting up. A rising trend over " +
			"weeks usually means accumulated fatigue before anything else shows it.",
		Steps: []string{
			"Measure immediately on waking, lying down, before coffee",
			"Average over 5 minutes, or take the watch's overnight low",
		},
		Inputs: []TestInput{
			{Key: "bpm", Label: "Resting HR", Unit: "bpm", Kind: "number", Required: true},
		},
		Caveat: "Single readings are noisy. The trend is the signal.",
		Source: "Standard practice", RetestAfterDays: 14,
	},
	{
		Kind: TestBodyComp, Name: "Body composition", Discipline: "",
		Measures: "Weight and body fat", Duration: "5 min",
		Description: "Weight feeds power-to-weight and the ruck load curve directly.",
		Steps:       []string{"Measure at the same time of day, before eating"},
		Inputs: []TestInput{
			{Key: "weight_lb", Label: "Weight", Unit: "lb", Kind: "number", Required: true},
			{Key: "body_fat_pct", Label: "Body fat", Unit: "%", Kind: "number"},
		},
		Caveat: "Consumer body-fat measurements are imprecise; watch the direction, " +
			"not the absolute number.",
		Source:  "Direct measurement",
		Updates: []string{"WeightKg"}, RetestAfterDays: 14,
	},
}

// CustomKind builds the TestKind for a user-defined protocol.
func CustomKind(id int) TestKind { return TestKind(fmt.Sprintf("custom_%d", id)) }

func IsCustom(kind TestKind) bool {
	return len(kind) > 7 && kind[:7] == "custom_"
}

// Custom test value types.
const (
	ValueTime     = "time"
	ValueDistance = "distance"
	ValueWeight   = "weight"
	ValueReps     = "reps"
	ValueNumber   = "number"
	// Pace is time per distance, entered as mm:ss and stored in seconds per
	// unit — "7:45 /mi", not 465.
	ValuePace = "pace"
	// Power, heart rate and speed are the other quantities endurance tests
	// produce. Typed rather than left as a free-text number so the planner
	// can tell a 5-minute power from a heart rate, and use the right one as
	// a target.
	ValuePower     = "power"
	ValueHeartRate = "heart_rate"
	ValueSpeed     = "speed"
)

// customValueTypes lists every type, for validation messages.
var customValueTypes = []string{ValueTime, ValueDistance, ValueWeight, ValueReps,
	ValuePace, ValuePower, ValueHeartRate, ValueSpeed, ValueNumber}

// customUnits lists the units a value type accepts; the first is the default.
// Time and reps take none, and a plain number takes anything.
var customUnits = map[string][]string{
	ValueDistance:  {"mi", "km", "m", "yd", "ft"},
	ValueWeight:    {"lb", "kg"},
	ValuePace:      {"/mi", "/km", "/100yd", "/100m"},
	ValuePower:     {"W"},
	ValueHeartRate: {"bpm"},
	ValueSpeed:     {"mph", "km/h"},
}

// unitFactors converts a stored value into the unit's base for its type —
// metres, kilograms, seconds per metre, metres per second — so a test whose
// unit is changed can have its history converted rather than reinterpreted.
var unitFactors = map[string]map[string]float64{
	ValueDistance: {"mi": metresPerMile, "km": 1000, "m": 1, "yd": metresPerYard, "ft": metresPerFoot},
	ValueWeight:   {"lb": kgPerPound, "kg": 1},
	// Seconds per unit → seconds per metre.
	ValuePace:  {"/mi": 1 / metresPerMile, "/km": 1.0 / 1000, "/100yd": 1 / (100 * metresPerYard), "/100m": 1.0 / 100},
	ValueSpeed: {"mph": metresPerMile / 3600, "km/h": 1000.0 / 3600},
}

// ConvertCustomValue converts a value between two units of the same type.
// ok is false when the units are not convertible.
func ConvertCustomValue(valueType, from, to string, v float64) (float64, bool) {
	if from == to {
		return v, true
	}
	f, ok := unitFactors[valueType]
	if !ok {
		return v, false
	}
	a, okA := f[from]
	b, okB := f[to]
	if !okA || !okB {
		return v, false
	}
	return v * a / b, true
}

// inferValueType reads a value type from the free-text unit that custom tests
// had before types existed. Only units whose stored numbers already mean the
// right thing are mapped — "s" results are seconds, so they read correctly as
// a time — while "min" or anything unrecognised stays a plain number rather
// than having its history reinterpreted.
func inferValueType(unit string) string {
	u := strings.ToLower(strings.TrimSpace(unit))
	switch u {
	case "s", "sec", "secs", "second", "seconds":
		return ValueTime
	case "rep", "reps":
		return ValueReps
	// Stored numbers in these units already mean exactly that quantity, so
	// typing them changes how they read and nothing else.
	case "w", "watt", "watts":
		return ValuePower
	case "bpm":
		return ValueHeartRate
	}
	for vt, units := range customUnits {
		for _, x := range units {
			if u == x {
				return vt
			}
		}
	}
	return ValueNumber
}

// Normalize fills in and checks a custom test's value type and unit. Tests
// saved before types existed get one inferred from their unit. The error is
// for the save path; readers apply it and ignore the error, because a stored
// test has to render whatever it holds.
func (c *CustomProtocol) Normalize() error {
	if c.ValueType == "" {
		c.ValueType = inferValueType(c.Unit)
	}
	c.Unit = strings.TrimSpace(c.Unit)
	switch c.ValueType {
	case ValueTime, ValueReps:
		c.Unit = ""
	case ValueNumber:
	case ValueDistance, ValueWeight, ValuePace, ValuePower, ValueHeartRate, ValueSpeed:
		units := customUnits[c.ValueType]
		if c.Unit == "" {
			c.Unit = units[0]
		}
		for _, u := range units {
			if strings.EqualFold(c.Unit, u) {
				c.Unit = u
				return nil
			}
		}
		return fmt.Errorf("a %s is measured in %s", strings.ReplaceAll(c.ValueType, "_", " "), strings.Join(units, ", "))
	default:
		return fmt.Errorf("value type must be one of %s", strings.Join(customValueTypes, ", "))
	}
	return nil
}

// CustomDisplay renders a custom test's value the way its type reads: a time
// as 17:22 rather than 1042.
func CustomDisplay(c CustomProtocol, v float64) string {
	switch c.ValueType {
	case ValueTime:
		return FormatDuration(int(math.Round(v)))
	case ValueReps:
		return fmt.Sprintf("%g reps", v)
	case ValuePace:
		return fmtPace(v) + " " + c.Unit
	case ValuePower, ValueHeartRate:
		return fmt.Sprintf("%.0f %s", v, c.Unit)
	case ValueSpeed:
		return fmt.Sprintf("%.1f %s", v, c.Unit)
	}
	if c.Unit == "" {
		return fmt.Sprintf("%g", v)
	}
	return fmt.Sprintf("%g %s", v, c.Unit)
}

// ProtocolFromCustom presents a custom test in the same shape as a built-in so
// the UI can render one library rather than two.
func ProtocolFromCustom(c CustomProtocol) Protocol {
	return Protocol{
		Kind: c.Kind, Name: c.Name, Discipline: c.Discipline,
		Measures: c.Measures, Duration: "—",
		Description: c.Description, Steps: c.Steps,
		Inputs:          []TestInput{customInput(c)},
		ValueType:       c.ValueType,
		Caveat:          "Custom test — you define what it measures and how.",
		Source:          "User-defined",
		RetestAfterDays: c.RetestAfterDays,
	}
}

// customInput is the single field a custom test records, shaped by its type
// so the entry form parses a time as a time.
func customInput(c CustomProtocol) TestInput {
	in := TestInput{Key: "value", Label: c.Measures, Unit: c.Unit,
		Kind: "number", Required: true}
	switch c.ValueType {
	case ValueTime:
		in.Kind, in.Unit = "duration", "h:mm:ss"
		in.Hint = "mm:ss, or h:mm:ss for longer efforts"
	case ValueReps:
		in.Unit = "reps"
	case ValuePace:
		in.Kind, in.Hint = "duration", "mm:ss per "+strings.TrimPrefix(c.Unit, "/")
	}
	return in
}

func ProtocolFor(kind TestKind) (Protocol, bool) {
	for _, p := range Protocols {
		if p.Kind == kind {
			return p, true
		}
	}
	return Protocol{}, false
}

// ComputeTest turns raw test inputs into derived values.
//
// Each branch cites the formula it uses. Where a protocol has a known bias, the
// unbiased figure is reported alongside rather than silently applied — the user
// should see both.
func ComputeTest(kind TestKind, in map[string]float64) (map[string]float64, map[string]string) {
	d := map[string]float64{}
	disp := map[string]string{}

	// A custom test has no formula — the measured value is the result.
	if IsCustom(kind) {
		if v, ok := in["value"]; ok {
			d["value"] = v
			disp["value"] = fmt.Sprintf("%g", v)
		}
		return d, disp
	}

	switch kind {
	case TestFTP20:
		// FTP = 95% of 20-minute average power.
		if p := in["avg_power_w"]; p > 0 {
			d["ftp_w"] = math.Round(p * 0.95)
			disp["ftp_w"] = fmt.Sprintf("%.0f W", d["ftp_w"])
			if hr := in["avg_hr"]; hr > 0 {
				d["threshold_hr"] = hr
				disp["threshold_hr"] = fmt.Sprintf("%.0f bpm", hr)
			}
		}

	case TestCSS:
		// CSS velocity = (D2 − D1) / (T2 − T1), the classic two-distance form.
		// Distances are yards here; pace is reported per 100 yd.
		t400, t200 := in["t400_s"], in["t200_s"]
		if t400 > t200 && t200 > 0 {
			velYdPerS := 200.0 / (t400 - t200)
			per100 := 100.0 / velYdPerS
			d["css_per_100yd_s"] = math.Round(per100)
			disp["css_per_100yd_s"] = fmtPace(per100) + " /100yd"
			// CSS overestimates lactate threshold by ~5.3%; report the
			// corrected figure rather than quietly substituting it.
			d["lt_per_100yd_s"] = math.Round(per100 * 1.053)
			disp["lt_per_100yd_s"] = fmtPace(per100*1.053) + " /100yd"
		}

	case TestRunThresh:
		mi := in["distance_mi"]
		if mi > 0 {
			perMile := 1800.0 / mi // 30 min over the distance covered
			d["threshold_pace_s_per_mi"] = math.Round(perMile)
			disp["threshold_pace_s_per_mi"] = fmtPace(perMile) + " /mi"
			if hr := in["avg_hr_last20"]; hr > 0 {
				d["threshold_hr"] = hr
				disp["threshold_hr"] = fmt.Sprintf("%.0f bpm", hr)
			}
		}

	case TestCooper:
		// Cooper (1968): VO2max = 35.97·miles − 11.29.
		if mi := in["distance_mi"]; mi > 0 {
			v := 35.97*mi - 11.29
			d["vo2max"] = math.Round(v*10) / 10
			disp["vo2max"] = fmt.Sprintf("%.1f ml/kg/min", d["vo2max"])
		}

	case TestRunTT:
		mi, t := in["distance_mi"], in["time_s"]
		if mi > 0 && t > 0 {
			perMile := t / mi
			d["pace_s_per_mi"] = math.Round(perMile)
			disp["pace_s_per_mi"] = fmtPace(perMile) + " /mi"
			d["speed_mph"] = math.Round(mi/(t/3600)*100) / 100
			disp["speed_mph"] = fmt.Sprintf("%.2f mph", d["speed_mph"])
		}

	case TestOneRM:
		w, reps := in["weight_lb"], in["reps"]
		if w > 0 && reps > 0 {
			// Epley and Brzycki disagree at the edges; averaging them is more
			// robust than picking a side.
			epley := w * (1 + reps/30)
			brzycki := w * 36 / (37 - reps)
			if reps >= 37 {
				brzycki = epley // Brzycki breaks down at high reps
			}
			est := (epley + brzycki) / 2
			// An RPE below 10 means reps were left in reserve; adjust for them.
			if rpe := in["rpe"]; rpe > 0 && rpe < 10 {
				est *= 1 + (10-rpe)*0.03
			}
			d["one_rm_lb"] = math.Round(est/2.5) * 2.5
			disp["one_rm_lb"] = fmt.Sprintf("%.0f lb", d["one_rm_lb"])
		}

	case TestRuckTT:
		mi, t, pack := in["distance_mi"], in["time_s"], in["pack_lb"]
		if mi > 0 && t > 0 {
			perMile := t / mi
			d["pace_s_per_mi"] = math.Round(perMile)
			disp["pace_s_per_mi"] = fmtPace(perMile) + " /mi"
			if pack > 0 {
				// Work done carrying load over distance and vertical — a
				// crude index, but comparable against itself over time.
				vert := in["elev_gain_ft"]
				d["load_index"] = math.Round((mi*pack + vert*pack/1000) / (t / 3600))
				disp["load_index"] = fmt.Sprintf("%.0f", d["load_index"])
			}
		}

	case TestRestingHR:
		if b := in["bpm"]; b > 0 {
			d["resting_hr"] = b
			disp["resting_hr"] = fmt.Sprintf("%.0f bpm", b)
		}

	case TestBodyComp:
		if w := in["weight_lb"]; w > 0 {
			d["weight_lb"] = w
			disp["weight_lb"] = fmt.Sprintf("%.1f lb", w)
			if bf := in["body_fat_pct"]; bf > 0 {
				d["body_fat_pct"] = bf
				disp["body_fat_pct"] = fmt.Sprintf("%.1f%%", bf)
				d["lean_mass_lb"] = math.Round(w*(1-bf/100)*10) / 10
				disp["lean_mass_lb"] = fmt.Sprintf("%.1f lb", d["lean_mass_lb"])
			}
		}
	}
	return d, disp
}

func fmtPace(seconds float64) string {
	s := int(math.Round(seconds))
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}

// ApplyTestToRefs writes a test result through to the athlete's reference
// performances. This is what makes testing worth doing: race predictions and
// readiness are built on AthleteRefs, so a test immediately improves both.
func ApplyTestToRefs(refs AthleteRefs, t TestResult) (AthleteRefs, []string) {
	var changed []string

	switch t.Kind {
	case TestFTP20:
		if v := t.Derived["ftp_w"]; v > 0 {
			changed = append(changed, fmt.Sprintf("FTP %.0f → %.0f W", refs.FTPWatts, v))
			refs.FTPWatts = v
		}
	case TestCSS:
		// Stored per 100 m internally; the test measures per 100 yd.
		if v := t.Derived["css_per_100yd_s"]; v > 0 {
			per100m := v / 0.9144
			changed = append(changed, fmt.Sprintf("Swim CSS %s → %s /100yd",
				fmtPace(refs.SwimCSSPer100S*0.9144), fmtPace(v)))
			refs.SwimCSSPer100S = per100m
		}
	case TestRunThresh, TestRunTT:
		mi := t.Inputs["distance_mi"]
		secs := t.Inputs["time_s"]
		if t.Kind == TestRunThresh {
			secs = 1800
		}
		if mi > 0 && secs > 0 {
			changed = append(changed, fmt.Sprintf("Run reference → %.2f mi in %s",
				mi, FormatDuration(int(secs))))
			refs.RunRefDistanceM = MilesToMetres(mi)
			refs.RunRefTimeS = secs
		}
	case TestBodyComp:
		if v := t.Derived["weight_lb"]; v > 0 {
			changed = append(changed, fmt.Sprintf("Weight %.0f → %.0f lb",
				KgToPounds(refs.WeightKg), v))
			refs.WeightKg = PoundsToKg(v)
		}
	}
	return refs, changed
}

// FitRiegelExponent fits the Riegel exponent to an athlete's own time trials.
//
// The generic 1.06 is a population average that underestimates the marathon.
// With three or more efforts across distances, a log-log regression gives a
// personal exponent — this is the single biggest improvement available to race
// prediction, and it is why logging time trials matters.
func FitRiegelExponent(results []TestResult) (float64, int, bool) {
	type point struct{ logD, logT float64 }
	var pts []point

	for _, r := range results {
		if r.Kind != TestRunTT || r.notForPredictions() {
			continue
		}
		mi, t := r.Inputs["distance_mi"], r.Inputs["time_s"]
		if mi <= 0 || t <= 0 {
			continue
		}
		pts = append(pts, point{math.Log(mi), math.Log(t)})
	}
	if len(pts) < 3 {
		return riegelExponent, len(pts), false
	}

	// Least squares on log(T) = a + b·log(D); b is the exponent.
	var sx, sy, sxy, sxx float64
	n := float64(len(pts))
	for _, p := range pts {
		sx += p.logD
		sy += p.logT
		sxy += p.logD * p.logT
		sxx += p.logD * p.logD
	}
	denom := n*sxx - sx*sx
	if math.Abs(denom) < 1e-9 {
		return riegelExponent, len(pts), false
	}
	b := (n*sxy - sx*sy) / denom

	// Guard against nonsense from noisy or clustered data. Real exponents sit
	// between about 1.01 and 1.20; anything outside that is a data problem.
	if b < 1.01 || b > 1.20 {
		return riegelExponent, len(pts), false
	}
	return math.Round(b*1000) / 1000, len(pts), true
}

// TestTrend is one metric's history, for charting progress over time.
type TestTrend struct {
	Kind   TestKind `json:"kind"`
	Metric string   `json:"metric"`
	Label  string   `json:"label"`
	Unit   string   `json:"unit"`
	// ValueType says what the numbers are — time, pace, power, weight — so
	// a chart can label its axis "17:30" rather than "1050".
	ValueType string       `json:"value_type"`
	Points    []TrendPoint `json:"points"`
	Change    float64      `json:"change"`
	ChangePct float64      `json:"change_pct"`
	// HigherIsBetter tells the UI which direction is improvement — pace going
	// down is progress, power going up is progress.
	HigherIsBetter bool   `json:"higher_is_better"`
	Direction      string `json:"direction"` // improving | declining | flat
	Stale          bool   `json:"stale"`
	StaleNote      string `json:"stale_note,omitempty"`
}

type TrendPoint struct {
	Date    string  `json:"date"`
	Value   float64 `json:"value"`
	Display string  `json:"display"`
}

var trendMetrics = map[TestKind]struct {
	metric, label, unit string
	higherBetter        bool
}{
	TestFTP20:     {"ftp_w", "FTP", "W", true},
	TestCSS:       {"css_per_100yd_s", "Swim CSS", "/100yd", false},
	TestRunThresh: {"threshold_pace_s_per_mi", "Threshold pace", "/mi", false},
	TestCooper:    {"vo2max", "VO₂max", "ml/kg/min", true},
	TestOneRM:     {"one_rm_lb", "Estimated 1RM", "lb", true},
	TestRuckTT:    {"load_index", "Ruck load index", "", true},
	TestRestingHR: {"resting_hr", "Resting HR", "bpm", false},
	TestBodyComp:  {"weight_lb", "Weight", "lb", false},
}

// standardValueTypes gives the built-in metrics the same value types custom
// tests use, so one chart formats both.
var standardValueTypes = map[TestKind]string{
	TestFTP20:     ValuePower,
	TestCSS:       ValuePace,
	TestRunThresh: ValuePace,
	TestCooper:    ValueNumber,
	TestRuckTT:    ValueNumber,
	TestRestingHR: ValueHeartRate,
	TestBodyComp:  ValueWeight,
}

// BuildTrends turns test history into per-metric series.
//
// customs supplies the metadata for user-defined tests, which have no entry in
// the built-in metric table.
func BuildTrends(results []TestResult, now time.Time, customs []CustomProtocol) []TestTrend {
	customByKind := map[TestKind]CustomProtocol{}
	for _, c := range customs {
		customByKind[c.Kind] = c
	}

	byKind := map[TestKind][]TestResult{}
	for _, r := range results {
		byKind[r.Kind] = append(byKind[r.Kind], r)
	}

	var out []TestTrend
	for kind, rs := range byKind {
		meta, ok := trendMetrics[kind]
		if !ok {
			// Custom tests carry their own metadata.
			c, isCustom := customByKind[kind]
			if !isCustom {
				continue
			}
			meta = struct {
				metric, label, unit string
				higherBetter        bool
			}{"value", c.Name, c.Unit, c.HigherIsBetter}
		}
		// 1RM is per-exercise; a single series across different lifts would be
		// meaningless, so it is handled separately by the caller.
		if kind == TestOneRM {
			continue
		}

		t := TestTrend{
			Kind: kind, Metric: meta.metric, Label: meta.label,
			Unit: meta.unit, HigherIsBetter: meta.higherBetter,
			ValueType: standardValueTypes[kind],
		}
		if c, isCustom := customByKind[kind]; isCustom {
			t.ValueType = c.ValueType
		}
		for _, r := range rs {
			if v, ok := r.Derived[meta.metric]; ok {
				disp := r.Display[meta.metric]
				// Rendered from the type rather than read back, so results
				// logged before the test had a type display correctly too.
				if c, isCustom := customByKind[kind]; isCustom {
					disp = CustomDisplay(c, v)
				}
				t.Points = append(t.Points, TrendPoint{
					Date: r.Date, Value: v, Display: disp,
				})
			}
		}
		if len(t.Points) == 0 {
			continue
		}
		sortTrendPoints(t.Points)

		// Points are sorted by date, so the last is the most recent.
		first, last := t.Points[0].Value, t.Points[len(t.Points)-1].Value
		t.Change = round1(last - first)
		if first != 0 {
			t.ChangePct = round1((last - first) / first * 100)
		}
		improved := last > first
		if !meta.higherBetter {
			improved = last < first
		}
		switch {
		case len(t.Points) < 2 || math.Abs(t.ChangePct) < 1:
			t.Direction = "flat"
		case improved:
			t.Direction = "improving"
		default:
			t.Direction = "declining"
		}

		// Flag a stale result, since a six-month-old FTP is quietly wrong in a
		// way that a missing one is not.
		retestDays := 0
		if p, ok := ProtocolFor(kind); ok {
			retestDays = p.RetestAfterDays
		} else if c, ok := customByKind[kind]; ok {
			retestDays = c.RetestAfterDays
		}
		if retestDays > 0 {
			if d, err := time.Parse("2006-01-02", t.Points[len(t.Points)-1].Date); err == nil {
				age := int(now.Sub(d).Hours() / 24)
				if age > retestDays {
					t.Stale = true
					t.StaleNote = fmt.Sprintf(
						"Last tested %d days ago — %s drifts, and everything built on it drifts with it.",
						age, meta.label)
				}
			}
		}
		out = append(out, t)
	}
	return out
}

func sortTrendPoints(p []TrendPoint) {
	for i := 1; i < len(p); i++ {
		for j := i; j > 0 && p[j].Date < p[j-1].Date; j-- {
			p[j], p[j-1] = p[j-1], p[j]
		}
	}
}

// OneRMTrends handles the per-exercise case that BuildTrends skips.
func OneRMTrends(results []TestResult, now time.Time) map[string][]TrendPoint {
	out := map[string][]TrendPoint{}
	for _, r := range results {
		if r.Kind != TestOneRM {
			continue
		}
		ex := r.Notes
		if ex == "" {
			ex = "Unspecified lift"
		}
		if v, ok := r.Derived["one_rm_lb"]; ok {
			out[ex] = append(out[ex], TrendPoint{
				Date: r.Date, Value: v, Display: r.Display["one_rm_lb"],
			})
		}
	}
	for k := range out {
		sortTrendPoints(out[k])
	}
	return out
}

// DueTests lists protocols worth running, ordered by how overdue they are.
func DueTests(results []TestResult, now time.Time, customs []CustomProtocol) []Protocol {
	all := append([]Protocol(nil), Protocols...)
	for _, c := range customs {
		all = append(all, ProtocolFromCustom(c))
	}
	return dueFrom(all, results, now)
}

func dueFrom(all []Protocol, results []TestResult, now time.Time) []Protocol {
	latest := map[TestKind]string{}
	for _, r := range results {
		if r.Date > latest[r.Kind] {
			latest[r.Kind] = r.Date
		}
	}

	var due []Protocol
	for _, p := range all {
		if p.RetestAfterDays == 0 {
			continue
		}
		last, ok := latest[p.Kind]
		if !ok {
			due = append(due, p) // never tested
			continue
		}
		if d, err := time.Parse("2006-01-02", last); err == nil {
			if int(now.Sub(d).Hours()/24) > p.RetestAfterDays {
				due = append(due, p)
			}
		}
	}
	return due
}
