package db

import (
	"database/sql"
	"errors"
	"fmt"

	"workout-tracker/internal"
)

// Drinks holds how strong each person's coffee is, and the unit they read
// fluids in. See internal/drinks.go.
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

func (s *Drinks) FluidUnit(uid int) (string, error) {
	unit := internal.DefaultFluidUnit
	err := s.DB.QueryRow(`SELECT unit FROM fluid_units WHERE user_id=$1`, uid).Scan(&unit)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return unit, fmt.Errorf("reading the fluid unit: %w", err)
	}
	return unit, nil
}

func (s *Drinks) SaveFluidUnit(uid int, unit string) error {
	if _, err := s.DB.Exec(`INSERT INTO fluid_units (user_id, unit) VALUES ($1,$2)
ON CONFLICT (user_id) DO UPDATE SET unit=EXCLUDED.unit`, uid, unit); err != nil {
		return fmt.Errorf("saving the fluid unit: %w", err)
	}
	return nil
}
