package demo

import (
	"context"
	"errors"
	"sort"
	"sync"
	"time"

	"workout-tracker/internal"
)

// MemAuth is an in-memory internal.AuthStore for the demo and for local runs
// without a database. Nothing survives a restart.
type MemAuth struct {
	mu       sync.Mutex
	store    *MemStore
	accounts map[int]*memAccount
	sessions map[string]memSession
	audit    []internal.AuditEntry
}

type memAccount struct {
	internal.Account
	hash string
}

type memSession struct {
	uid             int
	expires, seenAt time.Time
}

// NewMemAuth gives every user of the demo store an account with the same
// password hash (an empty hash means nobody can sign in).
func NewMemAuth(store *MemStore, hash string) *MemAuth {
	m := &MemAuth{store: store, accounts: map[int]*memAccount{}, sessions: map[string]memSession{}}
	for _, u := range store.Users() {
		m.accounts[u.ID] = &memAccount{Account: internal.Account{
			ID: u.ID, Username: u.Username, Name: u.Name, Admin: u.Role == "admin",
			Active: true, PasswordSet: hash != ""}, hash: hash}
	}
	return m
}

var _ internal.AuthStore = (*MemAuth)(nil)

func (m *MemAuth) PasswordHash(_ context.Context, username string) (int, string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, a := range m.accounts {
		if a.Username == username {
			return a.ID, a.hash, a.Active, nil
		}
	}
	return 0, "", false, internal.ErrNotFound
}

func (m *MemAuth) Account(_ context.Context, id int) (internal.Account, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if a, ok := m.accounts[id]; ok {
		return a.Account, nil
	}
	return internal.Account{}, internal.ErrNotFound
}

func (m *MemAuth) Accounts(_ context.Context) ([]internal.Account, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]internal.Account, 0, len(m.accounts))
	for _, a := range m.accounts {
		out = append(out, a.Account)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (m *MemAuth) CreateAccount(_ context.Context, username, name string, admin bool, hash string) (int, error) {
	m.mu.Lock()
	for _, a := range m.accounts {
		if a.Username == username {
			m.mu.Unlock()
			return 0, internal.ErrUsernameTaken
		}
	}
	m.mu.Unlock()
	id := m.store.NextID()
	role := "member"
	if admin {
		role = "admin"
	}
	m.store.addUser(internal.User{ID: id, Username: username, Name: name, Role: role,
		Timezone: time.Local.String(), Units: "imperial", Experience: "recreational"})
	m.mu.Lock()
	defer m.mu.Unlock()
	m.accounts[id] = &memAccount{Account: internal.Account{ID: id, Username: username, Name: name,
		Admin: admin, Active: true, PasswordSet: hash != ""}, hash: hash}
	return id, nil
}

func (m *MemAuth) update(id int, f func(*memAccount)) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.accounts[id]
	if !ok {
		return internal.ErrNotFound
	}
	f(a)
	return nil
}

func (m *MemAuth) SetPassword(_ context.Context, id int, hash string) error {
	return m.update(id, func(a *memAccount) { a.hash, a.PasswordSet = hash, hash != "" })
}
func (m *MemAuth) SetAdmin(_ context.Context, id int, admin bool) error {
	return m.update(id, func(a *memAccount) { a.Admin = admin })
}
func (m *MemAuth) SetActive(_ context.Context, id int, active bool) error {
	return m.update(id, func(a *memAccount) { a.Active = active })
}
func (m *MemAuth) SetName(_ context.Context, id int, name string) error {
	return m.update(id, func(a *memAccount) { a.Name = name })
}
func (m *MemAuth) TouchLogin(_ context.Context, id int, at time.Time) error {
	return m.update(id, func(a *memAccount) { t := at; a.LastLogin = &t })
}

func (m *MemAuth) CreateSession(_ context.Context, h string, uid int, _ string, now, expires time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sessions[h] = memSession{uid: uid, expires: expires, seenAt: now}
	return nil
}

func (m *MemAuth) Session(_ context.Context, h string) (int, time.Time, time.Time, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sessions[h]
	if !ok || m.accounts[s.uid] == nil || !m.accounts[s.uid].Active {
		return 0, time.Time{}, time.Time{}, internal.ErrNotFound
	}
	return s.uid, s.expires, s.seenAt, nil
}

func (m *MemAuth) TouchSession(_ context.Context, h string, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s, ok := m.sessions[h]; ok {
		s.seenAt = at
		m.sessions[h] = s
	}
	return nil
}

func (m *MemAuth) DeleteSession(_ context.Context, h string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.sessions, h)
	return nil
}

func (m *MemAuth) DeleteSessions(_ context.Context, uid int, keep string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for h, s := range m.sessions {
		if s.uid == uid && h != keep {
			delete(m.sessions, h)
		}
	}
	return nil
}

func (m *MemAuth) Audit(_ context.Context, e internal.AuditEntry) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	e.ID = int64(len(m.audit) + 1)
	m.audit = append(m.audit, e)
	// Bounded: the demo runs for weeks between restarts.
	if len(m.audit) > 2000 {
		m.audit = m.audit[len(m.audit)-1000:]
	}
	return nil
}

func (m *MemAuth) AuditLog(_ context.Context, limit int) ([]internal.AuditEntry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []internal.AuditEntry{}
	for i := len(m.audit) - 1; i >= 0 && len(out) < limit; i-- {
		out = append(out, m.audit[i])
	}
	return out, nil
}

// The demo has no devices: the intake port is not served there.
func (m *MemAuth) CreateDevice(context.Context, int, string, string) (int, error) {
	return 0, errDemo
}
func (m *MemAuth) Devices(context.Context, int) ([]internal.Device, error) {
	return []internal.Device{}, nil
}
func (m *MemAuth) DeleteDevice(context.Context, int, int) error { return internal.ErrNotFound }
func (m *MemAuth) DeviceByToken(context.Context, string) (int, int, error) {
	return 0, 0, internal.ErrNotFound
}
func (m *MemAuth) TouchDevice(context.Context, int, time.Time) error { return nil }

// Nor connected apps: the feed is on the same port.
func (m *MemAuth) CreateAppToken(context.Context, int, string, string) (int, error) {
	return 0, errDemo
}
func (m *MemAuth) AppTokens(context.Context, int) ([]internal.AppToken, error) {
	return []internal.AppToken{}, nil
}
func (m *MemAuth) DeleteAppToken(context.Context, int, int) error { return internal.ErrNotFound }
func (m *MemAuth) AppByToken(context.Context, string) (int, int, error) {
	return 0, 0, internal.ErrNotFound
}
func (m *MemAuth) TouchAppToken(context.Context, int, time.Time) error { return nil }

var errDemo = errors.New("not available in the demo")
