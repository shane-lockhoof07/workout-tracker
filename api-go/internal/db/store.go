package db

import (
	"database/sql"
	"encoding/json"
	"log"
	"time"

	"workout-tracker/internal"
)

// Store is the Postgres implementation of internal.Store.
//
// The interface it satisfies was written against an in-memory map, so several
// methods take or return whole slices ("here is this user's entire activity
// list"). Rather than change every handler, those are implemented as a delete
// -and-reinsert inside one transaction: the caller's mental model is a
// wholesale replacement, and doing it atomically means a reader never observes
// the half-replaced state.
//
// Errors are logged rather than returned, because the interface has no error
// in its signatures. That is a real tradeoff and the reason failures are
// logged loudly: a write that silently does nothing is the worst outcome, so
// every path that can fail says so in the log.
type Store struct {
	conn *sql.DB
	now  func() time.Time
}

// Conn is the underlying pool, for stores that share it (AI settings).
func (s *Store) Conn() *sql.DB { return s.conn }

func NewStore(conn *sql.DB) *Store {
	return &Store{conn: conn, now: time.Now}
}

func (s *Store) Now() time.Time { return s.now() }

// jsonb marshals a value for a JSONB column. A nil slice or map must become
// SQL NULL rather than the literal "null", so that reading it back yields an
// empty Go value instead of a decode of the string.
//
// The result is a string, not []byte, and that distinction is load-bearing.
// lib/pq encodes []byte as a bytea hex literal (\x7b...), which Postgres
// rejects for a json column — and pq.CopyIn does not go through the usual
// parameter path, so the mistake only shows up as "invalid input syntax for
// type json" at COPY flush time, after every row has been buffered.
// jsonbObj is jsonb for columns declared NOT NULL. A DEFAULT does not apply
// when a statement passes NULL explicitly, so a nil map here would violate the
// constraint rather than fall back to '{}'. Used for vectors and contrib,
// which are always conceptually present even when empty.
func jsonbObj(v any) any {
	if out := jsonb(v); out != nil {
		return out
	}
	return "{}"
}

func jsonb(v any) any {
	if v == nil {
		return nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		log.Printf("db: marshalling jsonb: %v", err)
		return nil
	}
	if string(b) == "null" {
		return nil
	}
	return string(b)
}

// unjson decodes a nullable JSONB column into dst, leaving dst untouched when
// the column is NULL.
func unjson(raw []byte, dst any) {
	if len(raw) == 0 {
		return
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		log.Printf("db: unmarshalling jsonb: %v", err)
	}
}

// ns converts an empty string to NULL, keeping "" and NULL from becoming two
// different representations of "not set" in the same column.
func ns(v string) any {
	if v == "" {
		return nil
	}
	return v
}

// nf maps a zero float to NULL, so "not measured" and "measured as zero" stay
// distinguishable — the coaster's raw grams are absent on a manual entry.
func nf(v float64) any {
	if v == 0 {
		return nil
	}
	return v
}

// ni maps a zero int to NULL. Battery percent is genuinely unknown when the
// device does not report it, which is not the same as a flat battery.
func ni(v int) any {
	if v == 0 {
		return nil
	}
	return v
}

// nts maps an empty timestamp string to NULL. A coaster payload posted before
// NTP landed has no start time, and storing "" would fail the column type.
func nts(v string) any {
	if v == "" {
		return nil
	}
	return v
}

// nz64 maps a zero id to NULL. Zero means "not from Garmin", and the unique
// index must not treat several such rows as duplicates of each other.
func nz64(v int64) any {
	if v == 0 {
		return nil
	}
	return v
}

func str(v sql.NullString) string {
	if v.Valid {
		return v.String
	}
	return ""
}

func iptr(v sql.NullInt64) *int {
	if !v.Valid {
		return nil
	}
	n := int(v.Int64)
	return &n
}

func pv(p *int) any {
	if p == nil {
		return nil
	}
	return *p
}

// tx runs fn in a transaction, rolling back on error. Used by every
// replace-whole-collection write.
func (s *Store) tx(what string, fn func(*sql.Tx) error) {
	t, err := s.conn.Begin()
	if err != nil {
		log.Printf("db: %s: begin: %v", what, err)
		return
	}
	if err := fn(t); err != nil {
		t.Rollback() //nolint:errcheck
		log.Printf("db: %s: %v", what, err)
		return
	}
	if err := t.Commit(); err != nil {
		log.Printf("db: %s: commit: %v", what, err)
	}
}

// NextID allocates from a single counter shared by every entity, matching the
// in-memory store's behaviour. UPDATE ... RETURNING is atomic, so two
// concurrent callers cannot receive the same id.
func (s *Store) NextID() int {
	var id int
	err := s.conn.QueryRow(
		`UPDATE id_counter SET next_id = next_id + 1 WHERE only_row RETURNING next_id - 1`,
	).Scan(&id)
	if err != nil {
		log.Printf("db: NextID: %v", err)
		return 0
	}
	return id
}

