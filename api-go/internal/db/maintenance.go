package db

import (
	"database/sql"
	"fmt"
	"time"

	"github.com/lib/pq"

	"workout-tracker/internal"
)

// Maintenance holds equipment jobs and gear in Postgres. See
// internal/maintenance.go.
type Maintenance struct {
	DB *sql.DB
}

func (s *Maintenance) MaintenanceItems(uid int) ([]internal.MaintenanceItem, error) {
	rows, err := s.DB.Query(`
SELECT id, name, notes, measure, every, sport, gear_id, indoor, since, notified_at
  FROM maintenance_items WHERE user_id=$1 ORDER BY id`, uid)
	if err != nil {
		return nil, fmt.Errorf("listing maintenance: %w", err)
	}
	defer rows.Close()
	var out []internal.MaintenanceItem
	for rows.Next() {
		var m internal.MaintenanceItem
		if err := rows.Scan(&m.ID, &m.Name, &m.Notes, &m.Measure, &m.Every, &m.Sport, &m.GearID,
			&m.Indoor, &m.Since, &m.NotifiedAt); err != nil {
			return nil, fmt.Errorf("reading maintenance: %w", err)
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Maintenance) SaveMaintenanceItem(uid int, m internal.MaintenanceItem) error {
	return s.exec(`
INSERT INTO maintenance_items (user_id, id, name, notes, measure, every, sport, gear_id, indoor, since, notified_at)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)
ON CONFLICT (user_id, id) DO UPDATE SET name=EXCLUDED.name, notes=EXCLUDED.notes, measure=EXCLUDED.measure,
    every=EXCLUDED.every, sport=EXCLUDED.sport, gear_id=EXCLUDED.gear_id, indoor=EXCLUDED.indoor,
    since=EXCLUDED.since, notified_at=EXCLUDED.notified_at`,
		uid, m.ID, m.Name, m.Notes, m.Measure, m.Every, m.Sport, m.GearID, m.Indoor, m.Since, m.NotifiedAt)
}

func (s *Maintenance) DeleteMaintenanceItem(uid, id int) error {
	return s.exec(`DELETE FROM maintenance_items WHERE user_id=$1 AND id=$2`, uid, id)
}

func (s *Maintenance) MaintenanceHistory(uid int) ([]internal.MaintenanceDone, error) {
	rows, err := s.DB.Query(`
SELECT id, item_id, done_at, used FROM maintenance_done WHERE user_id=$1 ORDER BY done_at DESC, id DESC`, uid)
	if err != nil {
		return nil, fmt.Errorf("listing maintenance history: %w", err)
	}
	defer rows.Close()
	var out []internal.MaintenanceDone
	for rows.Next() {
		var d internal.MaintenanceDone
		if err := rows.Scan(&d.ID, &d.ItemID, &d.At, &d.Used); err != nil {
			return nil, fmt.Errorf("reading maintenance history: %w", err)
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *Maintenance) AddMaintenanceDone(uid int, d internal.MaintenanceDone) error {
	return s.exec(`INSERT INTO maintenance_done (user_id, id, item_id, done_at, used) VALUES ($1,$2,$3,$4,$5)`,
		uid, d.ID, d.ItemID, d.At, d.Used)
}

func (s *Maintenance) DeleteMaintenanceDone(uid, id int) error {
	return s.exec(`DELETE FROM maintenance_done WHERE user_id=$1 AND id=$2`, uid, id)
}

func (s *Maintenance) MarkMaintenanceNotified(uid, id int, at *time.Time) error {
	return s.exec(`UPDATE maintenance_items SET notified_at=$3 WHERE user_id=$1 AND id=$2`, uid, id, at)
}

func (s *Maintenance) Gear(uid int) ([]internal.Gear, error) {
	rows, err := s.DB.Query(`
SELECT g.id, g.name, g.kind, g.retired,
       ARRAY(SELECT garmin_activity_id FROM gear_activities x WHERE x.user_id=g.user_id AND x.gear_id=g.id ORDER BY 1)
  FROM gear g WHERE g.user_id=$1 ORDER BY g.retired, g.name, g.id`, uid)
	if err != nil {
		return nil, fmt.Errorf("listing gear: %w", err)
	}
	defer rows.Close()
	var out []internal.Gear
	for rows.Next() {
		var g internal.Gear
		if err := rows.Scan(&g.ID, &g.Name, &g.Kind, &g.Retired, pq.Array(&g.Activities)); err != nil {
			return nil, fmt.Errorf("reading gear: %w", err)
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// SaveGear writes only what changed, as it runs after most syncs.
func (s *Maintenance) SaveGear(uid int, gear []internal.Gear) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return fmt.Errorf("saving gear: %w", err)
	}
	defer tx.Rollback()
	ids := []string{}
	for _, g := range gear {
		ids = append(ids, g.ID)
		if _, err := tx.Exec(`
INSERT INTO gear (user_id, id, name, kind, retired) VALUES ($1,$2,$3,$4,$5)
ON CONFLICT (user_id, id) DO UPDATE SET name=EXCLUDED.name, kind=EXCLUDED.kind, retired=EXCLUDED.retired
 WHERE (gear.name, gear.kind, gear.retired) IS DISTINCT FROM (EXCLUDED.name, EXCLUDED.kind, EXCLUDED.retired)`,
			uid, g.ID, g.Name, g.Kind, g.Retired); err != nil {
			return fmt.Errorf("saving gear: %w", err)
		}
		if g.Activities == nil {
			continue
		}
		used := pq.Array(g.Activities)
		if _, err := tx.Exec(`
DELETE FROM gear_activities WHERE user_id=$1 AND gear_id=$2 AND garmin_activity_id <> ALL($3::bigint[])`, uid, g.ID, used); err != nil {
			return fmt.Errorf("saving gear use: %w", err)
		}
		if _, err := tx.Exec(`
INSERT INTO gear_activities (user_id, gear_id, garmin_activity_id)
SELECT $1, $2, x FROM unnest($3::bigint[]) x ON CONFLICT DO NOTHING`, uid, g.ID, used); err != nil {
			return fmt.Errorf("saving gear use: %w", err)
		}
	}
	if _, err := tx.Exec(`DELETE FROM gear WHERE user_id=$1 AND id <> ALL($2::text[])`, uid, pq.Array(ids)); err != nil {
		return fmt.Errorf("removing old gear: %w", err)
	}
	return tx.Commit()
}

func (s *Maintenance) exec(query string, args ...any) error {
	if _, err := s.DB.Exec(query, args...); err != nil {
		return fmt.Errorf("saving maintenance: %w", err)
	}
	return nil
}
