package internal

import (
	"testing"
	"time"
)

// The block's length is not a setting — it is however many weeks remain before
// the event. That is the property worth protecting.

var blockNow = time.Date(2026, 9, 7, 12, 0, 0, 0, time.UTC) // a Monday

func testUser() User {
	return User{ID: 1, Name: "Test", Experience: "experienced", TypicalWeeklyHours: 10}
}

// Weeks run Sunday to Saturday, so the block opens on Sunday 6 September —
// the day before blockNow. A Monday event therefore falls in the week after
// the last whole one, which is why each of these is one more than the plain
// difference in weeks suggests. The taper lands on the week containing the
// event, which is the property that actually matters.
func TestBlockLengthComesFromTheEventDate(t *testing.T) {
	for _, c := range []struct {
		date      string
		wantWeeks int
	}{
		{"2026-10-05", 5},
		{"2026-11-30", 13},
		{"2026-12-28", 17},
	} {
		ev := &Event{ID: 1, Name: "Race", Kind: "run", Date: c.date}
		b, err := BuildBlock(testUser(), ev, 6, 10, blockNow)
		if err != nil {
			t.Fatal(err)
		}
		if len(b.Weeks) != c.wantWeeks {
			t.Errorf("event on %s produced %d weeks, want %d",
				c.date, len(b.Weeks), c.wantWeeks)
		}
	}
}

func TestBlockEndsWithATaper(t *testing.T) {
	ev := &Event{ID: 1, Name: "70.3", Kind: "triathlon_70.3", Date: "2026-11-30"}
	b, _ := BuildBlock(testUser(), ev, 6, 12, blockNow)

	last := b.Weeks[len(b.Weeks)-1]
	if last.Phase != PhaseTaper {
		t.Errorf("block ends in %s, not a taper", last.Phase)
	}
	// Taper volume must actually fall.
	peak := 0.0
	for _, w := range b.Weeks {
		if w.Hours > peak {
			peak = w.Hours
		}
	}
	if last.Hours >= peak {
		t.Errorf("final week is %.1fh against a peak of %.1fh — that is not a taper",
			last.Hours, peak)
	}
}

// A 140.6 needs longer to shed fatigue than a 10k.
func TestTaperLengthVariesByEvent(t *testing.T) {
	long := taperWeeks(&Event{Kind: "triathlon_140.6"})
	short := taperWeeks(&Event{Kind: "run"})
	if long <= short {
		t.Errorf("140.6 taper (%d) is not longer than a run taper (%d)", long, short)
	}
}

func TestEveryFourthWeekIsRecovery(t *testing.T) {
	ev := &Event{ID: 1, Name: "Race", Kind: "run", Date: "2026-12-28"}
	b, _ := BuildBlock(testUser(), ev, 6, 12, blockNow)

	// The last build week is the peak and is never a recovery week, however
	// the fours fall — otherwise the block's biggest week gets the 0.7
	// recovery multiplier and ends up lighter than the taper after it.
	lastBuild := 0
	for _, w := range b.Weeks {
		if w.Phase != PhaseTaper {
			lastBuild = w.Index
		}
	}

	for _, w := range b.Weeks {
		if w.Phase == PhaseTaper {
			continue
		}
		wantRecovery := w.Index%4 == 0 && w.Index != lastBuild
		if w.Recovery != wantRecovery {
			t.Errorf("week %d recovery=%v, want %v", w.Index, w.Recovery, wantRecovery)
		}
		if w.Recovery {
			// A recovery week that is not lighter is not a recovery week.
			prev := b.Weeks[w.Index-2]
			if w.Hours >= prev.Hours {
				t.Errorf("recovery week %d is %.1fh vs %.1fh the week before",
					w.Index, w.Hours, prev.Hours)
			}
		}
	}
}

func TestVolumeBuildsTowardPeak(t *testing.T) {
	ev := &Event{ID: 1, Name: "Race", Kind: "run", Date: "2026-11-30"}
	b, _ := BuildBlock(testUser(), ev, 5, 11, blockNow)

	if b.Weeks[0].Hours > 6 {
		t.Errorf("block opens at %.1fh, well above the starting 5h", b.Weeks[0].Hours)
	}
	peak := 0.0
	for _, w := range b.Weeks {
		if w.Hours > peak {
			peak = w.Hours
		}
	}
	if peak < 10 {
		t.Errorf("block peaks at %.1fh, never approaching the 11h target", peak)
	}
}

func TestBlockWithoutAnEventIsShort(t *testing.T) {
	b, err := BuildBlock(testUser(), nil, 6, 9, blockNow)
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Weeks) != 4 {
		t.Errorf("event-less block is %d weeks, want 4 — anything longer is a guess",
			len(b.Weeks))
	}
}

func TestPastEventIsRejected(t *testing.T) {
	ev := &Event{ID: 1, Name: "Gone", Kind: "run", Date: "2026-01-01"}
	if _, err := BuildBlock(testUser(), ev, 6, 10, blockNow); err == nil {
		t.Error("a block was built toward an event that has already happened")
	}
}

// Beyond about six months the later weeks are fiction; the block is capped.
func TestVeryDistantEventIsCapped(t *testing.T) {
	ev := &Event{ID: 1, Name: "Far", Kind: "run", Date: "2028-01-01"}
	b, _ := BuildBlock(testUser(), ev, 6, 10, blockNow)
	if len(b.Weeks) > 26 {
		t.Errorf("block is %d weeks; it should be capped at 26", len(b.Weeks))
	}
}

func TestCurrentWeekLookup(t *testing.T) {
	ev := &Event{ID: 1, Name: "Race", Kind: "run", Date: "2026-11-30"}
	b, _ := BuildBlock(testUser(), ev, 6, 10, blockNow)

	if w := b.CurrentWeek("2026-09-09"); w == nil || w.Index != 1 {
		t.Errorf("mid-week-1 lookup returned %v", w)
	}
	if w := b.CurrentWeek("2025-01-01"); w != nil {
		t.Error("a date outside the block returned a week")
	}
}

// The peak week must be the hardest week of the block. It sounds like a
// tautology and is not: when the build phase is a multiple of four, the peak
// week is also an "every fourth week" recovery week, and the multiplier used
// to leave it lighter than the taper that follows.
func TestPeakWeekIsNeverLighterThanTheTaper(t *testing.T) {
	// 2026-10-05 gives a four-week build, which is the colliding case.
	for _, date := range []string{"2026-10-05", "2026-11-30", "2026-12-28"} {
		ev := &Event{ID: 1, Name: "Race", Kind: "run", Date: date}
		b, err := BuildBlock(testUser(), ev, 6, 10, blockNow)
		if err != nil {
			t.Fatal(err)
		}

		// The last build week specifically, not the largest of them: taking
		// the maximum would let a healthy week 3 hide a week 4 that the
		// recovery multiplier had collapsed, which is the actual bug.
		var lastBuild, firstTaper float64
		for _, w := range b.Weeks {
			if w.Phase == PhaseTaper {
				if firstTaper == 0 {
					firstTaper = w.Hours
				}
				continue
			}
			lastBuild = w.Hours
		}
		if firstTaper > 0 && lastBuild <= firstTaper {
			t.Errorf("%s: the peak week is %.1fh, not above the taper's %.1fh",
				date, lastBuild, firstTaper)
		}
	}
}