// SeedIDCounter advances the counter past every id already stored, so that
// data imported with explicit ids (a migration from the in-memory store) does
// not collide with the next allocation.
func (s *Store) SeedIDCounter() {
	const q = `
UPDATE id_counter SET next_id = GREATEST(next_id, 1 + (
    SELECT COALESCE(MAX(m), 0) FROM (
        SELECT MAX(id) AS m FROM users
        UNION ALL SELECT MAX(id) FROM activities
        UNION ALL SELECT MAX(id) FROM planned_sessions
        UNION ALL SELECT MAX(id) FROM plans
        UNION ALL SELECT MAX(id) FROM events
        UNION ALL SELECT MAX(id) FROM goals
        UNION ALL SELECT MAX(id) FROM targets
        UNION ALL SELECT MAX(id) FROM test_results
        UNION ALL SELECT MAX(id) FROM custom_protocols
        UNION ALL SELECT MAX(id) FROM calendar_blocks
        UNION ALL SELECT MAX(id) FROM training_blocks
        UNION ALL SELECT MAX(id) FROM pr_trackers
        UNION ALL SELECT MAX(id) FROM pr_results
    ) AS ids
)) WHERE only_row`
	if _, err := s.conn.Exec(q); err != nil {
		log.Printf("db: SeedIDCounter: %v", err)
	}
}

// --- users ------------------------------------------------------------------

func (s *Store) Users() []internal.User {
	rows, err := s.conn.Query(`
SELECT id, username, name, COALESCE(email,''), COALESCE(role,''),
       COALESCE(timezone,''), home_altitude_m, shift_worker,
       COALESCE(work_start,''), COALESCE(work_end,''), units,
       COALESCE(experience,''), COALESCE(typical_weekly_hours,0)
  FROM users ORDER BY id`)
	if err != nil {
		log.Printf("db: Users: %v", err)
		return []internal.User{}
	}
	defer rows.Close()

	out := []internal.User{}
	for rows.Next() {
		var u internal.User
		var alt int
		if err := rows.Scan(&u.ID, &u.Username, &u.Name, &u.Email, &u.Role,
			&u.Timezone, &alt, &u.ShiftWorker, &u.WorkStart, &u.WorkEnd,
			&u.Units, &u.Experience, &u.TypicalWeeklyHours); err != nil {
			log.Printf("db: Users scan: %v", err)
			continue
		}
		u.HomeAltitudeM = internal.Metres(alt)
		out = append(out, u)
	}
	logCut("Users", 0, rows)
	return out
}

// SaveUser upserts one user's profile. Used by the test seed.
func (s *Store) SaveUser(u internal.User) {
	_, err := s.conn.Exec(`
INSERT INTO users (id, username, name, email, role, timezone, home_altitude_m,
                   shift_worker, work_start, work_end, units, experience,
                   typical_weekly_hours)
VALUES ($1,$2,$3,$4,COALESCE($5,'member'),$6,$7,$8,$9,$10,$11,$12,$13)
ON CONFLICT (id) DO UPDATE SET
    username=EXCLUDED.username, name=EXCLUDED.name, email=EXCLUDED.email,
    -- role is not updated here: it is the account's access level and only
    -- the sign-in store changes it.
    timezone=EXCLUDED.timezone,
    home_altitude_m=EXCLUDED.home_altitude_m,
    shift_worker=EXCLUDED.shift_worker, work_start=EXCLUDED.work_start,
    work_end=EXCLUDED.work_end, units=EXCLUDED.units,
    experience=EXCLUDED.experience,
    typical_weekly_hours=EXCLUDED.typical_weekly_hours`,
		u.ID, u.Username, u.Name, ns(u.Email), ns(u.Role), ns(u.Timezone),
		u.HomeAltitudeM.Int(), u.ShiftWorker, ns(u.WorkStart), ns(u.WorkEnd),
		u.Units, ns(u.Experience), u.TypicalWeeklyHours)
	if err != nil {
		log.Printf("db: SaveUser: %v", err)
	}
}

func (s *Store) SetWorkHours(uid int, start, end string, weeklyHours float64) error {
	_, err := s.conn.Exec(`UPDATE users SET work_start=$2, work_end=$3, typical_weekly_hours=$4 WHERE id=$1`,
		uid, ns(start), ns(end), weeklyHours)
	if err != nil {
		log.Printf("db: SetWorkHours(%d): %v", uid, err)
	}
	return err
}

// Compile-time proof that this satisfies the interface the handlers use. The
// interface has 37 methods; without this a missing one would surface as a
// startup panic on the Pi rather than a build error here.
var _ internal.Store = (*Store)(nil)
