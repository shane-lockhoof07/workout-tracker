package internal

import "testing"

func TestPackFactorScalesWithBodyweight(t *testing.T) {
	// Why body weight matters beyond the chart: the same pack is a heavier
	// relative load on a lighter athlete, and this multiplier feeds every
	// ruck's structural cost.
	light := packFactor(20, 60)
	heavy := packFactor(20, 90)
	if light <= heavy {
		t.Errorf("a 20kg pack should load a 60kg athlete more than a 90kg one: %v vs %v",
			light, heavy)
	}
	// 1 + 1.8*(20/80) = 1.45
	if got := packFactor(20, 80); got < 1.44 || got > 1.46 {
		t.Errorf("packFactor(20, 80) = %v, want about 1.45", got)
	}
}

func TestPackFactorIsSafeWithNoBodyweight(t *testing.T) {
	// A missing weight must not divide by zero or inflate the load — before
	// Garmin supplied one, this was the common case.
	if got := packFactor(20, 0); got != 1.0 {
		t.Errorf("packFactor with no bodyweight = %v, want 1.0", got)
	}
	if got := packFactor(0, 80); got != 1.0 {
		t.Errorf("packFactor with no pack = %v, want 1.0", got)
	}
}

func TestStaleWeightSkewsRuckLoad(t *testing.T) {
	// The practical consequence of never fetching weight: an athlete who has
	// changed by 10kg scores every ruck against the wrong denominator.
	assumed := packFactor(20, 70) // stale figure
	actual := packFactor(20, 80)  // what they weigh now
	diff := (assumed - actual) / actual * 100
	if diff < 3 {
		t.Errorf("a 10kg error should move the load factor meaningfully; got %.1f%%", diff)
	}
}
