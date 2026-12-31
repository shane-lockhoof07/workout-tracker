package db

import (
	"database/sql"
	"fmt"
	"log"

	"workout-tracker/internal"
)

// --- planned sessions -------------------------------------------------------

const sessionSelect = `
SELECT user_id, id, COALESCE(plan_id,0), date, COALESCE(start_time,''), sport,
       duration_min, COALESCE(intensity,''), COALESCE(title,''),
       COALESCE(description,''), COALESCE(rationale,''), vectors, key, status,
       COALESCE(venue,''), blocks, planned_strength,
       shared_with_user_id, linked_activity_id, COALESCE(status_note,''),
       COALESCE(planned_date,''), COALESCE(link_note,''), distance_m, archived,
       COALESCE(test_kind,''), COALESCE(recipe,'')
  FROM planned_sessions WHERE user_id=$1`

func (s *Store) Sessions(uid int) []internal.PlannedSession {
	out, err := s.ReadSessions(uid)
	if err != nil {
		log.Printf("db: Sessions(%d): %v", uid, err)
	}
	return out
}

func (s *Store) ReadSessions(uid int) ([]internal.PlannedSession, error) {
	rows, err := s.conn.Query(sessionSelect+` ORDER BY date, start_time`, uid)
	return readAll(rows, err, scanSession)
}

func scanSession(rows *sql.Rows) (internal.PlannedSession, error) {
	var p internal.PlannedSession
	var vectors, blocks, strength []byte
	var shared, linked sql.NullInt64

	if err := rows.Scan(&p.UserID, &p.ID, &p.PlanID, &p.Date, &p.StartTime,
		&p.Sport, &p.DurationMin, &p.Intensity, &p.Title, &p.Description,
		&p.Rationale, &vectors, &p.Key, &p.Status, &p.Venue, &blocks,
		&strength, &shared, &linked, &p.StatusNote,
		&p.PlannedDate, &p.LinkNote, &p.DistanceM, &p.Archived, &p.TestKind, &p.Recipe); err != nil {
		return p, err
	}
	unjson(vectors, &p.Vectors)
	unjson(blocks, &p.Blocks)
	unjson(strength, &p.PlannedStrength)
	p.SharedWithUser = iptr(shared)
	p.LinkedActivity = iptr(linked)
	return p, nil
}

func sessionArgs(uid int, p internal.PlannedSession) []any {
	return []any{uid, p.ID, p.PlanID, p.Date, ns(p.StartTime),
		p.Sport, p.DurationMin, ns(p.Intensity), ns(p.Title),
		ns(p.Description), ns(p.Rationale), jsonbObj(p.Vectors), p.Key,
		p.Status, ns(p.Venue), jsonb(p.Blocks), jsonb(p.PlannedStrength),
		pv(p.SharedWithUser), pv(p.LinkedActivity),
		ns(p.StatusNote), ns(p.PlannedDate),
		ns(p.LinkNote), p.DistanceM, p.Archived, ns(p.TestKind), ns(p.Recipe)}
}

// SetSessions makes the stored sessions equal to ss, writing only what
// changed (see syncByID). The Garmin poll calls it every hour.
func (s *Store) SetSessions(uid int, ss []internal.PlannedSession) {
	s.tx(fmt.Sprintf("SetSessions(%d)", uid), func(t *sql.Tx) error {
		_, err := syncSessions(t, uid, ss)
		return err
	})
}

func syncSessions(t *sql.Tx, uid int, ss []internal.PlannedSession) (syncResult, error) {
	rows, err := t.Query(sessionSelect+` FOR UPDATE`, uid)
	if err != nil {
		return syncResult{}, fmt.Errorf("reading current rows: %w", err)
	}
	current := map[int]string{}
	for rows.Next() {
		p, err := scanSession(rows)
		if err != nil {
			rows.Close()
			return syncResult{}, fmt.Errorf("scanning current rows: %w", err)
		}
		current[p.ID] = fingerprint(sessionArgs(uid, p))
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return syncResult{}, err
	}
	want := make([]syncRow, len(ss))
	for i, p := range ss {
		args := sessionArgs(uid, p)
		want[i] = syncRow{ID: p.ID, Args: args, Fingerprint: fingerprint(args)}
	}
	return syncByID(t, "planned_sessions", uid, current, want, `
INSERT INTO planned_sessions (user_id, id, plan_id, date, start_time, sport,
    duration_min, intensity, title, description, rationale, vectors, key,
    status, venue, blocks, planned_strength, shared_with_user_id,
    linked_activity_id, status_note, planned_date, link_note, distance_m,
    archived, test_kind, recipe)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,$25,$26)
ON CONFLICT (user_id, id) DO UPDATE SET
    plan_id=EXCLUDED.plan_id, date=EXCLUDED.date, start_time=EXCLUDED.start_time,
    sport=EXCLUDED.sport, duration_min=EXCLUDED.duration_min,
    intensity=EXCLUDED.intensity, title=EXCLUDED.title,
    description=EXCLUDED.description, rationale=EXCLUDED.rationale,
    vectors=EXCLUDED.vectors, key=EXCLUDED.key, status=EXCLUDED.status,
    venue=EXCLUDED.venue, blocks=EXCLUDED.blocks,
    planned_strength=EXCLUDED.planned_strength,
    shared_with_user_id=EXCLUDED.shared_with_user_id,
    linked_activity_id=EXCLUDED.linked_activity_id,
    status_note=EXCLUDED.status_note, planned_date=EXCLUDED.planned_date,
    link_note=EXCLUDED.link_note, distance_m=EXCLUDED.distance_m,
    archived=EXCLUDED.archived, test_kind=EXCLUDED.test_kind,
    recipe=EXCLUDED.recipe`)
}

