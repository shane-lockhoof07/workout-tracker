package db

import (
	"database/sql"
	"encoding/json"
	"fmt"

	"workout-tracker/internal"
)

// PRs holds personal records in Postgres. See internal/prs.go.
type PRs struct {
	DB *sql.DB
}

func (s *PRs) ListPRTrackers(uid int) ([]internal.PRTracker, error) {
	rows, err := s.DB.Query(`
SELECT id, name, sport, value_type, unit, higher_is_better, parts, link
  FROM pr_trackers WHERE user_id=$1 ORDER BY id`, uid)
	if err != nil {
		return nil, fmt.Errorf("listing PR trackers: %w", err)
	}
	defer rows.Close()
	out := []internal.PRTracker{}
	for rows.Next() {
		var t internal.PRTracker
		var parts, link []byte
		if err := rows.Scan(&t.ID, &t.Label, &t.Sport, &t.ValueType, &t.Unit,
			&t.HigherIsBetter, &parts, &link); err != nil {
			return nil, fmt.Errorf("reading PR tracker: %w", err)
		}
		if err := json.Unmarshal(parts, &t.Parts); err != nil {
			return nil, fmt.Errorf("PR tracker %d parts: %w", t.ID, err)
		}
		if len(link) > 0 {
			if err := json.Unmarshal(link, &t.Link); err != nil {
				return nil, fmt.Errorf("PR tracker %d link: %w", t.ID, err)
			}
		}
		t.Key, t.Custom = internal.PRTrackerKey(t.ID), true
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *PRs) SavePRTracker(uid int, t internal.PRTracker) error {
	if t.Parts == nil {
		t.Parts = []internal.PRPart{}
	}
	parts, err := json.Marshal(t.Parts)
	if err != nil {
		return fmt.Errorf("PR tracker parts: %w", err)
	}
	var link any // NULL when there is none
	if t.Link != nil {
		b, err := json.Marshal(t.Link)
		if err != nil {
			return fmt.Errorf("PR tracker link: %w", err)
		}
		link = string(b)
	}
	if _, err := s.DB.Exec(`
INSERT INTO pr_trackers (user_id, id, name, sport, value_type, unit, higher_is_better, parts, link)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
ON CONFLICT (user_id, id) DO UPDATE SET name=EXCLUDED.name, sport=EXCLUDED.sport,
    value_type=EXCLUDED.value_type, unit=EXCLUDED.unit,
    higher_is_better=EXCLUDED.higher_is_better, parts=EXCLUDED.parts, link=EXCLUDED.link`,
		uid, t.ID, t.Label, t.Sport, t.ValueType, t.Unit, t.HigherIsBetter, string(parts), link); err != nil {
		return fmt.Errorf("saving PR tracker: %w", err)
	}
	return nil
}

// DeletePRTracker removes a tracker with the results logged on it.
func (s *PRs) DeletePRTracker(uid, id int) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return fmt.Errorf("deleting PR tracker: %w", err)
	}
	defer tx.Rollback()
	key := internal.PRTrackerKey(id)
	if _, err := tx.Exec(`DELETE FROM pr_results WHERE user_id=$1 AND tracker=$2`, uid, key); err != nil {
		return fmt.Errorf("deleting PR tracker results: %w", err)
	}
	if _, err := tx.Exec(`DELETE FROM pr_hidden WHERE user_id=$1 AND tracker=$2`, uid, key); err != nil {
		return fmt.Errorf("deleting PR tracker visibility: %w", err)
	}
	if _, err := tx.Exec(`DELETE FROM pr_trackers WHERE user_id=$1 AND id=$2`, uid, id); err != nil {
		return fmt.Errorf("deleting PR tracker: %w", err)
	}
	return tx.Commit()
}

func (s *PRs) HiddenPRs(uid int) ([]string, error) {
	rows, err := s.DB.Query(`SELECT tracker FROM pr_hidden WHERE user_id=$1 ORDER BY tracker`, uid)
	if err != nil {
		return nil, fmt.Errorf("listing hidden PRs: %w", err)
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, fmt.Errorf("reading hidden PR: %w", err)
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

func (s *PRs) SetPRHidden(uid int, key string, hidden bool) error {
	q := `DELETE FROM pr_hidden WHERE user_id=$1 AND tracker=$2`
	if hidden {
		q = `INSERT INTO pr_hidden (user_id, tracker) VALUES ($1, $2) ON CONFLICT DO NOTHING`
	}
	if _, err := s.DB.Exec(q, uid, key); err != nil {
		return fmt.Errorf("hiding PR: %w", err)
	}
	return nil
}

func (s *PRs) ListPRResults(uid int) ([]internal.PRResult, error) {
	rows, err := s.DB.Query(`
SELECT id, tracker, date, value, parts, name, notes, applied
  FROM pr_results WHERE user_id=$1 ORDER BY date DESC, id DESC`, uid)
	if err != nil {
		return nil, fmt.Errorf("listing PR results: %w", err)
	}
	defer rows.Close()
	out := []internal.PRResult{}
	for rows.Next() {
		var r internal.PRResult
		var parts []byte
		if err := rows.Scan(&r.ID, &r.Tracker, &r.Date, &r.Value, &parts, &r.Name, &r.Notes, &r.Applied); err != nil {
			return nil, fmt.Errorf("reading PR result: %w", err)
		}
		if err := json.Unmarshal(parts, &r.Parts); err != nil {
			return nil, fmt.Errorf("PR result %d parts: %w", r.ID, err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *PRs) SavePRResult(uid int, r internal.PRResult) error {
	if r.Parts == nil {
		r.Parts = map[string]float64{}
	}
	parts, err := json.Marshal(r.Parts)
	if err != nil {
		return fmt.Errorf("PR result parts: %w", err)
	}
	if _, err := s.DB.Exec(`
INSERT INTO pr_results (user_id, id, tracker, date, value, parts, name, notes, applied)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
		uid, r.ID, r.Tracker, r.Date, r.Value, string(parts), r.Name, r.Notes, r.Applied); err != nil {
		return fmt.Errorf("saving PR result: %w", err)
	}
	return nil
}

func (s *PRs) DeletePRResult(uid, id int) error {
	if _, err := s.DB.Exec(`DELETE FROM pr_results WHERE user_id=$1 AND id=$2`, uid, id); err != nil {
		return fmt.Errorf("deleting PR result: %w", err)
	}
	return nil
}
