package db

import (
	"database/sql"
	"errors"
	"fmt"

	"workout-tracker/internal"
)

// Drinks holds how strong each person's coffee is. See internal/drinks.go.
type Drinks struct {
	DB *sql.DB
}

func (s *Drinks) DrinkStrengths(uid int) (internal.DrinkStrengths, error) {
	d := internal.DefaultDrinkStrengths
	err := s.DB.QueryRow(`SELECT drip_mg_per_cup, espresso_mg_per_shot FROM drink_strengths WHERE user_id=$1`, uid).
		Scan(&d.DripMgPerCup, &d.EspressoMgPerShot)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return d, fmt.Errorf("reading drink strengths: %w", err)
	}
	return d, nil
}

func (s *Drinks) SaveDrinkStrengths(uid int, d internal.DrinkStrengths) error {
	if _, err := s.DB.Exec(`
INSERT INTO drink_strengths (user_id, drip_mg_per_cup, espresso_mg_per_shot) VALUES ($1,$2,$3)
ON CONFLICT (user_id) DO UPDATE SET drip_mg_per_cup=EXCLUDED.drip_mg_per_cup,
    espresso_mg_per_shot=EXCLUDED.espresso_mg_per_shot`,
		uid, d.DripMgPerCup, d.EspressoMgPerShot); err != nil {
		return fmt.Errorf("saving drink strengths: %w", err)
	}
	return nil
}
