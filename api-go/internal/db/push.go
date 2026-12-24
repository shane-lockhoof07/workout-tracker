package db

import (
	"database/sql"
	"fmt"

	"workout-tracker/internal"
)

// Push holds the browsers to notify in Postgres. See internal/push.go.
type Push struct {
	DB *sql.DB
}

// PushSubscriptions is empty for a deactivated account: it is signed out
// everywhere, and its phones should go quiet too.
func (s *Push) PushSubscriptions(uid int) ([]internal.PushSubscription, error) {
	rows, err := s.DB.Query(`
SELECT p.endpoint, p.reported_week FROM push_subscriptions p JOIN users u ON u.id = p.user_id
 WHERE p.user_id=$1 AND u.is_active ORDER BY p.endpoint`, uid)
	if err != nil {
		return nil, fmt.Errorf("listing push subscriptions: %w", err)
	}
	defer rows.Close()
	out := []internal.PushSubscription{}
	for rows.Next() {
		var p internal.PushSubscription
		if err := rows.Scan(&p.Endpoint, &p.ReportedWeek); err != nil {
			return nil, fmt.Errorf("reading push subscription: %w", err)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Push) SavePushSubscription(uid int, endpoint, zone string) error {
	return s.exec(`WITH zone AS (UPDATE users SET timezone=$3 WHERE id=$1)
INSERT INTO push_subscriptions (user_id, endpoint) VALUES ($1, $2)
ON CONFLICT (endpoint) DO UPDATE SET user_id=EXCLUDED.user_id, reported_week=''`, uid, endpoint, zone)
}

func (s *Push) DeletePushSubscription(uid int, endpoint string) error {
	return s.exec(`DELETE FROM push_subscriptions WHERE user_id=$1 AND endpoint=$2`, uid, endpoint)
}

func (s *Push) MarkReported(uid int, endpoint, week string) error {
	return s.exec(`UPDATE push_subscriptions SET reported_week=$3 WHERE user_id=$1 AND endpoint=$2`, uid, endpoint, week)
}

func (s *Push) PushKey(fresh string) (string, error) {
	if err := s.exec(`INSERT INTO push_key (private_key) VALUES ($1) ON CONFLICT DO NOTHING`, fresh); err != nil {
		return "", err
	}
	var kept string
	err := s.DB.QueryRow(`SELECT private_key FROM push_key`).Scan(&kept)
	return kept, err
}

func (s *Push) exec(query string, args ...any) error {
	if _, err := s.DB.Exec(query, args...); err != nil {
		return fmt.Errorf("saving push data: %w", err)
	}
	return nil
}
