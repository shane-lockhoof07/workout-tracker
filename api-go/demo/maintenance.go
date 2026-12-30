package demo

import (
	"time"

	"workout-tracker/internal"
)

// NewMaintenance is Jordan's: a chain, goggles, and tires looked at by the
// calendar. The demo has no Garmin gear, so the chain counts every ride.
func NewMaintenance(now time.Time, liveUsers map[int]bool) *internal.MemMaintenance {
	m := internal.NewMemMaintenance()
	if liveUsers[1] {
		return m
	}
	// Above the demo store's own ids and the PRs'.
	id := 9_100_000
	add := func(x internal.MaintenanceItem, daysAgo int) {
		id++
		x.ID, x.Indoor = id, true
		x.Since = now.AddDate(0, 0, -daysAgo)
		m.SaveMaintenanceItem(1, x)
	}
	add(internal.MaintenanceItem{Name: "Clean and grease the chain", Measure: "distance", Every: internal.MilesToMetres(150),
		Sport: "bike", Notes: "Degrease, dry, one drop of lube per link, wipe off the rest."}, 24)
	add(internal.MaintenanceItem{Name: "Defog the goggles", Measure: "sessions", Every: 2, Sport: "swim"}, 15)
	add(internal.MaintenanceItem{Name: "Check tires and brake pads", Measure: "days", Every: 60}, 20)
	return m
}
