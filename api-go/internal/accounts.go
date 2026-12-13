package internal

import (
	"context"
	"errors"
	"time"
)

// Account is a user as sign-in sees them. The training profile (User) stays
// separate: nothing that edits a profile can change a role or a password.
type Account struct {
	ID          int        `json:"id"`
	Username    string     `json:"username"`
	Name        string     `json:"name"`
	Admin       bool       `json:"admin"`
	Active      bool       `json:"active"`
	PasswordSet bool       `json:"password_set"`
	LastLogin   *time.Time `json:"last_login,omitempty"`
}

// Device is a token-holding device such as the coaster.
type Device struct {
	ID        int        `json:"id"`
	UserID    int        `json:"user_id"`
	Name      string     `json:"name"`
	CreatedAt time.Time  `json:"created_at"`
	LastSeen  *time.Time `json:"last_seen,omitempty"`
}

// AppToken lets another app of the athlete's read the feed (feed.go).
type AppToken struct {
	ID        int        `json:"id"`
	Name      string     `json:"name"`
	CreatedAt time.Time  `json:"created_at"`
	LastUsed  *time.Time `json:"last_used,omitempty"`
}

// AuditEntry is one line of the append-only audit log.
type AuditEntry struct {
	ID         int64          `json:"id"`
	At         time.Time      `json:"at"`
	ActorID    int            `json:"actor_id,omitempty"`
	Action     string         `json:"action"`
	TargetType string         `json:"target_type,omitempty"`
	TargetID   string         `json:"target_id,omitempty"`
	IP         string         `json:"ip,omitempty"`
	Detail     map[string]any `json:"detail,omitempty"`
}

var (
	ErrNotFound      = errors.New("not found")
	ErrUsernameTaken = errors.New("username taken")
)

// AuthStore keeps accounts, sessions and the audit log. Postgres implements
// it for the app, memory for the demo and tests.
type AuthStore interface {
	// PasswordHash returns the account's id, hash and active flag for a
	// lower-cased username, or ErrNotFound.
	PasswordHash(ctx context.Context, username string) (id int, hash string, active bool, err error)
	Account(ctx context.Context, id int) (Account, error)
	Accounts(ctx context.Context) ([]Account, error)
	// CreateAccount adds a user with a profile of defaults the athlete then
	// edits in onboarding. Returns ErrUsernameTaken.
	CreateAccount(ctx context.Context, username, name string, admin bool, hash string) (int, error)
	SetPassword(ctx context.Context, id int, hash string) error
	SetAdmin(ctx context.Context, id int, admin bool) error
	SetActive(ctx context.Context, id int, active bool) error
	SetName(ctx context.Context, id int, name string) error
	TouchLogin(ctx context.Context, id int, at time.Time) error

	CreateSession(ctx context.Context, tokenHash string, uid int, userAgent string, now, expires time.Time) error
	// Session returns the session's user, absolute expiry and last use, or
	// ErrNotFound. Sessions of inactive accounts are not found.
	Session(ctx context.Context, tokenHash string) (uid int, expires, lastSeen time.Time, err error)
	TouchSession(ctx context.Context, tokenHash string, at time.Time) error
	DeleteSession(ctx context.Context, tokenHash string) error
	// DeleteSessions ends every session of uid except keepHash ("" keeps none).
	DeleteSessions(ctx context.Context, uid int, keepHash string) error

	// Devices (the coaster): a token per device, logging for its owner.
	CreateDevice(ctx context.Context, uid int, name, tokenHash string) (int, error)
	Devices(ctx context.Context, uid int) ([]Device, error)
	// DeleteDevice removes uid's device id, or returns ErrNotFound.
	DeleteDevice(ctx context.Context, uid, id int) error
	// DeviceByToken returns the device's owner (an active user) and id, or
	// ErrNotFound.
	DeviceByToken(ctx context.Context, tokenHash string) (uid, id int, err error)
	TouchDevice(ctx context.Context, id int, at time.Time) error

	// Connected apps (feed.go): a read-only token per app. The same rules as
	// for devices.
	CreateAppToken(ctx context.Context, uid int, name, tokenHash string) (int, error)
	AppTokens(ctx context.Context, uid int) ([]AppToken, error)
	DeleteAppToken(ctx context.Context, uid, id int) error
	AppByToken(ctx context.Context, tokenHash string) (uid, id int, err error)
	TouchAppToken(ctx context.Context, id int, at time.Time) error

	Audit(ctx context.Context, e AuditEntry) error
	AuditLog(ctx context.Context, limit int) ([]AuditEntry, error)
}
