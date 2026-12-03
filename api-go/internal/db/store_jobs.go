package db

import (
	"database/sql"
	"encoding/json"
	"log"
	"time"

	"workout-tracker/internal"
)

// Durable AI jobs. See internal/jobs.go for why they exist.

func nullText(b json.RawMessage) any {
	if len(b) == 0 {
		return nil
	}
	return string(b)
}

func nullTime(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// SaveJob inserts or updates a job. Called once when it starts and once when
// it finishes, and again if it is acknowledged.
func (s *Store) SaveJob(j internal.AIJob) {
	if _, err := s.conn.Exec(`
INSERT INTO ai_jobs (id, user_id, kind, key, status, request, http_status,
    result, error, acknowledged, created_at, finished_at)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)
ON CONFLICT (id) DO UPDATE SET
    status = EXCLUDED.status, http_status = EXCLUDED.http_status,
    result = EXCLUDED.result, error = EXCLUDED.error,
    acknowledged = EXCLUDED.acknowledged, finished_at = EXCLUDED.finished_at`,
		j.ID, j.UserID, j.Kind, j.Key, j.Status, nullText(j.Request),
		j.HTTPStatus, nullText(j.Result), j.Error, j.Acknowledged,
		j.CreatedAt, nullTime(j.FinishedAt)); err != nil {
		log.Printf("db: SaveJob(%s, %s): %v", j.ID, j.Kind, err)
	}
}

// Timestamps are rendered in UTC with a "Z". to_char's OF gives "+00",
// which is not RFC 3339 and which browsers parse as Invalid Date — so a
// finished job's age came out as NaN and the 24-hour resume check misfired.
const jobColumns = `id, user_id, kind, key, status, request, http_status,
    result, error, acknowledged,
    to_char(created_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'),
    COALESCE(to_char(finished_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'), '')`

func scanJob(row interface{ Scan(...any) error }) (internal.AIJob, error) {
	var j internal.AIJob
	var req, res sql.NullString
	err := row.Scan(&j.ID, &j.UserID, &j.Kind, &j.Key, &j.Status, &req,
		&j.HTTPStatus, &res, &j.Error, &j.Acknowledged, &j.CreatedAt, &j.FinishedAt)
	if req.Valid {
		j.Request = json.RawMessage(req.String)
	}
	if res.Valid {
		j.Result = json.RawMessage(res.String)
	}
	return j, err
}

func (s *Store) Job(uid int, id string) (internal.AIJob, bool) {
	j, err := scanJob(s.conn.QueryRow(
		`SELECT `+jobColumns+` FROM ai_jobs WHERE id=$1 AND user_id=$2`, id, uid))
	if err == sql.ErrNoRows {
		return internal.AIJob{}, false
	}
	if err != nil {
		log.Printf("db: Job(%s): %v", id, err)
		return internal.AIJob{}, false
	}
	return j, true
}

func (s *Store) LatestJob(uid int, kind, key string) (internal.AIJob, bool) {
	j, err := scanJob(s.conn.QueryRow(`SELECT `+jobColumns+` FROM ai_jobs
 WHERE user_id=$1 AND kind=$2 AND key=$3
 ORDER BY created_at DESC LIMIT 1`, uid, kind, key))
	if err == sql.ErrNoRows {
		return internal.AIJob{}, false
	}
	if err != nil {
		log.Printf("db: LatestJob(%s, %s): %v", kind, key, err)
		return internal.AIJob{}, false
	}
	return j, true
}

func (s *Store) InterruptRunningJobs(note string) int {
	res, err := s.conn.Exec(`UPDATE ai_jobs
   SET status=$1, error=$2, finished_at=now()
 WHERE status=$3`, internal.JobInterrupted, note, internal.JobRunning)
	if err != nil {
		log.Printf("db: InterruptRunningJobs: %v", err)
		return 0
	}
	n, _ := res.RowsAffected()
	return int(n)
}

func (s *Store) PruneJobs(before time.Time) int {
	res, err := s.conn.Exec(`DELETE FROM ai_jobs WHERE created_at < $1`, before)
	if err != nil {
		log.Printf("db: PruneJobs: %v", err)
		return 0
	}
	n, _ := res.RowsAffected()
	return int(n)
}

var _ internal.JobPersister = (*Store)(nil)
