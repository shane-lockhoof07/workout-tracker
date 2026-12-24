package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"workout-tracker/internal"
	"workout-tracker/internal/crypto"
)

// Notify holds the ntfy topics in Postgres. See internal/notify.go.
type Notify struct {
	DB *sql.DB
}

// NotifyTopic is nil for a deactivated account: it is signed out everywhere,
// and its phone should go quiet too.
func (s *Notify) NotifyTopic(uid int) (*internal.NotifyTopic, error) {
	var t internal.NotifyTopic
	err := s.DB.QueryRow(`
SELECT n.sealed, n.link, n.reported_week FROM notify_topics n JOIN users u ON u.id = n.user_id
 WHERE n.user_id=$1 AND u.is_active`, uid).Scan(&t.Sealed, &t.Link, &t.ReportedWeek)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading notification topic: %w", err)
	}
	return &t, nil
}

func (s *Notify) SaveNotifyTopic(uid int, sealed, link, zone string) error {
	return s.exec(`WITH zone AS (UPDATE users SET timezone=$4 WHERE id=$1)
INSERT INTO notify_topics (user_id, sealed, link) VALUES ($1, $2, $3)
ON CONFLICT (user_id) DO UPDATE SET sealed=EXCLUDED.sealed, link=EXCLUDED.link, reported_week=''`, uid, sealed, link, zone)
}

func (s *Notify) DeleteNotifyTopic(uid int) error {
	return s.exec(`DELETE FROM notify_topics WHERE user_id=$1`, uid)
}

func (s *Notify) MarkReported(uid int, week string) error {
	return s.exec(`UPDATE notify_topics SET reported_week=$2 WHERE user_id=$1`, uid, week)
}

func (s *Notify) exec(query string, args ...any) error {
	if _, err := s.DB.Exec(query, args...); err != nil {
		return fmt.Errorf("saving notification topic: %w", err)
	}
	return nil
}

// Reencrypt re-seals every topic with the current master key, as
// ai.Store.Reencrypt does for the AI keys.
func (s *Notify) Reencrypt(ctx context.Context, keys *crypto.Keyring) (int, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT user_id, sealed FROM notify_topics`)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	old := map[int]string{}
	for rows.Next() {
		var uid int
		var sealed string
		if err := rows.Scan(&uid, &sealed); err != nil {
			return 0, err
		}
		if crypto.Version(sealed) != keys.Current() {
			old[uid] = sealed
		}
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	n := 0
	for uid, sealed := range old {
		topic, err := keys.Open(internal.NotifyContext(uid), sealed)
		if err != nil {
			return n, fmt.Errorf("notification topic of user %d: %w", uid, err)
		}
		if sealed, err = keys.Seal(internal.NotifyContext(uid), topic); err != nil {
			return n, err
		}
		if _, err := s.DB.ExecContext(ctx, `UPDATE notify_topics SET sealed=$2 WHERE user_id=$1`, uid, sealed); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}
