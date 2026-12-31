package db

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"workout-tracker/internal"
)

const activityCols = `user_id, id, sport, sub_sport, start_time, duration_s,
    distance_m, elevation_gain_m, avg_hr, avg_power, name, intensity,
    pack_weight_kg, vectors, contrib, strength_sets, planned_session_id,
    link_confidence, link_source, garmin_activity_id, archived`

// activityBriefCols is the same columns with the JSON ones left out.
var activityBriefCols = strings.Replace(activityCols, "vectors, contrib, strength_sets", "NULL, NULL, NULL", 1)

// Activities returns the user's activities, newest first.
//
// Descending deliberately, matching SortActivities: every view of this list is
// "what have I done recently", and the in-memory store this replaced ordered
// it that way. Reading ascending here silently reversed the Activities page.
func (s *Store) Activities(uid int) []internal.Activity {
	out, err := s.ReadActivities(uid)
	if err != nil {
		log.Printf("db: Activities(%d): %v", uid, err)
	}
	return out
}

func (s *Store) ReadActivities(uid int) ([]internal.Activity, error) {
	rows, err := s.conn.Query(
		`SELECT `+activityCols+`
           FROM activities WHERE user_id=$1
          ORDER BY start_time DESC`, uid)
	return readAll(rows, err, scanActivity)
}

