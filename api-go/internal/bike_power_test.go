package internal

import (
	"math"
	"strings"
	"testing"
)

var boost = BikeSetup{Trainer: "tacx_boost", Level: 2, Known: KnownPower{Level: 2, KmH: 36, Watts: 250},
	Levels: []LevelSince{{Level: 2}}}

func bikeRide(sub string, min int, km float64) Activity {
	return Activity{ID: 1, Sport: "bike", SubSport: sub, DurationS: min * 60, DistanceM: km * 1000}
}

func TestATrainerRideGetsItsPowerFromItsSpeed(t *testing.T) {
	p := ridePower(bikeRide("indoor_cycling", 60, 36), boost, RideEdit{}, 80)
	if p == nil || p.Watts != 250 || p.Source != "trainer" || p.Level != 2 {
		t.Fatalf("at the known point: %+v", p)
	}
	harder := ridePower(bikeRide("indoor_cycling", 60, 36), boost, RideEdit{Level: 3}, 80)
	if harder.Watts <= p.Watts || harder.Level != 3 {
		t.Errorf("a level up at the same speed: %+v", harder)
	}
	if got := boost.watts(boost.speed(171, 2), 2); math.Abs(got-171) > 0.01 {
		t.Errorf("171 W became a speed worth %.1f W", got)
	}
	if p := ridePower(bikeRide("indoor_cycling", 60, 36), BikeSetup{}, RideEdit{}, 80); p != nil {
		t.Errorf("no trainer set up, and still %+v", p)
	}
}

func TestAChangedLevelLeavesOlderRidesAlone(t *testing.T) {
	first := BikeSetup{Trainer: "tacx_boost", Level: 3, Known: boost.Known}
	first.Levels = first.since(BikeSetup{}, "2026-03-10")
	later := first
	later.Level = 4
	later.Levels = later.since(first, "2026-04-01")
	level := func(day string, e RideEdit) int {
		ride := dashActivity(day, "bike", 60)
		ride.SubSport, ride.DistanceM = "indoor_cycling", 30000
		p := ridePower(ride, later, e, 80)
		if p == nil {
			return 0
		}
		return p.Level
	}
	for day, want := range map[string]int{"2026-03-09": 0, "2026-03-10": 3, "2026-03-31": 3, "2026-04-01": 4} {
		if got := level(day, RideEdit{}); got != want {
			t.Errorf("%s: level %d, want %d", day, got, want)
		}
	}
	if got := level("2026-03-09", RideEdit{Level: 2}); got != 2 {
		t.Errorf("an old ride given its level: %d", got)
	}
	// Saving again changes nothing, and a slip put right the same day leaves no trace.
	if again := later.since(later, "2026-05-01"); len(again) != 2 {
		t.Errorf("saved again: %+v", again)
	}
	if back := first.since(later, "2026-04-01"); len(back) != 1 {
		t.Errorf("put back the same day: %+v", back)
	}
}

func TestWhatWasMeasuredOrTypedComesFirst(t *testing.T) {
	a := bikeRide("indoor_cycling", 60, 36)
	a.AvgPower = 180
	if p := ridePower(a, boost, RideEdit{}, 80); p.Watts != 180 || p.Source != "meter" {
		t.Errorf("a power meter: %+v", p)
	}
	if p := ridePower(a, boost, RideEdit{Watts: 200}, 80); p.Watts != 200 || p.Source != "you" {
		t.Errorf("typed in: %+v", p)
	}
}

func TestAnOutdoorEstimateAgreesWithTheRacePrediction(t *testing.T) {
	a := bikeRide("cycling", 0, 40)
	a.ElevGainM = 200
	a.DurationS = int(PredictBike(a.DistanceM, a.ElevGainM, 170, 80))
	p := ridePower(a, boost, RideEdit{}, 80)
	if p == nil || p.Source != "outdoor" || math.Abs(float64(p.Watts)-170/(1-driveLoss)) > 5 {
		t.Errorf("%+v", p)
	}
}

func TestTheKnownPointComesFromTheFTPTest(t *testing.T) {
	ride := dashActivity("2026-03-10", "bike", 60)
	ride.ID, ride.SubSport = 7, "indoor_cycling"
	test := TestResult{Kind: TestFTP20, Date: "2026-03-10", Inputs: map[string]float64{"avg_power_w": 250}, Derived: map[string]float64{"ftp_w": 237}}
	laps := func(int) []Lap {
		return []Lap{{DurationS: 1200, DistanceM: 7000}, {DurationS: 800, DistanceM: 8000}, {DurationS: 400, DistanceM: 4000}, {DurationS: 600, DistanceM: 3000}}
	}
	if k := testedPoint([]TestResult{test}, []Activity{ride}, func(Activity) int { return 2 }, laps); k == nil || k.KmH != 36 || k.Watts != 250 {
		t.Errorf("%+v", k)
	}
	test.Date = "2026-03-01"
	if k := testedPoint([]TestResult{test}, []Activity{ride}, func(Activity) int { return 2 }, laps); k != nil {
		t.Errorf("a ride from another day: %+v", k)
	}
}