// --- plans ------------------------------------------------------------------

func (s *Store) Plans(uid int) []internal.Plan {
	rows, err := s.conn.Query(`
SELECT user_id, id, week_start, COALESCE(generated_at,''), tier,
       COALESCE(model,''), COALESCE(summary,''), cost_usd, COALESCE(status,'')
  FROM plans WHERE user_id=$1 ORDER BY week_start`, uid)
	if err != nil {
		log.Printf("db: Plans(%d): %v", uid, err)
		return []internal.Plan{}
	}
	defer rows.Close()

	out := []internal.Plan{}
	for rows.Next() {
		var p internal.Plan
		if err := rows.Scan(&p.UserID, &p.ID, &p.WeekStart, &p.GeneratedAt,
			&p.Tier, &p.Model, &p.Summary, &p.CostUSD, &p.Status); err != nil {
			log.Printf("db: Plans scan: %v", err)
			continue
		}
		out = append(out, p)
	}
	logCut("Plans", uid, rows)
	return out
}

func (s *Store) SetPlans(uid int, ps []internal.Plan) {
	s.tx(fmt.Sprintf("SetPlans(%d)", uid), func(t *sql.Tx) error {
		if _, err := t.Exec(`DELETE FROM plans WHERE user_id=$1`, uid); err != nil {
			return fmt.Errorf("clearing: %w", err)
		}
		for _, p := range ps {
			if _, err := t.Exec(`
INSERT INTO plans (user_id, id, week_start, generated_at, tier, model, summary,
                   cost_usd, status)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
				uid, p.ID, p.WeekStart, ns(p.GeneratedAt), p.Tier, ns(p.Model),
				ns(p.Summary), p.CostUSD, ns(p.Status)); err != nil {
				return fmt.Errorf("insert plan id=%d: %w", p.ID, err)
			}
		}
		return nil
	})
}

// --- training blocks --------------------------------------------------------

func (s *Store) TrainingBlocks(uid int) []internal.TrainingBlock {
	rows, err := s.conn.Query(
		`SELECT data FROM training_blocks WHERE user_id=$1 ORDER BY id`, uid)
	if err != nil {
		log.Printf("db: TrainingBlocks(%d): %v", uid, err)
		return []internal.TrainingBlock{}
	}
	defer rows.Close()

	out := []internal.TrainingBlock{}
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			log.Printf("db: TrainingBlocks scan: %v", err)
			continue
		}
		var b internal.TrainingBlock
		unjson(raw, &b)
		out = append(out, b)
	}
	logCut("TrainingBlocks", uid, rows)
	return out
}

func (s *Store) SaveTrainingBlock(uid int, b internal.TrainingBlock) internal.TrainingBlock {
	if b.ID == 0 {
		b.ID = s.NextID()
	}
	b.UserID = uid
	if _, err := s.conn.Exec(`
INSERT INTO training_blocks (user_id, id, data) VALUES ($1,$2,$3)
ON CONFLICT (user_id, id) DO UPDATE SET data=EXCLUDED.data`,
		uid, b.ID, jsonb(b)); err != nil {
		log.Printf("db: SaveTrainingBlock(%d): %v", uid, err)
	}
	return b
}

// --- shifts -----------------------------------------------------------------

func (s *Store) Shifts(uid int) map[string]internal.Shift {
	rows, err := s.conn.Query(`
SELECT user_id, id, date, shift_type, COALESCE(start_time,''),
       COALESCE(end_time,''), COALESCE(source,''), locked
  FROM shifts WHERE user_id=$1`, uid)
	if err != nil {
		log.Printf("db: Shifts(%d): %v", uid, err)
		return map[string]internal.Shift{}
	}
	defer rows.Close()

	out := map[string]internal.Shift{}
	for rows.Next() {
		var sh internal.Shift
		if err := rows.Scan(&sh.UserID, &sh.ID, &sh.Date, &sh.ShiftType,
			&sh.StartTime, &sh.EndTime, &sh.Source, &sh.Locked); err != nil {
			log.Printf("db: Shifts scan: %v", err)
			continue
		}
		out[sh.Date] = sh
	}
	logCut("Shifts", uid, rows)
	return out
}

// SetShift writes one day's shift. The date is the key, so re-setting a day
// replaces it rather than accumulating rows.
func (s *Store) SetShift(uid int, sh internal.Shift) {
	if sh.ID == 0 {
		sh.ID = s.NextID()
	}
	if _, err := s.conn.Exec(`
INSERT INTO shifts (user_id, date, id, shift_type, start_time, end_time,
                    source, locked)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
ON CONFLICT (user_id, date) DO UPDATE SET
    shift_type=EXCLUDED.shift_type, start_time=EXCLUDED.start_time,
    end_time=EXCLUDED.end_time, source=EXCLUDED.source, locked=EXCLUDED.locked`,
		uid, sh.Date, sh.ID, sh.ShiftType, ns(sh.StartTime), ns(sh.EndTime),
		ns(sh.Source), sh.Locked); err != nil {
		log.Printf("db: SetShift(%d,%s): %v", uid, sh.Date, err)
	}
}

// --- calendar blocks --------------------------------------------------------

func (s *Store) Blocks(uid int) []internal.CalendarBlock {
	out, err := s.ReadBlocks(uid)
	if err != nil {
		log.Printf("db: Blocks(%d): %v", uid, err)
	}
	return out
}

func (s *Store) ReadBlocks(uid int) ([]internal.CalendarBlock, error) {
	rows, err := s.conn.Query(`
SELECT user_id, id, date, COALESCE(start_time,''), COALESCE(end_time,''),
       busy, COALESCE(label,'')
  FROM calendar_blocks WHERE user_id=$1 ORDER BY date, start_time`, uid)
	return readAll(rows, err, scanCalendarBlock)
}

func scanCalendarBlock(rows *sql.Rows) (internal.CalendarBlock, error) {
	var b internal.CalendarBlock
	err := rows.Scan(&b.UserID, &b.ID, &b.Date, &b.StartTime,
		&b.EndTime, &b.Busy, &b.Label)
	return b, err
}

// SetBlocks replaces the user's calendar blocks. It answers with an error,
// so that nobody is told their busy times are known when they are not.
func (s *Store) SetBlocks(uid int, blocks []internal.CalendarBlock) error {
	t, err := s.conn.Begin()
	if err != nil {
		return err
	}
	defer t.Rollback() //nolint:errcheck // does nothing once committed
	if _, err := t.Exec(`DELETE FROM calendar_blocks WHERE user_id=$1`, uid); err != nil {
		return err
	}
	for _, b := range blocks {
		if _, err := t.Exec(`
INSERT INTO calendar_blocks (user_id, id, date, start_time, end_time, busy, label)
VALUES ($1,$2,$3,$4,$5,$6,$7)`,
			uid, b.ID, b.Date, b.StartTime, b.EndTime, b.Busy, ns(b.Label)); err != nil {
			return err
		}
	}
	return t.Commit()
}

// --- model usage ------------------------------------------------------------

// RecordUsage logs one model call.
//
// Best-effort by design: a failure to write an accounting row must never fail
// the request that made the call. A logged error is the right outcome —
// losing a week's plan because the audit insert failed would be absurd.
func (s *Store) RecordUsage(u internal.ModelUsage) {
	if _, err := s.conn.Exec(`
INSERT INTO model_usage (user_id, route, provider, model, input_tokens,
    output_tokens, cost_usd, latency_ms, stubbed)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
		u.UserID, u.Route, ns(u.Provider), ns(u.Model), u.InputTokens,
		u.OutputTokens, u.CostUSD, u.LatencyMs, u.Stubbed); err != nil {
		log.Printf("db: RecordUsage(%d, %s): %v", u.UserID, u.Route, err)
	}
}

func (s *Store) Usage(uid, limit int) []internal.ModelUsage {
	if limit <= 0 {
		limit = 200
	}
	rows, err := s.conn.Query(`
SELECT id, user_id, route, COALESCE(provider,''), COALESCE(model,''),
       input_tokens, output_tokens, cost_usd, latency_ms, stubbed,
       to_char(created_at, 'YYYY-MM-DD"T"HH24:MI:SSOF')
  FROM model_usage WHERE user_id=$1
 ORDER BY created_at DESC LIMIT $2`, uid, limit)
	if err != nil {
		log.Printf("db: Usage(%d): %v", uid, err)
		return []internal.ModelUsage{}
	}
	defer rows.Close()

	out := []internal.ModelUsage{}
	for rows.Next() {
		var u internal.ModelUsage
		if err := rows.Scan(&u.ID, &u.UserID, &u.Route, &u.Provider, &u.Model,
			&u.InputTokens, &u.OutputTokens, &u.CostUSD, &u.LatencyMs,
			&u.Stubbed, &u.CreatedAt); err != nil {
			log.Printf("db: Usage scan: %v", err)
			continue
		}
		out = append(out, u)
	}
	logCut("Usage", uid, rows)
	return out
}
