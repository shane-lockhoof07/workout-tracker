package db

import (
	"database/sql"
	"fmt"

	"workout-tracker/internal"
)

// Races holds race results in Postgres. See internal/races.go.
type Races struct {
	DB *sql.DB
}

func (s *Races) ListRaceResults(uid int) ([]internal.RaceResult, error) {
	rows, err := s.DB.Query(`
SELECT user_id, id, event, date, time_s, name, notes
  FROM race_results WHERE user_id=$1 ORDER BY date DESC, id DESC`, uid)
	if err != nil {
		return nil, fmt.Errorf("listing race results: %w", err)
	}
	defer rows.Close()
	out := []internal.RaceResult{}
	for rows.Next() {
		var r internal.RaceResult
		if err := rows.Scan(&r.UserID, &r.ID, &r.Event, &r.Date, &r.TimeS, &r.Name, &r.Notes); err != nil {
			return nil, fmt.Errorf("reading race result: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Races) SaveRaceResult(uid int, r internal.RaceResult) error {
	if _, err := s.DB.Exec(`
INSERT INTO race_results (user_id, id, event, date, time_s, name, notes)
VALUES ($1, $2, $3, $4, $5, $6, $7)
ON CONFLICT (user_id, id) DO UPDATE SET event=EXCLUDED.event, date=EXCLUDED.date,
    time_s=EXCLUDED.time_s, name=EXCLUDED.name, notes=EXCLUDED.notes`,
		uid, r.ID, r.Event, r.Date, r.TimeS, r.Name, r.Notes); err != nil {
		return fmt.Errorf("saving race result: %w", err)
	}
	return nil
}

func (s *Races) DeleteRaceResult(uid, id int) (bool, error) {
	res, err := s.DB.Exec(`DELETE FROM race_results WHERE user_id=$1 AND id=$2`, uid, id)
	if err != nil {
		return false, fmt.Errorf("deleting race result: %w", err)
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}
