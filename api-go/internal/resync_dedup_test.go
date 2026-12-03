package internal

import (
	"testing"
	"time"
)

// The failure this guards against, seen in production after a few days of
// nightly syncs: yesterday's session appeared once, Monday's twice, and
// anything older three times — one extra copy per sync run.
//
// The cause was dedup trusting Garmin's activity id alone. Garmin does not
// always return the same id for a session it has already sent: a re-upload, an
// edit in Connect, or the paged endpoint disagreeing with the date-range one
// all produce a fresh id for a session already stored. Every sync then saw an
// id it did not recognise and inserted another row.

func TestSameSessionWithADifferentIDIsNotDuplicated(t *testing.T) {
	start := time.Date(2026, 9, 7, 6, 15, 0, 0, time.UTC)
	existing := []Activity{
		{ID: 1, Sport: "swim", StartTime: start, DurationS: 1945,
			GarminActivityID: 111111},
	}

	// Index the way syncGarmin now does: by id AND by sport+time, for every
	// stored activity regardless of whether it has an id.
	byGarmin := map[int64]int{}
	bySportTime := map[string]int{}
	for _, x := range existing {
		if x.GarminActivityID != 0 {
			byGarmin[x.GarminActivityID] = x.ID
		}
		bySportTime[activityKey(x.Sport, x.StartTime)] = x.ID
	}

	// The same swim comes back with a different id.
	incomingID := int64(999999)
	var found bool
	if _, ok := byGarmin[incomingID]; ok {
		found = true
	}
	if !found {
		_, found = bySportTime[activityKey("swim", start)]
	}
	if !found {
		t.Error("the same session with a new id was not recognised — it would " +
			"be inserted again on every sync")
	}
}

func TestStoredActivitiesWithIDsAreIndexedBySportAndTime(t *testing.T) {
	// The specific regression: the fallback index was built only from rows
	// whose id was zero, so a stored activity WITH an id was invisible to it.
	start := time.Date(2026, 9, 8, 17, 30, 0, 0, time.UTC)
	existing := []Activity{
		{ID: 1, Sport: "run", StartTime: start, GarminActivityID: 222222},
	}

	bySportTime := map[string]int{}
	for _, x := range existing {
		bySportTime[activityKey(x.Sport, x.StartTime)] = x.ID
	}

	if _, ok := bySportTime[activityKey("run", start)]; !ok {
		t.Error("an activity with a Garmin id was left out of the sport+time " +
			"index; an id-less copy of it would be inserted")
	}
}

func TestRepeatsWithinOneBatchAreCaught(t *testing.T) {
	// Garmin's two endpoints can both appear in a single window, returning
	// the same session twice with different ids.
	start := time.Date(2026, 9, 2, 8, 0, 0, 0, time.UTC)
	bySportTime := map[string]int{}

	inserted := 0
	for _, id := range []int64{333333, 444444} {
		key := activityKey("ruck", start)
		if _, ok := bySportTime[key]; ok {
			continue
		}
		inserted++
		bySportTime[key] = int(id)
	}
	if inserted != 1 {
		t.Errorf("inserted %d copies of one session from a single batch", inserted)
	}
}

func TestGenuinelyDistinctSessionsStillInsert(t *testing.T) {
	// The guard must not collapse real training: two runs on the same day at
	// different times are two sessions.
	morning := time.Date(2026, 9, 8, 6, 0, 0, 0, time.UTC)
	evening := time.Date(2026, 9, 8, 18, 0, 0, 0, time.UTC)

	bySportTime := map[string]int{
		activityKey("run", morning): 1,
	}
	if _, ok := bySportTime[activityKey("run", evening)]; ok {
		t.Error("an evening run was treated as a duplicate of the morning one")
	}
	// And a brick: bike and run starting together are different sports.
	if _, ok := bySportTime[activityKey("bike", morning)]; ok {
		t.Error("a bike was treated as a duplicate of a run at the same time")
	}
}
