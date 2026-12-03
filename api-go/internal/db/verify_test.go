package db

import (
	"context"
	"strings"
	"testing"
)

func TestVerifySeesEveryChange(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	syncActs(t, s, 1, sampleActivities(1))

	var report strings.Builder
	if err := Verify(ctx, s.conn, s.conn, &report); err != nil {
		t.Fatalf("a database against itself: %v\n%s", err, report.String())
	}

	before, err := Summarise(ctx, s.conn)
	if err != nil {
		t.Fatal(err)
	}
	for _, change := range []string{
		`UPDATE activities SET name = name || '.' WHERE id = 1`,
		`UPDATE activities SET contrib = '{"run": 1.0000001}' WHERE id = 1`,
		`UPDATE activities SET start_time = start_time + interval '1 microsecond' WHERE id = 1`,
		`DELETE FROM activities WHERE id = 3`,
	} {
		if _, err := s.conn.Exec(change); err != nil {
			t.Fatal(err)
		}
		after, err := Summarise(ctx, s.conn)
		if err != nil {
			t.Fatal(err)
		}
		if after["activities"] == before["activities"] {
			t.Errorf("not detected: %s", change)
		}
		before = after
	}
	// The ledger's applied_at differs between servers by nature; it must
	// not count as a difference.
	if _, err := s.conn.Exec(`UPDATE schema_migrations SET applied_at = applied_at - interval '1 day'`); err != nil {
		t.Fatal(err)
	}
	after, _ := Summarise(ctx, s.conn)
	if after["schema_migrations"] != before["schema_migrations"] {
		t.Error("applied_at changed the schema_migrations checksum")
	}
}
