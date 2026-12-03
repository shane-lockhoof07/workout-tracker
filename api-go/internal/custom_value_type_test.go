package internal

import (
	"testing"
	"time"
)

// Custom tests declare what kind of quantity they record, so a time is entered
// and shown as a time rather than as a bare number of seconds.

func TestTimedCustomTestEntersAndReadsAsTime(t *testing.T) {
	c := CustomProtocol{Name: "Hill repeats", Measures: "Time for 5 reps",
		ValueType: ValueTime, Unit: "whatever"}
	if err := c.Normalize(); err != nil {
		t.Fatal(err)
	}
	if c.Unit != "" {
		t.Errorf("a time carries no unit, got %q", c.Unit)
	}
	in := ProtocolFromCustom(c).Inputs[0]
	if in.Kind != "duration" {
		t.Errorf("input kind = %q, want duration so the form parses mm:ss", in.Kind)
	}
	for secs, want := range map[float64]string{1042: "17:22", 3725: "1:02:05"} {
		if got := CustomDisplay(c, secs); got != want {
			t.Errorf("CustomDisplay(%v) = %q, want %q", secs, got, want)
		}
	}
}

// Tests saved before types existed get one from their unit, but only where the
// stored numbers already mean the right thing.
func TestLegacyUnitInfersValueType(t *testing.T) {
	cases := map[string]string{
		"s": ValueTime, "seconds": ValueTime, "lb": ValueWeight,
		"mi": ValueDistance, "reps": ValueReps,
		// Minutes stored as 17.5 are not 17.5 seconds; leave them alone.
		"min": ValueNumber, "": ValueNumber,
		// Watts and bpm numbers already are watts and bpm: typing them
		// changes how they read, not what they mean.
		"watts": ValuePower, "W": ValuePower, "bpm": ValueHeartRate,
	}
	for unit, want := range cases {
		c := CustomProtocol{Unit: unit}
		c.Normalize()
		if c.ValueType != want {
			t.Errorf("unit %q inferred %q, want %q", unit, c.ValueType, want)
		}
	}
}

func TestDistanceAndWeightUnitsAreChecked(t *testing.T) {
	c := CustomProtocol{ValueType: ValueDistance}
	if err := c.Normalize(); err != nil || c.Unit != "mi" {
		t.Errorf("distance with no unit: unit %q err %v, want mi", c.Unit, err)
	}
	c = CustomProtocol{ValueType: ValueWeight, Unit: "KG"}
	if err := c.Normalize(); err != nil || c.Unit != "kg" {
		t.Errorf("weight in KG: unit %q err %v, want kg", c.Unit, err)
	}
	c = CustomProtocol{ValueType: ValueWeight, Unit: "mi"}
	if err := c.Normalize(); err == nil {
		t.Error("a weight in miles should be rejected")
	}
	c = CustomProtocol{ValueType: "colour"}
	if err := c.Normalize(); err == nil {
		t.Error("an unknown value type should be rejected")
	}
}

// Trend points are rendered from the type, so history logged before the test
// had one reads correctly rather than as the stored "1042".
func TestTrendRendersCustomTimeFromType(t *testing.T) {
	c := CustomProtocol{ID: 7, Kind: CustomKind(7), Name: "Hill", Unit: "s"}
	c.Normalize()
	results := []TestResult{{
		Kind: c.Kind, Date: "2026-09-01",
		Derived: map[string]float64{"value": 1042},
		Display: map[string]string{"value": "1042"},
	}}
	trends := BuildTrends(results, time.Date(2026, 9, 20, 0, 0, 0, 0, time.UTC),
		[]CustomProtocol{c})
	if len(trends) != 1 || trends[0].Points[0].Display != "17:22" {
		t.Fatalf("trend display = %+v, want 17:22", trends)
	}
	if got := withCustomDisplay(results, []CustomProtocol{c}); got[0].Display["value"] != "17:22" {
		t.Errorf("result display = %q, want 17:22", got[0].Display["value"])
	}
}
