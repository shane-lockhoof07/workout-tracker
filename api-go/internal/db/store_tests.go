package db

import (
	"database/sql"
	"fmt"
	"log"

	"workout-tracker/internal"
)

// --- test results -----------------------------------------------------------

func (s *Store) Tests(uid int) []internal.TestResult {
	out, err := s.ReadTests(uid)
	if err != nil {
		log.Printf("db: Tests(%d): %v", uid, err)
	}
	return out
}

func (s *Store) ReadTests(uid int) ([]internal.TestResult, error) {
	rows, err := s.conn.Query(`
SELECT user_id, id, kind, date, inputs, derived, display, COALESCE(notes,''),
       COALESCE(conditions,''), applied, COALESCE(caveat,''), archived
  FROM test_results WHERE user_id=$1 ORDER BY date`, uid)
	return readAll(rows, err, scanTest)
}

func scanTest(rows *sql.Rows) (internal.TestResult, error) {
	var t internal.TestResult
	var kind string
	var inputs, derived, display []byte
	if err := rows.Scan(&t.UserID, &t.ID, &kind, &t.Date, &inputs, &derived,
		&display, &t.Notes, &t.Conditions, &t.Applied, &t.Caveat, &t.Archived); err != nil {
		return t, err
	}
	t.Kind = internal.TestKind(kind)
	unjson(inputs, &t.Inputs)
	unjson(derived, &t.Derived)
	unjson(display, &t.Display)
	return t, nil
}

func (s *Store) SaveTest(uid int, t internal.TestResult) internal.TestResult {
	t.UserID = uid
	if t.ID == 0 {
		t.ID = s.NextID()
	}
	if _, err := s.conn.Exec(`
INSERT INTO test_results (user_id, id, kind, date, inputs, derived, display,
                          notes, conditions, applied, caveat, archived)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)
ON CONFLICT (user_id, id) DO UPDATE SET
    kind=EXCLUDED.kind, date=EXCLUDED.date, inputs=EXCLUDED.inputs,
    derived=EXCLUDED.derived, display=EXCLUDED.display, notes=EXCLUDED.notes,
    conditions=EXCLUDED.conditions, applied=EXCLUDED.applied,
    caveat=EXCLUDED.caveat, archived=EXCLUDED.archived`,
		uid, t.ID, string(t.Kind), t.Date, jsonbObj(t.Inputs), jsonbObj(t.Derived),
		jsonbObj(t.Display), ns(t.Notes), ns(t.Conditions), t.Applied,
		ns(t.Caveat), t.Archived); err != nil {
		log.Printf("db: SaveTest(%d): %v", uid, err)
	}
	return t
}

func (s *Store) DeleteTest(uid, id int) bool {
	res, err := s.conn.Exec(`DELETE FROM test_results WHERE user_id=$1 AND id=$2`, uid, id)
	if err != nil {
		log.Printf("db: DeleteTest(%d,%d): %v", uid, id, err)
		return false
	}
	n, _ := res.RowsAffected()
	return n > 0
}

// --- custom protocols -------------------------------------------------------

func (s *Store) CustomProtocols(uid int) []internal.CustomProtocol {
	out, err := s.ReadCustomProtocols(uid)
	if err != nil {
		log.Printf("db: CustomProtocols(%d): %v", uid, err)
	}
	return out
}

func (s *Store) ReadCustomProtocols(uid int) ([]internal.CustomProtocol, error) {
	rows, err := s.conn.Query(`
SELECT user_id, id, name, COALESCE(discipline,''), COALESCE(measures,''),
       COALESCE(unit,''), higher_is_better, COALESCE(description,''), steps,
       retest_after_days, kind, pinned, COALESCE(value_type,'')
  FROM custom_protocols WHERE user_id=$1 ORDER BY id`, uid)
	return readAll(rows, err, scanCustomProtocol)
}

func scanCustomProtocol(rows *sql.Rows) (internal.CustomProtocol, error) {
	var c internal.CustomProtocol
	var kind string
	var steps []byte
	if err := rows.Scan(&c.UserID, &c.ID, &c.Name, &c.Discipline,
		&c.Measures, &c.Unit, &c.HigherIsBetter, &c.Description, &steps,
		&c.RetestAfterDays, &kind, &c.Pinned, &c.ValueType); err != nil {
		return c, err
	}
	c.Kind = internal.TestKind(kind)
	unjson(steps, &c.Steps)
	return c, nil
}

