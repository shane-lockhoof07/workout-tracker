package db

import (
	"database/sql"
	"fmt"
	"log"

	"workout-tracker/internal"
)

// --- events -----------------------------------------------------------------

func (s *Store) Events(uid int) []internal.Event {
	rows, err := s.conn.Query(`
SELECT user_id, id, name, kind, date, COALESCE(end_date,''),
       COALESCE(priority,''), COALESCE(location,''), altitude_m,
       arrive_days_before, COALESCE(notes,''), sub_events, goal_lifts, review
  FROM events WHERE user_id=$1 ORDER BY date`, uid)
	if err != nil {
		log.Printf("db: Events(%d): %v", uid, err)
		return []internal.Event{}
	}
	defer rows.Close()

	out := []internal.Event{}
	for rows.Next() {
		var e internal.Event
		var alt int
		var subs, lifts []byte
		if err := rows.Scan(&e.UserID, &e.ID, &e.Name, &e.Kind, &e.Date,
			&e.EndDate, &e.Priority, &e.Location, &alt, &e.ArriveDaysBefore,
			&e.Notes, &subs, &lifts, &e.Review); err != nil {
			log.Printf("db: Events scan: %v", err)
			continue
		}
		e.AltitudeM = internal.Metres(alt)
		unjson(subs, &e.SubEvents)
		unjson(lifts, &e.GoalLifts)
		out = append(out, e)
	}
	logCut("Events", uid, rows)
	return out
}

func (s *Store) SaveEvent(uid int, e internal.Event) internal.Event {
	e.UserID = uid
	if e.ID == 0 {
		e.ID = s.NextID()
	}
	if err := s.conn.QueryRow(`
INSERT INTO events (user_id, id, name, kind, date, end_date, priority, location,
                    altitude_m, arrive_days_before, notes, sub_events, goal_lifts)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)
ON CONFLICT (user_id, id) DO UPDATE SET
    name=EXCLUDED.name, kind=EXCLUDED.kind, date=EXCLUDED.date,
    end_date=EXCLUDED.end_date, priority=EXCLUDED.priority,
    location=EXCLUDED.location, altitude_m=EXCLUDED.altitude_m,
    arrive_days_before=EXCLUDED.arrive_days_before, notes=EXCLUDED.notes,
    sub_events=EXCLUDED.sub_events, goal_lifts=EXCLUDED.goal_lifts
RETURNING review`,
		uid, e.ID, e.Name, e.Kind, e.Date, ns(e.EndDate), ns(e.Priority),
		ns(e.Location), e.AltitudeM.Int(), e.ArriveDaysBefore, ns(e.Notes),
		jsonb(e.SubEvents), jsonb(e.GoalLifts)).Scan(&e.Review); err != nil {
		log.Printf("db: SaveEvent(%d): %v", uid, err)
	}
	return e
}

