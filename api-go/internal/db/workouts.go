package db

import (
	"database/sql"
	"encoding/json"
	"fmt"

	"workout-tracker/internal"
)

// Workouts holds phone-logged workouts in Postgres. See internal/workouts.go.
type Workouts struct {
	DB *sql.DB
}

func (w *Workouts) ListWorkoutLogs(uid int) ([]internal.WorkoutLog, error) {
	rows, err := w.DB.Query(`
SELECT data FROM workout_logs WHERE user_id=$1 ORDER BY started_at DESC, id`, uid)
	if err != nil {
		return nil, fmt.Errorf("listing workout logs: %w", err)
	}
	defer rows.Close()
	out := []internal.WorkoutLog{}
	for rows.Next() {
		var data []byte
		if err := rows.Scan(&data); err != nil {
			return nil, fmt.Errorf("reading workout log: %w", err)
		}
		var l internal.WorkoutLog
		if err := json.Unmarshal(data, &l); err != nil {
			return nil, fmt.Errorf("workout log: %w", err)
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

func (w *Workouts) SaveWorkoutLog(uid int, l internal.WorkoutLog) error {
	data, err := json.Marshal(l)
	if err != nil {
		return err
	}
	if _, err = w.DB.Exec(`
INSERT INTO workout_logs (user_id, id, started_at, data) VALUES ($1, $2, $3, $4)
ON CONFLICT (user_id, id) DO UPDATE SET started_at=EXCLUDED.started_at,
    data=EXCLUDED.data, updated_at=now()`, uid, l.ID, l.StartedAt, data); err != nil {
		return fmt.Errorf("saving workout log: %w", err)
	}
	return nil
}

func (w *Workouts) DeleteWorkoutLog(uid int, id string) error {
	_, err := w.DB.Exec(`DELETE FROM workout_logs WHERE user_id=$1 AND id=$2`, uid, id)
	return err
}
