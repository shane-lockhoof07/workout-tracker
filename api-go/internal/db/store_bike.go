package db

import (
	"database/sql"
	"errors"
	"log"

	"workout-tracker/internal"
)

// BikeSetup is the athlete's trainer, or the zero value.
func (s *Store) BikeSetup(uid int) internal.BikeSetup {
	b, err := s.ReadBikeSetup(uid)
	if err != nil {
		log.Printf("db: BikeSetup(%d): %v", uid, err)
	}
	return b
}

func (s *Store) ReadBikeSetup(uid int) (internal.BikeSetup, error) {
	var raw []byte
	var b internal.BikeSetup
	err := s.conn.QueryRow(`SELECT data FROM bike_setups WHERE user_id=$1`, uid).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return b, nil
	}
	if err != nil {
		return b, err
	}
	unjson(raw, &b)
	return b, nil
}

func (s *Store) SaveBikeSetup(uid int, b internal.BikeSetup) error {
	_, err := s.conn.Exec(`
INSERT INTO bike_setups (user_id, data) VALUES ($1,$2)
ON CONFLICT (user_id) DO UPDATE SET data=EXCLUDED.data, updated_at=now()`, uid, jsonbObj(b))
	return err
}

// RideEdits is what the athlete said about their rides' power, by activity.
func (s *Store) RideEdits(uid int) map[int]internal.RideEdit {
	out := map[int]internal.RideEdit{}
	rows, err := s.conn.Query(`SELECT activity_id, level, watts FROM ride_power WHERE user_id=$1`, uid)
	if err != nil {
		log.Printf("db: RideEdits(%d): %v", uid, err)
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var id int
		var e internal.RideEdit
		if err := rows.Scan(&id, &e.Level, &e.Watts); err != nil {
			log.Printf("db: RideEdits(%d): %v", uid, err)
			return out
		}
		out[id] = e
	}
	if err := rows.Err(); err != nil {
		log.Printf("db: RideEdits(%d): %v", uid, err)
	}
	return out
}

func (s *Store) SaveRideEdit(uid, activityID int, e internal.RideEdit) error {
	_, err := s.conn.Exec(`
INSERT INTO ride_power (user_id, activity_id, level, watts) VALUES ($1,$2,$3,$4)
ON CONFLICT (user_id, activity_id) DO UPDATE SET level=EXCLUDED.level, watts=EXCLUDED.watts`,
		uid, activityID, e.Level, e.Watts)
	return err
}
