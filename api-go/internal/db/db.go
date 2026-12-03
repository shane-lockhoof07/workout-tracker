package db

import (
	"database/sql"
	"errors"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/lib/pq"
)

// Connect opens the pool and applies migrations.
//
// DSN comes from DATABASE_URL, matching the convention the other apps on this
// cluster use:
//
//	postgres://workout:pw@postgres.postgres-db.svc.cluster.local:5432/workout_tracker?sslmode=disable
//
// The host must be fully qualified. Postgres lives in the postgres-db
// namespace and this app does not, so a short "postgres" does not resolve —
// and the failure looks like a DNS error at startup rather than anything
// pointing at the namespace.
func Connect(dsn string) (*sql.DB, error) {
	conn, err := sql.Open("postgres", dsn)
	if err != nil {
		return nil, fmt.Errorf("opening database: %w", err)
	}

	// Two users on a Raspberry Pi sharing a Postgres with three other apps.
	// A large pool here would take connection slots from them for no benefit.
	conn.SetMaxOpenConns(8)
	conn.SetMaxIdleConns(4)
	// Postgres or a network hiccup can leave a pooled connection dead; recycling
	// bounds how long a stale one can sit waiting to fail a request.
	conn.SetConnMaxLifetime(30 * time.Minute)

	// sql.Open is lazy — it validates the DSN but connects on first use. Ping
	// so a bad password or an unreachable host fails here, where the log says
	// so plainly, instead of on someone's first page load.
	//
	// Retry rather than failing immediately. Postgres is a shared instance on
	// the same small box: a pod that starts while it is still replaying WAL,
	// or during its own rollout, gets "connection refused" for a few seconds.
	// Exiting there means the container dies, restarts, and the whole thing is
	// decided by whether the race happens to go the right way — which is how
	// this looked in production: refused on first boot, fine on the retry.
	//
	// Bounded, because a genuinely wrong password must still fail loudly
	// rather than retrying forever behind a healthy-looking pod.
	if err := pingWithRetry(conn); err != nil {
		conn.Close()
		return nil, err
	}

	if err := Migrate(conn); err != nil {
		conn.Close()
		return nil, fmt.Errorf("migrating: %w", err)
	}
	return conn, nil
}

// Open connects without migrating: for tools that only read, such as verify,
// which must never change the schema of the database it is checking.
func Open(dsn string) (*sql.DB, error) {
	conn, err := sql.Open("postgres", dsn)
	if err != nil {
		return nil, fmt.Errorf("opening database: %w", err)
	}
	conn.SetMaxOpenConns(2)
	if err := pingWithRetry(conn); err != nil {
		conn.Close()
		return nil, err
	}
	return conn, nil
}

// DSN returns the configured connection string, or "" when there is none.
func DSN() string { return os.Getenv("DATABASE_URL") }

// connectTimeout bounds how long to wait for Postgres before giving up.
//
// Long enough to cover a restart of the shared instance including WAL replay,
// short enough that a real misconfiguration is not hidden behind minutes of a
// pod that looks like it is starting.
const connectTimeout = 90 * time.Second

// pingWithRetry waits for Postgres, distinguishing "not up yet" from "will
// never work".
func pingWithRetry(conn *sql.DB) error {
	deadline := time.Now().Add(connectTimeout)
	delay := 500 * time.Millisecond
	attempt := 0

	for {
		attempt++
		err := conn.Ping()
		if err == nil {
			if attempt > 1 {
				log.Printf("db: connected after %d attempt(s)", attempt)
			}
			return nil
		}

		// An authentication or authorisation failure will not fix itself.
		// Retrying it wastes 90 seconds and buries the real problem.
		if isPermanent(err) {
			return fmt.Errorf("connecting to postgres: %w", err)
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("connecting to postgres after %v: %w", connectTimeout, err)
		}

		log.Printf("db: not ready (%v) — retrying in %v", err, delay)
		time.Sleep(delay)
		// Back off, but keep checking often enough that a database returning
		// after 3 seconds does not cost 30 seconds of startup.
		if delay < 5*time.Second {
			delay *= 2
		}
	}
}

// isPermanent reports whether an error will still be there in a minute.
//
// Postgres reports these through SQLSTATE, which is stable across versions —
// matching on message text would break the first time a message is reworded.
func isPermanent(err error) bool {
	var pqErr *pq.Error
	if !errors.As(err, &pqErr) {
		// A dial failure is not a *pq.Error; those are exactly the transient
		// ones worth retrying.
		return false
	}
	switch pqErr.Code.Class() {
	case "28": // invalid authorization specification (bad password, no such role)
		return true
	case "3D": // invalid catalog name (database does not exist)
		return true
	case "42": // syntax error or access rule violation (missing grants)
		return true
	}
	return false
}
