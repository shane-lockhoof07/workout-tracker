package demo

import "workout-tracker/internal"

// Reading from memory cannot fail or stop half way.

func (m *MemStore) ReadActivities(uid int) ([]internal.Activity, error) {
	return m.Activities(uid), nil
}
func (m *MemStore) ReadSessions(uid int) ([]internal.PlannedSession, error) {
	return m.Sessions(uid), nil
}
func (m *MemStore) ReadMetrics(uid int) ([]internal.DailyMetric, error) { return m.Metrics(uid), nil }
func (m *MemStore) ReadBlocks(uid int) ([]internal.CalendarBlock, error) {
	return m.Blocks(uid), nil
}
func (m *MemStore) ReadTests(uid int) ([]internal.TestResult, error) { return m.Tests(uid), nil }
func (m *MemStore) ReadArchivedTests(uid int) ([]string, error)      { return m.ArchivedTests(uid), nil }
func (m *MemStore) ReadCustomProtocols(uid int) ([]internal.CustomProtocol, error) {
	return m.CustomProtocols(uid), nil
}
func (m *MemStore) ReadRefs(uid int) (internal.AthleteRefs, error) { return m.Refs(uid), nil }
func (m *MemStore) ReadPreferences(uid int) (internal.PlanPreferences, error) {
	return m.Preferences(uid), nil
}
func (m *MemStore) ReadBikeSetup(uid int) (internal.BikeSetup, error) { return m.BikeSetup(uid), nil }
