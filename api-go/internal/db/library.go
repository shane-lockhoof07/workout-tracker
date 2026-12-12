package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"workout-tracker/internal"
)

// Library is the workout library in Postgres. See internal/library.go.
type Library struct {
	DB *sql.DB
}

func (l *Library) ListWorkouts(ctx context.Context) ([]internal.LibraryWorkout, error) {
	rows, err := l.DB.QueryContext(ctx, `
SELECT id, active, data, updated_at FROM workout_library ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("listing library: %w", err)
	}
	defer rows.Close()
	out := []internal.LibraryWorkout{}
	for rows.Next() {
		var (
			id      int
			active  bool
			data    []byte
			updated time.Time
		)
		if err := rows.Scan(&id, &active, &data, &updated); err != nil {
			return nil, fmt.Errorf("reading library row: %w", err)
		}
		var w internal.LibraryWorkout
		if err := json.Unmarshal(data, &w); err != nil {
			return nil, fmt.Errorf("library row %d: %w", id, err)
		}
		// The columns are the truth for what they hold.
		w.ID, w.Active = id, active
		w.UpdatedAt = updated.UTC().Format(time.RFC3339)
		out = append(out, w)
	}
	return out, rows.Err()
}

func (l *Library) SaveWorkout(ctx context.Context, w internal.LibraryWorkout) (internal.LibraryWorkout, error) {
	w.UpdatedAt = ""
	data, err := json.Marshal(w)
	if err != nil {
		return w, err
	}
	var updated time.Time
	if w.ID == 0 {
		err = l.DB.QueryRowContext(ctx, `
INSERT INTO workout_library (sport, active, data) VALUES ($1, $2, $3)
RETURNING id, updated_at`, w.Sport, w.Active, data).Scan(&w.ID, &updated)
	} else {
		err = l.DB.QueryRowContext(ctx, `
UPDATE workout_library SET sport=$2, active=$3, data=$4, updated_at=now()
 WHERE id=$1 RETURNING updated_at`, w.ID, w.Sport, w.Active, data).Scan(&updated)
		if errors.Is(err, sql.ErrNoRows) {
			return w, internal.ErrWorkoutNotFound
		}
	}
	if err != nil {
		return w, fmt.Errorf("saving library workout: %w", err)
	}
	w.UpdatedAt = updated.UTC().Format(time.RFC3339)
	return w, nil
}

func (l *Library) DeleteWorkout(ctx context.Context, id int) (bool, error) {
	res, err := l.DB.ExecContext(ctx, `DELETE FROM workout_library WHERE id=$1`, id)
	if err != nil {
		return false, fmt.Errorf("deleting library workout: %w", err)
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}
