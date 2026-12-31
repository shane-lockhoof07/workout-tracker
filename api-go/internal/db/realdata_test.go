package db

import (
	"database/sql"
	"os"
	"testing"
)

// TestRealDataResyncWritesNothing runs against a restored copy of a real
// database (REALDATA_DATABASE_URL), never the live one. Re-syncing what is
// stored must write nothing; everything runs in a transaction that is rolled
// back, so the copy is left as it was.
func TestRealDataResyncWritesNothing(t *testing.T) {
	dsn := os.Getenv("REALDATA_DATABASE_URL")
	if dsn == "" {
		t.Skip("REALDATA_DATABASE_URL not set")
	}
	conn, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	s := NewStore(conn)

	for _, u := range s.Users() {
		acts, sessions := s.Activities(u.ID), s.Sessions(u.ID)
		tx, err := conn.Begin()
		if err != nil {
			t.Fatal(err)
		}
		ra, err := syncActivities(tx, u.ID, acts, nil)
		if err != nil {
			tx.Rollback()
			t.Fatalf("user %d activities: %v", u.ID, err)
		}
		rs, err := syncSessions(tx, u.ID, sessions, nil)
		tx.Rollback()
		if err != nil {
			t.Fatalf("user %d sessions: %v", u.ID, err)
		}
		t.Logf("user %d: activities %+v, sessions %+v", u.ID, ra, rs)
		if ra.Inserted+ra.Updated+ra.Deleted != 0 || rs.Inserted+rs.Updated+rs.Deleted != 0 {
			t.Errorf("user %d: a re-sync of unchanged data wrote rows", u.ID)
		}
	}
}