func (s *Store) SaveCustomProtocol(uid int, c internal.CustomProtocol) internal.CustomProtocol {
	c.UserID = uid
	if c.ID == 0 {
		c.ID = s.NextID()
	}
	// Kind keys results back to the protocol, so it must exist before any
	// result references it.
	if c.Kind == "" {
		c.Kind = internal.TestKind(fmt.Sprintf("custom_%d", c.ID))
	}
	if _, err := s.conn.Exec(`
INSERT INTO custom_protocols (user_id, id, name, discipline, measures, unit,
    higher_is_better, description, steps, retest_after_days, kind, pinned,
    value_type)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)
ON CONFLICT (user_id, id) DO UPDATE SET
    name=EXCLUDED.name, discipline=EXCLUDED.discipline,
    measures=EXCLUDED.measures, unit=EXCLUDED.unit,
    higher_is_better=EXCLUDED.higher_is_better,
    description=EXCLUDED.description, steps=EXCLUDED.steps,
    retest_after_days=EXCLUDED.retest_after_days, kind=EXCLUDED.kind,
    pinned=EXCLUDED.pinned, value_type=EXCLUDED.value_type`,
		uid, c.ID, c.Name, ns(c.Discipline), ns(c.Measures), ns(c.Unit),
		c.HigherIsBetter, ns(c.Description), jsonb(c.Steps),
		c.RetestAfterDays, string(c.Kind), c.Pinned, ns(c.ValueType)); err != nil {
		log.Printf("db: SaveCustomProtocol(%d): %v", uid, err)
	}
	return c
}

// DeleteCustomProtocol removes the protocol and the results recorded against
// it — those results have no meaning once the definition of what was measured
// is gone.
func (s *Store) DeleteCustomProtocol(uid, id int) bool {
	var deleted bool
	s.tx(fmt.Sprintf("DeleteCustomProtocol(%d,%d)", uid, id), func(t *sql.Tx) error {
		var kind string
		err := t.QueryRow(
			`SELECT kind FROM custom_protocols WHERE user_id=$1 AND id=$2`,
			uid, id).Scan(&kind)
		if err == sql.ErrNoRows {
			return nil
		}
		if err != nil {
			return err
		}
		if _, err := t.Exec(
			`DELETE FROM custom_protocols WHERE user_id=$1 AND id=$2`, uid, id); err != nil {
			return err
		}
		if _, err := t.Exec(
			`DELETE FROM test_results WHERE user_id=$1 AND kind=$2`, uid, kind); err != nil {
			return fmt.Errorf("cascading results: %w", err)
		}
		if _, err := t.Exec(
			`DELETE FROM pinned_tests WHERE user_id=$1 AND kind=$2`, uid, kind); err != nil {
			return fmt.Errorf("cascading pin: %w", err)
		}
		deleted = true
		return nil
	})
	return deleted
}

// --- pinned tests -----------------------------------------------------------

func (s *Store) PinnedTests(uid int) []string {
	rows, err := s.conn.Query(
		`SELECT kind FROM pinned_tests WHERE user_id=$1 ORDER BY kind`, uid)
	if err != nil {
		log.Printf("db: PinnedTests(%d): %v", uid, err)
		return []string{}
	}
	defer rows.Close()

	out := []string{}
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			log.Printf("db: PinnedTests scan: %v", err)
			continue
		}
		out = append(out, k)
	}
	logCut("PinnedTests", uid, rows)
	return out
}

func (s *Store) SetPinnedTests(uid int, kinds []string) {
	s.tx(fmt.Sprintf("SetPinnedTests(%d)", uid), func(t *sql.Tx) error {
		if _, err := t.Exec(`DELETE FROM pinned_tests WHERE user_id=$1`, uid); err != nil {
			return fmt.Errorf("clearing: %w", err)
		}
		for _, k := range kinds {
			if _, err := t.Exec(
				`INSERT INTO pinned_tests (user_id, kind) VALUES ($1,$2)
                 ON CONFLICT DO NOTHING`, uid, k); err != nil {
				return fmt.Errorf("insert pin %q: %w", k, err)
			}
		}
		return nil
	})
}

// --- athlete refs -----------------------------------------------------------

func (s *Store) Refs(uid int) internal.AthleteRefs {
	r, err := s.ReadRefs(uid)
	if err != nil {
		log.Printf("db: Refs(%d): %v", uid, err)
	}
	return r
}

