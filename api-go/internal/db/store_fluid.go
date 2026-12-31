package db

import (
	"database/sql"
	"log"

	"workout-tracker/internal"
)

// Fluid intake from the smart coaster.
//
// The write is an upsert on session_id rather than a plain insert. The device
// holds unsent payloads in NVS and retries them when WiFi returns, and it
// cannot tell a request that never arrived from one whose reply was lost — so
// the same session does get posted twice. Silently inserting it again would
// double the day's total and, once the Garmin push lands, double what is
// written there too.

// SaveFluidIntake stores one session. The bool reports whether a row was
// actually created: false means this session id was already known and the
// POST was a retry.
func (s *Store) SaveFluidIntake(f internal.FluidIntake) (internal.FluidIntake, bool) {
	var (
		id      int64
		created string
	)
	err := s.conn.QueryRow(`
INSERT INTO fluid_intake (user_id, session_id, kind, source, volume_ml, grams,
    caffeine_mg, started_at, ended_at, local_date, sips, refills, duration_s,
    drift_grams, battery_pct, firmware, clock_synced, label)
SELECT $1::int,$2::text,$3,$4,$5::float8,$6::float8,$7::float8,$8::timestamptz,$9::timestamptz,$10::date,
    $11::int,$12::int,$13::int,$14::float8,$15::int,$16,$17::boolean,$18
 WHERE NOT EXISTS (SELECT 1 FROM deleted_drinks WHERE user_id = $1::int AND session_id = $2::text)
ON CONFLICT (session_id) DO NOTHING
RETURNING id, to_char(created_at, 'YYYY-MM-DD"T"HH24:MI:SSTZH:TZM')`,
		f.UserID, f.SessionID, f.Kind, f.Source, f.VolumeML, nf(f.Grams),
		f.CaffeineMG, nts(f.StartedAt), f.EndedAt, f.LocalDate, f.Sips,
		f.Refills, f.DurationS, f.DriftGrams, ni(f.BatteryPct), ns(f.Firmware),
		f.ClockSynced, f.Label,
	).Scan(&id, &created)

	// No rows returned means the session is already here, or was deleted.
	if err == sql.ErrNoRows {
		return f, false
	}
	if err != nil {
		log.Printf("db: SaveFluidIntake(%d, %s): %v", f.UserID, f.SessionID, err)
		return f, false
	}
	f.ID = id
	f.CreatedAt = created
	return f, true
}

// FluidIntake returns rows on or after `since` (YYYY-MM-DD), newest first.
func (s *Store) FluidIntake(uid int, since string) []internal.FluidIntake {
	rows, err := s.conn.Query(`
SELECT id, user_id, session_id, kind, source, volume_ml,
       COALESCE(grams, 0), caffeine_mg,
       COALESCE(to_char(started_at, 'YYYY-MM-DD"T"HH24:MI:SSTZH:TZM'), ''),
       to_char(ended_at, 'YYYY-MM-DD"T"HH24:MI:SSTZH:TZM'),
       to_char(local_date, 'YYYY-MM-DD'),
       sips, refills, duration_s, drift_grams,
       COALESCE(battery_pct, 0), COALESCE(firmware, ''), clock_synced,
       COALESCE(to_char(garmin_pushed_at, 'YYYY-MM-DD"T"HH24:MI:SSTZH:TZM'), ''), label, garmin_before_ml
  FROM fluid_intake
 WHERE user_id = $1 AND local_date >= $2::date
 ORDER BY ended_at DESC`, uid, since)
	if err != nil {
		log.Printf("db: FluidIntake(%d): %v", uid, err)
		return []internal.FluidIntake{}
	}
	defer rows.Close()

	out := []internal.FluidIntake{}
	for rows.Next() {
		var f internal.FluidIntake
		if err := rows.Scan(&f.ID, &f.UserID, &f.SessionID, &f.Kind, &f.Source,
			&f.VolumeML, &f.Grams, &f.CaffeineMG, &f.StartedAt, &f.EndedAt,
			&f.LocalDate, &f.Sips, &f.Refills, &f.DurationS, &f.DriftGrams,
			&f.BatteryPct, &f.Firmware, &f.ClockSynced, &f.GarminPushedAt, &f.Label, &f.GarminBeforeML); err != nil {
			log.Printf("db: FluidIntake scan: %v", err)
			continue
		}
		out = append(out, f)
	}
	logCut("FluidIntake", uid, rows)
	return out
}

// PendingGarminPush returns coaster water not yet written to Garmin.
//
// Oldest first, so drinks reach Garmin in the order they happened. Only
// clock-synced rows: one without a trustworthy timestamp would be filed under
// the wrong day, and Garmin's log is additive with no practical undo.
func (s *Store) PendingGarminPush(uid int) []internal.FluidIntake {
	rows, err := s.conn.Query(`
SELECT id, session_id, volume_ml,
       to_char(ended_at, 'YYYY-MM-DD"T"HH24:MI:SSTZH:TZM'),
       to_char(local_date, 'YYYY-MM-DD'), garmin_before_ml
  FROM fluid_intake
 WHERE user_id = $1 AND kind = 'water' AND garmin_pushed_at IS NULL
   AND clock_synced = TRUE
 ORDER BY ended_at ASC`, uid)
	if err != nil {
		log.Printf("db: PendingGarminPush(%d): %v", uid, err)
		return []internal.FluidIntake{}
	}
	defer rows.Close()

	out := []internal.FluidIntake{}
	for rows.Next() {
		var f internal.FluidIntake
		if err := rows.Scan(&f.ID, &f.SessionID, &f.VolumeML,
			&f.EndedAt, &f.LocalDate, &f.GarminBeforeML); err != nil {
			log.Printf("db: PendingGarminPush scan: %v", err)
			continue
		}
		f.UserID = uid
		out = append(out, f)
	}
	logCut("PendingGarminPush", uid, rows)
	return out
}

