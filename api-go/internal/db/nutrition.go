package db

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"workout-tracker/internal"
	"workout-tracker/internal/nutrition"
)

// Nutrition holds the food diary in Postgres. See internal/diary.go.
type Nutrition struct {
	DB *sql.DB
}

// one reads a single JSON column into v, and says whether there was a row.
func (s *Nutrition) one(v any, query string, args ...any) (bool, error) {
	var data []byte
	err := s.DB.QueryRow(query, args...).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err == nil {
		err = json.Unmarshal(data, v)
	}
	if err != nil {
		return false, fmt.Errorf("reading the food diary: %w", err)
	}
	return true, nil
}

func many[T any](conn *sql.DB, query string, args ...any) ([]T, error) {
	rows, err := conn.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("reading the food diary: %w", err)
	}
	defer rows.Close()
	out := []T{}
	for rows.Next() {
		var data []byte
		var v T
		if err := rows.Scan(&data); err != nil {
			return nil, fmt.Errorf("reading the food diary: %w", err)
		}
		if err := json.Unmarshal(data, &v); err != nil {
			return nil, fmt.Errorf("reading the food diary: %w", err)
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (s *Nutrition) save(v any, query string, args ...any) error {
	data, err := json.Marshal(v)
	if err == nil {
		_, err = s.DB.Exec(query, append([]any{data}, args...)...)
	}
	if err != nil {
		return fmt.Errorf("saving to the food diary: %w", err)
	}
	return nil
}

func (s *Nutrition) NutritionProfile(uid int) (*internal.NutritionProfile, error) {
	var x struct {
		internal.NutritionProfile
		On string `json:"reminded_on"`
	}
	ok, err := s.one(&x, `
SELECT data || jsonb_build_object('shared', shared, 'reminded_on', reminded_on) FROM nutrition_profiles WHERE user_id=$1`, uid)
	if !ok {
		return nil, err
	}
	x.RemindedOn = x.On
	return &x.NutritionProfile, nil
}

func (s *Nutrition) SaveNutritionProfile(uid int, p internal.NutritionProfile) error {
	return s.save(p, `
INSERT INTO nutrition_profiles (data, user_id, shared) VALUES ($1, $2, $3)
ON CONFLICT (user_id) DO UPDATE SET data=EXCLUDED.data, shared=EXCLUDED.shared, updated_at=now()`, uid, p.Shared)
}

func (s *Nutrition) DiaryEntries(uid int, from, to string) ([]internal.DiaryEntry, error) {
	return many[internal.DiaryEntry](s.DB, `
SELECT data FROM diary_entries
 WHERE user_id=$1 AND local_date BETWEEN $2::date AND $3::date AND NOT COALESCE((data->>'deleted')::boolean, FALSE)
 ORDER BY local_date, id`, uid, from, to)
}

func (s *Nutrition) DiaryEntry(uid int, id string) (*internal.DiaryEntry, error) {
	var e internal.DiaryEntry
	ok, err := s.one(&e, `SELECT data FROM diary_entries WHERE user_id=$1 AND id=$2`, uid, id)
	if !ok {
		return nil, err
	}
	return &e, nil
}

func (s *Nutrition) SaveDiaryEntry(uid int, e internal.DiaryEntry) error {
	return s.save(e, `
INSERT INTO diary_entries (data, user_id, id, rev, local_date) VALUES ($1, $2, $3, $4, $5::date)
ON CONFLICT (user_id, id) DO UPDATE SET data=EXCLUDED.data, rev=EXCLUDED.rev,
    local_date=EXCLUDED.local_date, updated_at=now()
 WHERE diary_entries.rev < EXCLUDED.rev`, uid, e.ID, e.Rev, e.Date)
}

func (s *Nutrition) CustomFoods() ([]internal.CustomFood, error) {
	return many[internal.CustomFood](s.DB, `SELECT data FROM custom_foods ORDER BY data->>'name', user_id, id`)
}

func (s *Nutrition) SaveCustomFood(f internal.CustomFood) error {
	return s.save(f, `
INSERT INTO custom_foods (data, user_id, id) VALUES ($1, $2, $3)
ON CONFLICT (user_id, id) DO UPDATE SET data=EXCLUDED.data, updated_at=now()`, f.UserID, f.ID)
}

func (s *Nutrition) FoodMatches() (map[string]nutrition.Match, error) {
	all, err := many[nutrition.Match](s.DB, `SELECT data FROM food_matches ORDER BY updated_at, user_id`)
	out := map[string]nutrition.Match{}
	for _, m := range all {
		out[m.Key] = m
	}
	return out, err
}

func (s *Nutrition) SaveFoodMatch(uid int, m nutrition.Match) error {
	return s.save(m, `
INSERT INTO food_matches (data, user_id, id) VALUES ($1, $2, $3)
ON CONFLICT (user_id, id) DO UPDATE SET data=EXCLUDED.data, updated_at=now()`, uid, m.Key)
}

func (s *Nutrition) MarkReminded(uid int, day string) error {
	_, err := s.DB.Exec(`UPDATE nutrition_profiles SET reminded_on=$2 WHERE user_id=$1`, uid, day)
	return err
}