func TestATrainerLapIsJudgedOnItsEstimatedPower(t *testing.T) {
	kmh := boost.speed(260, 2)
	lap := func(s, kmh float64) Lap { return Lap{DurationS: s, DistanceM: kmh / 3.6 * s} }
	laps := []Lap{lap(360, 22), lap(180, kmh), lap(180, 20), lap(180, kmh), lap(180, 20), lap(180, 25), lap(360, 20)}
	laps = lapsWithPower(laps, bikeRide("indoor_cycling", 30, 15), boost, RideEdit{})
	views, sets := CompareLaps("bike", "imperial", "- main set, 18 min: 3 × 3 min at VO2 max power (242–274 W), 3 min easy after each.", laps)
	if sets == nil || !strings.Contains(sets.Summary, "2 on target") || !views[1].Estimated {
		t.Errorf("%+v", sets)
	}
}

func TestLightsAndTrafficDoNotSpoilAnOutdoorRide(t *testing.T) {
	plan := "- main set, 24 min: 3 × 5 min at threshold power (207–239 W), 3 min easy after each."
	laps := []Lap{{DurationS: 600, DistanceM: 4000}, {DurationS: 345, DistanceM: 3400}, {DurationS: 200, DistanceM: 1000},
		{DurationS: 300, DistanceM: 3000}, {DurationS: 200, DistanceM: 1000}, {DurationS: 262, DistanceM: 2600}, {DurationS: 700, DistanceM: 4000}}
	if _, s := compareLaps("bike", "imperial", plan, laps, true); !strings.Contains(s.Summary, "3 of 3") || !strings.Contains(s.Summary, "Not judged on watts") {
		t.Errorf("outdoors: %q", s.Summary)
	}
	if _, s := compareLaps("bike", "imperial", plan, laps, false); !strings.Contains(s.Summary, "1 of 3") {
		t.Errorf("on a trainer nothing stops you: %q", s.Summary)
	}
	p := PlannedSession{Sport: "bike", Vectors: Vectors{AerobicLoad: 100}}
	a := bikeRide("cycling", 80, 30)
	a.Vectors.AerobicLoad = 135
	if got, why := deriveStatus(a, p); got != "completed" {
		t.Errorf("a third longer with the stops: %s, %s", got, why)
	}
	a.SubSport = "indoor_cycling"
	if got, _ := deriveStatus(a, p); got != "modified" {
		t.Errorf("a third more on the trainer: %s", got)
	}
}

func TestWattTargetsReadAsSpeedAndHeartRate(t *testing.T) {
	text := "- warm-up, 6 min: easy, 128–171 W.\n- main set, 18 min: 3 × 3 min at VO2 max power (242–274 W), 3 min easy.\n- cool-down, 6 min: 128–171 W."
	g := rideGuide(text, boost, 228, 160, "imperial")
	if len(g) != 2 {
		t.Fatalf("%+v", g)
	}
	says(t, g[0].Trainer, "mph at level 2")
	says(t, g[0].Road, "110–133 bpm")
	says(t, g[1].Road, "effort 9")
	if g := rideGuide(text, BikeSetup{}, 228, 0, "metric"); g[0].Trainer != "" || strings.Contains(g[0].Road, "bpm") {
		t.Errorf("made up a speed or a heart rate: %+v", g[0])
	}
}

func TestATrainerSetupIsChecked(t *testing.T) {
	for want, b := range map[string]BikeSetup{
		"trainer":     {Trainer: "other", Level: 2},
		"level":       {Trainer: "tacx_boost", Level: 11},
		"known speed": {Trainer: "tacx_boost", Level: 2, Known: KnownPower{Level: 2, KmH: 5, Watts: 200}},
		"known watts": {Trainer: "tacx_boost", Level: 2, Known: KnownPower{Level: 2, KmH: 30, Watts: 2000}},
	} {
		if msg := b.validate(); !strings.HasPrefix(msg, want) {
			t.Errorf("%+v: %q", b, msg)
		}
	}
	if msg := boost.validate() + (BikeSetup{}).validate(); msg != "" {
		t.Error(msg)
	}
}
