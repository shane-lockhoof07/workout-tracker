package db

import (
	"database/sql"
	"log"

	"workout-tracker/internal"
)

// Preferences returns the athlete's standing planning preferences, empty
// when none have been set.
func (s *Store) Preferences(uid int) internal.PlanPreferences {
	var raw []byte
	err := s.conn.QueryRow(`SELECT data FROM plan_preferences WHERE user_id=$1`, uid).Scan(&raw)
	var p internal.PlanPreferences
	if err == sql.ErrNoRows {
		return p
	}
	if err != nil {
		log.Printf("db: Preferences(%d): %v", uid, err)
		return p
	}
	unjson(raw, &p)
	return p
}

func (s *Store) SavePreferences(uid int, p internal.PlanPreferences) {
	if _, err := s.conn.Exec(`
INSERT INTO plan_preferences (user_id, data, updated_at) VALUES ($1, $2, now())
ON CONFLICT (user_id) DO UPDATE SET data=EXCLUDED.data, updated_at=now()`,
		uid, jsonbObj(p)); err != nil {
		log.Printf("db: SavePreferences(%d): %v", uid, err)
	}
}
