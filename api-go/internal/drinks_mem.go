package internal

import "sync"

// MemDeletedDrinks keeps deleted drinks in memory, for the demo and the tests.
// The store that embeds it takes the drink itself out of its log.
type MemDeletedDrinks struct {
	mu   sync.Mutex
	list []memDeleted
}

type memDeleted struct {
	uid int
	DrinkRemoval
}

// Remember records a drink that was just deleted.
func (m *MemDeletedDrinks) Remember(f FluidIntake, garminML float64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.list = append(m.list, memDeleted{f.UserID, DrinkRemoval{
		SessionID: f.SessionID, LocalDate: f.LocalDate, VolumeML: garminML}})
}

func (m *MemDeletedDrinks) DrinkDeleted(uid int, sessionID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.find(uid, sessionID) != nil
}

func (m *MemDeletedDrinks) find(uid int, sessionID string) *memDeleted {
	for i := range m.list {
		if m.list[i].uid == uid && m.list[i].SessionID == sessionID {
			return &m.list[i]
		}
	}
	return nil
}

func (m *MemDeletedDrinks) DrinkRemovals(uid int, since string) []DrinkRemoval {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []DrinkRemoval
	for _, d := range m.list {
		if d.uid == uid && d.LocalDate >= since && d.VolumeML > 0 {
			out = append(out, d.DrinkRemoval)
		}
	}
	return out
}

func (m *MemDeletedDrinks) SetRemovalBefore(uid int, sessionID string, totalML float64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if d := m.find(uid, sessionID); d != nil {
		d.BeforeML = &totalML
	}
	return nil
}

func (m *MemDeletedDrinks) MarkRemoved(uid int, sessionID, at string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if d := m.find(uid, sessionID); d != nil {
		d.RemovedAt = at
	}
}
