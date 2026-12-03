package internal

import (
	"testing"
	"time"
)

func TestPeakExceedsTypicalVolume(t *testing.T) {
	// The bug: peak was set to TypicalWeeklyHours outright, so a block
	// "built" to exactly what the athlete already does every week. Alex's
	// 70.3 block peaked at 8h against a typical 8h.
	user := User{ID: 2, Experience: "experienced", TypicalWeeklyHours: 8}
	ev := &Event{Name: "70.3", Kind: "triathlon_70.3", Date: "2026-11-29"}
	now := time.Date(2026, 8, 31, 6, 0, 0, 0, time.UTC)

	// Peak is computed by the caller; assert the multiplier is a real step up.
	peak := round1(user.TypicalWeeklyHours * peakMultiplier)
	if peak <= user.TypicalWeeklyHours {
		t.Fatalf("peak %.1f does not exceed typical %.1f", peak, user.TypicalWeeklyHours)
	}

	b, err := BuildBlock(user, ev, 6, peak, now)
	if err != nil {
		t.Fatal(err)
	}
	maxWeek := 0.0
	for _, w := range b.Weeks {
		if w.Hours > maxWeek {
			maxWeek = w.Hours
		}
	}
	if maxWeek <= user.TypicalWeeklyHours {
		t.Errorf("the biggest week is %.1fh against a typical %.1fh — that is "+
			"maintenance, not a build", maxWeek, user.TypicalWeeklyHours)
	}
}

func TestPeakMultiplierIsAStepNotALeap(t *testing.T) {
	// Big enough to matter, small enough to reach.
	if peakMultiplier <= 1.1 {
		t.Errorf("peakMultiplier %.2f is not a meaningful build", peakMultiplier)
	}
	if peakMultiplier > 1.5 {
		t.Errorf("peakMultiplier %.2f asks for a jump most athletes cannot absorb",
			peakMultiplier)
	}
}

func TestThinHistoryDoesNotSetTheStartingVolume(t *testing.T) {
	// An athlete whose Garmin never connected has a near-zero trailing
	// average. Planning from it produced 4-hour base weeks for a 70.3.
	//
	// The threshold is what protects against that.
	if minSessionsToTrustVolume < 4 {
		t.Errorf("minSessionsToTrustVolume %d is too low to distinguish a "+
			"quiet month from a broken sync", minSessionsToTrustVolume)
	}

	// Two sessions in four weeks is not a training history.
	if 2 >= minSessionsToTrustVolume {
		t.Error("two activities in a month would be treated as reliable")
	}
	// Three a week clearly is.
	if 12 < minSessionsToTrustVolume {
		t.Error("twelve activities in a month would be treated as unreliable")
	}
}

func TestABlockStillRampsFromWhereTheyAre(t *testing.T) {
	// The fix must not overshoot in the other direction: someone genuinely
	// training 4 hours should not be handed a block starting at 10.
	user := User{Experience: "recreational", TypicalWeeklyHours: 5}
	ev := &Event{Name: "10k", Kind: "run", Date: "2026-11-29"}
	now := time.Date(2026, 8, 31, 6, 0, 0, 0, time.UTC)

	b, err := BuildBlock(user, ev, 4, round1(5*peakMultiplier), now)
	if err != nil {
		t.Fatal(err)
	}
	if b.Weeks[0].Hours > 5 {
		t.Errorf("week one is %.1fh for someone doing 4 — that is not a ramp",
			b.Weeks[0].Hours)
	}
}