// FindActivities is the part of that list a filter asks for. Anything that
// keeps the answer from being complete is an error, never a shorter list.
func (s *Store) FindActivities(uid int, f internal.ActivityFilter) ([]internal.Activity, error) {
	cols, where, args := activityCols, `user_id=$1`, []any{uid}
	if f.Brief {
		cols = activityBriefCols
	}
	and := func(cond string, v any) {
		args = append(args, v)
		where += fmt.Sprintf(` AND %s$%d`, cond, len(args))
	}
	if f.ID != 0 {
		and(`id=`, f.ID)
	}
	if f.Sport != "" {
		and(`sport=`, f.Sport)
	}
	if !f.Since.IsZero() {
		and(`start_time>=`, f.Since)
	}
	if f.Archived != nil {
		and(`archived=`, *f.Archived)
	}
	limit := ""
	if f.Limit > 0 {
		args = append(args, f.Limit)
		limit = fmt.Sprintf(` LIMIT $%d`, len(args))
	}
	rows, err := s.conn.Query(`SELECT `+cols+` FROM activities WHERE `+where+` ORDER BY start_time DESC`+limit, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []internal.Activity{}
	for rows.Next() {
		a, err := scanActivity(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func scanActivity(rows *sql.Rows) (internal.Activity, error) {
	var a internal.Activity
	var subSport, name, intensity, linkSource sql.NullString
	var dist, elev, pack, linkConf sql.NullFloat64
	var hr, power, sessionID, garminID sql.NullInt64
	var vectors, contrib, sets []byte

	err := rows.Scan(&a.UserID, &a.ID, &a.Sport, &subSport, &a.StartTime,
		&a.DurationS, &dist, &elev, &hr, &power, &name, &intensity, &pack,
		&vectors, &contrib, &sets, &sessionID, &linkConf, &linkSource,
		&garminID, &a.Archived)
	if err != nil {
		return a, err
	}
	// lib/pq returns TIMESTAMPTZ in the database session's zone, which is UTC
	// on the deployed Postgres. Serialized as-is, a 19:41 Denver session reads
	// "…T01:41:00Z" the next day, and the frontend takes the date from the
	// first ten characters. Converting here makes every consumer see the
	// athlete's day, not just the ones that remember to call LocalDate.
	a.StartTime = a.StartTime.In(time.Local)

	a.SubSport = str(subSport)
	a.Name = str(name)
	a.Intensity = str(intensity)
	a.LinkSource = str(linkSource)
	a.DistanceM = dist.Float64
	a.ElevGainM = elev.Float64
	a.PackWeightK = pack.Float64
	a.AvgHR = int(hr.Int64)
	a.AvgPower = int(power.Int64)
	a.LinkConfidence = linkConf.Float64
	a.PlannedSessionID = iptr(sessionID)
	a.GarminActivityID = garminID.Int64

	unjson(vectors, &a.Vectors)
	unjson(contrib, &a.Contrib)
	unjson(sets, &a.StrengthSets)
	return a, nil
}

// SetActivities saves acts, writing only the rows that differ. Activities that
// are not among them stay.
//
// Callers hand over the complete list (the interface has no notion of what
// changed), and the hourly Garmin poll calls this with every activity even
// when nothing is new. It used to delete and re-copy the whole list each time,
// about a thousand rows per user per hour, which bloated the table for no
// change at all. Now the stored rows are read inside the same transaction,
// compared on exactly the values that would be written, and only new or
// changed rows are upserted.
func (s *Store) SetActivities(uid int, acts []internal.Activity) {
	s.ReplaceActivities(uid, acts, nil)
}

// ReplaceActivities is SetActivities that also deletes the ones named in gone.
func (s *Store) ReplaceActivities(uid int, acts []internal.Activity, gone []int) {
	s.tx(fmt.Sprintf("SetActivities(%d)", uid), func(t *sql.Tx) error {
		_, err := syncActivities(t, uid, acts, gone)
		return err
	})
}

func syncActivities(t *sql.Tx, uid int, acts []internal.Activity, gone []int) (syncResult, error) {
	rows, err := t.Query(`SELECT `+activityCols+` FROM activities WHERE user_id=$1 FOR UPDATE`, uid)
	if err != nil {
		return syncResult{}, fmt.Errorf("reading current rows: %w", err)
	}
	current := map[int]string{}
	for rows.Next() {
		a, err := scanActivity(rows)
		if err != nil {
			rows.Close()
			return syncResult{}, fmt.Errorf("scanning current rows: %w", err)
		}
		current[a.ID] = activityFingerprint(uid, a)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return syncResult{}, err
	}
	want := make([]syncRow, len(acts))
	for i, a := range acts {
		want[i] = syncRow{ID: a.ID, Args: activityArgs(uid, a), Fingerprint: activityFingerprint(uid, a)}
	}
	return syncByID(t, "activities", uid, current, want, gone, `INSERT INTO activities (`+activityCols+`)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21)
ON CONFLICT (user_id, id) DO UPDATE SET
    sport=EXCLUDED.sport, sub_sport=EXCLUDED.sub_sport,
    start_time=EXCLUDED.start_time, duration_s=EXCLUDED.duration_s,
    distance_m=EXCLUDED.distance_m, elevation_gain_m=EXCLUDED.elevation_gain_m,
    avg_hr=EXCLUDED.avg_hr, avg_power=EXCLUDED.avg_power, name=EXCLUDED.name,
    intensity=EXCLUDED.intensity, pack_weight_kg=EXCLUDED.pack_weight_kg,
    vectors=EXCLUDED.vectors, contrib=EXCLUDED.contrib,
    strength_sets=EXCLUDED.strength_sets,
    planned_session_id=EXCLUDED.planned_session_id,
    link_confidence=EXCLUDED.link_confidence, link_source=EXCLUDED.link_source,
    garmin_activity_id=EXCLUDED.garmin_activity_id, archived=EXCLUDED.archived`)
}

// activityArgs is the row exactly as it is written, in activityCols order.
func activityArgs(uid int, a internal.Activity) []any {
	return []any{
		uid, a.ID, a.Sport, ns(a.SubSport), a.StartTime, a.DurationS,
		a.DistanceM, a.ElevGainM, a.AvgHR, a.AvgPower, a.Name,
		a.Intensity, a.PackWeightK, jsonbObj(a.Vectors), jsonbObj(a.Contrib),
		jsonb(a.StrengthSets), pv(a.PlannedSessionID),
		a.LinkConfidence, ns(a.LinkSource), nz64(a.GarminActivityID),
		a.Archived,
	}
}

// activityFingerprint renders the written values comparably: the instant in
// UTC rounded to the microsecond, as the column stores it, JSON as Go marshals it (the
// stored JSONB is read back and re-marshalled through the same types, so equal
// data gives equal text). A false "changed" only costs one extra write.
func activityFingerprint(uid int, a internal.Activity) string {
	args := activityArgs(uid, a)
	args[4] = a.StartTime.UTC().Round(time.Microsecond).Format(time.RFC3339Nano)
	return fingerprint(args)
}

// UpdateActivity writes one activity in place, returning whether it existed.
// Used when a user edits strength sets or confirms a link.
func (s *Store) UpdateActivity(uid int, a internal.Activity) bool {
	res, err := s.conn.Exec(`
UPDATE activities SET
    sport=$3, sub_sport=$4, start_time=$5, duration_s=$6, distance_m=$7,
    elevation_gain_m=$8, avg_hr=$9, avg_power=$10, name=$11, intensity=$12,
    pack_weight_kg=$13, vectors=$14, contrib=$15, strength_sets=$16,
    planned_session_id=$17, link_confidence=$18, link_source=$19,
    garmin_activity_id=$20, archived=$21
WHERE user_id=$1 AND id=$2`,
		uid, a.ID, a.Sport, ns(a.SubSport), a.StartTime, a.DurationS,
		a.DistanceM, a.ElevGainM, a.AvgHR, a.AvgPower, a.Name, a.Intensity,
		a.PackWeightK, jsonbObj(a.Vectors), jsonbObj(a.Contrib), jsonb(a.StrengthSets),
		pv(a.PlannedSessionID), a.LinkConfidence, ns(a.LinkSource),
		nz64(a.GarminActivityID), a.Archived)
	if err != nil {
		log.Printf("db: UpdateActivity(%d,%d): %v", uid, a.ID, err)
		return false
	}
	n, _ := res.RowsAffected()
	return n > 0
}

// --- daily metrics ----------------------------------------------------------

func (s *Store) Metrics(uid int) []internal.DailyMetric {
	rows, err := s.conn.Query(metricSelect, uid)
	if err != nil {
		log.Printf("db: Metrics(%d): %v", uid, err)
		return []internal.DailyMetric{}
	}
	defer rows.Close()

	out := []internal.DailyMetric{}
	for rows.Next() {
		m, err := scanMetric(rows)
		if err != nil {
			log.Printf("db: Metrics scan: %v", err)
			continue
		}
		out = append(out, m)
	}
	logCut("Metrics", uid, rows)
	return out
}

const metricSelect = `
SELECT user_id, date, COALESCE(hrv_ms,0), COALESCE(resting_hr,0),
       COALESCE(sleep_h,0), COALESCE(sleep_score,0),
       COALESCE(body_battery_high,0), COALESCE(stress_avg,0),
       COALESCE(weight_kg,0), COALESCE(body_fat_pct,0),
       COALESCE(total_kcal,0), COALESCE(active_kcal,0)
  FROM daily_metrics WHERE user_id=$1 ORDER BY date`

func scanMetric(rows *sql.Rows) (internal.DailyMetric, error) {
	var m internal.DailyMetric
	err := rows.Scan(&m.UserID, &m.Date, &m.HRVMs, &m.RestingHR,
		&m.SleepH, &m.SleepScore, &m.BodyBattery, &m.StressAvg,
		&m.WeightKg, &m.BodyFatPct, &m.TotalKcal, &m.ActiveKcal)
	return m, err
}

// SetMetrics replaces the user's metric history.
//
// Upsert rather than delete-and-replace: a Garmin sync fetches a trailing
// window (30 days on the nightly run), and deleting everything first would
// throw away the older history that the window does not cover.
//
// Days that are already stored as given are left alone: the hourly poll hands
// over every day on record to change the last three.
func (s *Store) SetMetrics(uid int, ms []internal.DailyMetric) {
	s.tx(fmt.Sprintf("SetMetrics(%d)", uid), func(t *sql.Tx) error {
		_, err := syncMetrics(t, uid, ms)
		return err
	})
}

func syncMetrics(t *sql.Tx, uid int, ms []internal.DailyMetric) (written int, err error) {
	rows, err := t.Query(metricSelect, uid)
	if err != nil {
		return 0, fmt.Errorf("reading current days: %w", err)
	}
	defer rows.Close()
	current := map[string]internal.DailyMetric{}
	for rows.Next() {
		m, err := scanMetric(rows)
		if err != nil {
			return 0, fmt.Errorf("scanning current days: %w", err)
		}
		current[m.Date] = m
	}
	if err := rows.Err(); err != nil {
		return 0, fmt.Errorf("reading current days: %w", err)
	}
	var changed []internal.DailyMetric
	for _, m := range ms {
		m.UserID = uid
		if was, ok := current[m.Date]; !ok || was != m {
			changed = append(changed, m)
		}
	}
	if len(changed) == 0 {
		return 0, nil
	}
	stmt, err := t.Prepare(`
INSERT INTO daily_metrics (user_id, date, hrv_ms, resting_hr, sleep_h,
                           sleep_score, body_battery_high, stress_avg,
                           weight_kg, body_fat_pct, total_kcal, active_kcal)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)
ON CONFLICT (user_id, date) DO UPDATE SET
    hrv_ms=EXCLUDED.hrv_ms, resting_hr=EXCLUDED.resting_hr,
    sleep_h=EXCLUDED.sleep_h, sleep_score=EXCLUDED.sleep_score,
    body_battery_high=EXCLUDED.body_battery_high,
    stress_avg=EXCLUDED.stress_avg,
    -- COALESCE: a sync window with no scale reading must not blank a
    -- weight recorded earlier for the same day.
    weight_kg=COALESCE(NULLIF(EXCLUDED.weight_kg,0), daily_metrics.weight_kg),
    body_fat_pct=COALESCE(NULLIF(EXCLUDED.body_fat_pct,0), daily_metrics.body_fat_pct),
    total_kcal=EXCLUDED.total_kcal, active_kcal=EXCLUDED.active_kcal`)
	if err != nil {
		return 0, fmt.Errorf("preparing: %w", err)
	}
	defer stmt.Close()

	for _, m := range changed {
		if _, err := stmt.Exec(uid, m.Date, m.HRVMs, m.RestingHR, m.SleepH,
			m.SleepScore, m.BodyBattery, m.StressAvg,
			m.WeightKg, m.BodyFatPct, m.TotalKcal, m.ActiveKcal); err != nil {
			return 0, fmt.Errorf("upsert %s: %w", m.Date, err)
		}
	}
	return len(changed), nil
}

func (s *Store) ReadMetrics(uid int) ([]internal.DailyMetric, error) {
	rows, err := s.conn.Query(metricSelect, uid)
	return readAll(rows, err, scanMetric)
}

// Laps are an activity's laps, or none if they have not been read yet.
func (s *Store) Laps(uid, activityID int) ([]internal.Lap, error) {
	var raw []byte
	err := s.conn.QueryRow(`SELECT laps FROM activity_laps WHERE user_id=$1 AND activity_id=$2`,
		uid, activityID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		log.Printf("db: Laps(%d,%d): %v", uid, activityID, err)
		return nil, err
	}
	var laps []internal.Lap
	return laps, json.Unmarshal(raw, &laps)
}

// SaveLaps keeps laps read from Garmin. They can be read again, so a failure
// is only logged.
func (s *Store) SaveLaps(uid, activityID int, laps []internal.Lap) {
	if _, err := s.conn.Exec(`
INSERT INTO activity_laps (user_id, activity_id, laps) VALUES ($1,$2,$3)
ON CONFLICT (user_id, activity_id) DO UPDATE SET laps=EXCLUDED.laps, read_at=now()`,
		uid, activityID, jsonb(laps)); err != nil {
		log.Printf("db: SaveLaps(%d,%d): %v", uid, activityID, err)
	}
}

// Recording is an activity from moment to moment, or nil if it has not been
// read yet.
func (s *Store) Recording(uid, activityID int) (*internal.Recording, error) {
	var raw []byte
	err := s.conn.QueryRow(`SELECT recording FROM activity_recordings WHERE user_id=$1 AND activity_id=$2`,
		uid, activityID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var rec internal.Recording
	return &rec, json.Unmarshal(raw, &rec)
}

// SaveRecording keeps a recording read from Garmin. It can be read again, so a
// failure is only logged.
func (s *Store) SaveRecording(uid, activityID int, rec internal.Recording) {
	if _, err := s.conn.Exec(`
INSERT INTO activity_recordings (user_id, activity_id, recording) VALUES ($1,$2,$3)
ON CONFLICT (user_id, activity_id) DO UPDATE SET recording=EXCLUDED.recording, read_at=now()`,
		uid, activityID, jsonb(rec)); err != nil {
		log.Printf("db: SaveRecording(%d,%d): %v", uid, activityID, err)
	}
}