// SaveEventReview stores how an event went. false means there is no such event.
func (s *Store) SaveEventReview(uid, id int, review string) (bool, error) {
	res, err := s.conn.Exec(`UPDATE events SET review=$3 WHERE user_id=$1 AND id=$2`, uid, id, review)
	if err != nil {
		return false, fmt.Errorf("saving event review: %w", err)
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// DeleteEvent removes an event and everything that hangs off it. Targets and
// assessments are meaningless without their event, and leaving them would
// resurrect as orphans against a future event that reuses the id.
func (s *Store) DeleteEvent(uid, id int) bool {
	var deleted bool
	s.tx(fmt.Sprintf("DeleteEvent(%d,%d)", uid, id), func(t *sql.Tx) error {
		res, err := t.Exec(`DELETE FROM events WHERE user_id=$1 AND id=$2`, uid, id)
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		if n == 0 {
			return nil
		}
		deleted = true
		if _, err := t.Exec(`DELETE FROM targets WHERE user_id=$1 AND event_id=$2`, uid, id); err != nil {
			return fmt.Errorf("cascading targets: %w", err)
		}
		if _, err := t.Exec(`DELETE FROM assessments WHERE user_id=$1 AND event_id=$2`, uid, id); err != nil {
			return fmt.Errorf("cascading assessments: %w", err)
		}
		return nil
	})
	return deleted
}

// --- prediction reviews -----------------------------------------------------

func (s *Store) PredictionReviews(uid int) []internal.StoredReview {
	rows, err := s.conn.Query(`
SELECT event_id, review, inputs, reviewed_at FROM prediction_reviews WHERE user_id=$1`, uid)
	if err != nil {
		log.Printf("db: PredictionReviews(%d): %v", uid, err)
		return nil
	}
	defer rows.Close()

	var out []internal.StoredReview
	for rows.Next() {
		var r internal.StoredReview
		var review, inputs []byte
		if err := rows.Scan(&r.EventID, &review, &inputs, &r.ReviewedAt); err != nil {
			log.Printf("db: PredictionReviews scan: %v", err)
			continue
		}
		unjson(review, &r.Review)
		unjson(inputs, &r.Inputs)
		out = append(out, r)
	}
	logCut("PredictionReviews", uid, rows)
	return out
}

func (s *Store) SavePredictionReview(uid int, r internal.StoredReview) {
	if _, err := s.conn.Exec(`
INSERT INTO prediction_reviews (user_id, event_id, review, inputs, reviewed_at)
VALUES ($1,$2,$3,$4,$5)
ON CONFLICT (user_id, event_id) DO UPDATE SET
    review=EXCLUDED.review, inputs=EXCLUDED.inputs, reviewed_at=EXCLUDED.reviewed_at`,
		uid, r.EventID, jsonb(r.Review), jsonb(r.Inputs), r.ReviewedAt); err != nil {
		log.Printf("db: SavePredictionReview(%d,%d): %v", uid, r.EventID, err)
	}
}

// --- dismissed suggestions --------------------------------------------------

func (s *Store) DismissedFixes(uid int) ([]internal.DismissedFix, error) {
	rows, err := s.conn.Query(`SELECT event_id, fix, goal FROM dismissed_fixes WHERE user_id=$1`, uid)
	if err != nil {
		return nil, fmt.Errorf("reading dismissed suggestions: %w", err)
	}
	defer rows.Close()
	var out []internal.DismissedFix
	for rows.Next() {
		var d internal.DismissedFix
		if err := rows.Scan(&d.EventID, &d.Fix, &d.Goal); err != nil {
			return nil, fmt.Errorf("reading dismissed suggestions: %w", err)
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *Store) DismissFix(uid int, d internal.DismissedFix) error {
	_, err := s.conn.Exec(`
INSERT INTO dismissed_fixes (user_id, event_id, fix, goal) VALUES ($1,$2,$3,$4)
ON CONFLICT (user_id, event_id, fix) DO UPDATE SET goal=EXCLUDED.goal`, uid, d.EventID, d.Fix, d.Goal)
	return err
}

func (s *Store) RestoreFix(uid, eventID int, fix string) error {
	_, err := s.conn.Exec(`DELETE FROM dismissed_fixes WHERE user_id=$1 AND event_id=$2 AND fix=$3`, uid, eventID, fix)
	return err
}

// --- targets ----------------------------------------------------------------

func (s *Store) Targets(uid int) []internal.Target {
	rows, err := s.conn.Query(`
SELECT id, event_id, discipline, target_time_s, version, active
  FROM targets WHERE user_id=$1 ORDER BY event_id, version`, uid)
	if err != nil {
		log.Printf("db: Targets(%d): %v", uid, err)
		return []internal.Target{}
	}
	defer rows.Close()

	out := []internal.Target{}
	for rows.Next() {
		var t internal.Target
		if err := rows.Scan(&t.ID, &t.EventID, &t.Discipline, &t.TargetTimeS,
			&t.Version, &t.Active); err != nil {
			log.Printf("db: Targets scan: %v", err)
			continue
		}
		out = append(out, t)
	}
	logCut("Targets", uid, rows)
	return out
}

// SaveTargets replaces the targets for one event, leaving other events alone.
func (s *Store) SaveTargets(uid, eventID int, ts []internal.Target) {
	s.tx(fmt.Sprintf("SaveTargets(%d,%d)", uid, eventID), func(tx *sql.Tx) error {
		if _, err := tx.Exec(
			`DELETE FROM targets WHERE user_id=$1 AND event_id=$2`, uid, eventID); err != nil {
			return fmt.Errorf("clearing: %w", err)
		}
		for _, t := range ts {
			if t.ID == 0 {
				t.ID = s.NextID()
			}
			if _, err := tx.Exec(`
INSERT INTO targets (user_id, id, event_id, discipline, target_time_s, version, active)
VALUES ($1,$2,$3,$4,$5,$6,$7)`,
				uid, t.ID, eventID, t.Discipline, t.TargetTimeS, t.Version,
				t.Active); err != nil {
				return fmt.Errorf("insert target id=%d: %w", t.ID, err)
			}
		}
		return nil
	})
}

// --- goals ------------------------------------------------------------------

func (s *Store) Goals(uid int) []internal.Goal {
	rows, err := s.conn.Query(`
SELECT user_id, id, name, COALESCE(kind,''), COALESCE(discipline,''),
       COALESCE(target_date,''), event_id, COALESCE(description,''),
       COALESCE(metric,''), COALESCE(target_value,0), COALESCE(current_value,0),
       COALESCE(unit,''), COALESCE(priority,''), active, COALESCE(created_at,'')
  FROM goals WHERE user_id=$1 ORDER BY id`, uid)
	if err != nil {
		log.Printf("db: Goals(%d): %v", uid, err)
		return []internal.Goal{}
	}
	defer rows.Close()

	out := []internal.Goal{}
	for rows.Next() {
		var g internal.Goal
		var eventID sql.NullInt64
		if err := rows.Scan(&g.UserID, &g.ID, &g.Name, &g.Kind, &g.Discipline,
			&g.TargetDate, &eventID, &g.Description, &g.Metric, &g.TargetValue,
			&g.CurrentValue, &g.Unit, &g.Priority, &g.Active,
			&g.CreatedAt); err != nil {
			log.Printf("db: Goals scan: %v", err)
			continue
		}
		g.EventID = iptr(eventID)
		out = append(out, g)
	}
	logCut("Goals", uid, rows)
	return out
}

func (s *Store) SaveGoal(uid int, g internal.Goal) internal.Goal {
	g.UserID = uid
	if g.ID == 0 {
		g.ID = s.NextID()
	}
	if _, err := s.conn.Exec(`
INSERT INTO goals (user_id, id, name, kind, discipline, target_date, event_id,
                   description, metric, target_value, current_value, unit,
                   priority, active, created_at)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)
ON CONFLICT (user_id, id) DO UPDATE SET
    name=EXCLUDED.name, kind=EXCLUDED.kind, discipline=EXCLUDED.discipline,
    target_date=EXCLUDED.target_date, event_id=EXCLUDED.event_id,
    description=EXCLUDED.description, metric=EXCLUDED.metric,
    target_value=EXCLUDED.target_value, current_value=EXCLUDED.current_value,
    unit=EXCLUDED.unit, priority=EXCLUDED.priority, active=EXCLUDED.active,
    created_at=EXCLUDED.created_at`,
		uid, g.ID, g.Name, ns(g.Kind), ns(g.Discipline), ns(g.TargetDate),
		pv(g.EventID), ns(g.Description), ns(g.Metric), g.TargetValue,
		g.CurrentValue, ns(g.Unit), ns(g.Priority), g.Active,
		ns(g.CreatedAt)); err != nil {
		log.Printf("db: SaveGoal(%d): %v", uid, err)
	}
	return g
}

func (s *Store) DeleteGoal(uid, id int) bool {
	res, err := s.conn.Exec(`DELETE FROM goals WHERE user_id=$1 AND id=$2`, uid, id)
	if err != nil {
		log.Printf("db: DeleteGoal(%d,%d): %v", uid, id, err)
		return false
	}
	n, _ := res.RowsAffected()
	return n > 0
}