// MarkGarminPushed records that a row reached Garmin.
func (s *Store) MarkGarminPushed(id int64, at string) {
	if _, err := s.conn.Exec(
		`UPDATE fluid_intake SET garmin_pushed_at = $2::timestamptz WHERE id = $1`,
		id, at); err != nil {
		log.Printf("db: MarkGarminPushed(%d): %v", id, err)
	}
}

// SetGarminBefore records Garmin's total for the day just before a drink is
// sent.
func (s *Store) SetGarminBefore(id int64, totalML float64) error {
	_, err := s.conn.Exec(`UPDATE fluid_intake SET garmin_before_ml = $2 WHERE id = $1`, id, totalML)
	return err
}

// DeleteDrink moves a drink out of the log, remembering its session id and how
// much of it Garmin holds.
func (s *Store) DeleteDrink(uid int, id int64, garminML float64) error {
	res, err := s.conn.Exec(`
WITH gone AS (DELETE FROM fluid_intake WHERE user_id = $1 AND id = $2 RETURNING user_id, session_id, local_date)
INSERT INTO deleted_drinks (user_id, session_id, local_date, garmin_ml)
SELECT user_id, session_id, local_date, $3 FROM gone`, uid, id, garminML)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		if err != nil {
			return err
		}
		return internal.ErrNotFound
	}
	return nil
}

// DrinkDeleted says whether a session id belongs to a deleted drink.
func (s *Store) DrinkDeleted(uid int, sessionID string) bool {
	var yes bool
	if err := s.conn.QueryRow(`SELECT EXISTS (SELECT 1 FROM deleted_drinks WHERE user_id = $1 AND session_id = $2)`,
		uid, sessionID).Scan(&yes); err != nil {
		log.Printf("db: DrinkDeleted(%d): %v", uid, err)
	}
	return yes
}

// DrinkRemovals returns deleted drinks that Garmin holds or held.
func (s *Store) DrinkRemovals(uid int, since string) []internal.DrinkRemoval {
	rows, err := s.conn.Query(`
SELECT session_id, to_char(local_date, 'YYYY-MM-DD'), garmin_ml, garmin_before_ml,
       COALESCE(to_char(garmin_removed_at, 'YYYY-MM-DD"T"HH24:MI:SSTZH:TZM'), '')
  FROM deleted_drinks
 WHERE user_id = $1 AND local_date >= $2::date AND garmin_ml > 0
 ORDER BY deleted_at`, uid, since)
	if err != nil {
		log.Printf("db: DrinkRemovals(%d): %v", uid, err)
		return nil
	}
	defer rows.Close()
	var out []internal.DrinkRemoval
	for rows.Next() {
		var r internal.DrinkRemoval
		if err := rows.Scan(&r.SessionID, &r.LocalDate, &r.VolumeML, &r.BeforeML, &r.RemovedAt); err != nil {
			log.Printf("db: DrinkRemovals scan: %v", err)
			continue
		}
		out = append(out, r)
	}
	logCut("DrinkRemovals", uid, rows)
	return out
}

// SetRemovalBefore records Garmin's total just before a drink is taken out.
func (s *Store) SetRemovalBefore(uid int, sessionID string, totalML float64) error {
	_, err := s.conn.Exec(`UPDATE deleted_drinks SET garmin_before_ml = $3 WHERE user_id = $1 AND session_id = $2`,
		uid, sessionID, totalML)
	return err
}

// MarkRemoved records that Garmin no longer holds a deleted drink.
func (s *Store) MarkRemoved(uid int, sessionID, at string) {
	if _, err := s.conn.Exec(`UPDATE deleted_drinks SET garmin_removed_at = $3::timestamptz WHERE user_id = $1 AND session_id = $2`,
		uid, sessionID, at); err != nil {
		log.Printf("db: MarkRemoved(%d, %s): %v", uid, sessionID, err)
	}
}

// SaveGarminHydration stores one day's total as Garmin holds it.
func (s *Store) SaveGarminHydration(uid int, date string, totalML float64, at string) {
	if _, err := s.conn.Exec(`
INSERT INTO garmin_hydration_day (user_id, local_date, total_ml, synced_at)
VALUES ($1, $2::date, $3, $4::timestamptz)
ON CONFLICT (user_id, local_date)
DO UPDATE SET total_ml = EXCLUDED.total_ml, synced_at = EXCLUDED.synced_at`,
		uid, date, totalML, at); err != nil {
		log.Printf("db: SaveGarminHydration(%d, %s): %v", uid, date, err)
	}
}

// GarminHydration returns snapshots on or after since, keyed by date.
func (s *Store) GarminHydration(uid int, since string) map[string]internal.GarminHydrationDay {
	out := map[string]internal.GarminHydrationDay{}
	rows, err := s.conn.Query(`
SELECT to_char(local_date, 'YYYY-MM-DD'), total_ml,
       to_char(synced_at, 'YYYY-MM-DD"T"HH24:MI:SSTZH:TZM')
  FROM garmin_hydration_day
 WHERE user_id = $1 AND local_date >= $2::date`, uid, since)
	if err != nil {
		log.Printf("db: GarminHydration(%d): %v", uid, err)
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var d internal.GarminHydrationDay
		if err := rows.Scan(&d.Date, &d.TotalML, &d.SyncedAt); err != nil {
			log.Printf("db: GarminHydration scan: %v", err)
			continue
		}
		out[d.Date] = d
	}
	logCut("GarminHydration", uid, rows)
	return out
}
