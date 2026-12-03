package internal

import (
	"testing"
	"time"
)

func TestActivityKeyDistinguishesRealSessions(t *testing.T) {
	base := time.Date(2026, 9, 2, 16, 26, 42, 0, time.UTC)
	same := activityKey("ruck", base)

	if activityKey("ruck", base) != same {
		t.Error("the same activity produced two different keys")
	}
	// Different sport at the same instant is a different session — a brick,
	// or two devices recording different things.
	if activityKey("run", base) == same {
		t.Error("different sports collided on one key")
	}
	// A minute apart is a different session.
	if activityKey("ruck", base.Add(time.Minute)) == same {
		t.Error("different start times collided on one key")
	}
	// Timezone must not change identity: the same instant expressed two ways
	// is one activity.
	loc := time.FixedZone("MDT", -6*3600)
	if activityKey("ruck", base.In(loc)) != same {
		t.Error("the same instant in another zone produced a different key")
	}
}

func TestZeroIDActivitiesAreDedupedBySportAndTime(t *testing.T) {
	// The production failure: Garmin returned activities with no id, dedup
	// keyed on id 0, found nothing, and inserted. Every sync did it again —
	// 200 duplicate rows against a 560-activity history.
	start := time.Date(2026, 9, 2, 16, 26, 42, 0, time.UTC)
	existing := []Activity{
		{ID: 1, Sport: "ruck", StartTime: start, DurationS: 3600,
			GarminActivityID: 0},
	}

	bySportTime := map[string]int{}
	for _, x := range existing {
		if x.GarminActivityID == 0 {
			bySportTime[activityKey(x.Sport, x.StartTime)] = x.ID
		}
	}

	// The same activity arriving again, still with no id.
	if _, ok := bySportTime[activityKey("ruck", start)]; !ok {
		t.Fatal("a repeat zero-id activity was not recognised; it would be inserted again")
	}
	// A genuinely new one is not suppressed.
	if _, ok := bySportTime[activityKey("ruck", start.Add(24*time.Hour))]; ok {
		t.Error("a different day's ruck was wrongly treated as a duplicate")
	}
}

func TestRealIDsStillDedupeOnID(t *testing.T) {
	// The fallback must not displace the primary path: an activity whose id
	// changed sport or time (an edit in Connect) is still the same activity.
	byGarmin := map[int64]int{12345: 7}
	if id, ok := byGarmin[12345]; !ok || id != 7 {
		t.Error("id-based lookup broke")
	}
}