func (s *Store) ReadRefs(uid int) (internal.AthleteRefs, error) {
	var r internal.AthleteRefs
	err := s.conn.QueryRow(`
SELECT run_ref_distance_m, run_ref_time_s, run_exponent, ftp_watts,
       swim_css_per_100_s, weight_kg
  FROM athlete_refs WHERE user_id=$1`, uid).Scan(
		&r.RunRefDistanceM, &r.RunRefTimeS, &r.RunExponent, &r.FTPWatts,
		&r.SwimCSSPer100S, &r.WeightKg)
	// No row is normal for a new athlete: the zero value means "no reference
	// performance yet", which the predictors already handle.
	if err == sql.ErrNoRows {
		err = nil
	}
	return r, err
}

func (s *Store) SetRefs(uid int, r internal.AthleteRefs) {
	if _, err := s.conn.Exec(`
INSERT INTO athlete_refs (user_id, run_ref_distance_m, run_ref_time_s,
                          run_exponent, ftp_watts, swim_css_per_100_s, weight_kg)
VALUES ($1,$2,$3,$4,$5,$6,$7)
ON CONFLICT (user_id) DO UPDATE SET
    run_ref_distance_m=EXCLUDED.run_ref_distance_m,
    run_ref_time_s=EXCLUDED.run_ref_time_s,
    run_exponent=EXCLUDED.run_exponent, ftp_watts=EXCLUDED.ftp_watts,
    swim_css_per_100_s=EXCLUDED.swim_css_per_100_s,
    weight_kg=EXCLUDED.weight_kg`,
		uid, r.RunRefDistanceM, r.RunRefTimeS, r.RunExponent, r.FTPWatts,
		r.SwimCSSPer100S, r.WeightKg); err != nil {
		log.Printf("db: SetRefs(%d): %v", uid, err)
	}
}

// --- readiness assessments --------------------------------------------------

func (s *Store) Assessments(uid int) []internal.ReadinessAssessment {
	rows, err := s.conn.Query(
		`SELECT data FROM assessments WHERE user_id=$1 ORDER BY generated_at`, uid)
	if err != nil {
		log.Printf("db: Assessments(%d): %v", uid, err)
		return []internal.ReadinessAssessment{}
	}
	defer rows.Close()

	out := []internal.ReadinessAssessment{}
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			log.Printf("db: Assessments scan: %v", err)
			continue
		}
		var a internal.ReadinessAssessment
		unjson(raw, &a)
		out = append(out, a)
	}
	logCut("Assessments", uid, rows)
	return out
}

// SaveAssessment appends a run. Keyed by (event, generated_at) so the weekly
// history accumulates rather than each run overwriting the last — the trend of
// verdicts over time is the point.
func (s *Store) SaveAssessment(uid int, a internal.ReadinessAssessment) {
	if _, err := s.conn.Exec(`
INSERT INTO assessments (user_id, event_id, generated_at, data)
VALUES ($1,$2,$3,$4)
ON CONFLICT (user_id, event_id, generated_at) DO UPDATE SET data=EXCLUDED.data`,
		uid, a.EventID, a.GeneratedAt, jsonb(a)); err != nil {
		log.Printf("db: SaveAssessment(%d): %v", uid, err)
	}
}

// --- archived tests ---------------------------------------------------------

// ArchivedTests returns the kinds of test the user has archived from their
// library, standard or custom.
func (s *Store) ArchivedTests(uid int) []string {
	out, err := s.ReadArchivedTests(uid)
	if err != nil {
		log.Printf("db: ArchivedTests(%d): %v", uid, err)
	}
	return out
}

func (s *Store) ReadArchivedTests(uid int) ([]string, error) {
	rows, err := s.conn.Query(
		`SELECT kind FROM archived_tests WHERE user_id=$1 ORDER BY kind`, uid)
	return readAll(rows, err, scanText)
}

func scanText(rows *sql.Rows) (string, error) {
	var v string
	err := rows.Scan(&v)
	return v, err
}

func (s *Store) SetArchivedTests(uid int, kinds []string) {
	s.tx(fmt.Sprintf("SetArchivedTests(%d)", uid), func(t *sql.Tx) error {
		if _, err := t.Exec(`DELETE FROM archived_tests WHERE user_id=$1`, uid); err != nil {
			return fmt.Errorf("clearing: %w", err)
		}
		for _, k := range kinds {
			if _, err := t.Exec(`INSERT INTO archived_tests (user_id, kind) VALUES ($1,$2)
                 ON CONFLICT DO NOTHING`, uid, k); err != nil {
				return fmt.Errorf("insert %q: %w", k, err)
			}
		}
		return nil
	})
}
