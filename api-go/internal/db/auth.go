package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/lib/pq"

	"workout-tracker/internal"
)

// AuthStore is the Postgres internal.AuthStore.
type AuthStore struct{ s *Store }

// Auth returns the sign-in store over the same connection.
func (s *Store) Auth() *AuthStore { return &AuthStore{s: s} }

var _ internal.AuthStore = (*AuthStore)(nil)

const accountCols = `id, username, name, role = 'admin', is_active, password_hash <> '', last_login_at`

func scanAccount(row interface{ Scan(...any) error }) (internal.Account, error) {
	var a internal.Account
	var last sql.NullTime
	if err := row.Scan(&a.ID, &a.Username, &a.Name, &a.Admin, &a.Active, &a.PasswordSet, &last); err != nil {
		return a, err
	}
	if last.Valid {
		t := last.Time
		a.LastLogin = &t
	}
	return a, nil
}

func notFound(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return internal.ErrNotFound
	}
	return err
}

func (a *AuthStore) PasswordHash(ctx context.Context, username string) (int, string, bool, error) {
	var id int
	var hash string
	var active bool
	err := a.s.conn.QueryRowContext(ctx,
		`SELECT id, password_hash, is_active FROM users WHERE username = $1`, username).
		Scan(&id, &hash, &active)
	return id, hash, active, notFound(err)
}

func (a *AuthStore) Account(ctx context.Context, id int) (internal.Account, error) {
	acct, err := scanAccount(a.s.conn.QueryRowContext(ctx,
		`SELECT `+accountCols+` FROM users WHERE id = $1`, id))
	return acct, notFound(err)
}

func (a *AuthStore) Accounts(ctx context.Context) ([]internal.Account, error) {
	rows, err := a.s.conn.QueryContext(ctx, `SELECT `+accountCols+` FROM users ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []internal.Account{}
	for rows.Next() {
		acct, err := scanAccount(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, acct)
	}
	return out, rows.Err()
}

func (a *AuthStore) CreateAccount(ctx context.Context, username, name string, admin bool, hash string) (int, error) {
	id := a.s.NextID()
	if id == 0 {
		return 0, fmt.Errorf("allocating an id")
	}
	role := "member"
	if admin {
		role = "admin"
	}
	// A profile of neutral defaults; onboarding replaces them.
	_, err := a.s.conn.ExecContext(ctx, `
INSERT INTO users (id, username, name, role, timezone, units, experience, password_hash)
VALUES ($1, $2, $3, $4, $5, 'imperial', 'recreational', $6)`,
		id, username, name, role, time.Local.String(), hash)
	var pqErr *pq.Error
	if errors.As(err, &pqErr) && pqErr.Code == "23505" && pqErr.Constraint == "users_username_key" {
		return 0, internal.ErrUsernameTaken
	}
	return id, err
}

func (a *AuthStore) exec(ctx context.Context, q string, args ...any) error {
	res, err := a.s.conn.ExecContext(ctx, q, args...)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return internal.ErrNotFound
	}
	return nil
}

func (a *AuthStore) SetPassword(ctx context.Context, id int, hash string) error {
	return a.exec(ctx, `UPDATE users SET password_hash = $2 WHERE id = $1`, id, hash)
}

func (a *AuthStore) SetAdmin(ctx context.Context, id int, admin bool) error {
	role := "member"
	if admin {
		role = "admin"
	}
	return a.exec(ctx, `UPDATE users SET role = $2 WHERE id = $1`, id, role)
}

func (a *AuthStore) SetActive(ctx context.Context, id int, active bool) error {
	return a.exec(ctx, `UPDATE users SET is_active = $2 WHERE id = $1`, id, active)
}

func (a *AuthStore) SetName(ctx context.Context, id int, name string) error {
	return a.exec(ctx, `UPDATE users SET name = $2 WHERE id = $1`, id, name)
}

func (a *AuthStore) TouchLogin(ctx context.Context, id int, at time.Time) error {
	return a.exec(ctx, `UPDATE users SET last_login_at = $2 WHERE id = $1`, id, at)
}

func (a *AuthStore) CreateSession(ctx context.Context, tokenHash string, uid int, userAgent string, now, expires time.Time) error {
	_, err := a.s.conn.ExecContext(ctx, `
INSERT INTO sessions (id, user_id, created_at, expires_at, last_seen_at, user_agent)
VALUES ($1, $2, $3, $4, $3, $5)`, tokenHash, uid, now, expires, userAgent)
	return err
}

func (a *AuthStore) Session(ctx context.Context, tokenHash string) (int, time.Time, time.Time, error) {
	var uid int
	var expires, seen time.Time
	err := a.s.conn.QueryRowContext(ctx, `
SELECT s.user_id, s.expires_at, s.last_seen_at FROM sessions s
  JOIN users u ON u.id = s.user_id
 WHERE s.id = $1 AND u.is_active`, tokenHash).Scan(&uid, &expires, &seen)
	return uid, expires, seen, notFound(err)
}

func (a *AuthStore) TouchSession(ctx context.Context, tokenHash string, at time.Time) error {
	_, err := a.s.conn.ExecContext(ctx, `UPDATE sessions SET last_seen_at = $2 WHERE id = $1`, tokenHash, at)
	return err
}

func (a *AuthStore) DeleteSession(ctx context.Context, tokenHash string) error {
	_, err := a.s.conn.ExecContext(ctx, `DELETE FROM sessions WHERE id = $1`, tokenHash)
	return err
}

func (a *AuthStore) DeleteSessions(ctx context.Context, uid int, keepHash string) error {
	_, err := a.s.conn.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = $1 AND id <> $2`, uid, keepHash)
	return err
}

// DeleteExpiredSessions clears sessions past their absolute expiry or idle
// longer than idle. The API calls it daily.
func (a *AuthStore) DeleteExpiredSessions(ctx context.Context, now time.Time, idle time.Duration) (int64, error) {
	res, err := a.s.conn.ExecContext(ctx,
		`DELETE FROM sessions WHERE expires_at <= $1 OR last_seen_at <= $2`, now, now.Add(-idle))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (a *AuthStore) Audit(ctx context.Context, e internal.AuditEntry) error {
	var detail any
	if len(e.Detail) > 0 {
		b, err := json.Marshal(e.Detail)
		if err != nil {
			return err
		}
		detail = string(b)
	}
	var actor any
	if e.ActorID != 0 {
		actor = e.ActorID
	}
	_, err := a.s.conn.ExecContext(ctx, `
INSERT INTO audit_log (at, actor_id, action, target_type, target_id, ip, detail)
VALUES ($1, $2, $3, $4, $5, $6, $7)`, e.At, actor, e.Action, e.TargetType, e.TargetID, e.IP, detail)
	return err
}

func (a *AuthStore) AuditLog(ctx context.Context, limit int) ([]internal.AuditEntry, error) {
	rows, err := a.s.conn.QueryContext(ctx, `
SELECT id, at, COALESCE(actor_id, 0), action, target_type, target_id, ip, detail
  FROM audit_log ORDER BY id DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []internal.AuditEntry{}
	for rows.Next() {
		var e internal.AuditEntry
		var detail []byte
		if err := rows.Scan(&e.ID, &e.At, &e.ActorID, &e.Action, &e.TargetType, &e.TargetID, &e.IP, &detail); err != nil {
			return nil, err
		}
		unjson(detail, &e.Detail)
		out = append(out, e)
	}
	return out, rows.Err()
}

func (a *AuthStore) CreateDevice(ctx context.Context, uid int, name, tokenHash string) (int, error) {
	var id int
	err := a.s.conn.QueryRowContext(ctx, `INSERT INTO devices (user_id, name, token_hash)
		VALUES ($1, $2, $3) RETURNING id`, uid, name, tokenHash).Scan(&id)
	return id, err
}

func (a *AuthStore) Devices(ctx context.Context, uid int) ([]internal.Device, error) {
	rows, err := a.s.conn.QueryContext(ctx, `SELECT id, user_id, name, created_at, last_seen_at
		FROM devices WHERE user_id = $1 ORDER BY id`, uid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []internal.Device{}
	for rows.Next() {
		var d internal.Device
		var seen sql.NullTime
		if err := rows.Scan(&d.ID, &d.UserID, &d.Name, &d.CreatedAt, &seen); err != nil {
			return nil, err
		}
		if seen.Valid {
			t := seen.Time
			d.LastSeen = &t
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (a *AuthStore) DeleteDevice(ctx context.Context, uid, id int) error {
	return a.exec(ctx, `DELETE FROM devices WHERE id = $1 AND user_id = $2`, id, uid)
}

func (a *AuthStore) DeviceByToken(ctx context.Context, tokenHash string) (int, int, error) {
	var uid, id int
	err := a.s.conn.QueryRowContext(ctx, `SELECT d.user_id, d.id FROM devices d
		JOIN users u ON u.id = d.user_id WHERE d.token_hash = $1 AND u.is_active`, tokenHash).Scan(&uid, &id)
	return uid, id, notFound(err)
}

func (a *AuthStore) TouchDevice(ctx context.Context, id int, at time.Time) error {
	_, err := a.s.conn.ExecContext(ctx, `UPDATE devices SET last_seen_at = $2 WHERE id = $1`, id, at)
	return err
}

func (a *AuthStore) CreateAppToken(ctx context.Context, uid int, name, tokenHash string) (int, error) {
	var id int
	err := a.s.conn.QueryRowContext(ctx, `INSERT INTO app_tokens (user_id, name, token_hash)
		VALUES ($1, $2, $3) RETURNING id`, uid, name, tokenHash).Scan(&id)
	return id, err
}

func (a *AuthStore) AppTokens(ctx context.Context, uid int) ([]internal.AppToken, error) {
	rows, err := a.s.conn.QueryContext(ctx, `SELECT id, name, created_at, last_used_at
		FROM app_tokens WHERE user_id = $1 ORDER BY id`, uid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []internal.AppToken{}
	for rows.Next() {
		var t internal.AppToken
		var used sql.NullTime
		if err := rows.Scan(&t.ID, &t.Name, &t.CreatedAt, &used); err != nil {
			return nil, err
		}
		if used.Valid {
			t.LastUsed = &used.Time
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (a *AuthStore) DeleteAppToken(ctx context.Context, uid, id int) error {
	return a.exec(ctx, `DELETE FROM app_tokens WHERE id = $1 AND user_id = $2`, id, uid)
}

func (a *AuthStore) AppByToken(ctx context.Context, tokenHash string) (int, int, error) {
	var uid, id int
	err := a.s.conn.QueryRowContext(ctx, `SELECT t.user_id, t.id FROM app_tokens t
		JOIN users u ON u.id = t.user_id WHERE t.token_hash = $1 AND u.is_active`, tokenHash).Scan(&uid, &id)
	return uid, id, notFound(err)
}

func (a *AuthStore) TouchAppToken(ctx context.Context, id int, at time.Time) error {
	_, err := a.s.conn.ExecContext(ctx, `UPDATE app_tokens SET last_used_at = $2 WHERE id = $1`, id, at)
	return err
}
